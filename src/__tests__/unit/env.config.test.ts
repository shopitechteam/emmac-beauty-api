import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

/**
 * Configuration is parsed once at import time, so each case reloads the module
 * with a fresh `process.env`.
 */
const originalEnv = { ...process.env };

async function loadConfig(overrides: Record<string, string | undefined>) {
  vi.resetModules();
  for (const [key, value] of Object.entries(overrides)) {
    if (value === undefined) delete process.env[key];
    else process.env[key] = value;
  }
  return import('@config/env.config');
}

beforeEach(() => {
  process.env = { ...originalEnv };
});

afterEach(() => {
  process.env = { ...originalEnv };
});

describe('environment validation', () => {
  it('refuses to load without MONGODB_URI', async () => {
    await expect(loadConfig({ MONGODB_URI: '' })).rejects.toThrow(/MONGODB_URI is required/);
  });

  it('refuses to load without REDIS_URL', async () => {
    await expect(loadConfig({ REDIS_URL: '' })).rejects.toThrow(/REDIS_URL is required/);
  });

  it('rejects a JWT secret short enough to brute force', async () => {
    await expect(loadConfig({ JWT_SECRET: 'too-short' })).rejects.toThrow(/at least 16 characters/);
  });

  it('reports every invalid variable at once, not just the first', async () => {
    await expect(loadConfig({ MONGODB_URI: '', REDIS_URL: '' })).rejects.toThrow(
      /MONGODB_URI[\s\S]*REDIS_URL/,
    );
  });
});

describe('environment parsing', () => {
  it('reads "false" as false — string coercion would make it true', async () => {
    const { env } = await loadConfig({ REDIS_TLS: 'false', START_WORKERS: 'false' });
    expect(env.redis.tls).toBe(false);
    expect(env.workers.enabledInApi).toBe(false);
  });

  it('accepts the usual truthy spellings', async () => {
    const { env } = await loadConfig({ START_WORKERS: 'TRUE', MONGODB_DEBUG: '1' });
    expect(env.workers.enabledInApi).toBe(true);
    expect(env.mongodb.debug).toBe(true);
  });

  it('enables TLS for a rediss:// URL even when the flag is unset', async () => {
    const { env } = await loadConfig({
      REDIS_URL: 'rediss://user:pass@redis.example.com:6380',
      REDIS_TLS: undefined,
    });
    expect(env.redis.tls).toBe(true);
    expect(env.redis.host).toBe('redis.example.com');
    expect(env.redis.port).toBe(6380);
  });

  it('splits CORS_ORIGIN into a trimmed allow-list without trailing slashes', async () => {
    const { env } = await loadConfig({
      CORS_ORIGIN: 'https://emmac.com/, https://admin.emmac.com',
    });
    expect(env.http.corsOrigins).toEqual(['https://emmac.com', 'https://admin.emmac.com']);
  });

  it('derives the API prefix from the configured version', async () => {
    const { env } = await loadConfig({ API_VERSION: 'v2' });
    expect(env.apiPrefix).toBe('/api/v2');
  });

  it('coerces numeric variables from their string form', async () => {
    const { env } = await loadConfig({ PORT: '8080' });
    expect(env.port).toBe(8080);
  });
});
