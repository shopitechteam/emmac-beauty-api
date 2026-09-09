import { Router } from 'express';
import { z } from 'zod';
import { requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, validate } from '@middleware/index';
import { brandController } from './brand.controller';
import {
  brandIdParamSchema,
  brandSlugParamSchema,
  createBrandSchema,
  listBrandsQuerySchema,
  updateBrandSchema,
} from './brand.schema';

const reorderSchema = z.object({
  ids: z.array(z.string().regex(/^[0-9a-fA-F]{24}$/)).min(1).max(200),
});

/** Public, read-only. Mounted at /brands. */
const publicRouter = Router();

publicRouter.get(
  '/',
  validate({ query: listBrandsQuerySchema }),
  asyncHandler(brandController.list),
);
publicRouter.get(
  '/:slug',
  validate({ params: brandSlugParamSchema }),
  asyncHandler(brandController.getBySlug),
);

/** Admin CRUD. Mounted at /admin/brands. */
const adminRouter = Router();

adminRouter.use(requireAuth(), requireRoles('admin'));

adminRouter.get('/', asyncHandler(brandController.adminList));
adminRouter.post('/', validate({ body: createBrandSchema }), asyncHandler(brandController.create));

// Before /:id, or "reorder" would be parsed as an id.
adminRouter.patch(
  '/reorder',
  validate({ body: reorderSchema }),
  asyncHandler(brandController.reorder),
);

adminRouter.get(
  '/:id',
  validate({ params: brandIdParamSchema }),
  asyncHandler(brandController.getById),
);
adminRouter.patch(
  '/:id',
  validate({ params: brandIdParamSchema, body: updateBrandSchema }),
  asyncHandler(brandController.update),
);
adminRouter.delete(
  '/:id',
  validate({ params: brandIdParamSchema }),
  asyncHandler(brandController.remove),
);

export const brandRoutes = publicRouter;
export const adminBrandRoutes = adminRouter;
