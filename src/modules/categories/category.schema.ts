import { z } from 'zod';

const objectId = z.string().regex(/^[0-9a-fA-F]{24}$/, 'Must be a valid id');

/**
 * Slugs are lowercase, hyphen-separated and URL-safe. Accepted from the admin
 * so an editor can pin one deliberately, but generated from the name when
 * omitted — see the service.
 */
const slug = z
  .string()
  .trim()
  .toLowerCase()
  .min(1)
  .max(140)
  .regex(/^[a-z0-9]+(?:-[a-z0-9]+)*$/, 'Use lowercase letters, numbers and hyphens');

export const createCategorySchema = z.object({
  name: z.string().trim().min(1).max(120),
  slug: slug.optional(),
  description: z.string().trim().max(2000).optional(),
  // null and absent both mean "top level"; the admin form sends null when the
  // parent select is cleared.
  parentId: objectId.nullable().optional(),
  icon: z.string().trim().max(16).optional(),
  imageKey: z.string().trim().max(300).optional(),
  imageAlt: z.string().trim().max(200).optional(),
  seoTitle: z.string().trim().max(200).optional(),
  seoDescription: z.string().trim().max(400).optional(),
  seoKeywords: z.array(z.string().trim().min(1).max(60)).max(25).optional(),
  position: z.number().int().min(0).max(9999).optional(),
  isActive: z.boolean().optional(),
});

/** Every field optional, but at least one present — an empty PATCH is a bug
 *  in the caller, not a no-op worth a 200. */
export const updateCategorySchema = createCategorySchema
  .partial()
  .refine((value) => Object.keys(value).length > 0, {
    message: 'Provide at least one field to update',
  });

export const categoryIdParamSchema = z.object({ id: objectId });

export const categorySlugParamSchema = z.object({ slug });

export const listCategoriesQuerySchema = z.object({
  // Admin lists want the inactive ones too; the storefront never does.
  includeInactive: z
    .enum(['true', 'false'])
    .optional()
    .transform((v) => v === 'true'),
  level: z.coerce.number().int().min(1).max(3).optional(),
  parentId: objectId.optional(),
});

/** How deep the storefront wants the tree nested. */
export const categoryTreeQuerySchema = z.object({
  depth: z.coerce
    .number()
    .int()
    .min(1)
    .max(3)
    .default(3)
    // Narrowed after validation so the service's own 1|2|3 signature holds.
    .transform((value) => value as 1 | 2 | 3),
});

/** Drag-and-drop reordering: the admin sends the ids in their new order. */
export const reorderCategoriesSchema = z.object({
  ids: z.array(objectId).min(1).max(200),
});

export type CreateCategoryInput = z.infer<typeof createCategorySchema>;
export type UpdateCategoryInput = z.infer<typeof updateCategorySchema>;
export type ListCategoriesQuery = z.infer<typeof listCategoriesQuerySchema>;
export type ReorderCategoriesInput = z.infer<typeof reorderCategoriesSchema>;
export type CategoryTreeQuery = z.infer<typeof categoryTreeQuerySchema>;
