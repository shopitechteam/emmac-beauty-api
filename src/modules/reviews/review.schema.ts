import { z } from 'zod';

const objectId = z.string().regex(/^[0-9a-fA-F]{24}$/, 'Must be a valid id');

/**
 * How a product's reviews are ordered.
 *
 * `helpful` is the default a shopper actually wants — the review other buyers
 * voted up says more than the newest one — but the store's own default is
 * `recent`, so both are first-class and each has an index behind it.
 */
export const reviewSortSchema = z.enum([
  'recent',
  'oldest',
  'helpful',
  'rating_high',
  'rating_low',
  'photos',
]);

export const reviewIdParamSchema = z.object({ id: objectId });

export const replyParamsSchema = z.object({ id: objectId, replyId: objectId });

export const productIdParamSchema = z.object({ productId: objectId });

export const listReviewsQuerySchema = z.object({
  page: z.coerce.number().int().min(1).optional(),
  limit: z.coerce.number().int().min(1).max(50).optional(),
  sort: reviewSortSchema.optional(),
  /** Filter to a single star bucket, as the histogram bars do. */
  rating: z.coerce.number().int().min(1).max(5).optional(),
  /** Only reviews carrying at least one photo. */
  withPhotos: z.coerce.boolean().optional(),
  /** Only reviews from a confirmed order. */
  verifiedOnly: z.coerce.boolean().optional(),
});

/**
 * Images arrive as R2 keys the browser has already uploaded to, never as
 * bytes: the API signs a PUT and the file goes straight to the bucket, so a
 * review with four photos costs the API four HEAD requests, not 20MB of body.
 */
const imageKeys = z
  .array(z.string().trim().min(1).max(300))
  .max(4, 'Up to 4 photos per review')
  .optional();

export const createReviewSchema = z.object({
  productId: objectId,
  variantId: objectId.optional(),
  rating: z.number().int().min(1).max(5),
  // Matches the storefront's own "min 20 characters" hint, less the trimming
  // slack — a ten-character review is a rating with noise attached.
  comment: z.string().trim().min(10, 'Please write at least 10 characters').max(2000),
  imageKeys,
});

export const updateReviewSchema = z
  .object({
    rating: z.number().int().min(1).max(5).optional(),
    comment: z.string().trim().min(10).max(2000).optional(),
    imageKeys,
  })
  .refine((value) => Object.keys(value).length > 0, {
    message: 'Provide at least one field to update',
  });

export const createReplySchema = z.object({
  comment: z.string().trim().min(1, 'Write something first').max(1000),
});

/**
 * The store-wide feed behind the home page's testimonial strip.
 *
 * `minRating` lets the strip lead with the good ones. The headline average
 * shown beside it comes from the unfiltered stats endpoint, so selecting what
 * to display never distorts what is claimed.
 */
export const showcaseReviewsQuerySchema = z.object({
  page: z.coerce.number().int().min(1).optional(),
  limit: z.coerce.number().int().min(1).max(50).optional(),
  sort: reviewSortSchema.optional(),
  minRating: z.coerce.number().int().min(1).max(5).optional(),
  withPhotos: z.coerce.boolean().optional(),
  verifiedOnly: z.coerce.boolean().optional(),
});

/** What the shopper's own review list can be filtered by. */
export const myReviewsQuerySchema = z.object({
  page: z.coerce.number().int().min(1).optional(),
  limit: z.coerce.number().int().min(1).max(50).optional(),
  status: z.enum(['pending', 'published', 'rejected']).optional(),
});

// ── Admin ──────────────────────────────────────────────────────────────────

export const adminListReviewsQuerySchema = z.object({
  page: z.coerce.number().int().min(1).optional(),
  limit: z.coerce.number().int().min(1).max(100).optional(),
  status: z.enum(['pending', 'published', 'rejected']).optional(),
  productId: objectId.optional(),
  userId: objectId.optional(),
  rating: z.coerce.number().int().min(1).max(5).optional(),
  verifiedOnly: z.coerce.boolean().optional(),
  withPhotos: z.coerce.boolean().optional(),
  /** Free text over the comment body. */
  q: z.string().trim().min(1).max(120).optional(),
  sort: reviewSortSchema.optional(),
});

export const moderateReviewSchema = z.object({
  status: z.enum(['pending', 'published', 'rejected']),
  /** Why it was rejected. Kept for the audit trail, never shown publicly. */
  note: z.string().trim().max(500).optional(),
});

export const featureReviewSchema = z.object({
  isFeatured: z.boolean(),
});

/**
 * Bulk moderation. The queue's whole point is clearing many rows at once, and
 * one request per row would be a hundred round trips on a busy morning.
 */
export const bulkModerateSchema = z.object({
  ids: z.array(objectId).min(1).max(100),
  status: z.enum(['pending', 'published', 'rejected']),
  note: z.string().trim().max(500).optional(),
});

export type ListReviewsQuery = z.infer<typeof listReviewsQuerySchema>;
export type ShowcaseReviewsQuery = z.infer<typeof showcaseReviewsQuerySchema>;
export type MyReviewsQuery = z.infer<typeof myReviewsQuerySchema>;
export type CreateReviewInput = z.infer<typeof createReviewSchema>;
export type UpdateReviewInput = z.infer<typeof updateReviewSchema>;
export type CreateReplyInput = z.infer<typeof createReplySchema>;
export type AdminListReviewsQuery = z.infer<typeof adminListReviewsQuerySchema>;
export type ModerateReviewInput = z.infer<typeof moderateReviewSchema>;
export type FeatureReviewInput = z.infer<typeof featureReviewSchema>;
export type BulkModerateInput = z.infer<typeof bulkModerateSchema>;
export type ReviewSort = z.infer<typeof reviewSortSchema>;
