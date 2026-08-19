import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import {
  clearTestRedis,
  connectTestRedis,
  disconnectTestRedis,
  isRedisAvailable,
  TEST_REDIS_DB,
} from '../helpers';
import { redisService } from '@services/redis.service';

// Skipped rather than failed when no Redis is running locally.
const redisAvailable = isRedisAvailable();

beforeAll(async () => {
  if (redisAvailable) await connectTestRedis(TEST_REDIS_DB.cache);
});

afterEach(async () => {
  vi.restoreAllMocks();
  if (redisAvailable) await clearTestRedis();
});

afterAll(async () => {
  if (redisAvailable) await disconnectTestRedis();
});
describe.skipIf(!redisAvailable)('cache abstraction', () => {
  it('round-trips a structured value', async () => {
    await redisService.set('product:1', { id: '1', name: 'Serum', tags: ['skin'] });

    expect(await redisService.get('product:1')).toEqual({
      id: '1',
      name: 'Serum',
      tags: ['skin'],
    });
  });

  it('returns null for a key that was never written', async () => {
    expect(await redisService.get('missing')).toBeNull();
  });

  it('reports existence', async () => {
    await redisService.set('key', 'value');

    expect(await redisService.exists('key')).toBe(true);
    expect(await redisService.exists('other')).toBe(false);
  });

  it('deletes keys and reports how many were removed', async () => {
    await redisService.set('a', 1);
    await redisService.set('b', 2);

    expect(await redisService.delete('a', 'b', 'never-existed')).toBe(2);
  });

  it('invalidates a whole key prefix', async () => {
    await redisService.set('product:1', 1);
    await redisService.set('product:2', 2);
    await redisService.set('category:1', 3);

    await redisService.invalidate('product:*');

    expect(await redisService.exists('product:1')).toBe(false);
    expect(await redisService.exists('category:1')).toBe(true);
  });

  it('stores a TTL when one is given', async () => {
    await redisService.set('short-lived', 'value', 60);

    expect(await redisService.getClient().ttl('short-lived')).toBeGreaterThan(0);
  });
});

describe.skipIf(!redisAvailable)('remember()', () => {
  it('calls the source once and serves the cached value afterwards', async () => {
    const source = vi.fn().mockResolvedValue({ price: 2500 });

    const first = await redisService.remember('price:1', 60, source);
    const second = await redisService.remember('price:1', 60, source);

    expect(first).toEqual({ price: 2500 });
    expect(second).toEqual({ price: 2500 });
    expect(source).toHaveBeenCalledTimes(1);
  });

  it('falls through to the source when the cache misbehaves', async () => {
    vi.spyOn(redisService, 'get').mockRejectedValueOnce(new Error('redis down'));
    const source = vi.fn().mockResolvedValue('from-source');

    await expect(redisService.remember('key', 60, source)).resolves.toBe('from-source');
  });
});
