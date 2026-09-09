import type { ProductStatus, Specification, VariantAttribute } from './product.model';

/** A resolved picture: a public URL plus the alt text the storefront renders. */
export interface PublicImage {
  url: string;
  alt: string;
}

/** A resolved clip and its poster still. */
export interface PublicVideo {
  url: string;
  posterUrl?: string;
}

/**
 * What the storefront shows about availability.
 *
 * Derived rather than stored: it is a reading of `stock`, `lowStockThreshold`
 * and `isOnRequest` together, and storing it would be a fourth field to keep
 * in step with the other three.
 */
export type StockState = 'in' | 'low' | 'out' | 'onRequest';

export interface PublicVariant {
  id: string;
  sku: string;
  attributes: VariantAttribute[];
  price: number;
  compareAtPrice?: number;
  /** Whole-shilling saving against `compareAtPrice`; 0 when not discounted. */
  discount: number;
  discountPercent: number;
  stock: number;
  stockState: StockState;
  isOnRequest: boolean;
  /** Resolved URLs, in display order. The only media a product now has. */
  imageUrls: string[];
  /** The same pictures with alt text, for anything that renders an <img>. */
  images: PublicImage[];
  /** This variant's own clip, or null. */
  video?: PublicVideo | null;
  weightGrams?: number;
  isActive: boolean;
}

/** The full product, for the detail page. */
export interface PublicProduct {
  id: string;
  name: string;
  slug: string;
  description: string;
  shortDescription?: string;
  brand: string;
  brandSlug: string;
  category: {
    id: string;
    name?: string;
    slug?: string;
  };
  /**
   * The first image of the first variant that has one.
   *
   * Products no longer own media — every picture belongs to a variant — but a
   * single representative image is still needed for an og:image, a share card
   * and structured data. Empty when no variant has been given a picture yet.
   */
  heroImageUrl: string;
  specifications: Specification[];
  tags: string[];
  variants: PublicVariant[];
  minPrice: number;
  maxPrice: number;
  inStock: boolean;
  stockState: StockState;
  /** draft / active / archived. The admin needs it to manage publish state. */
  status: ProductStatus;
  isFeatured: boolean;
  ratingAverage: number;
  reviewCount: number;
  /** When it first became buyable. Null while it is still a draft. */
  publishedAt?: Date | null;
  isOnSale: boolean;
  maxDiscountPercent: number;
  /** Lifetime demand, for badges like "500+ sold". */
  unitsSold: number;
  seoTitle?: string;
  seoDescription?: string;
  seoKeywords: string[];
  createdAt: Date;
  updatedAt: Date;
}

/** One carousel slide on a product card: a variant and how it looks. */
export interface ProductCardMedia {
  variantId: string;
  /** The variant's attributes joined, e.g. "Shade Warm Beige". */
  label: string;
  imageUrl: string;
}

/**
 * The trimmed shape for grids and rails.
 *
 * A category page renders dozens of these at once, and shipping every
 * variant's specs to draw a card is bandwidth the shopper waits on.
 */
export interface ProductListItem {
  id: string;
  name: string;
  slug: string;
  brand: string;
  brandSlug: string;
  categoryId: string;
  /** The hero image — first picture of the first variant that has one. */
  imageUrl: string;
  /**
   * One slide per variant, for the card's carousel.
   *
   * A shopper scanning a grid should be able to see that a lipstick comes in
   * four shades without opening it, so each entry is a different variant
   * rather than another angle of the same one. `label` is the variant's
   * attributes joined — "Shade Warm Beige", "Size 30ml" — and is what the
   * carousel captions each slide with.
   *
   * Only variants that actually have a picture appear, so the carousel never
   * steps onto a blank slide.
   */
  variantMedia: ProductCardMedia[];
  /** So a grid can badge a card without fetching the whole product. */
  hasVideo: boolean;
  minPrice: number;
  maxPrice: number;
  /** The best `compareAtPrice` across variants, so a card can show a saving. */
  compareAtPrice?: number;
  discountPercent: number;
  inStock: boolean;
  stockState: StockState;
  status: ProductStatus;
  variantCount: number;
  isFeatured: boolean;
  ratingAverage: number;
  reviewCount: number;
  isOnSale: boolean;
  unitsSold: number;
  publishedAt?: Date | null;
  createdAt: Date;
}
