import type { NextFunction, Request, RequestHandler, Response } from 'express';
import passport from 'passport';
import { ForbiddenError, UnauthorizedError } from '@common/errors';

/**
 * Rejects the request unless a valid JWT is present.
 *
 * The strategy itself is registered by the auth module; until then this guard
 * fails closed, which is the safe default for a route that asks for it.
 */
export function requireAuth(strategy = 'jwt'): RequestHandler {
  return (req: Request, res: Response, next: NextFunction) => {
    passport.authenticate(
      strategy,
      { session: false },
      (err: unknown, user: Express.User | false) => {
        if (err) return next(err);
        if (!user) return next(new UnauthorizedError('Authentication required'));
        req.user = user;
        return next();
      },
    )(req, res, next);
  };
}

/**
 * Populates `req.user` when credentials are present but never blocks the
 * request — for endpoints that behave differently for signed-in shoppers.
 */
export function optionalAuth(strategy = 'jwt'): RequestHandler {
  return (req: Request, res: Response, next: NextFunction) => {
    passport.authenticate(
      strategy,
      { session: false },
      (_err: unknown, user: Express.User | false) => {
        if (user) req.user = user;
        return next();
      },
    )(req, res, next);
  };
}

/** Role gate. Runs after `requireAuth`. */
export function requireRoles(...roles: string[]): RequestHandler {
  return (req: Request, _res: Response, next: NextFunction) => {
    if (!req.user) return next(new UnauthorizedError('Authentication required'));

    const userRoles = req.user.roles ?? [];
    const allowed = roles.some((role) => userRoles.includes(role));
    return allowed ? next() : next(new ForbiddenError('Insufficient permissions'));
  };
}
