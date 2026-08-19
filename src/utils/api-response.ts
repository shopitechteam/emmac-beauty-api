import type { Response } from 'express';
import type { ApiSuccessResponse, PaginationMeta } from '@/types/api.types';

/**
 * Every REST endpoint answers with the same envelope:
 *   { "success": true, "data": … }
 * Errors are produced exclusively by the centralized error middleware.
 */
export function sendSuccess<T>(res: Response, data: T, statusCode = 200): Response {
  const body: ApiSuccessResponse<T> = { success: true, data };
  return res.status(statusCode).json(body);
}

export function sendPaginated<T>(
  res: Response,
  items: T[],
  meta: PaginationMeta,
  statusCode = 200,
): Response {
  return res.status(statusCode).json({ success: true, data: { items, meta } });
}

export function sendNoContent(res: Response): Response {
  return res.status(204).send();
}
