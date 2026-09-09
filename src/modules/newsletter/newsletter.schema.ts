import { z } from 'zod';
import { paginationQuerySchema } from '@common/pagination/pagination.schema';

export const subscribeSchema = z.object({
  email: z.string().trim().toLowerCase().email('Enter a valid email address'),
  name: z.string().trim().max(120).optional(),
  source: z.string().trim().max(60).optional(),
});

export const unsubscribeSchema = z.object({
  email: z.string().trim().toLowerCase().email('Enter a valid email address'),
});

export const listSubscribersQuerySchema = paginationQuerySchema.extend({
  /** Defaults to current subscribers; the admin can ask for the rest. */
  status: z.enum(['active', 'unsubscribed', 'all']).default('active'),
  q: z.string().trim().min(1).max(120).optional(),
});

export type SubscribeInput = z.infer<typeof subscribeSchema>;
export type UnsubscribeInput = z.infer<typeof unsubscribeSchema>;
export type ListSubscribersQuery = z.infer<typeof listSubscribersQuerySchema>;
