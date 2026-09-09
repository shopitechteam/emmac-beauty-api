import { z } from 'zod';

const objectId = z.string().regex(/^[0-9a-fA-F]{24}$/, 'Must be a valid id');

const slug = z
  .string()
  .trim()
  .toLowerCase()
  .min(1)
  .max(140)
  .regex(/^[a-z0-9]+(?:-[a-z0-9]+)*$/, 'Use lowercase letters, numbers and hyphens');

const rule = z.enum([
  'newest',
  'best_selling',
  'trending',
  'on_sale',
  'top_rated',
  'featured',
]);

export const createCollectionSchema = z.object({
  name: z.string().trim().min(1).max(120),
  slug: slug.optional(),
  subtitle: z.string().trim().max(300).optional(),
  description: z.string().trim().max(2000).optional(),
  type: z.enum(['automatic', 'manual']).optional(),
  rule: rule.nullable().optional(),
  ruleWindowDays: z.number().int().min(1).max(3650).nullable().optional(),
  limit: z.number().int().min(1).max(100).optional(),
  /** Ordered product ids; array order becomes the shelf order. */
  members: z.array(objectId).max(200).optional(),
  pinned: z.array(objectId).max(20).optional(),
  heroImageKey: z.string().trim().max(300).optional(),
  isActive: z.boolean().optional(),
  position: z.number().int().min(0).max(9999).optional(),
  seoTitle: z.string().trim().max(200).optional(),
  seoDescription: z.string().trim().max(400).optional(),
});

export const updateCollectionSchema = createCollectionSchema
  .partial()
  .refine((value) => Object.keys(value).length > 0, {
    message: 'Provide at least one field to update',
  });

export const collectionIdParamSchema = z.object({ id: objectId });
export const collectionSlugParamSchema = z.object({ slug });

export const collectionQuerySchema = z.object({
  /** Overrides the shelf's own default size, for a "view all" page. */
  limit: z.coerce.number().int().min(1).max(100).optional(),
});

export const pinProductSchema = z.object({ productId: objectId });

export const pinParamsSchema = z.object({ id: objectId, productId: objectId });

export const reorderCollectionsSchema = z.object({
  ids: z.array(objectId).min(1).max(100),
});

export type CreateCollectionInput = z.infer<typeof createCollectionSchema>;
export type UpdateCollectionInput = z.infer<typeof updateCollectionSchema>;
export type CollectionQuery = z.infer<typeof collectionQuerySchema>;
export type ReorderCollectionsInput = z.infer<typeof reorderCollectionsSchema>;
export type PinProductInput = z.infer<typeof pinProductSchema>;
