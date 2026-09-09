import { z } from 'zod';

const objectId = z.string().regex(/^[0-9a-fA-F]{24}$/, 'Must be a valid id');

/** Internal paths or absolute URLs; both are legitimate CTA destinations. */
const href = z.string().trim().max(500);

export const createBannerSchema = z
  .object({
    placement: z.enum(['hero', 'promo']),
    eyebrow: z.string().trim().max(80).optional(),
    title: z.string().trim().min(1).max(160),
    subtitle: z.string().trim().max(400).optional(),
    imageKey: z.string().trim().max(300).optional(),
    imageAlt: z.string().trim().max(200).optional(),
    ctaLabel: z.string().trim().max(60).optional(),
    ctaHref: href.optional(),
    secondaryCtaLabel: z.string().trim().max(60).optional(),
    secondaryCtaHref: href.optional(),
    startsAt: z.coerce.date().nullable().optional(),
    endsAt: z.coerce.date().nullable().optional(),
    isActive: z.boolean().optional(),
    position: z.number().int().min(0).max(9999).optional(),
  })
  // A window that closes before it opens is never live — a typo, not an intent.
  .refine((v) => !v.startsAt || !v.endsAt || v.endsAt > v.startsAt, {
    message: 'endsAt must be after startsAt',
    path: ['endsAt'],
  })
  // A button with no destination is a dead control; a destination with no
  // label is invisible. Either both or neither.
  .refine((v) => Boolean(v.ctaLabel) === Boolean(v.ctaHref), {
    message: 'A call to action needs both a label and a link',
    path: ['ctaHref'],
  });

export const updateBannerSchema = z
  .object({
    placement: z.enum(['hero', 'promo']).optional(),
    eyebrow: z.string().trim().max(80).optional(),
    title: z.string().trim().min(1).max(160).optional(),
    subtitle: z.string().trim().max(400).optional(),
    imageKey: z.string().trim().max(300).optional(),
    imageAlt: z.string().trim().max(200).optional(),
    ctaLabel: z.string().trim().max(60).optional(),
    ctaHref: href.optional(),
    secondaryCtaLabel: z.string().trim().max(60).optional(),
    secondaryCtaHref: href.optional(),
    startsAt: z.coerce.date().nullable().optional(),
    endsAt: z.coerce.date().nullable().optional(),
    isActive: z.boolean().optional(),
    position: z.number().int().min(0).max(9999).optional(),
  })
  .refine((value) => Object.keys(value).length > 0, {
    message: 'Provide at least one field to update',
  });

export const bannerIdParamSchema = z.object({ id: objectId });

export const listBannersQuerySchema = z.object({
  placement: z.enum(['hero', 'promo']).optional(),
});

export const reorderBannersSchema = z.object({
  ids: z.array(objectId).min(1).max(100),
});

export type CreateBannerInput = z.infer<typeof createBannerSchema>;
export type UpdateBannerInput = z.infer<typeof updateBannerSchema>;
export type ListBannersQuery = z.infer<typeof listBannersQuerySchema>;
export type ReorderBannersInput = z.infer<typeof reorderBannersSchema>;
