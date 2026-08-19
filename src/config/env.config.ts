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
  BODY_LIMIT: z.string().min(1).default('1mb'),
  RATE_LIMIT_WINDOW_SECONDS: z.coerce.number().int().positive().default(60),
  RATE_LIMIT_MAX: z.coerce.number().int().positive().default(600),

  JWT_SECRET: z.string().min(16, 'JWT_SECRET must be at least 16 characters'),
  JWT_ACCESS_EXPIRES_IN: z.string().min(1).default('15m'),
  JWT_REFRESH_EXPIRES_IN: z.string().min(1).default('30d'),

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

  jwt: {
    secret: parsed.JWT_SECRET,
    accessExpiresIn: parsed.JWT_ACCESS_EXPIRES_IN,
    refreshExpiresIn: parsed.JWT_REFRESH_EXPIRES_IN,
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
