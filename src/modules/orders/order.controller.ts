import type { Request, Response } from 'express';
import { UnauthorizedError } from '@common/errors';
import { CART_TOKEN_HEADER } from '@modules/carts';
import { sendPaginated, sendSuccess } from '@utils/api-response';
import { orderService } from './order.service';
import type {
  AdminListOrdersQuery,
  CancelOrderInput,
  CreateOrderInput,
  ListOrdersQuery,
  PaymentCallbackInput,
  UpdateOrderStatusInput,
} from './order.schema';

function requireUserId(req: Request): string {
  if (!req.user?.id) throw new UnauthorizedError('Authentication required');
  return req.user.id;
}

export class OrderController {
  /** Checkout: turns the caller's cart into an order. */
  create = async (req: Request, res: Response): Promise<Response> => {
    const userId = requireUserId(req);
    const result = await orderService.placeOrder(
      // The guest token is passed through so a cart built before sign-in can
      // still be checked out in the same session.
      { userId, token: req.header(CART_TOKEN_HEADER) },
      req.body as CreateOrderInput,
      req.user?.email,
    );
    return sendSuccess(res, result, 201);
  };

  list = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as ListOrdersQuery;
    const { data, meta } = await orderService.listForUser(requireUserId(req), query);
    return sendPaginated(res, data, meta);
  };

  getByReference = async (req: Request, res: Response): Promise<Response> => {
    const order = await orderService.getForUser(
      requireUserId(req),
      req.params.reference as string,
    );
    return sendSuccess(res, order);
  };

  cancel = async (req: Request, res: Response): Promise<Response> => {
    const { reason } = req.body as CancelOrderInput;
    const order = await orderService.cancelOwn(
      requireUserId(req),
      req.params.reference as string,
      reason,
    );
    return sendSuccess(res, order);
  };

  // ── Admin ────────────────────────────────────────────────────────────────

  adminList = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as AdminListOrdersQuery;
    const { data, meta } = await orderService.adminList(query);
    return sendPaginated(res, data, meta);
  };

  adminGet = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await orderService.adminGet(req.params.id as string));
  };

  updateStatus = async (req: Request, res: Response): Promise<Response> => {
    const order = await orderService.updateStatus(
      req.params.id as string,
      req.body as UpdateOrderStatusInput,
      req.user?.id,
    );
    return sendSuccess(res, order);
  };

  markPaid = async (req: Request, res: Response): Promise<Response> => {
    const { receipt } = req.body as { receipt?: string };
    return sendSuccess(res, await orderService.markPaid(req.params.id as string, receipt));
  };

  /**
   * Provider callback. Unauthenticated by nature — the payment processor calls
   * it, not a signed-in user — so it identifies the order solely by the
   * provider reference issued when the charge was requested.
   */
  paymentCallback = async (req: Request, res: Response): Promise<Response> => {
    const order = await orderService.handlePaymentCallback(req.body as PaymentCallbackInput);
    return sendSuccess(res, { reference: order.reference, paymentStatus: order.payment.status });
  };
}

export const orderController = new OrderController();
