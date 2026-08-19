import type { Application } from 'express';
import { env } from '@config/env.config';
import { v1Routes } from '@routes/index';
import { errorMiddleware, notFoundMiddleware } from '@middleware/index';

/**
 * Mounts the versioned API and the terminal handlers.
 * Order matters: routes, then 404, then the error middleware last.
 */
export function loadRoutes(app: Application): void {
  app.use(env.apiPrefix, v1Routes);

  app.use(notFoundMiddleware);
  app.use(errorMiddleware);
}
