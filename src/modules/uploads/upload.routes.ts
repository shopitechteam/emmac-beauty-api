import { Router } from 'express';
import { z } from 'zod';
import { requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, createRateLimiter, validate } from '@middleware/index';
import { storageService } from '@services/storage.service';
import { sendSuccess } from '@utils/api-response';

/**
 * Presigned upload URLs for the admin panel.
 *
 * Admin-only and rate limited: a signed PUT is a write capability on the
 * bucket, so handing them out cheaply to anyone with a customer token would be
 * an open upload endpoint with a CDN in front of it.
 */
const signUploadSchema = z.object({
  // Which part of the bucket this belongs to. Constrained to a known list so
  // the key space stays predictable and an admin cannot scatter objects.
  folder: z.enum(['categories', 'products', 'brands', 'banners']),
  contentType: z.string().trim().min(1).max(100),
});

const adminRouter = Router();

adminRouter.post(
  '/sign',
  requireAuth(),
  requireRoles('admin'),
  createRateLimiter({ windowSeconds: 60, max: 60, keyPrefix: 'upload-sign' }),
  validate({ body: signUploadSchema }),
  asyncHandler(async (req, res) => {
    const { folder, contentType } = req.body as z.infer<typeof signUploadSchema>;
    const signed = await storageService.createSignedUpload(folder, contentType);
    return sendSuccess(res, signed, 201);
  }),
);

/**
 * The one upload a shopper is allowed: a photo on their own review.
 *
 * Separate from the admin route rather than a role branch inside it, because
 * the two differ in every dimension that matters — the folder is fixed, video
 * types are refused outright, and the limit is far tighter. A customer token
 * can reach this and nothing else in the bucket.
 */
const signReviewImageSchema = z.object({
  contentType: z.enum(['image/jpeg', 'image/png', 'image/webp']),
});

const publicRouter = Router();

publicRouter.post(
  '/review-image',
  requireAuth(),
  // Four photos per review, and a shopper writing several reviews in an hour
  // is already unusual — 40 signatures an hour is generous for the honest case
  // and useless for filling a bucket.
  createRateLimiter({ windowSeconds: 3600, max: 40, keyPrefix: 'upload-review' }),
  validate({ body: signReviewImageSchema }),
  asyncHandler(async (req, res) => {
    const { contentType } = req.body as z.infer<typeof signReviewImageSchema>;
    const signed = await storageService.createSignedUpload('reviews', contentType);
    return sendSuccess(res, signed, 201);
  }),
);

export const uploadRoutes = adminRouter;
export const publicUploadRoutes = publicRouter;
