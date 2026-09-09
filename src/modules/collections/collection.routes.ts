import { Router } from 'express';
import { requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, validate } from '@middleware/index';
import { collectionController } from './collection.controller';
import { z } from 'zod';
import {
  collectionIdParamSchema,
  collectionQuerySchema,
  collectionSlugParamSchema,
  createCollectionSchema,
  pinParamsSchema,
  pinProductSchema,
  reorderCollectionsSchema,
  updateCollectionSchema,
} from './collection.schema';

/**
 * Public, read-only. Mounted at /collections.
 *
 * Only active shelves are ever returned here; a shelf being prepared for a
 * campaign is invisible until it is switched on.
 */
const objectIdParam = z.string().regex(/^[0-9a-fA-F]{24}$/, 'Must be a valid id');

const publicRouter = Router();

// Before /:slug, or "home" would be parsed as a slug and 404.
publicRouter.get(
  '/home',
  validate({ query: collectionQuerySchema }),
  asyncHandler(collectionController.home),
);
publicRouter.get('/', asyncHandler(collectionController.list));
publicRouter.get(
  '/:slug',
  validate({ params: collectionSlugParamSchema, query: collectionQuerySchema }),
  asyncHandler(collectionController.getBySlug),
);

/** Admin CRUD. Mounted at /admin/collections, behind a JWT and the admin role. */
const adminRouter = Router();

adminRouter.use(requireAuth(), requireRoles('admin'));

adminRouter.get('/', asyncHandler(collectionController.adminList));
adminRouter.post(
  '/',
  validate({ body: createCollectionSchema }),
  asyncHandler(collectionController.create),
);

// Before /:id, or "reorder" would be parsed as an id and fail validation.
adminRouter.patch(
  '/reorder',
  validate({ body: reorderCollectionsSchema }),
  asyncHandler(collectionController.reorder),
);

// Pinning is its own endpoint rather than a PATCH of the whole `pinned`
// array: two merchandisers pinning seconds apart would otherwise each send a
// list read before the other's change, and the second write would drop the
// first. Registered before /:id so "pins" is never parsed as an id.
adminRouter.get(
  '/pins/:productId',
  validate({ params: z.object({ productId: objectIdParam }) }),
  asyncHandler(collectionController.shelvesForProduct),
);

adminRouter.post(
  '/:id/pin',
  validate({ params: collectionIdParamSchema, body: pinProductSchema }),
  asyncHandler(collectionController.pin),
);

adminRouter.delete(
  '/:id/pin/:productId',
  validate({ params: pinParamsSchema }),
  asyncHandler(collectionController.unpin),
);

adminRouter.patch(
  '/:id',
  validate({ params: collectionIdParamSchema, body: updateCollectionSchema }),
  asyncHandler(collectionController.update),
);
adminRouter.delete(
  '/:id',
  validate({ params: collectionIdParamSchema }),
  asyncHandler(collectionController.remove),
);

export const collectionRoutes = publicRouter;
export const adminCollectionRoutes = adminRouter;
