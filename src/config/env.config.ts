import 'dotenv/config';
import { z } from 'zod';

/**
 * Environment variables are strings, and `z.coerce.boolean()` would read the
 * literal "false" as true. Only the recognised truthy spellings count.
 */
const booleanFromEnv = (defaultValue: boolean) =>
  z
    .string()
    .optional()
    .transform((value) => (value === undefined ? defaultValue : ['true', '1', 'yes', 'on'].includes(value.trim().toLowerCase())));

/**
 * Every environment variable the API and workers read is declared here and
 * validated once at startup. Nothing outside this file touches `process.env`.
 */
const envSchema = z.object({
  NODE_ENV: z.enum(['development', 'test', 'production']).default('development'),
  PORT: z.coerce.number().int().positive().default(4000),
  HOST: z.string().min(1).default('0.0.0.0'),
  API_VERSION: z.string().min(1).default('v1'),

  MONGODB_URI: z.string().min(1, 'MONGODB_URI is required'),
  DATABASE_NAME: z.string().min(1).default('emmac'),
  MONGODB_DEBUG: booleanFromEnv(false),

  REDIS_URL: z.string().min(1, 'REDIS_URL is required'),
  REDIS_TLS: booleanFromEnv(false),

  // Comma-separated list, e.g. CORS_ORIGIN=https://emmac.com,https://admin.emmac.com
  CORS_ORIGIN: z.string().min(1).default('http://localhost:3000'),
  FRONTEND_AUTH_CALLBACK_URL: z.string().url().optional(),
  BODY_LIMIT: z.string().min(1).default('1mb'),
  RATE_LIMIT_WINDOW_SECONDS: z.coerce.number().int().positive().default(60),
  RATE_LIMIT_MAX: z.coerce.number().int().positive().default(600),
  API_KEYS: z.string().optional().default(''),

  JWT_SECRET: z.string().min(16, 'JWT_SECRET must be at least 16 characters'),
  JWT_ACCESS_EXPIRES_IN: z.string().min(1).default('15m'),
  JWT_REFRESH_EXPIRES_IN: z.string().min(1).default('30d'),
  BCRYPT_COST: z.coerce.number().int().min(10).max(15).default(12),

  GOOGLE_CLIENT_ID: z.string().optional().default(''),
  GOOGLE_CLIENT_SECRET: z.string().optional().default(''),
  GOOGLE_CALLBACK_URL: z.string().url().optional(),
  FACEBOOK_APP_ID: z.string().optional().default(''),
  FACEBOOK_APP_SECRET: z.string().optional().default(''),
  FACEBOOK_CALLBACK_URL: z.string().url().optional(),

  // Cloudflare R2. Optional so the API still boots without object storage
  // configured; the upload routes report 503 rather than the process refusing
  // to start. `r2.configured` below is the single check for that.
  R2_ACCOUNT_ID: z.string().optional().default(''),
  R2_ACCESS_KEY_ID: z.string().optional().default(''),
  R2_SECRET_ACCESS_KEY: z.string().optional().default(''),
  R2_BUCKET: z.string().optional().default(''),
  // The public origin the bucket is served from — an r2.dev subdomain or a
  // custom domain bound to the bucket. Stored keys are turned into URLs with
  // this, so images can move buckets without rewriting the database.
  R2_PUBLIC_BASE_URL: z.string().url().optional(),
  R2_UPLOAD_URL_TTL_SECONDS: z.coerce.number().int().positive().max(3600).default(300),

  LOG_LEVEL: z.enum(['fatal', 'error', 'warn', 'info', 'debug', 'trace', 'silent']).default('info'),

  START_WORKERS: booleanFromEnv(false),
});

export type RawEnv = z.infer<typeof envSchema>;

function parseEnv(source: NodeJS.ProcessEnv): RawEnv {
  const result = envSchema.safeParse(source);

  if (!result.success) {
    const issues = result.error.issues
      .map((issue) => `  - ${issue.path.join('.') || '(root)'}: ${issue.message}`)
      .join('\n');
    // Configuration failures are fatal: never boot a half-configured process.
    throw new Error(`Invalid environment configuration:\n${issues}`);
  }

  return result.data;
}

const parsed = parseEnv(process.env);

function normalizeRedisUrl(url: string): string {
  const trimmed = url.trim();
  return trimmed.includes('://') ? trimmed : `redis://${trimmed}`;
}

