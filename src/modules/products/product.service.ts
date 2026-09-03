import type { FilterQuery, HydratedDocument, SortOrder } from 'mongoose';
import { BadRequestError, ConflictError, NotFoundError } from '@common/errors';
import { categoryRepository } from '@modules/categories';
import { storageService } from '@services/storage.service';
import type { PaginatedResult } from '@/types/api.types';
import { slugify } from '@modules/categories';
import { ProductModel, type Product, type ProductVariant } from './product.model';
import { productRepository } from './product.repository';
import type {
  AdminListProductsQuery,
  CreateProductInput,
  ListProductsQuery,
  UpdateProductInput,
  VariantInput,
} from './product.schema';
import type { ProductListItem, PublicProduct, PublicVariant, StockState } from './product.types';

/** Best-first, so a product reports the most available state among its variants. */
const STOCK_RANK: Record<StockState, number> = { in: 3, low: 2, onRequest: 1, out: 0 };

function variantStockState(variant: ProductVariant): StockState {
  if (variant.stock > 0) {
    return variant.stock <= variant.lowStockThreshold ? 'low' : 'in';
  }
  return variant.isOnRequest ? 'onRequest' : 'out';
}

export class ProductService {
  // ── Derivation ───────────────────────────────────────────────────────────

  /**
   * Recomputes the fields denormalized from `variants`.
   *
   * Called on every write rather than in a hook, so the values are visible in
   * the same object the service then persists and returns.
   */
  private deriveFromVariants(variants: ProductVariant[]): {
    minPrice: number;
    maxPrice: number;
    inStock: boolean;
  } {
    const sellable = variants.filter((v) => v.isActive);
    // An all-inactive product still needs a price to sort by, so fall back to
    // the full set rather than reporting zero.
    const priced = sellable.length > 0 ? sellable : variants;
    const prices = priced.map((v) => v.price);

    return {
      minPrice: prices.length > 0 ? Math.min(...prices) : 0,
      maxPrice: prices.length > 0 ? Math.max(...prices) : 0,
      inStock: sellable.some((v) => v.stock > 0 || v.isOnRequest),
    };
  }

  private productStockState(variants: ProductVariant[]): StockState {
    const active = variants.filter((v) => v.isActive);
    if (active.length === 0) return 'out';
    return active
      .map(variantStockState)
      .reduce((best, s) => (STOCK_RANK[s] > STOCK_RANK[best] ? s : best), 'out' as StockState);
  }

  // ── Serialization ────────────────────────────────────────────────────────

  private toPublicVariant(variant: ProductVariant): PublicVariant {
    const discount =
      variant.compareAtPrice && variant.compareAtPrice > variant.price
        ? variant.compareAtPrice - variant.price
        : 0;

    return {
      id: String(variant._id),
      sku: variant.sku,
      attributes: variant.attributes ?? [],
      price: variant.price,
      compareAtPrice: variant.compareAtPrice,
      discount,
      discountPercent:
        discount > 0 && variant.compareAtPrice
          ? Math.round((discount / variant.compareAtPrice) * 100)
          : 0,
      stock: variant.stock,
      stockState: variantStockState(variant),
      isOnRequest: variant.isOnRequest,
      imageUrls: (variant.imageKeys ?? []).map((key) => storageService.publicUrl(key)),
      weightGrams: variant.weightGrams,
      isActive: variant.isActive,
    };
  }

