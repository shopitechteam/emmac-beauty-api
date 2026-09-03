import { Router } from 'express';
import { requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, validate } from '@middleware/index';
import { productController } from './product.controller';
import {
  adjustStockSchema,
  adminListProductsQuerySchema,
  createProductSchema,
  listProductsQuerySchema,
  productIdParamSchema,
  productSlugParamSchema,
  updateProductSchema,
} from './product.schema';

/**
 * Public, read-only. Mounted at /products.
 *
 * No auth: the storefront browses the catalogue for signed-out visitors, and
 * only `active` products are ever returned here.
 */
const publicRouter = Router();

publicRouter.get(
  '/',
  validate({ query: listProductsQuerySchema }),
  asyncHandler(productController.list),
);
publicRouter.get(
  '/:slug',
  validate({ params: productSlugParamSchema }),
  asyncHandler(productController.getBySlug),
);

/**
 * Admin CRUD. Mounted at /admin/products, behind a JWT *and* the admin role —
 * a valid customer token gets a 403 here, not a 200.
 */
const adminRouter = Router();

adminRouter.use(requireAuth(), requireRoles('admin'));

adminRouter.get(
  '/',
  validate({ query: adminListProductsQuerySchema }),
  asyncHandler(productController.adminList),
);
adminRouter.post(
  '/',
  validate({ body: createProductSchema }),
  asyncHandler(productController.create),
);

adminRouter.get(
  '/:id',
  validate({ params: productIdParamSchema }),
  asyncHandler(productController.getById),
);
adminRouter.patch(
  '/:id',
  validate({ params: productIdParamSchema, body: updateProductSchema }),
  asyncHandler(productController.update),
);
adminRouter.delete(
  '/:id',
  validate({ params: productIdParamSchema }),
  asyncHandler(productController.remove),
);

// Stock moves on its own endpoint rather than through PATCH: it is a signed
// delta applied atomically, not a value the caller can overwrite from a stale
// read of the product.
adminRouter.post(
  '/:id/stock',
  validate({ params: productIdParamSchema, body: adjustStockSchema }),
  asyncHandler(productController.adjustStock),
);

export const productRoutes = publicRouter;
export const adminProductRoutes = adminRouter;
