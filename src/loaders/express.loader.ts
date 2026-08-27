import express, { type Application } from 'express';
import helmet from 'helmet';
import cors from 'cors';
import compression from 'compression';
import cookieParser from 'cookie-parser';
import { env } from '@config/env.config';
import { passport } from '@auth/passport';
import {
  apiRateLimit,
  apiKeyMiddleware,
  requestIdMiddleware,
  requestLogger,
} from '@middleware/index';

/**
 * Wires the middleware stack, in the order it must run:
 * correlation id → security → parsing → logging → auth → rate limiting.
 */
export function loadExpress(app: Application): void {
  // Behind a proxy (Render, nginx, ngrok), req.ip is the proxy's address unless
  // Express is told to read X-Forwarded-For — otherwise every client shares one
  // rate-limit bucket. `1` trusts exactly one hop; `true` would let a client
  // spoof the header and bypass limiting entirely.
  app.set('trust proxy', 1);
  app.disable('x-powered-by');

  app.use(requestIdMiddleware);

  app.use(helmet({ contentSecurityPolicy: env.isProduction }));

  app.use(
    cors({
      origin: (origin, callback) => {
        // Same-origin and server-to-server requests carry no Origin header.
        if (!origin || env.http.corsOrigins.includes(origin)) return callback(null, true);
        return callback(new Error(`CORS: origin ${origin} is not allowed`));
      },
      credentials: true,
    }),
  );

  app.use(compression());

  // Request size limits guard against memory exhaustion from oversized payloads.
  app.use(express.json({ limit: env.http.bodyLimit }));
  app.use(express.urlencoded({ extended: true, limit: env.http.bodyLimit }));
  app.use(cookieParser());

  app.use(requestLogger);

  app.use(apiKeyMiddleware());

  app.use(passport.initialize());

  app.use(apiRateLimit);
}
