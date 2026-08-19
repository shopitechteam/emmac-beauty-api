import { redisService } from '@services/redis.service';

/**
 * Integration tests run against a real Redis, because the behaviour they check
 * — SCAN semantics, `EXPIRE … NX`, MULTI ordering — is exactly what an
 * in-memory stand-in tends to approximate rather than reproduce.
 *
 * When no server is reachable the suites that need one skip instead of
 * failing, so a developer without Redis running can still work.
 */
export function isRedisAvailable(): boolean {
  return process.env.TEST_REDIS_AVAILABLE === 'true';
}

/**
 * Connects the shared service and moves it onto a dedicated logical database.
 *
 * Test files run in parallel against the same Redis server, so each suite must
 * own its own keyspace — otherwise one suite's cleanup wipes another's keys
 * mid-test. Pass a distinct index per suite (see TEST_REDIS_DB).
 */
export async function connectTestRedis(dbIndex: number): Promise<typeof redisService> {
  await redisService.connect();
  await redisService.getClient().select(dbIndex);
  await redisService.getClient().flushdb();
  return redisService;
}

/** Logical database reserved for each integration suite. */
export const TEST_REDIS_DB = {
  cache: 9,
  rateLimit: 10,
} as const;

export async function clearTestRedis(): Promise<void> {
  await redisService.getClient().flushdb();
}

export async function disconnectTestRedis(): Promise<void> {
  await redisService.disconnect();
}
