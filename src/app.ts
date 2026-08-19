import express, { type Application } from 'express';
import { initializePassport } from '@auth/passport';
import { loadExpress, loadRoutes } from '@loaders/index';

/**
 * Builds the configured Express application.
 *
 * Deliberately does not call `listen()`: tests import this app and drive it
 * with supertest without opening a socket. Starting the server and connecting
 * infrastructure is `src/index.ts`'s job.
 */
export function createApp(): Application {
  const app = express();

  // Strategies must exist before any middleware that authenticates a request.
  initializePassport();

  loadExpress(app);
  loadRoutes(app);

  return app;
}
