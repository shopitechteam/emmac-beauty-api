import type { RedisOptions } from 'ioredis';
import { env } from '@config/env.config';

const retryableNetworkErrors = ['ECONNREFUSED', 'ETIMEDOUT', 'ECONNRESET'] as const;

const resilienceOptions: RedisOptions = {
  // BullMQ requires maxRetriesPerRequest to be null on its connections.
  maxRetriesPerRequest: null,
  enableReadyCheck: false,
  // Exponential backoff: 200ms → 400ms → … capped at 10s
  retryStrategy: (times) => Math.min(200 * 2 ** (times - 1), 10_000),
  reconnectOnError: (err) => retryableNetworkErrors.some((code) => err.message.includes(code)),
  // Keepalive prevents managed Redis from silently resetting idle connections.
  keepAlive: 10_000,
  lazyConnect: true,
};

function tlsOptions(): RedisOptions {
  return env.redis.tls ? { tls: {} } : {};
}

/** Connection options for the shared application Redis client (cache, rate limits). */
export function getRedisConnectionOptions(overrides: RedisOptions = {}): RedisOptions {
  return { ...tlsOptions(), ...resilienceOptions, ...overrides };
}

/**
 * BullMQ is more stable when each Queue/Worker owns its own client lifecycle
 * rather than sharing the application's ioredis instance.
 */
export function getBullConnectionOptions(overrides: RedisOptions = {}): RedisOptions {
  return {
    host: env.redis.host,
    port: env.redis.port,
    username: env.redis.username,
    password: env.redis.password,
    ...tlsOptions(),
    ...resilienceOptions,
    // BullMQ connects eagerly; lazyConnect would defer job processing.
    lazyConnect: false,
    ...overrides,
  };
}
