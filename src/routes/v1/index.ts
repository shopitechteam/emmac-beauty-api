import { Router } from 'express';
import { healthRoutes } from '@modules/health';

/**
 * Version 1 of the REST API.
 *
 * Business modules mount here as they are built:
 *   router.use('/products', productRoutes);
 *   router.use('/orders', orderRoutes);
 */
const router = Router();

router.use('/health', healthRoutes);

export const v1Routes = router;