  /** Document → wire shape. R2 keys never leave the API. */
  toPublic(doc: HydratedDocument<Product>): PublicProduct {
    const images = [...(doc.images ?? [])].sort((a, b) => a.position - b.position);

    // Populated when the caller asked for it; otherwise only the id is known.
    const category = doc.category as unknown as
      | { _id?: unknown; id?: string; name?: string; slug?: string }
      | undefined;

    return {
      id: doc.id as string,
      name: doc.name,
      slug: doc.slug,
      description: doc.description,
      shortDescription: doc.shortDescription,
      brand: doc.brand,
      brandSlug: doc.brandSlug,
      category: {
        id: String(category?._id ?? category?.id ?? doc.category),
        name: category?.name,
        slug: category?.slug,
      },
      imageUrls: images.map((img) => storageService.publicUrl(img.key)),
      images: images.map((img) => ({
        url: storageService.publicUrl(img.key),
        alt: img.alt,
      })),
      specifications: doc.specifications ?? [],
      tags: doc.tags ?? [],
      variants: (doc.variants ?? []).map((v) => this.toPublicVariant(v)),
      minPrice: doc.minPrice,
      maxPrice: doc.maxPrice,
      inStock: doc.inStock,
      stockState: this.productStockState(doc.variants ?? []),
      isFeatured: doc.isFeatured,
      ratingAverage: doc.ratingAverage,
      reviewCount: doc.reviewCount,
      seoTitle: doc.seoTitle,
      seoDescription: doc.seoDescription,
      seoKeywords: doc.seoKeywords ?? [],
      createdAt: doc.createdAt,
      updatedAt: doc.updatedAt,
    };
  }

  toListItem(doc: HydratedDocument<Product>): ProductListItem {
    const variants = doc.variants ?? [];
    const hero = [...(doc.images ?? [])].sort((a, b) => a.position - b.position)[0];

    // The deepest genuine discount across variants — that is the number a card
    // advertises, and it has to come from a variant that is actually cheaper.
    const best = variants
      .filter((v) => v.isActive && v.compareAtPrice && v.compareAtPrice > v.price)
      .sort(
        (a, b) =>
          (b.compareAtPrice as number) - b.price - ((a.compareAtPrice as number) - a.price),
      )[0];

    return {
      id: doc.id as string,
      name: doc.name,
      slug: doc.slug,
      brand: doc.brand,
      brandSlug: doc.brandSlug,
      categoryId: String(doc.category),
      imageUrl: storageService.publicUrl(hero?.key),
      minPrice: doc.minPrice,
      maxPrice: doc.maxPrice,
      compareAtPrice: best?.compareAtPrice,
      discountPercent: best?.compareAtPrice
        ? Math.round(((best.compareAtPrice - best.price) / best.compareAtPrice) * 100)
        : 0,
      inStock: doc.inStock,
      stockState: this.productStockState(variants),
      variantCount: variants.filter((v) => v.isActive).length,
      isFeatured: doc.isFeatured,
      ratingAverage: doc.ratingAverage,
      reviewCount: doc.reviewCount,
      createdAt: doc.createdAt,
    };
  }

  // ── Reads ────────────────────────────────────────────────────────────────

  private async buildFilter(
    query: ListProductsQuery | AdminListProductsQuery,
    { includeHidden }: { includeHidden: boolean },
  ): Promise<FilterQuery<Product>> {
    const filter: FilterQuery<Product> = {};

    if (includeHidden) {
      const status = (query as AdminListProductsQuery).status;
      if (status) filter.status = status;
    } else {
      // Draft and archived products are not browsable, whatever else matches.
      filter.status = 'active';
    }

    if (query.q) filter.$text = { $search: query.q };
    if (query.category) filter.category = query.category;

    if (query.categorySlug) {
      const category = await categoryRepository.findBySlug(query.categorySlug);
      // An unknown slug means an empty result, not every product.
      if (!category) return { _id: { $in: [] } };
      filter.category = category.id;
    }

    if (query.brand) filter.brandSlug = slugify(query.brand);
    if (query.tag) filter.tags = query.tag;
    if (query.inStock !== undefined) filter.inStock = query.inStock;
    if (query.featured !== undefined) filter.isFeatured = query.featured;

    if (query.minPrice !== undefined || query.maxPrice !== undefined) {
      const range: Record<string, number> = {};
      if (query.minPrice !== undefined) range.$gte = query.minPrice;
      if (query.maxPrice !== undefined) range.$lte = query.maxPrice;
      // Matches on the from-price, which is what the grid displays and what a
      // shopper filtering by budget is reading.
      filter.minPrice = range;
    }

    return filter;
  }

