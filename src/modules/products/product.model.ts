import { Schema, model, models, type Model, type Types } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

/**
 * Money is stored as a whole number of shillings.
 *
 * The market prices in whole KES and the storefront already works in them, so
 * minor units would mean dividing at every boundary for a precision nobody
 * charges in. Integers are enforced on the way in, which is what actually
 * keeps float rounding out of order totals.
 */
const wholeShillings = {
  type: Number,
  min: 0,
  validate: {
    validator: Number.isInteger,
    message: 'Prices are whole shillings',
  },
};

/** One selectable option on a variant: "Size 30ml", "Shade Warm Beige". */
export interface VariantAttribute {
  name: string;
  value: string;
  unit?: string;
  /** Set for attributes that sort or filter numerically, e.g. 30 for "30ml". */
  numericValue?: number;
}

/**
 * A buyable configuration of a product.
 *
 * Price, stock and SKU live here and nowhere else — a product-level price
 * alongside a variant price is two sources of truth that drift, and the one
 * the shopper is charged has to be the one they picked.
 */
export interface ProductVariant {
  _id?: Types.ObjectId;
  sku: string;
  attributes: VariantAttribute[];
  price: number;
  /** Was-price, shown struck through. Must exceed `price` to be meaningful. */
  compareAtPrice?: number;
  /**
   * Optional promotion window. Absent `saleStartsAt` means the discount is
   * live immediately; absent `saleEndsAt` means it runs until withdrawn.
   * Kept per variant because a 30ml can go on offer while the 60ml does not.
   */
  saleStartsAt?: Date | null;
  saleEndsAt?: Date | null;
  stock: number;
  /** Below this, the storefront says "only a few left" instead of "in stock". */
  lowStockThreshold: number;
  /**
   * Not held in stock but orderable on a longer lead time. Kept distinct from
   * `stock: 0` so the PDP can promise a slower delivery rather than refusing
   * the sale outright.
   */
  isOnRequest: boolean;
  /**
   * The variant's own pictures, as R2 object keys and never URLs. Array order
   * is display order.
   *
   * This is now the *only* place product media lives. A product-level gallery
   * alongside a variant one was two sources of truth for the same question —
   * "what does this look like?" — and the answer differs per shade and per
   * size, which is exactly what a variant is. Every image a shopper sees
   * belongs to something they can actually buy.
   */
  imageKeys: string[];
  /**
   * An optional clip for this variant, and its poster still.
   *
   * One per variant rather than one per product: a demonstration of the 700ml
   * is not a demonstration of the 50ml. Without a poster the browser picks an
   * arbitrary frame, which is often black.
   */
  videoKey?: string;
  videoPosterKey?: string;
  /** Shipping weight, for delivery quoting. */
  weightGrams?: number;
  isActive: boolean;
}

export interface Specification {
  key: string;
  value: string;
}

export type ProductStatus = 'draft' | 'active' | 'archived';

/**
 * Denormalized demand counters, kept on the product itself.
 *
 * Embedded rather than a joined collection because every listing query needs
 * them — sorting a grid by best-selling cannot afford a lookup per row. They
 * are maintained by `$inc` from the orders and view paths, and the
 * authoritative history lives in `ProductDailyStat`, which these summarize.
 */
export interface ProductStats {
  /** Lifetime units across all variants. Drives the bestsellers shelf. */
  unitsSold: number;
  /** Lifetime distinct orders containing this product. */
  orderCount: number;
  /** Lifetime detail-page views. */
  viewCount: number;
  /** Lifetime revenue in whole shillings, for merchandising reports. */
  revenue: number;
  /**
   * Recency-weighted demand over a rolling window, recomputed from
   * `ProductDailyStat`. Stored so "trending" is one indexed sort rather than
   * an aggregation across a week of rows on every home page render.
   */
  trendingScore: number;
  /** When `trendingScore` was last recalculated. */
  trendingScoreAt?: Date | null;
  lastOrderedAt?: Date | null;
}

export interface Product extends Timestamps {
  name: string;
  slug: string;
  description: string;
  shortDescription?: string;
  /**
   * Held as text rather than a reference: brands are a label on the product,
   * not an entity with its own lifecycle. `brandSlug` is what filters query,
   * so promoting this to its own collection later is an additive change.
   */
  brand: string;
  brandSlug: string;
  category: Types.ObjectId;
  specifications: Specification[];
  tags: string[];
  variants: ProductVariant[];
  /**
   * Denormalized from `variants` on every write. Listing grids sort and filter
   * by price, and neither is indexable against an array of subdocuments.
   */
  minPrice: number;
  maxPrice: number;
  /** True when any active variant is purchasable, on request included. */
  inStock: boolean;
  status: ProductStatus;
  isFeatured: boolean;
  /** Maintained by the reviews module. Read-only everywhere else. */
  ratingAverage: number;
  reviewCount: number;
  /**
   * When the product first became buyable.
   *
   * Distinct from `createdAt`: a product drafted in June and published today
   * is new to shoppers today. "New arrivals" anchors on this, so a long
   * editing period never costs a product its launch window.
   */
  publishedAt?: Date | null;
  /**
   * Denormalized from `variants`: true when any active variant carries a
   * genuine `compareAtPrice`. A discount lives inside a subdocument array,
   * which Mongo cannot index for "show me everything on offer" — so the
   * answer is hoisted to the document and indexed here.
   */
  isOnSale: boolean;
  /** Deepest discount across variants, for sorting the sale shelf. */
  maxDiscountPercent: number;
  /**
   * The union of the discounted variants' promotion windows. Null on either
   * side means open-ended. Queried alongside `isOnSale` so a scheduled sale
   * starts and ends on time without a job rewriting every row.
   */
  saleStartsAt?: Date | null;
  saleEndsAt?: Date | null;
  stats: ProductStats;
  seoTitle?: string;
  seoDescription?: string;
  seoKeywords: string[];
}

