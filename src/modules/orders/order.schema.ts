import { z } from 'zod';
import { paginationQuerySchema } from '@common/pagination/pagination.schema';

const objectId = z.string().regex(/^[0-9a-fA-F]{24}$/, 'Must be a valid id');

/**
 * Kenyan mobile numbers, in the forms the checkout form accepts:
 * 07XXXXXXXX, 01XXXXXXXX, +2547XXXXXXXX or 2547XXXXXXXX.
 */
const kenyanPhone = z
  .string()
  .trim()
  .transform((value) => value.replace(/\s+/g, ''))
  .refine((value) => /^(?:\+?254|0)[17]\d{8}$/.test(value), {
    message: 'Enter a valid Kenyan number e.g. 07XX XXX XXX',
  });

const deliveryAddressSchema = z.object({
  firstName: z.string().trim().min(1).max(80),
  lastName: z.string().trim().min(1).max(80),
  phone: kenyanPhone,
  addressLine: z.string().trim().min(1).max(300),
  town: z.string().trim().min(1).max(120),
  county: z.string().trim().min(1).max(120),
  notes: z.string().trim().max(500).optional(),
});

export const createOrderSchema = z
  .object({
    deliveryOptionId: z.string().trim().min(1).max(60),
    address: deliveryAddressSchema,
    paymentMethod: z.enum(['mpesa', 'cod']),
    /** Defaults to the delivery phone when the shopper pays from that number. */
    mpesaPhone: kenyanPhone.optional(),
  })
  // An M-Pesa order with no number to charge cannot be pushed to, and finding
  // that out after the order exists means a stuck, unpayable order.
  .refine((value) => value.paymentMethod !== 'mpesa' || Boolean(value.mpesaPhone), {
    message: 'An M-Pesa number is required to pay by M-Pesa',
    path: ['mpesaPhone'],
  });

export const orderIdParamSchema = z.object({ id: objectId });

export const orderReferenceParamSchema = z.object({
  reference: z.string().trim().min(3).max(40),
});

export const cancelOrderSchema = z.object({
  reason: z.string().trim().max(300).optional(),
});

export const listOrdersQuerySchema = paginationQuerySchema.extend({
  status: z.enum(['pending', 'processing', 'shipped', 'delivered', 'cancelled']).optional(),
});

export const adminListOrdersQuerySchema = listOrdersQuerySchema.extend({
  paymentStatus: z.enum(['pending', 'paid', 'failed', 'refunded']).optional(),
  /** Matches a reference, or a customer's name or phone. */
  q: z.string().trim().min(1).max(120).optional(),
});

export const updateOrderStatusSchema = z.object({
  status: z.enum(['pending', 'processing', 'shipped', 'delivered', 'cancelled']),
  note: z.string().trim().max(300).optional(),
  trackingNumber: z.string().trim().max(80).optional(),
});

/**
 * The provider callback. Deliberately loose about the provider's own payload —
 * only the fields the order needs are read, and the rest is logged.
 */
export const paymentCallbackSchema = z.object({
  providerRef: z.string().trim().min(1).max(120),
  success: z.boolean(),
  receipt: z.string().trim().max(120).optional(),
  failureReason: z.string().trim().max(300).optional(),
});

export type CreateOrderInput = z.infer<typeof createOrderSchema>;
export type CancelOrderInput = z.infer<typeof cancelOrderSchema>;
export type ListOrdersQuery = z.infer<typeof listOrdersQuerySchema>;
export type AdminListOrdersQuery = z.infer<typeof adminListOrdersQuerySchema>;
export type UpdateOrderStatusInput = z.infer<typeof updateOrderStatusSchema>;
export type PaymentCallbackInput = z.infer<typeof paymentCallbackSchema>;
