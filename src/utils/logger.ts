import pino, { type Logger, type LoggerOptions } from 'pino';
import { env } from '@config/env.config';

const baseOptions: LoggerOptions = {
  level: env.logging.level,
  base: { env: env.nodeEnv },
  timestamp: pino.stdTimeFunctions.isoTime,
  formatters: {
    level: (label) => ({ level: label }),
  },
  // Secrets must never reach the log stream, in any environment.
  redact: {
    paths: [
      'req.headers.authorization',
      'req.headers.cookie',
      'password',
      '*.password',
      'passwordHash',
      '*.passwordHash',
      'token',
      '*.token',
    ],
    censor: '[redacted]',
  },
  enabled: !env.isTest,
};

const devTransport = {
  target: 'pino-pretty',
  options: { colorize: true, translateTime: 'SYS:standard', ignore: 'pid,hostname' },
};

export const logger: Logger = pino(
  env.isProduction || env.isTest ? baseOptions : { ...baseOptions, transport: devTransport },
);

/** Namespaced child logger, e.g. `createLogger('database')`. */
export function createLogger(name: string, bindings: Record<string, unknown> = {}): Logger {
  return logger.child({ name, ...bindings });
}

export type { Logger };
