import type { FilterQuery, HydratedDocument, SortOrder } from 'mongoose';
import { BadRequestError, ConflictError, NotFoundError } from '@common/errors';
import { categoryRepository } from '@modules/categories';
import { storageService } from '@services/storage.service';
import type { PaginatedResult } from '@/types/api.types';
import { slugify } from '@modules/categories';
import { ProductModel, type Product, type ProductVariant } from './product.model';
import { productMetricsService } from './product-metrics.service';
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
    isOnSale: boolean;
    maxDiscountPercent: number;
    saleStartsAt: Date | null;
    saleEndsAt: Date | null;
  } {
    const sellable = variants.filter((v) => v.isActive);
    // An all-inactive product still needs a price to sort by, so fall back to
    // the full set rather than reporting zero.
    const priced = sellable.length > 0 ? sellable : variants;
    const prices = priced.map((v) => v.price);

    // A genuine markdown, not merely a `compareAtPrice` that happens to be set.
    const discounted = sellable.filter(
      (v) => v.compareAtPrice !== undefined && v.compareAtPrice !== null && v.compareAtPrice > v.price,
    );

    const maxDiscountPercent = discounted.reduce((deepest, v) => {
      const percent = Math.round(((v.compareAtPrice as number) - v.price) / (v.compareAtPrice as number) * 100);
      return Math.max(deepest, percent);
    }, 0);

    // The union of the promotion windows: a single variant with no start means
    // the product is on offer now, and one with no end means it stays on offer.
    const starts = discounted.map((v) => v.saleStartsAt ?? null);
    const ends = discounted.map((v) => v.saleEndsAt ?? null);

    return {
      minPrice: prices.length > 0 ? Math.min(...prices) : 0,
      maxPrice: prices.length > 0 ? Math.max(...prices) : 0,
      inStock: sellable.some((v) => v.stock > 0 || v.isOnRequest),
      isOnSale: discounted.length > 0,
      maxDiscountPercent,
      saleStartsAt: starts.some((d) => d === null)
        ? null
        : starts.reduce<Date | null>((min, d) => (!min || (d && d < min) ? d : min), null),
      saleEndsAt: ends.some((d) => d === null)
        ? null
        : ends.reduce<Date | null>((max, d) => (!max || (d && d > max) ? d : max), null),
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

  /**
   * Alt text for a variant's picture.
   *
   * Built from the product and the variant's own attributes — "PawPaw Oil,
   * Size 700ml" — because variant images carry no stored alt of their own and
   * an empty `alt` is invisible to a screen reader and worthless to search.
   */
  private variantAlt(productName: string, variant: ProductVariant): string {
    const attrs = (variant.attributes ?? [])
      .map((a) => `${a.name} ${a.value}`)
      .join(', ');
    return attrs ? `${productName}, ${attrs}` : productName;
  }

  private toPublicVariant(variant: ProductVariant, productName = ''): PublicVariant {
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
      images: (variant.imageKeys ?? []).map((key) => ({
        url: storageService.publicUrl(key),
        alt: this.variantAlt(productName, variant),
      })),
      video: variant.videoKey
        ? {
            url: storageService.publicUrl(variant.videoKey),
            posterUrl: variant.videoPosterKey
              ? storageService.publicUrl(variant.videoPosterKey)
              : undefined,
          }
        : null,
      weightGrams: variant.weightGrams,
      isActive: variant.isActive,
    };
  }

  /**
   * The first picture on the first variant that has one.
   *
   * Products own no media any more, but an og:image, a share card and the
   * structured data all need a single representative picture.
   */
  private heroKey(variants: ProductVariant[]): string | undefined {
    for (const variant of variants) {
      const key = (variant.imageKeys ?? [])[0];
      if (key) return key;
    }
    return undefined;
  }

  /** Document → wire shape. R2 keys never leave the API. */
  toPublic(doc: HydratedDocument<Product>): PublicProduct {
    const variants = doc.variants ?? [];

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
      heroImageUrl: storageService.publicUrl(this.heroKey(variants)),
      specifications: doc.specifications ?? [],
      tags: doc.tags ?? [],
      variants: variants.map((v) => this.toPublicVariant(v, doc.name)),
      minPrice: doc.minPrice,
      maxPrice: doc.maxPrice,
      inStock: doc.inStock,
      stockState: this.productStockState(variants),
      status: doc.status,
      isFeatured: doc.isFeatured,
      ratingAverage: doc.ratingAverage,
      reviewCount: doc.reviewCount,
      publishedAt: doc.publishedAt,
      isOnSale: doc.isOnSale,
      maxDiscountPercent: doc.maxDiscountPercent,
      unitsSold: doc.stats?.unitsSold ?? 0,
      seoTitle: doc.seoTitle,
      seoDescription: doc.seoDescription,
      seoKeywords: doc.seoKeywords ?? [],
      createdAt: doc.createdAt,
      updatedAt: doc.updatedAt,
    };
  }

  toListItem(doc: HydratedDocument<Product>): ProductListItem {
    const variants = doc.variants ?? [];

    // One slide per variant that has a picture, so a grid card can show the
    // shades or sizes without the shopper opening the product.
    const variantMedia = variants
      .filter((v) => v.isActive && (v.imageKeys ?? []).length > 0)
      .map((v) => ({
        variantId: String(v._id),
        label: (v.attributes ?? []).map((a) => `${a.name} ${a.value}`).join(', '),
        imageUrl: storageService.publicUrl((v.imageKeys ?? [])[0]),
      }));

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
      imageUrl: variantMedia[0]?.imageUrl ?? storageService.publicUrl(this.heroKey(variants)),
      variantMedia,
      hasVideo: variants.some((v) => Boolean(v.videoKey)),
      minPrice: doc.minPrice,
      maxPrice: doc.maxPrice,
      compareAtPrice: best?.compareAtPrice,
      discountPercent: best?.compareAtPrice
        ? Math.round(((best.compareAtPrice - best.price) / best.compareAtPrice) * 100)
        : 0,
      inStock: doc.inStock,
      stockState: this.productStockState(variants),
      status: doc.status,
      variantCount: variants.filter((v) => v.isActive).length,
      isFeatured: doc.isFeatured,
      ratingAverage: doc.ratingAverage,
      reviewCount: doc.reviewCount,
      isOnSale: doc.isOnSale,
      unitsSold: doc.stats?.unitsSold ?? 0,
      publishedAt: doc.publishedAt,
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
    // An explicit set still passes every other guard below, so an archived or
    // draft product cannot be pulled into the storefront by asking for it.
    if (query.ids) filter._id = { $in: query.ids };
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
  ): Promise<PaginatedResult<ProductListItem | PublicProduct>> {
    const filter = await this.buildFilter(query, { includeHidden });
    const full = includeHidden && (query as AdminListProductsQuery).view === 'full';

    const result = await productRepository.findPage(
      filter,
      { page: query.page, limit: query.limit },
      this.sortFor(query),
      // Only the full view renders a category name, so only it pays for the join.
      { populateCategory: full },
    );

    return {
      data: result.data.map((doc) => (full ? this.toPublic(doc) : this.toListItem(doc))),
      meta: result.meta,
    };
  }

  async getBySlug(
    slug: string,
    { includeHidden = false, trackView = false } = {},
  ): Promise<PublicProduct> {
    const doc = await ProductModel.findOne({ slug: slug.toLowerCase() })
      .populate('category', 'name slug')
      .exec();

    if (!doc) throw new NotFoundError('Product');
    // A draft product is a 404 to the storefront, not a 403 — its existence is
    // not something an anonymous visitor should be able to probe for.
    if (!includeHidden && doc.status !== 'active') throw new NotFoundError('Product');

    // Not awaited: a view is a weak signal and must never delay or fail the
    // page it is measuring. Admin previews are excluded so staff browsing the
    // catalogue cannot manufacture a trend.
    if (trackView) void productMetricsService.recordView(doc.id as string);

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

  /**
   * Confirms every referenced file really landed in R2 before recording it.
   *
   * All of it hangs off variants now: a product owns no media of its own.
   */
  private async assertMediaUploaded(input: {
    variants?: Array<{ imageKeys?: string[]; videoKey?: string; videoPosterKey?: string }>;
  }): Promise<void> {
    const variants = input.variants ?? [];

    const imageKeys = [
      ...variants.flatMap((v) => v.imageKeys ?? []),
      // A poster is a still, so it is held to the image rules and cap.
      ...variants.flatMap((v) => (v.videoPosterKey ? [v.videoPosterKey] : [])),
    ];
    const videoKeys = variants.flatMap((v) => (v.videoKey ? [v.videoKey] : []));

    await Promise.all([
      ...imageKeys.map((key) => storageService.assertUploadedImage(key)),
      ...videoKeys.map((key) => storageService.assertUploadedVideo(key)),
    ]);
  }

  /** Every R2 key a product references, across all its variants. */
  private mediaKeysOf(variants: ProductVariant[] = []): string[] {
    return variants.flatMap((v) => [
      ...(v.imageKeys ?? []),
      ...(v.videoKey ? [v.videoKey] : []),
      ...(v.videoPosterKey ? [v.videoPosterKey] : []),
    ]);
  }

  async create(input: CreateProductInput): Promise<PublicProduct> {
    await this.assertCategoryExists(input.categoryId);
    const slug = await this.resolveSlug(input.name, input.slug);
    await this.assertSkusFree(input.variants);
    await this.assertMediaUploaded(input);

    const variants = input.variants as unknown as ProductVariant[];
    const derived = this.deriveFromVariants(variants);

    const doc = await productRepository.create({
      ...input,
      slug,
      brandSlug: slugify(input.brand),
      category: input.categoryId as never,
      variants,
      ...derived,
      status: input.status ?? 'draft',
      // Stamped only when the product is actually buyable; a draft has not
      // "arrived" yet, and dating it now would burn its new-arrivals window.
      publishedAt: input.status === 'active' ? new Date() : null,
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

    // First publish stamps the arrival date; later edits never re-stamp it, or
    // a typo fix would send an old product back to the top of "new arrivals".
    if (input.status === 'active' && !existing.publishedAt) {
      patch.publishedAt = new Date();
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

    await this.assertMediaUploaded(input);

    const updated = await productRepository.updateById(id, patch as never);
    if (!updated) throw new NotFoundError('Product');

    // Only once the new keys are safely persisted, so a failed save cannot
    // delete media that is still in use. Variants are replaced wholesale, so
    // anything the old set referenced and the new one does not is orphaned.
    if (input.variants !== undefined) {
      const kept = new Set(this.mediaKeysOf(updated.variants));
      const orphaned = this.mediaKeysOf(existing.variants).filter((key) => !kept.has(key));
      await Promise.all(orphaned.map((key) => storageService.deleteObject(key)));
    }

    return this.getById(id);
  }

  async remove(id: string): Promise<void> {
    const existing = await productRepository.findById(id);
    if (!existing) throw new NotFoundError('Product');

    await productRepository.deleteById(id);

    const keys = this.mediaKeysOf(existing.variants);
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
