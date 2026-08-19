import { z } from 'zod';

/**
 * Query-string paging accepted by every list endpoint. Reused by module
 * schemas via `.merge()` so paging behaves identically across the API.
 */
export const paginationQuerySchema = z.object({
  page: z.coerce.number().int().positive().default(1),
  limit: z.coerce.number().int().positive().max(100).default(20),
  sort: z.string().trim().min(1).optional(),
  order: z.enum(['asc', 'desc']).default('desc'),
});

export type PaginationQuery = z.infer<typeof paginationQuerySchema>;
