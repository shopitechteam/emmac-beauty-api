import type { NextFunction, Request, RequestHandler, Response } from 'express';
import { env } from '@config/env.config';
import { UnauthorizedError } from '@common/errors';

const PUBLIC_PATHS = [/^\/api\/v\d+\/health(?:\/|$)/];

function isPublicPath(path: string): boolean {
  return PUBLIC_PATHS.some((pattern) => pattern.test(path));
}

/**
 * Optional client API-key gate.
 *
 * Set API_KEYS to enable it for deployed clients. It stays disabled when no
 * keys are configured so local development and tests do not need dummy secrets.
 */
export function apiKeyMiddleware(): RequestHandler {
  return (req: Request, _res: Response, next: NextFunction) => {
    if (env.security.apiKeys.length === 0 || isPublicPath(req.path)) return next();

    const supplied = req.header('x-api-key') ?? req.header('x-shopi-api-key');
    if (!supplied || !env.security.apiKeys.includes(supplied)) {
      return next(new UnauthorizedError('Valid API key required'));
    }

    return next();
  };
}
