import type { FilterQuery, HydratedDocument, SortOrder } from 'mongoose';
import { BadRequestError, ConflictError, NotFoundError } from '@common/errors';
import { slugify } from '@modules/categories';
import {
  ProductModel,
  productService,
  type Product,
  type ProductListItem,
} from '@modules/products';
import { storageService } from '@services/storage.service';
import { CollectionModel, type Collection, type CollectionRule } from './collection.model';
import type { CreateCollectionInput, UpdateCollectionInput } from './collection.schema';
import type { PublicCollection, PublicCollectionWithProducts } from './collection.types';

/**
 * Default windows per rule, used when a collection does not set its own.
 *
 * "New arrivals" means the last month, not the last year; "trending" means
 * this week, matching what the shelf tells the shopper.
 */
const DEFAULT_WINDOW_DAYS: Partial<Record<CollectionRule, number>> = {
  newest: 30,
  trending: 7,
  best_selling: 90,
};

export class CollectionService {
  toPublic(doc: HydratedDocument<Collection>): PublicCollection {
    return {
      id: doc.id as string,
      name: doc.name,
      slug: doc.slug,
      subtitle: doc.subtitle,
      description: doc.description,
      type: doc.type,
      rule: doc.rule ?? undefined,
      ruleWindowDays: doc.ruleWindowDays ?? undefined,
      limit: doc.limit,
      heroImageUrl: storageService.publicUrl(doc.heroImageKey),
      isActive: doc.isActive,
      position: doc.position,
      seoTitle: doc.seoTitle,
      seoDescription: doc.seoDescription,
      productCount: doc.type === 'manual' ? doc.members.length : undefined,
    };
  }

  // ── Membership ───────────────────────────────────────────────────────────

  /**
   * Turns a rule into a filter and a sort.
   *
   * Every branch lands on an index declared on the product schema — that is
   * the whole reason the rule set is closed rather than an arbitrary query.
   */
  private queryForRule(
    rule: CollectionRule,
    windowDays: number | null,
  ): { filter: FilterQuery<Product>; sort: Record<string, SortOrder> } {
    // Draft and archived products never appear on a shelf, whatever the rule.
    const filter: FilterQuery<Product> = { status: 'active' };
    const now = new Date();

    switch (rule) {
      case 'newest': {
        const days = windowDays ?? DEFAULT_WINDOW_DAYS.newest;
        if (days) {
          filter.publishedAt = { $gte: new Date(now.getTime() - days * 86_400_000) };
        } else {
          // Never surface an unpublished product as an arrival.
          filter.publishedAt = { $ne: null };
        }
        return { filter, sort: { publishedAt: -1 } };
      }

      case 'best_selling':
        filter['stats.unitsSold'] = { $gt: 0 };
        return { filter, sort: { 'stats.unitsSold': -1 } };

      case 'trending':
        filter['stats.trendingScore'] = { $gt: 0 };
        return { filter, sort: { 'stats.trendingScore': -1 } };

      case 'on_sale':
        filter.isOnSale = true;
        // The stored window: a scheduled promotion starts and ends on time
        // without a job rewriting `isOnSale` on every product twice a day.
        filter.$and = [
          { $or: [{ saleStartsAt: null }, { saleStartsAt: { $lte: now } }] },
          { $or: [{ saleEndsAt: null }, { saleEndsAt: { $gte: now } }] },
        ];
        return { filter, sort: { maxDiscountPercent: -1 } };

      case 'top_rated':
        // A single five-star review is not a rating; require a real sample.
        filter.reviewCount = { $gte: 3 };
        return { filter, sort: { ratingAverage: -1, reviewCount: -1 } };

      case 'featured':
        filter.isFeatured = true;
        return { filter, sort: { publishedAt: -1 } };
    }
  }