  private sortFor(query: ListProductsQuery): Record<string, SortOrder> {
    switch (query.sort) {
      case 'price_asc':
        return { minPrice: 1 };
      case 'price_desc':
        return { minPrice: -1 };
      case 'rating':
        return { ratingAverage: -1, reviewCount: -1 };
      case 'featured':
        return { isFeatured: -1, createdAt: -1 };
      case 'relevance':
        // Only meaningful alongside $text; falls back to newest without it.
        return query.q ? { score: { $meta: 'textScore' } as never } : { createdAt: -1 };
      default:
        return { createdAt: -1 };
    }
  }

  async list(
    query: ListProductsQuery | AdminListProductsQuery,
    { includeHidden = false }: { includeHidden?: boolean } = {},
  ): Promise<PaginatedResult<ProductListItem>> {
    const filter = await this.buildFilter(query, { includeHidden });
    const result = await productRepository.findPage(
      filter,
      { page: query.page, limit: query.limit },
      this.sortFor(query),
    );

    return {
      data: result.data.map((doc) => this.toListItem(doc)),
      meta: result.meta,
    };
  }

  async getBySlug(slug: string, { includeHidden = false } = {}): Promise<PublicProduct> {
    const doc = await ProductModel.findOne({ slug: slug.toLowerCase() })
      .populate('category', 'name slug')
      .exec();

    if (!doc) throw new NotFoundError('Product');
    // A draft product is a 404 to the storefront, not a 403 — its existence is
    // not something an anonymous visitor should be able to probe for.
    if (!includeHidden && doc.status !== 'active') throw new NotFoundError('Product');

    return this.toPublic(doc);
  }

  async getById(id: string): Promise<PublicProduct> {
    const doc = await ProductModel.findById(id).populate('category', 'name slug').exec();
    if (!doc) throw new NotFoundError('Product');
    return this.toPublic(doc);
  }

  // ── Writes ───────────────────────────────────────────────────────────────

  private async resolveSlug(
    name: string,
    requested: string | undefined,
    exceptId?: string,
  ): Promise<string> {
    const base = requested ?? slugify(name);
    if (!base) throw new BadRequestError('Could not derive a slug from that name');
    if (await productRepository.slugTaken(base, exceptId)) {
      throw new ConflictError(`The slug "${base}" is already in use`);
    }
    return base;
  }

  private async assertCategoryExists(categoryId: string): Promise<void> {
    const category = await categoryRepository.findById(categoryId);
    if (!category) throw new BadRequestError('Category does not exist');
  }

  private async assertSkusFree(variants: VariantInput[], exceptId?: string): Promise<void> {
    const skus = variants.map((v) => v.sku);

    const duplicatesInPayload = skus.filter((sku, i) => skus.indexOf(sku) !== i);
    if (duplicatesInPayload.length > 0) {
      throw new BadRequestError(`Duplicate SKU in this product: ${duplicatesInPayload[0]}`);
    }

    const taken = await productRepository.skusTaken(skus, exceptId);
    if (taken.length > 0) {
      throw new ConflictError(`SKU already in use: ${taken.join(', ')}`);
    }
  }

  /** Confirms every referenced image really landed in R2 before recording it. */
  private async assertImagesUploaded(input: {
    images?: Array<{ key: string }>;
    variants?: Array<{ imageKeys?: string[] }>;
  }): Promise<void> {
    const keys = [
      ...(input.images ?? []).map((img) => img.key),
      ...(input.variants ?? []).flatMap((v) => v.imageKeys ?? []),
    ];
    await Promise.all(keys.map((key) => storageService.assertUploadedImage(key)));
  }

  async create(input: CreateProductInput): Promise<PublicProduct> {
    await this.assertCategoryExists(input.categoryId);
    const slug = await this.resolveSlug(input.name, input.slug);
    await this.assertSkusFree(input.variants);
    await this.assertImagesUploaded(input);

    const variants = input.variants as unknown as ProductVariant[];
    const derived = this.deriveFromVariants(variants);

    const doc = await productRepository.create({
      ...input,
      slug,
      brandSlug: slugify(input.brand),
      category: input.categoryId as never,
      images: (input.images ?? []).map((img, i) => ({ ...img, position: img.position ?? i })),
      variants,
      ...derived,
      status: input.status ?? 'draft',
      isFeatured: input.isFeatured ?? false,
      seoKeywords: input.seoKeywords ?? [],
    } as never);

    return this.getById(doc.id as string);
  }

