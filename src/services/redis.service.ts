import Redis from 'ioredis';
import { env } from '@config/env.config';
import { getRedisConnectionOptions } from '@config/redis.config';
import { createLogger } from '@utils/logger';

const log = createLogger('redis');

/**
 * The application's Redis client: caching, rate limiting, short-lived state and
 * distributed locks. BullMQ deliberately opens its own connections (see
 * `getBullConnectionOptions`) so queue traffic cannot starve cache traffic.
 *
 * One instance is exported below; nothing else should construct a client.
 */
export class RedisService {
  private readonly client: Redis;
  private available = false;

  constructor() {
    this.client = new Redis(env.redis.url, getRedisConnectionOptions());

    this.client.on('ready', () => {
      this.available = true;
      log.info('Redis connected');
    });
    this.client.on('reconnecting', () => {
      this.available = false;
      log.warn('Redis reconnecting');
    });
    this.client.on('end', () => {
      this.available = false;
    });
    this.client.on('error', (err: NodeJS.ErrnoException) => {
      this.available = false;
      // Connection resets are normal on managed Redis; the retry strategy handles them.
      if (err.code === 'ECONNRESET' || err.code === 'ECONNREFUSED') {
        log.warn({ code: err.code }, 'Redis connection problem, retrying');
      } else {
        log.error({ err }, 'Redis error');
      }
    });
  }

  get isAvailable(): boolean {
    return this.available;
  }

  async connect(): Promise<void> {
    if (this.available) return;
    await this.client.connect();
    this.available = true;
  }

  async disconnect(): Promise<void> {
    try {
      await this.client.quit();
      log.info('Redis disconnected gracefully');
    } catch (err) {
      // quit() fails if the socket is already gone — close it forcefully.
      this.client.disconnect();
      log.warn({ err }, 'Redis quit failed; connection closed forcefully');
    } finally {
      this.available = false;
    }
  }

  async get<T>(key: string): Promise<T | null> {
    const value = await this.client.get(key);
    return value === null ? null : (JSON.parse(value) as T);
  }

  async set<T>(key: string, value: T, ttlSeconds?: number): Promise<void> {
    const serialized = JSON.stringify(value);
    if (ttlSeconds) {
      await this.client.setex(key, ttlSeconds, serialized);
    } else {
      await this.client.set(key, serialized);
    }
  }

  async delete(...keys: string[]): Promise<number> {
    if (keys.length === 0) return 0;
    return this.client.del(...keys);
  }

  async exists(key: string): Promise<boolean> {
    return (await this.client.exists(key)) > 0;
  }

  /**
   * Deletes every key matching a pattern, e.g. `product:*`.
   * SCAN is used instead of KEYS so a large keyspace never blocks Redis.
   */
  async invalidate(pattern: string): Promise<number> {
    let cursor = '0';
    let removed = 0;
    do {
      const [next, keys] = await this.client.scan(cursor, 'MATCH', pattern, 'COUNT', 250);
      cursor = next;
      if (keys.length > 0) removed += await this.client.del(...keys);
    } while (cursor !== '0');
    return removed;
  }

  /**
   * Cache-aside helper. Returns the cached value when present, otherwise runs
   * `fn`, caches it and returns it. A Redis failure falls through to `fn` —
   * the cache must never be the reason a request fails.
   */
  async remember<T>(key: string, ttlSeconds: number, fn: () => Promise<T>): Promise<T> {
    if (this.available) {
      try {
        const cached = await this.get<T>(key);
        if (cached !== null) return cached;
        const value = await fn();
        await this.set(key, value, ttlSeconds);
        return value;
      } catch (err) {
        log.warn({ err, key }, 'Cache read/write failed — falling back to source');
      }
    }
    return fn();
  }

  /** Raw client, for pipelines and commands the abstraction does not cover. */
  getClient(): Redis {
    return this.client;
  }
}

export const redisService = new RedisService();
