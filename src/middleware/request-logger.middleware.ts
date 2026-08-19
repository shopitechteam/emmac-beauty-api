import type { RequestHandler } from 'express';
import pinoHttp from 'pino-http';
import { env } from '@config/env.config';
import { logger } from '@utils/logger';

/**
 * Structured HTTP access logs bound to the request id set upstream by
 * `requestIdMiddleware`. Health checks are skipped so load-balancer polling
 * does not drown the log stream.
 */
export const requestLogger: RequestHandler = pinoHttp({
  logger,
  genReqId: (req) => (req as { id?: string }).id ?? '',
  quietReqLogger: true,
  autoLogging: {
    ignore: (req) => req.url === `${env.apiPrefix}/health`,
  },
  customLogLevel: (_req, res, err) => {
    if (err || res.statusCode >= 500) return 'error';
    if (res.statusCode >= 400) return 'warn';
    return 'info';
  },
  serializers: {
    req: (req) => ({ method: req.method, url: req.url, remoteAddress: req.remoteAddress }),
    res: (res) => ({ statusCode: res.statusCode }),
  },
});
