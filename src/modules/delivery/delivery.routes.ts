import { Router } from 'express';
import { asyncHandler } from '@middleware/index';
import { sendSuccess } from '@utils/api-response';
import {
  DELIVERY_OPTIONS,
  FREE_DELIVERY_THRESHOLD,
  VAT_RATE,
} from './delivery.constants';

/**
 * Public, read-only. Mounted at /delivery-options.
 *
 * The storefront hardcoded these; serving them means a price change lands in
 * the checkout UI without a redeploy, and the quoted fee always matches the
 * one the order is charged.
 */
const router = Router();

router.get(
  '/',
  asyncHandler(async (_req, res) =>
    sendSuccess(res, {
      options: DELIVERY_OPTIONS,
      freeDeliveryThreshold: FREE_DELIVERY_THRESHOLD,
      vatRate: VAT_RATE,
    }),
  ),
);

export const deliveryRoutes = router;
