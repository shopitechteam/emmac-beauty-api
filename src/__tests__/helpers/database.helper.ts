import mongoose from 'mongoose';
import { MongoMemoryServer } from 'mongodb-memory-server';
import { redisService } from '@services/redis.service';

/**
 * Disposable MongoDB for integration tests.
 *
 * Each suite gets its own in-memory server, so tests never touch a developer's
 * database and can run in parallel without colliding. The API surface mirrors
 * `src/database/connection.ts` deliberately: tests exercise real Mongoose
 * behaviour (indexes, validation, casting), not a stub.
 */
let memoryServer: MongoMemoryServer | null = null;

export async function connectTestDatabase(): Promise<typeof mongoose> {
  memoryServer = await MongoMemoryServer.create();
  return mongoose.connect(memoryServer.getUri(), { dbName: 'emmac_test' });
}

/**
 * Empties every collection between tests. Cheaper than restarting the server
 * and keeps each test independent of the ones before it.
 */
export async function clearTestDatabase(): Promise<void> {
  const { collections } = mongoose.connection;
  await Promise.all(Object.values(collections).map((collection) => collection.deleteMany({})));
  await clearRateLimitCounters();
}

/**
 * Drops the rate limiter's counters between tests.
 *
 * The limiter keys on the caller's IP, and every test in every file shares one
 * loopback address — so the twenty-per-minute cap on `/auth/register` and
 * `/auth/login` is a budget spread across the *whole suite*, not per test.
 * Adding a handful of tests that sign accounts up was enough to exhaust it,
 * and unrelated files then failed on a 429 in `beforeEach`, which reads as
 * flakiness rather than as the cap it is.
 *
 * Clearing them here keeps the limiter itself real — it is still exercised
 * directly by the rate-limit integration test — while making each test file
 * independent of how many accounts the ones before it created.
 */
async function clearRateLimitCounters(): Promise<void> {
  if (!redisService.isAvailable) return;
  try {
    const client = redisService.getClient();
    const keys = await client.keys('rl:*');
    if (keys.length > 0) await client.del(...keys);
  } catch {
    // Redis is optional in tests; the limiter fails open without it, so a
    // cleanup failure must not fail the test that asked for it.
  }
}

export async function disconnectTestDatabase(): Promise<void> {
  await mongoose.connection.dropDatabase();
  await mongoose.disconnect();
  await memoryServer?.stop();
  memoryServer = null;
}
