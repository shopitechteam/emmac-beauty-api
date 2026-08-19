import supertest, { type Agent } from 'supertest';
import type { Application } from 'express';
import { createApp } from '@/app';

/**
 * Builds the real Express application — the same middleware stack production
 * runs — without opening a socket.
 *
 * Every API test goes through this rather than calling controllers directly,
 * so routing, validation, auth and error handling are all exercised.
 */
export function createTestApp(): Application {
  return createApp();
}

/** A supertest client bound to a fresh application instance. */
export function createTestClient(app: Application = createTestApp()): Agent {
  return supertest(app);
}

export const API_PREFIX = '/api/v1';
