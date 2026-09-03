import type { HydratedDocument } from 'mongoose';
import { BadRequestError, ConflictError, NotFoundError } from '@common/errors';
import { storageService } from '@services/storage.service';
import type { Category } from './category.model';
import { categoryRepository } from './category.repository';
import type { CreateCategoryInput, UpdateCategoryInput } from './category.schema';
import type { CategoryDetail, CategoryTreeNode, PublicCategory } from './category.types';

/** The deepest the taxonomy nests: aisle › shelf › type. */
export const MAX_CATEGORY_DEPTH = 3;

/** "Health & Beauty" → "health-beauty". */
export function slugify(value: string): string {
  return value
    .normalize('NFKD')
    .replace(/[\u0300-\u036f]/g, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 140);
}

export class CategoryService {
  /** Document → wire shape. The R2 key never leaves the API. */
  toPublic(doc: HydratedDocument<Category>): PublicCategory {
    return {
      id: doc.id as string,
      name: doc.name,
      slug: doc.slug,
      description: doc.description,
      parentId: doc.parent ? String(doc.parent) : null,
      level: doc.level,
      icon: doc.icon,
      imageUrl: storageService.publicUrl(doc.imageKey),
      imageAlt: doc.imageAlt,
      seoTitle: doc.seoTitle,
      seoDescription: doc.seoDescription,
      seoKeywords: doc.seoKeywords ?? [],
      position: doc.position,
      isActive: doc.isActive,
      createdAt: doc.createdAt,
      updatedAt: doc.updatedAt,
    };
  }

  /**
   * The storefront's one call: the taxonomy nested to `depth`.
   *
   * Assembled from a single ordered find rather than a query per parent, and
   * in one pass: every row becomes a node, then each is attached to its parent.
   * `depth` exists because the homepage strip needs only the top level, and
   * shipping a few hundred descendants to draw nine tiles is bandwidth the
   * shopper waits on.
   */
  async getTree(includeInactive = false, depth: 1 | 2 | 3 = 3): Promise<CategoryTreeNode[]> {
    const filter: Record<string, unknown> = includeInactive ? {} : { isActive: true };
    filter.level = { $lte: depth };

    const docs = await categoryRepository.findAllOrdered(filter);

    const roots: CategoryTreeNode[] = [];
    const byId = new Map<string, CategoryTreeNode>();

    for (const doc of docs) {
      byId.set(String(doc._id), { ...this.toPublic(doc), children: [] });
    }

    // `findAllOrdered` sorts by level, so a parent is always in the map before
    // the children that look it up.
    for (const doc of docs) {
      const node = byId.get(String(doc._id)) as CategoryTreeNode;
      if (!doc.parent) {
        roots.push(node);
        continue;
      }
      // A child whose parent is inactive (and therefore absent from this list)
      // is dropped rather than orphaned into the top level.
      byId.get(String(doc.parent))?.children.push(node);
    }

    return roots;
  }

  async list(filter: {
    includeInactive?: boolean;
    level?: number;
    parentId?: string;
  }): Promise<PublicCategory[]> {
    const query: Record<string, unknown> = {};
    if (!filter.includeInactive) query.isActive = true;
    if (filter.level) query.level = filter.level;
    if (filter.parentId) query.parent = filter.parentId;

    const docs = await categoryRepository.findAllOrdered(query);
    return docs.map((doc) => this.toPublic(doc));
  }

  async getBySlug(slug: string): Promise<PublicCategory> {
    const doc = await categoryRepository.findBySlug(slug);
    if (!doc) throw new NotFoundError('Category');
    return this.toPublic(doc);
  }

  /**
   * A category plus its children and its breadcrumb trail.
   *
   * What every category landing page needs, in one round trip. Inactive
   * children are dropped — the storefront must not link to an aisle that has
   * been taken down.
   */
  async getDetailBySlug(slug: string, includeInactive = false): Promise<CategoryDetail> {
    const doc = await categoryRepository.findBySlug(slug);
    if (!doc) throw new NotFoundError('Category');
    if (!includeInactive && !doc.isActive) throw new NotFoundError('Category');

    const children = await categoryRepository.findChildren(doc.id as string);

    // Walk up to the root. The chain is at most three long, so the loop is
    // bounded and cheaper than an aggregation.
    const ancestors: PublicCategory[] = [];
    let cursor = doc.parent ? await categoryRepository.findById(String(doc.parent)) : null;
    while (cursor) {
      ancestors.unshift(this.toPublic(cursor));
      cursor = cursor.parent ? await categoryRepository.findById(String(cursor.parent)) : null;
    }

    return {
      ...this.toPublic(doc),
      children: children
        .filter((child) => includeInactive || child.isActive)
        .map((child) => this.toPublic(child)),
      ancestors,
    };
  }

  async getById(id: string): Promise<PublicCategory> {
    const doc = await categoryRepository.findById(id);
    if (!doc) throw new NotFoundError('Category');
    return this.toPublic(doc);
  }

  /**
   * Resolves the parent and the level together, because they are one decision:
   * a category sits one level below its parent. Three levels is the cap —
   * enforced here rather than trusted from the client, since `level` is what
   * every storefront query filters on.
   */
  private async resolveParent(parentId?: string | null): Promise<{
    parent: string | null;
    level: 1 | 2 | 3;
  }> {
    if (!parentId) return { parent: null, level: 1 };

    const parent = await categoryRepository.findById(parentId);
    if (!parent) throw new BadRequestError('Parent category does not exist');
    if (parent.level >= MAX_CATEGORY_DEPTH) {
      throw new BadRequestError(
        `Categories can only be nested ${MAX_CATEGORY_DEPTH} levels deep`,
      );
    }
    return { parent: parentId, level: (parent.level + 1) as 1 | 2 | 3 };
  }

