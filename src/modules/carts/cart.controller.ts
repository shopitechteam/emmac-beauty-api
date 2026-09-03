import type { Request, Response } from 'express';
import { sendSuccess } from '@utils/api-response';
import { DEFAULT_DELIVERY_OPTION_ID } from '@modules/delivery';
import { cartService, type CartIdentity } from './cart.service';
import type { AddCartItemInput, CartQuery, UpdateCartItemInput } from './cart.schema';

/** The header a signed-out shopper carries their cart in. */
export const CART_TOKEN_HEADER = 'x-cart-token';

function identify(req: Request): CartIdentity {
  // A signed-in shopper's cart is keyed by user id; the guest token on the
  // request is ignored, so a stale header cannot pull someone else's cart.
  if (req.user?.id) return { userId: req.user.id };
  const token = req.header(CART_TOKEN_HEADER);
  return token ? { token } : {};
}

/**
 * Echoes the guest token back so a first-time shopper's browser learns it.
 * Signed-in carts have no token and set no header.
 */
function withToken(res: Response, cart: { token?: string }): void {
  if (cart.token) res.setHeader('X-Cart-Token', cart.token);
}

export class CartController {
  get = async (req: Request, res: Response): Promise<Response> => {
    const { deliveryOptionId } = req.query as unknown as CartQuery;
    const cart = await cartService.get(
      identify(req),
      deliveryOptionId ?? DEFAULT_DELIVERY_OPTION_ID,
    );
    withToken(res, cart);
    return sendSuccess(res, cart);
  };

  addItem = async (req: Request, res: Response): Promise<Response> => {
    const cart = await cartService.addItem(identify(req), req.body as AddCartItemInput);
    withToken(res, cart);
    return sendSuccess(res, cart, 201);
  };

  updateItem = async (req: Request, res: Response): Promise<Response> => {
    const { quantity } = req.body as UpdateCartItemInput;
    const cart = await cartService.updateItem(
      identify(req),
      req.params.itemId as string,
      quantity,
    );
    withToken(res, cart);
    return sendSuccess(res, cart);
  };

  removeItem = async (req: Request, res: Response): Promise<Response> => {
    const cart = await cartService.removeItem(identify(req), req.params.itemId as string);
    withToken(res, cart);
    return sendSuccess(res, cart);
  };

  clear = async (req: Request, res: Response): Promise<Response> => {
    const cart = await cartService.clear(identify(req));
    withToken(res, cart);
    return sendSuccess(res, cart);
  };

  /** Called after sign-in to fold the guest cart into the account's. */
  merge = async (req: Request, res: Response): Promise<Response> => {
    const token = req.header(CART_TOKEN_HEADER);
    if (token && req.user?.id) {
      await cartService.mergeGuestCart(req.user.id, token);
    }
    return sendSuccess(res, await cartService.get({ userId: req.user?.id }));
  };
}

export const cartController = new CartController();
