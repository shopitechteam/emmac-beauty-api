import { Router } from 'express';
import { requireAuth, requireRoles } from '@auth/index';
import { asyncHandler, validate } from '@middleware/index';
import { orderController } from './order.controller';
import {
  adminListOrdersQuerySchema,
  cancelOrderSchema,
  createOrderSchema,
  listOrdersQuerySchema,
  orderIdParamSchema,
  orderReferenceParamSchema,
  paymentCallbackSchema,
  updateOrderStatusSchema,
} from './order.schema';

/**
 * The shopper's own orders. Mounted at /orders.
 *
 * Every route requires a session: an order belongs to an account, and guest
 * checkout would need a different identification scheme than a bearer token.
 */
const router = Router();

router.use(requireAuth());

router.post('/', validate({ body: createOrderSchema }), asyncHandler(orderController.create));

router.get('/', validate({ query: listOrdersQuerySchema }), asyncHandler(orderController.list));

router.get(
  '/:reference',
  validate({ params: orderReferenceParamSchema }),
  asyncHandler(orderController.getByReference),
);

router.post(
  '/:reference/cancel',
  validate({ params: orderReferenceParamSchema, body: cancelOrderSchema }),
  asyncHandler(orderController.cancel),
);

/**
 * Admin queue. Mounted at /admin/orders, behind a JWT *and* the admin role.
 */
const adminRouter = Router();

adminRouter.use(requireAuth(), requireRoles('admin'));

adminRouter.get(
  '/',
  validate({ query: adminListOrdersQuerySchema }),
  asyncHandler(orderController.adminList),
);

adminRouter.get(
  '/:id',
  validate({ params: orderIdParamSchema }),
  asyncHandler(orderController.adminGet),
);

adminRouter.patch(
  '/:id/status',
  validate({ params: orderIdParamSchema, body: updateOrderStatusSchema }),
  asyncHandler(orderController.updateStatus),
);

adminRouter.post(
  '/:id/mark-paid',
  validate({ params: orderIdParamSchema }),
  asyncHandler(orderController.markPaid),
);

/**
 * Payment provider webhook. Mounted at /payments/callback.
 *
 * Deliberately outside both routers: the processor has no bearer token and is
 * not an admin. It is authenticated by the provider reference it must already
 * know, and a real provider would add signature verification here.
 */
const paymentRouter = Router();

paymentRouter.post(
  '/callback',
  validate({ body: paymentCallbackSchema }),
  asyncHandler(orderController.paymentCallback),
);

export const orderRoutes = router;
export const adminOrderRoutes = adminRouter;
export const paymentRoutes = paymentRouter;