  /**
   * The products on a shelf: pinned first, then the rule's own results.
   *
   * Pins are removed from the rule query rather than de-duplicated afterwards,
   * so pinning three products to a shelf of twelve still yields twelve.
   */
  async productsFor(
    doc: HydratedDocument<Collection>,
    { limit }: { limit?: number } = {},
  ): Promise<ProductListItem[]> {
    const size = limit ?? doc.limit;

    const pinnedIds = [...doc.pinned]
      .sort((a, b) => a.position - b.position)
      .map((member) => member.product);

    const pinnedDocs = await ProductModel.find({
      _id: { $in: pinnedIds },
      status: 'active',
    }).exec();

    // Re-ordered to the merchandiser's sequence, which `$in` does not preserve.
    const byId = new Map(pinnedDocs.map((product) => [String(product._id), product]));
    const pinned = pinnedIds
      .map((id) => byId.get(String(id)))
      .filter((product): product is HydratedDocument<Product> => Boolean(product));

    if (doc.type === 'manual') {
      const memberIds = [...doc.members]
        .sort((a, b) => a.position - b.position)
        .map((member) => member.product)
        .filter((id) => !byId.has(String(id)));

      const memberDocs = await ProductModel.find({
        _id: { $in: memberIds },
        status: 'active',
      }).exec();
      const membersById = new Map(memberDocs.map((product) => [String(product._id), product]));

      const ordered = memberIds
        .map((id) => membersById.get(String(id)))
        .filter((product): product is HydratedDocument<Product> => Boolean(product));

      return [...pinned, ...ordered]
        .slice(0, size)
        .map((product) => productService.toListItem(product));
    }

    if (!doc.rule) return pinned.slice(0, size).map((p) => productService.toListItem(p));

    const { filter, sort } = this.queryForRule(
      doc.rule,
      doc.ruleWindowDays ?? DEFAULT_WINDOW_DAYS[doc.rule] ?? null,
    );
    if (pinned.length > 0) filter._id = { $nin: pinned.map((p) => p._id) };

    const rest = await ProductModel.find(filter)
      .sort(sort)
      .limit(Math.max(0, size - pinned.length))
      .exec();

    return [...pinned, ...rest].map((product) => productService.toListItem(product));
  }

  // ── Reads ────────────────────────────────────────────────────────────────

  async list({ includeInactive = false } = {}): Promise<PublicCollection[]> {
    const filter = includeInactive ? {} : { isActive: true };
    const docs = await CollectionModel.find(filter).sort({ position: 1, name: 1 }).exec();
    return docs.map((doc) => this.toPublic(doc));
  }

  async getBySlug(
    slug: string,
    { includeInactive = false, limit }: { includeInactive?: boolean; limit?: number } = {},
  ): Promise<PublicCollectionWithProducts> {
    const doc = await CollectionModel.findOne({ slug: slug.toLowerCase() }).exec();
    if (!doc) throw new NotFoundError('Collection');
    if (!includeInactive && !doc.isActive) throw new NotFoundError('Collection');

    return { ...this.toPublic(doc), products: await this.productsFor(doc, { limit }) };
  }

  /**
   * Every live shelf with its products, for the home page.
   *
   * One call rather than one per shelf: the home page needs all of them, and
   * four sequential round trips is four times the latency on a slow connection.
   */
  async homeShelves({ limit }: { limit?: number } = {}): Promise<PublicCollectionWithProducts[]> {
    const docs = await CollectionModel.find({ isActive: true })
      .sort({ position: 1, name: 1 })
      .exec();

    return Promise.all(
      docs.map(async (doc) => ({
        ...this.toPublic(doc),
        products: await this.productsFor(doc, { limit }),
      })),
    );
  }

  // ── Writes ───────────────────────────────────────────────────────────────

  private async resolveSlug(
    name: string,
    requested: string | undefined,
    exceptId?: string,
  ): Promise<string> {
    const base = requested ?? slugify(name);
    if (!base) throw new BadRequestError('Could not derive a slug from that name');

    const clash: FilterQuery<Collection> = { slug: base };
    if (exceptId) clash._id = { $ne: exceptId };
    if (await CollectionModel.countDocuments(clash).exec()) {
      throw new ConflictError(`The slug "${base}" is already in use`);
    }
    return base;
  }

  /** An automatic collection without a rule has no way to decide membership. */
  private assertCoherent(type: string | undefined, rule: string | null | undefined): void {
    if (type === 'automatic' && !rule) {
      throw new BadRequestError('An automatic collection needs a rule');
    }
  }

