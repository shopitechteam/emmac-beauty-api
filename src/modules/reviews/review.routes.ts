import { Router } from 'express';
import { optionalAuth, requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, createRateLimiter, validate } from '@middleware/index';
import { reviewController } from './review.controller';
import {
  adminListReviewsQuerySchema,
  bulkModerateSchema,
  createReplySchema,
  createReviewSchema,
  featureReviewSchema,
  listReviewsQuerySchema,
  moderateReviewSchema,
  myReviewsQuerySchema,
  productIdParamSchema,
  replyParamsSchema,
  reviewIdParamSchema,
  showcaseReviewsQuerySchema,
  updateReviewSchema,
} from './review.schema';

/**
 * Storefront reviews. Mounted at /reviews.
 *
 * The read routes use `optionalAuth` rather than `requireAuth`: a signed-out
 * visitor must still see the reviews, but a signed-in one needs their own
 * votes reflected back or the thumbs reset on every page load.
 */
const publicRouter = Router();

/**
 * Writing a review is rate limited per account, not per IP.
 *
 * Review spam arrives from one account across many products, which an IP
 * limit would not catch, and shoppers on a shared mobile network must not
 * limit each other.
 */
const writeLimiter = createRateLimiter({
  windowSeconds: 3600,
  max: 20,
  keyPrefix: 'review-write',
});

/** Votes and replies are cheap but easy to hammer from a script. */
const reactionLimiter = createRateLimiter({
  windowSeconds: 60,
  max: 60,
  keyPrefix: 'review-react',
});

// Literal segments first: "mine", "showcase" and "stats" must not be parsed
// as review ids.
publicRouter.get(
  '/mine',
  requireAuth(),
  validate({ query: myReviewsQuerySchema }),
  asyncHandler(reviewController.listMine),
);

// The home page's testimonial strip: real reviews from across the catalogue,
// each naming the product it is about.
publicRouter.get(
  '/showcase',
  optionalAuth(),
  validate({ query: showcaseReviewsQuerySchema }),
  asyncHandler(reviewController.showcase),
);

// The store's overall rating, over every published review.
publicRouter.get('/stats', asyncHandler(reviewController.storeStats));

publicRouter.get(
  '/product/:productId',
  optionalAuth(),
  validate({ params: productIdParamSchema, query: listReviewsQuerySchema }),
  asyncHandler(reviewController.listForProduct),
);

publicRouter.get(
  '/product/:productId/stats',
  validate({ params: productIdParamSchema }),
  asyncHandler(reviewController.statsForProduct),
);

publicRouter.get(
  '/product/:productId/eligibility',
  optionalAuth(),
  validate({ params: productIdParamSchema }),
  asyncHandler(reviewController.eligibility),
);

publicRouter.post(
  '/',
  requireAuth(),
  writeLimiter,
  validate({ body: createReviewSchema }),
  asyncHandler(reviewController.create),
);

publicRouter.patch(
  '/:id',
  requireAuth(),
  writeLimiter,
  validate({ params: reviewIdParamSchema, body: updateReviewSchema }),
  asyncHandler(reviewController.update),
);

publicRouter.delete(
  '/:id',
  requireAuth(),
  validate({ params: reviewIdParamSchema }),
  asyncHandler(reviewController.remove),
);

// Reactions are POSTs that toggle rather than PUT/DELETE pairs: the client
// knows it tapped, not which direction the tap resolves to under a race.
publicRouter.post(
  '/:id/like',
  requireAuth(),
  reactionLimiter,
  validate({ params: reviewIdParamSchema }),
  asyncHandler(reviewController.like),
);

publicRouter.post(
  '/:id/dislike',
  requireAuth(),
  reactionLimiter,
  validate({ params: reviewIdParamSchema }),
  asyncHandler(reviewController.dislike),
);

publicRouter.post(
  '/:id/replies',
  requireAuth(),
  writeLimiter,
  validate({ params: reviewIdParamSchema, body: createReplySchema }),
  asyncHandler(reviewController.addReply),
);

publicRouter.post(
  '/:id/replies/:replyId/like',
  requireAuth(),
  reactionLimiter,
  validate({ params: replyParamsSchema }),
  asyncHandler(reviewController.likeReply),
);

publicRouter.delete(
  '/:id/replies/:replyId',
  requireAuth(),
  validate({ params: replyParamsSchema }),
  asyncHandler(reviewController.removeReply),
);

/**
 * Moderation. Mounted at /admin/reviews, behind a JWT and the admin role.
 */
const adminRouter = Router();

adminRouter.use(requireAuth(), requireRoles('admin'));

// Before /:id, or "counts" and "resync" are parsed as ids and fail validation.
adminRouter.get('/counts', asyncHandler(reviewController.adminCounts));
adminRouter.post('/resync-ratings', asyncHandler(reviewController.resync));

adminRouter.patch(
  '/bulk',
  validate({ body: bulkModerateSchema }),
  asyncHandler(reviewController.bulkModerate),
);

adminRouter.get(
  '/',
  validate({ query: adminListReviewsQuerySchema }),
  asyncHandler(reviewController.adminList),
);

adminRouter.get(
  '/:id',
  validate({ params: reviewIdParamSchema }),
  asyncHandler(reviewController.adminGetById),
);

adminRouter.patch(
  '/:id/status',
  validate({ params: reviewIdParamSchema, body: moderateReviewSchema }),
  asyncHandler(reviewController.moderate),
);

adminRouter.patch(
  '/:id/feature',
  validate({ params: reviewIdParamSchema, body: featureReviewSchema }),
  asyncHandler(reviewController.setFeatured),
);

adminRouter.post(
  '/:id/replies',
  validate({ params: reviewIdParamSchema, body: createReplySchema }),
  asyncHandler(reviewController.adminReply),
);

adminRouter.delete(
  '/:id/replies/:replyId',
  validate({ params: replyParamsSchema }),
  asyncHandler(reviewController.adminRemoveReply),
);

adminRouter.delete(
  '/:id',
  validate({ params: reviewIdParamSchema }),
  asyncHandler(reviewController.adminRemove),
);

export const reviewRoutes = publicRouter;
export const adminReviewRoutes = adminRouter;