  /** How many levels the branch rooted at `id` occupies; 1 when it is a leaf. */
  private async subtreeDepth(id: string): Promise<number> {
    const children = await categoryRepository.findChildren(id);
    if (children.length === 0) return 1;

    const depths = await Promise.all(
      children.map((child) => this.subtreeDepth(String(child._id))),
    );
    return 1 + Math.max(...depths);
  }

  /** Whether `candidateId` sits somewhere beneath `ancestorId`. */
  private async isDescendantOf(candidateId: string, ancestorId: string): Promise<boolean> {
    let current = await categoryRepository.findById(candidateId);

    // Walks up rather than down: a category has one parent but many children,
    // and the chain is at most three long.
    while (current?.parent) {
      if (String(current.parent) === ancestorId) return true;
      current = await categoryRepository.findById(String(current.parent));
    }
    return false;
  }

  /** Rewrites the levels of everything beneath a category that has moved. */
  private async relevelDescendants(id: string, parentLevel: number): Promise<void> {
    const children = await categoryRepository.findChildren(id);

    for (const child of children) {
      const level = parentLevel + 1;
      await categoryRepository.updateById(String(child._id), { level } as never);
      await this.relevelDescendants(String(child._id), level);
    }
  }

  private async resolveSlug(
    name: string,
    requested: string | undefined,
    exceptId?: string,
  ): Promise<string> {
    const base = requested ?? slugify(name);
    if (!base) throw new BadRequestError('Could not derive a slug from that name');
    if (await categoryRepository.slugTaken(base, exceptId)) {
      throw new ConflictError(`The slug "${base}" is already in use`);
    }
    return base;
  }

  async create(input: CreateCategoryInput): Promise<PublicCategory> {
    const { parent, level } = await this.resolveParent(input.parentId);
    const slug = await this.resolveSlug(input.name, input.slug);

    // Confirm the image really landed in R2 before it is recorded, so a failed
    // upload cannot leave the storefront rendering a broken image.
    if (input.imageKey) await storageService.assertUploadedImage(input.imageKey);

    const doc = await categoryRepository.create({
      ...input,
      slug,
      parent: parent as never,
      level,
      seoKeywords: input.seoKeywords ?? [],
      position: input.position ?? (await categoryRepository.nextPosition(parent)),
      isActive: input.isActive ?? true,
    });

    return this.toPublic(doc);
  }

  async update(id: string, input: UpdateCategoryInput): Promise<PublicCategory> {
    const existing = await categoryRepository.findById(id);
    if (!existing) throw new NotFoundError('Category');

    const patch: Record<string, unknown> = { ...input };
    delete patch.parentId;

    let newLevelForDescendants: number | null = null;

    if (input.parentId !== undefined) {
      if (input.parentId === id) {
        throw new BadRequestError('A category cannot be its own parent');
      }
      // Moving a category under one of its own descendants would detach the
      // whole branch from the tree into a cycle.
      if (input.parentId && (await this.isDescendantOf(input.parentId, id))) {
        throw new BadRequestError('A category cannot be moved under its own subcategory');
      }

      const { parent, level } = await this.resolveParent(input.parentId);

      // The branch travels with the category, so what has to fit is its whole
      // depth, not just the category itself.
      const depth = await this.subtreeDepth(id);
      if (level + depth - 1 > MAX_CATEGORY_DEPTH) {
        throw new BadRequestError(
          `Moving this category there would nest its subcategories more than ${MAX_CATEGORY_DEPTH} levels deep`,
        );
      }

      patch.parent = parent;
      patch.level = level;
      // Recorded so the cascade below runs only when the level actually moved.
      newLevelForDescendants = level === existing.level ? null : level;
    }

    if (input.name !== undefined || input.slug !== undefined) {
      patch.slug = await this.resolveSlug(
        input.name ?? existing.name,
        input.slug ?? (input.name ? undefined : existing.slug),
        id,
      );
    }

    if (input.imageKey && input.imageKey !== existing.imageKey) {
      await storageService.assertUploadedImage(input.imageKey);
    }

    const updated = await categoryRepository.updateById(id, patch as never);
    if (!updated) throw new NotFoundError('Category');

    // A moved category takes its branch with it, and `level` is what every
    // storefront query filters on — leaving descendants at their old level
    // would hide them from the tree entirely.
    if (newLevelForDescendants !== null) {
      await this.relevelDescendants(id, newLevelForDescendants);
    }

    // Only once the new key is safely persisted — otherwise a failed save
    // would have deleted the image that is still in use.
    if (input.imageKey && existing.imageKey && input.imageKey !== existing.imageKey) {
      await storageService.deleteObject(existing.imageKey);
    }

    return this.toPublic(updated);
  }

  async remove(id: string): Promise<void> {
    const existing = await categoryRepository.findById(id);
    if (!existing) throw new NotFoundError('Category');

    if (await categoryRepository.countChildren(id)) {
      throw new ConflictError('This category still has subcategories. Delete or move them first.');
    }

    await categoryRepository.deleteById(id);
    await storageService.deleteObject(existing.imageKey);
  }

  /** Persists a drag-and-drop reorder: array index becomes `position`. */
  async reorder(ids: string[]): Promise<void> {
    await Promise.all(
      ids.map((id, index) => categoryRepository.updateById(id, { position: index } as never)),
    );
  }
}

export const categoryService = new CategoryService();
