import { Router } from 'express';
import { z } from 'zod';
import { requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, createRateLimiter, validate } from '@middleware/index';
import { newsletterController } from './newsletter.controller';
import {
  listSubscribersQuerySchema,
  subscribeSchema,
  unsubscribeSchema,
} from './newsletter.schema';

/**
 * Public signup. Mounted at /newsletter.
 *
 * Rate limited: the endpoint is unauthenticated and writes a row, so without a
 * limit it is a free way to fill the collection with junk addresses.
 */
const publicRouter = Router();

const signupRateLimit = createRateLimiter({
  windowSeconds: 60,
  max: 5,
  keyPrefix: 'newsletter',
});

publicRouter.post(
  '/subscribe',
  signupRateLimit,
  validate({ body: subscribeSchema }),
  asyncHandler(newsletterController.subscribe),
);

publicRouter.post(
  '/unsubscribe',
  signupRateLimit,
  validate({ body: unsubscribeSchema }),
  asyncHandler(newsletterController.unsubscribe),
);

/** Admin. Mounted at /admin/newsletter. */
const adminRouter = Router();

adminRouter.use(requireAuth(), requireRoles('admin'));

// Before /:id so "stats" is never parsed as an id.
adminRouter.get('/stats', asyncHandler(newsletterController.stats));

adminRouter.get(
  '/',
  validate({ query: listSubscribersQuerySchema }),
  asyncHandler(newsletterController.list),
);

adminRouter.delete(
  '/:id',
  validate({ params: z.object({ id: z.string().regex(/^[0-9a-fA-F]{24}$/) }) }),
  asyncHandler(newsletterController.remove),
);

export const newsletterRoutes = publicRouter;
export const adminNewsletterRoutes = adminRouter;
