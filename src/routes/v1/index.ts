import { Router } from 'express';
import { authRoutes } from '@modules/auth';
import { cartRoutes } from '@modules/carts';
import { adminCategoryRoutes, categoryRoutes } from '@modules/categories';
import { deliveryRoutes } from '@modules/delivery';
import { healthRoutes } from '@modules/health';
import { adminOrderRoutes, orderRoutes, paymentRoutes } from '@modules/orders';
import { adminProductRoutes, productRoutes } from '@modules/products';
import { uploadRoutes } from '@modules/uploads';

/**
 * Version 1 of the REST API.
 *
 * Business modules mount here as they are built:
 *   router.use('/reviews', reviewRoutes);
 *
 * Anything under /admin is staff-only; each admin router enforces that itself
 * with requireAuth + requireRoles rather than relying on a shared prefix guard,
 * so a route cannot become public by being mounted in the wrong place.
 */
const router = Router();

router.use('/health', healthRoutes);
router.use('/auth', authRoutes);
router.use('/categories', categoryRoutes);
router.use('/products', productRoutes);
router.use('/delivery-options', deliveryRoutes);
router.use('/cart', cartRoutes);
router.use('/orders', orderRoutes);
router.use('/payments', paymentRoutes);

router.use('/admin/categories', adminCategoryRoutes);
router.use('/admin/products', adminProductRoutes);
router.use('/admin/orders', adminOrderRoutes);
router.use('/admin/uploads', uploadRoutes);

export const v1Routes = router;
