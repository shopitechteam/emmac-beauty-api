import { Router } from 'express';
import { requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, validate } from '@middleware/index';
import { categoryController } from './category.controller';
import {
  categoryIdParamSchema,
  categoryTreeQuerySchema,
  categorySlugParamSchema,
  createCategorySchema,
  listCategoriesQuerySchema,
  reorderCategoriesSchema,
  updateCategorySchema,
} from './category.schema';

/**
 * Public, read-only. Mounted at /categories.
 *
 * No auth: the storefront renders these for signed-out visitors, and they are
 * the same for everyone.
 */
const publicRouter = Router();

publicRouter.get(
  '/',
  validate({ query: listCategoriesQuerySchema }),
  asyncHandler(categoryController.list),
);
publicRouter.get(
  '/tree',
  validate({ query: categoryTreeQuerySchema }),
  asyncHandler(categoryController.tree),
);
publicRouter.get(
  '/:slug',
  validate({ params: categorySlugParamSchema }),
  asyncHandler(categoryController.getBySlug),
);

/**
 * Admin CRUD. Mounted at /admin/categories, behind a JWT *and* the admin role
 * — a valid customer token gets a 403 here, not a 200.
 */
const adminRouter = Router();

adminRouter.use(requireAuth(), requireRoles('admin'));

adminRouter.get(
  '/',
  validate({ query: listCategoriesQuerySchema }),
  asyncHandler(categoryController.adminList),
);
adminRouter.get(
  '/tree',
  validate({ query: categoryTreeQuerySchema }),
  asyncHandler(categoryController.adminTree),
);

adminRouter.post(
  '/',
  validate({ body: createCategorySchema }),
  asyncHandler(categoryController.create),
);

// Before /:id, or "reorder" would be parsed as an id and fail validation.
adminRouter.patch(
  '/reorder',
  validate({ body: reorderCategoriesSchema }),
  asyncHandler(categoryController.reorder),
);

adminRouter.get(
  '/:id',
  validate({ params: categoryIdParamSchema }),
  asyncHandler(categoryController.getById),
);
adminRouter.patch(
  '/:id',
  validate({ params: categoryIdParamSchema, body: updateCategorySchema }),
  asyncHandler(categoryController.update),
);
adminRouter.delete(
  '/:id',
  validate({ params: categoryIdParamSchema }),
  asyncHandler(categoryController.remove),
);

export const categoryRoutes = publicRouter;
export const adminCategoryRoutes = adminRouter;
