import type { NextFunction, Request, Response } from 'express';
import { NotFoundError } from '@common/errors';

/**
 * Terminal route handler. Converts an unmatched path into the same error
 * envelope every other failure uses, instead of Express's HTML 404 page.
 */
export function notFoundMiddleware(req: Request, _res: Response, next: NextFunction): void {
  next(new NotFoundError(`Route ${req.method} ${req.originalUrl}`));
}
