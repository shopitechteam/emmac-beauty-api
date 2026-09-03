import { z } from 'zod';

const objectId = z.string().regex(/^[0-9a-fA-F]{24}$/, 'Must be a valid id');

/** Guard against a runaway quantity being typed or scripted into a line. */
const quantity = z.number().int().min(1).max(99);

export const addCartItemSchema = z.object({
  productId: objectId,
  variantId: objectId,
  quantity: quantity.default(1),
});

export const updateCartItemSchema = z.object({
  quantity,
});

export const cartItemParamSchema = z.object({ itemId: objectId });

export const cartQuerySchema = z.object({
  /** Previews the total against a delivery option before checkout binds one. */
  deliveryOptionId: z.string().trim().min(1).max(60).optional(),
});

export type AddCartItemInput = z.infer<typeof addCartItemSchema>;
export type UpdateCartItemInput = z.infer<typeof updateCartItemSchema>;
export type CartQuery = z.infer<typeof cartQuerySchema>;