const redisUrl = normalizeRedisUrl(parsed.REDIS_URL);
const redisParsed = new URL(redisUrl);

export const env = {
  nodeEnv: parsed.NODE_ENV,
  isProduction: parsed.NODE_ENV === 'production',
  isDevelopment: parsed.NODE_ENV === 'development',
  isTest: parsed.NODE_ENV === 'test',

  port: parsed.PORT,
  host: parsed.HOST,
  apiVersion: parsed.API_VERSION,
  apiPrefix: `/api/${parsed.API_VERSION}`,

  mongodb: {
    uri: parsed.MONGODB_URI,
    dbName: parsed.DATABASE_NAME,
    debug: parsed.MONGODB_DEBUG,
  },

  redis: {
    url: redisUrl,
    host: redisParsed.hostname,
    port: Number.parseInt(redisParsed.port || '6379', 10),
    username: redisParsed.username ? decodeURIComponent(redisParsed.username) : undefined,
    password: redisParsed.password ? decodeURIComponent(redisParsed.password) : undefined,
    // Managed providers often hand out a redis:// URL that still requires TLS,
    // so the explicit flag is honored alongside the rediss:// scheme.
    tls: redisUrl.startsWith('rediss://') || parsed.REDIS_TLS,
  },

  http: {
    bodyLimit: parsed.BODY_LIMIT,
    // Origin headers never carry a trailing slash.
    corsOrigins: parsed.CORS_ORIGIN.split(',')
      .map((origin) => origin.trim().replace(/\/$/, ''))
      .filter(Boolean),
    rateLimit: {
      windowSeconds: parsed.RATE_LIMIT_WINDOW_SECONDS,
      max: parsed.RATE_LIMIT_MAX,
    },
  },

  frontend: {
    authCallbackUrl:
      parsed.FRONTEND_AUTH_CALLBACK_URL ?? 'http://localhost:3000/auth/callback',
  },

  security: {
    apiKeys: parsed.API_KEYS.split(',')
      .map((key) => key.trim())
      .filter(Boolean),
  },

  jwt: {
    secret: parsed.JWT_SECRET,
    accessExpiresIn: parsed.JWT_ACCESS_EXPIRES_IN,
    refreshExpiresIn: parsed.JWT_REFRESH_EXPIRES_IN,
  },

  auth: {
    bcryptCost: parsed.BCRYPT_COST,
  },

  oauth: {
    google: {
      clientID: parsed.GOOGLE_CLIENT_ID,
      clientSecret: parsed.GOOGLE_CLIENT_SECRET,
      callbackURL:
        parsed.GOOGLE_CALLBACK_URL ??
        `http://localhost:${parsed.PORT}/api/${parsed.API_VERSION}/auth/google/callback`,
    },
    facebook: {
      clientID: parsed.FACEBOOK_APP_ID,
      clientSecret: parsed.FACEBOOK_APP_SECRET,
      callbackURL:
        parsed.FACEBOOK_CALLBACK_URL ??
        `http://localhost:${parsed.PORT}/api/${parsed.API_VERSION}/auth/facebook/callback`,
    },
  },

  r2: {
    accountId: parsed.R2_ACCOUNT_ID,
    accessKeyId: parsed.R2_ACCESS_KEY_ID,
    secretAccessKey: parsed.R2_SECRET_ACCESS_KEY,
    bucket: parsed.R2_BUCKET,
    // R2's S3-compatible endpoint is derived from the account id, so it is
    // never a separate variable to get wrong.
    endpoint: parsed.R2_ACCOUNT_ID
      ? `https://${parsed.R2_ACCOUNT_ID}.r2.cloudflarestorage.com`
      : '',
    publicBaseUrl: parsed.R2_PUBLIC_BASE_URL?.replace(/\/$/, '') ?? '',
    uploadUrlTtlSeconds: parsed.R2_UPLOAD_URL_TTL_SECONDS,
    configured: Boolean(
      parsed.R2_ACCOUNT_ID &&
        parsed.R2_ACCESS_KEY_ID &&
        parsed.R2_SECRET_ACCESS_KEY &&
        parsed.R2_BUCKET &&
        parsed.R2_PUBLIC_BASE_URL,
    ),
  },

  logging: {
    level: parsed.LOG_LEVEL,
  },

  workers: {
    // The API process can run workers in-line for local development; in
    // production `yarn worker` runs them as their own process.
    enabledInApi: parsed.START_WORKERS,
  },
} as const;

export type Env = typeof env;
