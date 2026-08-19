import type { NextFunction, Request, RequestHandler, Response } from 'express';
import { env } from '@config/env.config';
import { redisService } from '@services/redis.service';
import { TooManyRequestsError } from '@common/errors';
import { createLogger } from '@utils/logger';

const log = createLogger('rate-limit');

export interface RateLimitOptions {
  windowSeconds: number;
  max: number;
  keyPrefix: string;
}

/**
 * Fixed-window counter in Redis.
 *
 * INCR and EXPIRE are pipelined so a crash between them cannot leave a key
 * without a TTL — that would pin a caller at the limit forever.
 */
async function hit(
  keyPrefix: string,
  identifier: string,
  windowSeconds: number,
): Promise<{ count: number; ttl: number } | null> {
  if (!redisService.isAvailable) return null;

  const key = `rl:${keyPrefix}:${identifier}`;
  try {
    const client = redisService.getClient();
    const result = await client
      .multi()
      .incr(key)
      .expire(key, windowSeconds, 'NX')
      .ttl(key)
      .exec();

    const count = Number(result?.[0]?.[1] ?? 0);
    const ttl = Number(result?.[2]?.[1] ?? windowSeconds);
    return { count, ttl: ttl > 0 ? ttl : windowSeconds };
  } catch (err) {
    // Redis trouble must never take the API down with it.
    log.warn({ err, keyPrefix }, 'Rate limiter error — request allowed');
    return null;
  }
}

export function createRateLimiter(options: RateLimitOptions): RequestHandler {
  return async (req: Request, res: Response, next: NextFunction) => {
    const identifier = req.user?.id ?? req.ip ?? 'unknown';
    const result = await hit(options.keyPrefix, identifier, options.windowSeconds);

    // Redis unavailable — fail open rather than reject legitimate traffic.
    if (!result) return next();

    res.setHeader('X-RateLimit-Limit', options.max);
    res.setHeader('X-RateLimit-Remaining', Math.max(0, options.max - result.count));

    if (result.count > options.max) {
      res.setHeader('Retry-After', result.ttl);
      return next(new TooManyRequestsError('Too many requests', { retryAfterSeconds: result.ttl }));
    }

    return next();
  };
}

/** Baseline limit applied to the whole API surface. */
export const apiRateLimit = createRateLimiter({
  windowSeconds: env.http.rateLimit.windowSeconds,
  max: env.http.rateLimit.max,
  keyPrefix: 'api',
});
