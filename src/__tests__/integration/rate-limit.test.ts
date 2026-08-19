import type { NextFunction, Request, Response } from 'express';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import {
  clearTestRedis,
  connectTestRedis,
  disconnectTestRedis,
  isRedisAvailable,
  TEST_REDIS_DB,
} from '../helpers';
import { createRateLimiter } from '@middleware/rate-limit.middleware';
import { redisService } from '@services/redis.service';
import { TooManyRequestsError } from '@common/errors';

const redisAvailable = isRedisAvailable();

const headers: Record<string, unknown> = {};
const response = {
  setHeader: (name: string, value: unknown) => {
    headers[name] = value;
  },
} as unknown as Response;

/** Runs the limiter and returns whatever it handed to `next()`. */
function callLimiter(
  limiter: ReturnType<typeof createRateLimiter>,
  ip = '10.0.0.1',
): Promise<unknown> {
  const next = vi.fn() as unknown as NextFunction;
  return Promise.resolve(limiter({ ip } as Request, response, next)).then(
    () => vi.mocked(next).mock.calls[0]?.[0],
  );
}

beforeAll(async () => {
  if (redisAvailable) await connectTestRedis(TEST_REDIS_DB.rateLimit);
});

afterEach(async () => {
  // Mocks are restored first: the cleanup below uses the real client.
  vi.restoreAllMocks();
  if (redisAvailable) await clearTestRedis();
});

afterAll(async () => {
  if (redisAvailable) await disconnectTestRedis();
});

describe.skipIf(!redisAvailable)('rate limiter', () => {
  it('allows requests up to the limit and rejects the next one', async () => {
    const limiter = createRateLimiter({ windowSeconds: 60, max: 2, keyPrefix: 'test' });

    expect(await callLimiter(limiter)).toBeUndefined();
    expect(await callLimiter(limiter)).toBeUndefined();
    expect(await callLimiter(limiter)).toBeInstanceOf(TooManyRequestsError);
  });

  it('counts each caller separately', async () => {
    const limiter = createRateLimiter({ windowSeconds: 60, max: 1, keyPrefix: 'per-ip' });

    expect(await callLimiter(limiter, '10.0.0.1')).toBeUndefined();
    expect(await callLimiter(limiter, '10.0.0.2')).toBeUndefined();
    expect(await callLimiter(limiter, '10.0.0.1')).toBeInstanceOf(TooManyRequestsError);
  });

  it('advertises the remaining allowance to the client', async () => {
    const limiter = createRateLimiter({ windowSeconds: 60, max: 5, keyPrefix: 'headers' });
    await callLimiter(limiter);

    expect(headers['X-RateLimit-Limit']).toBe(5);
    expect(headers['X-RateLimit-Remaining']).toBe(4);
  });

  it('always sets a TTL, so a caller can never be locked out permanently', async () => {
    const limiter = createRateLimiter({ windowSeconds: 60, max: 1, keyPrefix: 'ttl' });
    await callLimiter(limiter);

    expect(await redisService.getClient().ttl('rl:ttl:10.0.0.1')).toBeGreaterThan(0);
  });

  it('fails open when Redis is unavailable rather than rejecting traffic', async () => {
    vi.spyOn(redisService, 'isAvailable', 'get').mockReturnValue(false);
    const limiter = createRateLimiter({ windowSeconds: 60, max: 1, keyPrefix: 'open' });

    expect(await callLimiter(limiter)).toBeUndefined();
    expect(await callLimiter(limiter)).toBeUndefined();
  });

  it('fails open when a Redis command throws', async () => {
    const limiter = createRateLimiter({ windowSeconds: 60, max: 1, keyPrefix: 'throws' });
    vi.spyOn(redisService, 'getClient').mockImplementation(() => {
      throw new Error('redis exploded');
    });

    expect(await callLimiter(limiter)).toBeUndefined();
  });
});