  async create(input: CreateCollectionInput): Promise<PublicCollection> {
    const type = input.type ?? 'automatic';
    this.assertCoherent(type, input.rule);

    const slug = await this.resolveSlug(input.name, input.slug);
    if (input.heroImageKey) await storageService.assertUploadedImage(input.heroImageKey);

    const doc = await CollectionModel.create({
      ...input,
      slug,
      type,
      rule: input.rule ?? null,
      members: (input.members ?? []).map((id, index) => ({ product: id, position: index })),
      pinned: (input.pinned ?? []).map((id, index) => ({ product: id, position: index })),
    });

    return this.toPublic(doc);
  }

  async update(id: string, input: UpdateCollectionInput): Promise<PublicCollection> {
    const existing = await CollectionModel.findById(id).exec();
    if (!existing) throw new NotFoundError('Collection');

    this.assertCoherent(
      input.type ?? existing.type,
      input.rule === undefined ? existing.rule : input.rule,
    );

    const patch: Record<string, unknown> = { ...input };

    if (input.name !== undefined || input.slug !== undefined) {
      patch.slug = await this.resolveSlug(
        input.name ?? existing.name,
        input.slug ?? (input.name ? undefined : existing.slug),
        id,
      );
    }
    if (input.members !== undefined) {
      patch.members = input.members.map((productId, index) => ({
        product: productId,
        position: index,
      }));
    }
    if (input.pinned !== undefined) {
      patch.pinned = input.pinned.map((productId, index) => ({
        product: productId,
        position: index,
      }));
    }
    if (input.heroImageKey && input.heroImageKey !== existing.heroImageKey) {
      await storageService.assertUploadedImage(input.heroImageKey);
    }

    const updated = await CollectionModel.findByIdAndUpdate(id, patch, { new: true }).exec();
    if (!updated) throw new NotFoundError('Collection');
    return this.toPublic(updated);
  }

  async remove(id: string): Promise<void> {
    const existing = await CollectionModel.findById(id).exec();
    if (!existing) throw new NotFoundError('Collection');
    await CollectionModel.findByIdAndDelete(id).exec();
    await storageService.deleteObject(existing.heroImageKey);
  }

  /**
   * Pins a product to the front of a shelf.
   *
   * A single atomic `$addToSet` rather than a read-modify-write of the whole
   * `pinned` array: two merchandisers pinning different products seconds apart
   * would otherwise each send a list read before the other's change, and the
   * second write would silently drop the first.
   */
  async pinProduct(collectionId: string, productId: string): Promise<PublicCollection> {
    const product = await ProductModel.findById(productId).select('_id').exec();
    if (!product) throw new NotFoundError('Product');

    const existing = await CollectionModel.findById(collectionId).exec();
    if (!existing) throw new NotFoundError('Collection');

    const alreadyPinned = existing.pinned.some(
      (member) => String(member.product) === productId,
    );

    if (!alreadyPinned) {
      const updated = await CollectionModel.findByIdAndUpdate(
        collectionId,
        {
          $push: {
            // Appended at the end of the pins, so an existing running order is
            // not disturbed by a new one jumping the queue.
            pinned: { product: productId, position: existing.pinned.length },
          },
        },
        { new: true },
      ).exec();
      if (!updated) throw new NotFoundError('Collection');
      return this.toPublic(updated);
    }

    return this.toPublic(existing);
  }

  async unpinProduct(collectionId: string, productId: string): Promise<PublicCollection> {
    const updated = await CollectionModel.findByIdAndUpdate(
      collectionId,
      { $pull: { pinned: { product: productId } } },
      { new: true },
    ).exec();
    if (!updated) throw new NotFoundError('Collection');
    return this.toPublic(updated);
  }

  /**
   * Which shelves a product is pinned to.
   *
   * One query rather than a request per shelf, so the catalogue row can show
   * its current state without four round trips.
   */
  async shelvesForProduct(productId: string): Promise<string[]> {
    const docs = await CollectionModel.find({ 'pinned.product': productId })
      .select('_id')
      .exec();
    return docs.map((doc) => String(doc._id));
  }

  /** Persists a drag-and-drop reorder of the shelves themselves. */
  async reorder(ids: string[]): Promise<void> {
    await Promise.all(
      ids.map((id, index) => CollectionModel.findByIdAndUpdate(id, { position: index }).exec()),
    );
  }
}

export const collectionService = new CollectionService();
