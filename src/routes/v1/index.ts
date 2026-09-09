import { Router } from 'express';
import { authRoutes } from '@modules/auth';
import { adminBannerRoutes, bannerRoutes } from '@modules/banners';
import { adminBrandRoutes, brandRoutes } from '@modules/brands';
import { cartRoutes } from '@modules/carts';
import { adminCategoryRoutes, categoryRoutes } from '@modules/categories';
import { adminCollectionRoutes, collectionRoutes } from '@modules/collections';
import { deliveryRoutes } from '@modules/delivery';
import { healthRoutes } from '@modules/health';
import { adminOrderRoutes, orderRoutes, paymentRoutes } from '@modules/orders';
import { adminNewsletterRoutes, newsletterRoutes } from '@modules/newsletter';
import { adminProductRoutes, productRoutes } from '@modules/products';
import { adminReviewRoutes, reviewRoutes } from '@modules/reviews';
import { publicUploadRoutes, uploadRoutes } from '@modules/uploads';

/**
 * Version 1 of the REST API.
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
router.use('/collections', collectionRoutes);
router.use('/banners', bannerRoutes);
router.use('/brands', brandRoutes);
router.use('/newsletter', newsletterRoutes);
router.use('/delivery-options', deliveryRoutes);
router.use('/cart', cartRoutes);
router.use('/orders', orderRoutes);
router.use('/payments', paymentRoutes);
router.use('/reviews', reviewRoutes);
router.use('/uploads', publicUploadRoutes);

router.use('/admin/categories', adminCategoryRoutes);
router.use('/admin/products', adminProductRoutes);
router.use('/admin/collections', adminCollectionRoutes);
router.use('/admin/banners', adminBannerRoutes);
router.use('/admin/brands', adminBrandRoutes);
router.use('/admin/newsletter', adminNewsletterRoutes);
router.use('/admin/orders', adminOrderRoutes);
router.use('/admin/reviews', adminReviewRoutes);
router.use('/admin/uploads', uploadRoutes);

export const v1Routes = router;
