import { Router } from 'express';
import { optionalAuth, requireAuth } from '@auth/index';
import { asyncHandler, validate } from '@middleware/index';
import { cartController } from './cart.controller';
import {
  addCartItemSchema,
  cartItemParamSchema,
  cartQuerySchema,
  updateCartItemSchema,
} from './cart.schema';

/**
 * Mounted at /cart.
 *
 * `optionalAuth` rather than `requireAuth`: shoppers fill a cart before they
 * sign in, and forcing an account to add an item loses the sale. A signed-in
 * request is keyed by user, a signed-out one by the X-Cart-Token header.
 */
const router = Router();

router.use(optionalAuth());

router.get('/', validate({ query: cartQuerySchema }), asyncHandler(cartController.get));

router.post('/items', validate({ body: addCartItemSchema }), asyncHandler(cartController.addItem));

router.patch(
  '/items/:itemId',
  validate({ params: cartItemParamSchema, body: updateCartItemSchema }),
  asyncHandler(cartController.updateItem),
);

router.delete(
  '/items/:itemId',
  validate({ params: cartItemParamSchema }),
  asyncHandler(cartController.removeItem),
);

router.delete('/', asyncHandler(cartController.clear));

// Sign-in hand-off. Needs a real session, so this one does require auth.
router.post('/merge', requireAuth(), asyncHandler(cartController.merge));

export const cartRoutes = router;
