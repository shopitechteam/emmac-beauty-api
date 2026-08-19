import Redis from 'ioredis';

/**
 * Runs once, before any test worker starts.
 *
 * Probing Redis here — rather than in each suite — means the check costs one
 * connection for the whole run and the result is a plain synchronous flag the
 * suites can use in `describe.skipIf(...)`.
 */
export default async function globalSetup(): Promise<void> {
  const probe = new Redis(process.env.REDIS_URL ?? 'redis://127.0.0.1:6379', {
    lazyConnect: true,
    connectTimeout: 1_000,
    maxRetriesPerRequest: 1,
    retryStrategy: () => null,
  });

  try {
    await probe.connect();
    await probe.ping();
    process.env.TEST_REDIS_AVAILABLE = 'true';
  } catch {
    process.env.TEST_REDIS_AVAILABLE = 'false';
    console.warn('\n[tests] Redis is not reachable — Redis integration suites will be skipped.\n');
  } finally {
    probe.disconnect();
  }
}
