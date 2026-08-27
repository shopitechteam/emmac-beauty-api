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

const router = Router();

router.post(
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

export const uploadRoutes = router;
