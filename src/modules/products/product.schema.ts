import { z } from 'zod';
import { paginationQuerySchema } from '@common/pagination/pagination.schema';

const objectId = z.string().regex(/^[0-9a-fA-F]{24}$/, 'Must be a valid id');

const slug = z
  .string()
  .trim()
  .toLowerCase()
  .min(1)
  .max(200)
  .regex(/^[a-z0-9]+(?:-[a-z0-9]+)*$/, 'Use lowercase letters, numbers and hyphens');

/** Prices are whole shillings — see the note in the model. */
const price = z.number().int().min(0).max(100_000_000);

const variantAttributeSchema = z.object({
  name: z.string().trim().min(1).max(60),
  value: z.string().trim().min(1).max(120),
  unit: z.string().trim().max(16).optional(),
  numericValue: z.number().optional(),
});

const variantSchema = z
  .object({
    sku: z.string().trim().toUpperCase().min(1).max(64),
    attributes: z.array(variantAttributeSchema).max(10).default([]),
    price,
    compareAtPrice: price.optional(),
    // Promotion window. Absent start means live now; absent end means it runs
    // until withdrawn. Accepts an ISO string, which is what JSON carries.
    saleStartsAt: z.coerce.date().nullable().optional(),
    saleEndsAt: z.coerce.date().nullable().optional(),
    stock: z.number().int().min(0).default(0),
    lowStockThreshold: z.number().int().min(0).max(1000).default(5),
    isOnRequest: z.boolean().default(false),
    // All product media hangs off variants now. R2 object keys, not URLs.
    imageKeys: z.array(z.string().trim().max(300)).max(10).default([]),
    videoKey: z.string().trim().max(300).optional(),
    videoPosterKey: z.string().trim().max(300).optional(),
    weightGrams: z.number().min(0).max(100_000).optional(),
    isActive: z.boolean().default(true),
  })
  // A was-price at or below the price shows the shopper a saving of zero or
  // less, which reads as a pricing error on the storefront.
  .refine((v) => v.compareAtPrice === undefined || v.compareAtPrice > v.price, {
    message: 'compareAtPrice must be greater than price',
    path: ['compareAtPrice'],
  })
  // A window that ends before it opens is never live, which is a typo rather
  // than an intention worth persisting.
  .refine(
    (v) => !v.saleStartsAt || !v.saleEndsAt || v.saleEndsAt > v.saleStartsAt,
    { message: 'saleEndsAt must be after saleStartsAt', path: ['saleEndsAt'] },
  )
  // A poster with no clip behind it is a still that never plays.
  .refine((v) => !v.videoPosterKey || Boolean(v.videoKey), {
    message: 'videoPosterKey needs a videoKey',
    path: ['videoPosterKey'],
  });

const specificationSchema = z.object({
  key: z.string().trim().min(1).max(80),
  value: z.string().trim().min(1).max(400),
});

export const createProductSchema = z.object({
  name: z.string().trim().min(1).max(200),
  slug: slug.optional(),
  description: z.string().trim().min(1).max(20000),
  shortDescription: z.string().trim().max(500).optional(),
  brand: z.string().trim().min(1).max(120),
  categoryId: objectId,
  specifications: z.array(specificationSchema).max(50).default([]),
  tags: z.array(z.string().trim().min(1).max(40)).max(30).default([]),
  // At least one: price and stock live on variants, so a product without one
  // is not purchasable at any price.
  variants: z.array(variantSchema).min(1).max(100),
  status: z.enum(['draft', 'active', 'archived']).optional(),
  isFeatured: z.boolean().optional(),
  seoTitle: z.string().trim().max(200).optional(),
  seoDescription: z.string().trim().max(400).optional(),
  seoKeywords: z.array(z.string().trim().min(1).max(60)).max(25).optional(),
});

export const updateProductSchema = createProductSchema
  .partial()
  .refine((value) => Object.keys(value).length > 0, {
    message: 'Provide at least one field to update',
  });

export const productIdParamSchema = z.object({ id: objectId });
export const productSlugParamSchema = z.object({ slug });

/** Adjusts one variant's stock by a signed delta, for receiving and returns. */
export const adjustStockSchema = z.object({
  variantId: objectId,
  delta: z.number().int(),
});

export const listProductsQuerySchema = paginationQuerySchema.extend({
  /** Free-text search across name, brand, tags and description. */
  q: z.string().trim().min(1).max(120).optional(),
  /**
   * A specific set of products, comma separated.
   *
   * For shelves the client already knows the membership of — "recently
   * viewed" and "saved", both of which live in the browser's own storage.
   * Without it those shelves would need one request per product. Capped at
   * the storage lists' own length so it cannot become an arbitrary bulk read.
   */
  ids: z
    .string()
    .trim()
    .optional()
    .transform((value) =>
      value
        ? value
            .split(',')
            .map((id) => id.trim())
            .filter(Boolean)
            .slice(0, 50)
        : undefined,
    )
    .refine(
      (ids) => !ids || ids.every((id) => /^[0-9a-fA-F]{24}$/.test(id)),
      'Every id must be a valid id',
    ),
  category: objectId.optional(),
  /** Accepts the slug too, so the storefront can filter straight from a URL. */
  categorySlug: slug.optional(),
  brand: z.string().trim().min(1).max(120).optional(),
  tag: z.string().trim().min(1).max(40).optional(),
  minPrice: z.coerce.number().int().min(0).optional(),
  maxPrice: z.coerce.number().int().min(0).optional(),
  inStock: z
    .enum(['true', 'false'])
    .optional()
    .transform((v) => (v === undefined ? undefined : v === 'true')),
  featured: z
    .enum(['true', 'false'])
    .optional()
    .transform((v) => (v === undefined ? undefined : v === 'true')),
  sort: z
    .enum(['newest', 'price_asc', 'price_desc', 'rating', 'featured', 'relevance'])
    .default('newest'),
});

/** Admin listing: same filters, plus the statuses the storefront hides. */
export const adminListProductsQuerySchema = listProductsQuerySchema.extend({
  status: z.enum(['draft', 'active', 'archived']).optional(),
  /**
   * `full` returns whole products, variants included, rather than the trimmed
   * card shape. Admin-only and deliberately not offered publicly: the admin
   * table edits variants inline, and a row per variant would otherwise cost a
   * request each. Admin pages are small and staff-only, so the payload is fine.
   */
  view: z.enum(['list', 'full']).default('list'),
});

export type CreateProductInput = z.infer<typeof createProductSchema>;
export type UpdateProductInput = z.infer<typeof updateProductSchema>;
export type ListProductsQuery = z.infer<typeof listProductsQuerySchema>;
export type AdminListProductsQuery = z.infer<typeof adminListProductsQuerySchema>;
export type AdjustStockInput = z.infer<typeof adjustStockSchema>;
export type VariantInput = z.infer<typeof variantSchema>;
