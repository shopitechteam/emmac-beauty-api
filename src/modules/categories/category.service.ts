import type { HydratedDocument } from 'mongoose';
import { BadRequestError, ConflictError, NotFoundError } from '@common/errors';
import { storageService } from '@services/storage.service';
import type { Category } from './category.model';
import { categoryRepository } from './category.repository';
import type { CreateCategoryInput, UpdateCategoryInput } from './category.schema';
import type { CategoryTreeNode, PublicCategory } from './category.types';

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
   * The storefront's one call: level-1 categories with their children nested.
   * Assembled from a single ordered find rather than a query per parent.
   */
  async getTree(includeInactive = false): Promise<CategoryTreeNode[]> {
    const docs = await categoryRepository.findAllOrdered(includeInactive ? {} : { isActive: true });

    const parents: CategoryTreeNode[] = [];
    const byId = new Map<string, CategoryTreeNode>();

    for (const doc of docs) {
      if (doc.level === 1) {
        const node: CategoryTreeNode = { ...this.toPublic(doc), children: [] };
        byId.set(node.id, node);
        parents.push(node);
      }
    }

    for (const doc of docs) {
      if (doc.level !== 2 || !doc.parent) continue;
      // A child whose parent is inactive (and therefore absent from this list)
      // is dropped rather than orphaned into the top level.
      byId.get(String(doc.parent))?.children.push(this.toPublic(doc));
    }

    return parents;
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

  async getById(id: string): Promise<PublicCategory> {
    const doc = await categoryRepository.findById(id);
    if (!doc) throw new NotFoundError('Category');
    return this.toPublic(doc);
  }

  /**
   * Resolves the parent and the level together, because they are one decision:
   * a category with a parent is level 2, and that parent must itself be a
   * level-1 category. Two levels, enforced here rather than trusted from the
   * client.
   */
  private async resolveParent(parentId?: string | null): Promise<{
    parent: string | null;
    level: 1 | 2;
  }> {
    if (!parentId) return { parent: null, level: 1 };

    const parent = await categoryRepository.findById(parentId);
    if (!parent) throw new BadRequestError('Parent category does not exist');
    if (parent.level !== 1) {
      throw new BadRequestError('Categories can only be nested one level deep');
    }
    return { parent: parentId, level: 2 };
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

    if (input.parentId !== undefined) {
      if (input.parentId === id) {
        throw new BadRequestError('A category cannot be its own parent');
      }
      // Demoting a parent that still has children would strand them at a
      // level that no longer exists.
      if (input.parentId && (await categoryRepository.countChildren(id)) > 0) {
        throw new BadRequestError(
          'Move or delete this category’s subcategories before nesting it under another',
        );
      }
      const { parent, level } = await this.resolveParent(input.parentId);
      patch.parent = parent;
      patch.level = level;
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
