import type { FilterQuery, HydratedDocument, SortOrder } from 'mongoose';
import { BaseRepository } from '@repositories/base.repository';
import { buildPaginationMeta, normalizePagination } from '@utils/pagination';
import type { PaginatedResult, PaginationParams } from '@/types/api.types';
import { ProductModel, type Product } from './product.model';

export class ProductRepository extends BaseRepository<Product> {
  constructor() {
    super(ProductModel);
  }

  findBySlug(slug: string): Promise<HydratedDocument<Product> | null> {
    return this.model.findOne({ slug: slug.toLowerCase() }).exec();
  }

  /** Slug uniqueness check that can exclude the row being edited. */
  async slugTaken(slug: string, exceptId?: string): Promise<boolean> {
    const filter: FilterQuery<Product> = { slug: slug.toLowerCase() };
    if (exceptId) filter._id = { $ne: exceptId };
    return (await this.model.countDocuments(filter).exec()) > 0;
  }

  /**
   * SKUs are unique across the catalogue, not just within a product, so this
   * looks at every product's variants — the same SKU on two products would
   * make stock adjustments ambiguous.
   */
  async skusTaken(skus: string[], exceptId?: string): Promise<string[]> {
    if (skus.length === 0) return [];
    const filter: FilterQuery<Product> = { 'variants.sku': { $in: skus } };
    if (exceptId) filter._id = { $ne: exceptId };

    const clashes = await this.model.find(filter).select('variants.sku').exec();
    const taken = new Set<string>();
    for (const doc of clashes) {
      for (const variant of doc.variants) {
        if (skus.includes(variant.sku)) taken.add(variant.sku);
      }
    }
    return [...taken];
  }

  /**
   * A page of products, optionally with the category resolved.
   *
   * `populateCategory` exists for the admin's full view, which shows a
   * category name per row: without it every row would read "Uncategorised",
   * and resolving them client-side would be a request per product.
   */
  async findPage(
    filter: FilterQuery<Product>,
    pagination: Partial<PaginationParams>,
    sort: Record<string, SortOrder>,
    { populateCategory = false }: { populateCategory?: boolean } = {},
  ): Promise<PaginatedResult<HydratedDocument<Product>>> {
    if (!populateCategory) return this.findPaginated(filter, pagination, sort);

    const { page, limit, skip } = normalizePagination(pagination);

    // The count runs alongside the page query, so the extra data costs one
    // round trip's latency rather than two.
    const [data, total] = await Promise.all([
      this.model
        .find(filter)
        .populate('category', 'name slug')
        .sort(sort)
        .skip(skip)
        .limit(limit)
        .exec(),
      this.model.countDocuments(filter).exec(),
    ]);

    return {
      data: data as HydratedDocument<Product>[],
      meta: buildPaginationMeta(total, page, limit),
    };
  }

  /** The distinct brands present in a filtered set, for the browse facets. */
  async distinctBrands(filter: FilterQuery<Product> = {}): Promise<string[]> {
    return this.model.distinct('brand', filter).exec();
  }

  /**
   * Applies a signed stock change to one variant in a single atomic update.
   *
   * The `$gte` guard is what makes it safe under concurrency: two checkouts
   * racing for the last unit both read stock 1, but only one update matches,
   * so the other is told there is none left instead of driving stock negative.
   */
  async adjustVariantStock(
    productId: string,
    variantId: string,
    delta: number,
  ): Promise<HydratedDocument<Product> | null> {
    const filter: FilterQuery<Product> = {
      _id: productId,
      'variants._id': variantId,
    };
    if (delta < 0) {
      filter.variants = { $elemMatch: { _id: variantId, stock: { $gte: -delta } } };
    }

    return this.model
      .findOneAndUpdate(filter, { $inc: { 'variants.$.stock': delta } }, { new: true })
      .exec();
  }

  countByCategory(categoryId: string): Promise<number> {
    return this.model.countDocuments({ category: categoryId }).exec();
  }
}

export const productRepository = new ProductRepository();
