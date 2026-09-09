import { Router } from 'express';
import { requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, validate } from '@middleware/index';
import { bannerController } from './banner.controller';
import {
  bannerIdParamSchema,
  createBannerSchema,
  listBannersQuerySchema,
  reorderBannersSchema,
  updateBannerSchema,
} from './banner.schema';

/** Public, read-only. Mounted at /banners. Live banners only. */
const publicRouter = Router();

publicRouter.get(
  '/',
  validate({ query: listBannersQuerySchema }),
  asyncHandler(bannerController.list),
);

/** Admin CRUD. Mounted at /admin/banners, behind a JWT and the admin role. */
const adminRouter = Router();

adminRouter.use(requireAuth(), requireRoles('admin'));

adminRouter.get(
  '/',
  validate({ query: listBannersQuerySchema }),
  asyncHandler(bannerController.adminList),
);
adminRouter.post(
  '/',
  validate({ body: createBannerSchema }),
  asyncHandler(bannerController.create),
);

// Before /:id, or "reorder" would be parsed as an id and fail validation.
adminRouter.patch(
  '/reorder',
  validate({ body: reorderBannersSchema }),
  asyncHandler(bannerController.reorder),
);

adminRouter.get(
  '/:id',
  validate({ params: bannerIdParamSchema }),
  asyncHandler(bannerController.getById),
);
adminRouter.patch(
  '/:id',
  validate({ params: bannerIdParamSchema, body: updateBannerSchema }),
  asyncHandler(bannerController.update),
);
adminRouter.delete(
  '/:id',
  validate({ params: bannerIdParamSchema }),
  asyncHandler(bannerController.remove),
);

export const bannerRoutes = publicRouter;
export const adminBannerRoutes = adminRouter;