  async update(id: string, input: UpdateProductInput): Promise<PublicProduct> {
    const existing = await productRepository.findById(id);
    if (!existing) throw new NotFoundError('Product');

    const patch: Record<string, unknown> = { ...input };
    delete patch.categoryId;

    if (input.categoryId !== undefined) {
      await this.assertCategoryExists(input.categoryId);
      patch.category = input.categoryId;
    }

    if (input.name !== undefined || input.slug !== undefined) {
      patch.slug = await this.resolveSlug(
        input.name ?? existing.name,
        input.slug ?? (input.name ? undefined : existing.slug),
        id,
      );
    }

    if (input.brand !== undefined) patch.brandSlug = slugify(input.brand);

    if (input.images !== undefined) {
      patch.images = input.images.map((img, i) => ({ ...img, position: img.position ?? i }));
    }

    if (input.variants !== undefined) {
      await this.assertSkusFree(input.variants, id);

      // Carry each surviving variant's _id across, matched on SKU.
      //
      // A replaced subdocument array is issued fresh ids by Mongoose, which
      // would orphan every cart line and every order item pointing at the old
      // ones — a shopper's cart would silently empty on any price edit. The
      // SKU is the stable business key, so it is what identifies "the same
      // variant" across an update.
      const idBySku = new Map(existing.variants.map((v) => [v.sku, v._id]));
      const variants = input.variants.map((variant) => {
        const previousId = idBySku.get(variant.sku);
        return (previousId ? { ...variant, _id: previousId } : variant) as ProductVariant;
      });

      patch.variants = variants;
      Object.assign(patch, this.deriveFromVariants(variants));
    }

    await this.assertImagesUploaded(input);

    const updated = await productRepository.updateById(id, patch as never);
    if (!updated) throw new NotFoundError('Product');

    // Only once the new keys are safely persisted, so a failed save cannot
    // delete images that are still in use.
    if (input.images !== undefined) {
      const kept = new Set(input.images.map((img) => img.key));
      const orphaned = (existing.images ?? []).map((i) => i.key).filter((key) => !kept.has(key));
      await Promise.all(orphaned.map((key) => storageService.deleteObject(key)));
    }

    return this.getById(id);
  }

  async remove(id: string): Promise<void> {
    const existing = await productRepository.findById(id);
    if (!existing) throw new NotFoundError('Product');

    await productRepository.deleteById(id);

    const keys = [
      ...(existing.images ?? []).map((img) => img.key),
      ...(existing.variants ?? []).flatMap((v) => v.imageKeys ?? []),
    ];
    await Promise.all(keys.map((key) => storageService.deleteObject(key)));
  }

  /**
   * Receiving stock, correcting a count, or returning a cancelled order.
   *
   * The guard against overselling lives in the repository's atomic update; a
   * no-match here means the variant is gone or the decrement would go
   * negative, and the two are told apart by re-reading the product.
   */
  async adjustStock(id: string, variantId: string, delta: number): Promise<PublicProduct> {
    const updated = await productRepository.adjustVariantStock(id, variantId, delta);

    if (!updated) {
      const product = await productRepository.findById(id);
      if (!product) throw new NotFoundError('Product');
      const variant = product.variants.find((v) => String(v._id) === variantId);
      if (!variant) throw new NotFoundError('Variant');
      throw new ConflictError(
        `Only ${variant.stock} in stock; cannot reduce by ${Math.abs(delta)}`,
      );
    }

    const derived = this.deriveFromVariants(updated.variants);
    if (derived.inStock !== updated.inStock) {
      await productRepository.updateById(id, { inStock: derived.inStock } as never);
    }

    return this.getById(id);
  }
}

export const productService = new ProductService();
