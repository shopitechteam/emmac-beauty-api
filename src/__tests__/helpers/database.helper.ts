import mongoose from 'mongoose';
import { MongoMemoryServer } from 'mongodb-memory-server';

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
}

export async function disconnectTestDatabase(): Promise<void> {
  await mongoose.connection.dropDatabase();
  await mongoose.disconnect();
  await memoryServer?.stop();
  memoryServer = null;
}
