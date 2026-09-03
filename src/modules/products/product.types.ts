import type { Specification, VariantAttribute } from './product.model';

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
  imageUrls: string[];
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
  imageUrls: string[];
  images: Array<{ url: string; alt?: string }>;
  specifications: Specification[];
  tags: string[];
  variants: PublicVariant[];
  minPrice: number;
  maxPrice: number;
  inStock: boolean;
  stockState: StockState;
  isFeatured: boolean;
  ratingAverage: number;
  reviewCount: number;
  seoTitle?: string;
  seoDescription?: string;
  seoKeywords: string[];
  createdAt: Date;
  updatedAt: Date;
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
  imageUrl: string;
  minPrice: number;
  maxPrice: number;
  /** The best `compareAtPrice` across variants, so a card can show a saving. */
  compareAtPrice?: number;
  discountPercent: number;
  inStock: boolean;
  stockState: StockState;
  variantCount: number;
  isFeatured: boolean;
  ratingAverage: number;
  reviewCount: number;
  createdAt: Date;
}