const variantAttributeSchema = new Schema<VariantAttribute>(
  {
    name: { type: String, required: true, trim: true, maxlength: 60 },
    value: { type: String, required: true, trim: true, maxlength: 120 },
    unit: { type: String, trim: true, maxlength: 16 },
    numericValue: { type: Number },
  },
  { _id: false },
);

const variantSchema = new Schema<ProductVariant>(
  {
    sku: { type: String, required: true, trim: true, uppercase: true, maxlength: 64 },
    attributes: { type: [variantAttributeSchema], default: [] },
    price: { ...wholeShillings, required: true },
    compareAtPrice: { ...wholeShillings },
    saleStartsAt: { type: Date, default: null },
    saleEndsAt: { type: Date, default: null },
    stock: { type: Number, required: true, min: 0, default: 0 },
    lowStockThreshold: { type: Number, min: 0, default: 5 },
    isOnRequest: { type: Boolean, default: false },
    imageKeys: { type: [String], default: [] },
    videoKey: { type: String, trim: true },
    videoPosterKey: { type: String, trim: true },
    weightGrams: { type: Number, min: 0 },
    isActive: { type: Boolean, default: true },
  },
  { _id: true },
);

const specificationSchema = new Schema<Specification>(
  {
    key: { type: String, required: true, trim: true, maxlength: 80 },
    value: { type: String, required: true, trim: true, maxlength: 400 },
  },
  { _id: false },
);

const productSchema = new Schema<Product>(
  {
    name: { type: String, required: true, trim: true, maxlength: 200 },
    slug: {
      type: String,
      required: true,
      trim: true,
      lowercase: true,
      unique: true,
      index: true,
    },
    description: { type: String, required: true, trim: true, maxlength: 20000 },
    shortDescription: { type: String, trim: true, maxlength: 500 },
    brand: { type: String, required: true, trim: true, maxlength: 120 },
    brandSlug: { type: String, required: true, trim: true, lowercase: true, index: true },
    category: { type: Schema.Types.ObjectId, ref: 'Category', required: true, index: true },
    specifications: { type: [specificationSchema], default: [] },
    tags: { type: [String], default: [], index: true },
    variants: {
      type: [variantSchema],
      default: [],
      validate: {
        validator: (v: ProductVariant[]) => v.length > 0,
        message: 'A product needs at least one variant',
      },
    },
    minPrice: { ...wholeShillings, default: 0, index: true },
    maxPrice: { ...wholeShillings, default: 0 },
    inStock: { type: Boolean, default: false, index: true },
    status: {
      type: String,
      enum: ['draft', 'active', 'archived'],
      default: 'draft',
      index: true,
    },
    isFeatured: { type: Boolean, default: false, index: true },
    ratingAverage: { type: Number, min: 0, max: 5, default: 0 },
    reviewCount: { type: Number, min: 0, default: 0 },
    publishedAt: { type: Date, default: null, index: true },
    isOnSale: { type: Boolean, default: false, index: true },
    maxDiscountPercent: { type: Number, min: 0, max: 100, default: 0 },
    saleStartsAt: { type: Date, default: null },
    saleEndsAt: { type: Date, default: null },
    stats: {
      unitsSold: { type: Number, default: 0, min: 0 },
      orderCount: { type: Number, default: 0, min: 0 },
      viewCount: { type: Number, default: 0, min: 0 },
      revenue: { type: Number, default: 0, min: 0 },
      trendingScore: { type: Number, default: 0, min: 0, index: true },
      trendingScoreAt: { type: Date, default: null },
      lastOrderedAt: { type: Date, default: null },
    },
    seoTitle: { type: String, trim: true, maxlength: 200 },
    seoDescription: { type: String, trim: true, maxlength: 400 },
    seoKeywords: { type: [String], default: [] },
  },
  baseSchemaOptions,
);

// The storefront's hot path: a category's live products, cheapest first.
productSchema.index({ status: 1, category: 1, minPrice: 1 });
// Home rails: featured and newest, without touching the category index.
productSchema.index({ status: 1, isFeatured: 1, createdAt: -1 });
// Sort-by-rating on the browse grid.
productSchema.index({ status: 1, ratingAverage: -1 });
// "New arrivals": the live catalogue, most recently published first.
productSchema.index({ status: 1, publishedAt: -1 });
// "Bestsellers": the live catalogue by lifetime units.
productSchema.index({ status: 1, 'stats.unitsSold': -1 });
// "Trending this week": the live catalogue by rolling demand score.
productSchema.index({ status: 1, 'stats.trendingScore': -1 });
// "On sale now": discounted products, deepest first, within their window.
productSchema.index({ status: 1, isOnSale: 1, maxDiscountPercent: -1 });
// A SKU identifies exactly one variant across the whole catalogue.
productSchema.index({ 'variants.sku': 1 }, { unique: true, sparse: true });
// Keyword search over the fields a shopper actually types.
productSchema.index(
  { name: 'text', brand: 'text', description: 'text', tags: 'text' },
  { weights: { name: 10, brand: 6, tags: 4, description: 1 }, name: 'product_text' },
);

export const ProductModel =
  (models.Product as Model<Product> | undefined) ?? model<Product>('Product', productSchema);
