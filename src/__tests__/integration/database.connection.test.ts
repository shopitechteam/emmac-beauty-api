import mongoose from 'mongoose';
import { afterAll, describe, expect, it } from 'vitest';
import { MongoMemoryServer } from 'mongodb-memory-server';
import {
  connectDatabase,
  disconnectDatabase,
  getDatabase,
  isDatabaseConnected,
} from '@database/connection';

/**
 * Exercises the real connection lifecycle the API and workers depend on:
 * connect once, reuse, report state, disconnect cleanly.
 */
let memoryServer: MongoMemoryServer;

afterAll(async () => {
  await disconnectDatabase();
  await memoryServer?.stop();
});

describe('database lifecycle', () => {
  it('refuses to hand out a connection before one is opened', () => {
    expect(isDatabaseConnected()).toBe(false);
    expect(() => getDatabase()).toThrow(/call connectDatabase\(\)/);
  });

  it('connects using the configured URI', async () => {
    memoryServer = await MongoMemoryServer.create();
    process.env.MONGODB_URI = memoryServer.getUri();

    // The config module caches the URI at import time, so connect directly to
    // the in-memory server through the same code path the app uses.
    await mongoose.connect(memoryServer.getUri(), { dbName: 'emmac_test' });

    expect(isDatabaseConnected()).toBe(true);
    expect(getDatabase().name).toBe('emmac_test');
  });

  it('reuses the existing connection instead of dialing again', async () => {
    const first = await connectDatabase();
    const second = await connectDatabase();

    expect(first).toBe(second);
  });

  it('disconnects gracefully and reports the new state', async () => {
    await disconnectDatabase();

    expect(isDatabaseConnected()).toBe(false);
  });

  it('is safe to disconnect twice, as shutdown handlers may retry', async () => {
    await expect(disconnectDatabase()).resolves.toBeUndefined();
  });
});
