/**
 * Global test bootstrap — runs once per test file, before any application
 * module is imported.
 *
 * `src/config/env.config.ts` validates the environment at import time, so the
 * required variables must exist before the first import of anything that
 * reaches it. Assignments use `??=` so a real environment (CI, a local .env)
 * always wins over these defaults.
 */
process.env.NODE_ENV = 'test';

process.env.MONGODB_URI ??= 'mongodb://127.0.0.1:27017';
process.env.DATABASE_NAME ??= 'emmac_test';
process.env.REDIS_URL ??= 'redis://127.0.0.1:6379';
process.env.JWT_SECRET ??= 'test-secret-value-at-least-16-chars';
process.env.BCRYPT_COST ??= '10';
process.env.CORS_ORIGIN ??= 'http://localhost:3000';

// Logs are silenced by NODE_ENV=test in the logger, but the level is pinned
// here too so a stray LOG_LEVEL in the shell cannot make test output noisy.
process.env.LOG_LEVEL = 'silent';
