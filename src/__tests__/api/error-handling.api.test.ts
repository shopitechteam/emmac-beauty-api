import express from 'express';
import request from 'supertest';
import { describe, expect, it } from 'vitest';
import { z } from 'zod';
import { API_PREFIX, createTestClient } from '../helpers';
import { errorMiddleware, notFoundMiddleware, validate } from '@middleware/index';
import { ConflictError } from '@common/errors';

/**
 * The error envelope is part of the API contract, so it is asserted through a
 * real request rather than by calling the middleware directly.
 */
describe('error responses', () => {
  const client = createTestClient();

  it('returns the error envelope for an unknown route', async () => {
    const response = await client.get(`${API_PREFIX}/not-a-route`);

    expect(response.status).toBe(404);
    expect(response.body).toEqual({
      success: false,
      error: {
        code: 'NOT_FOUND',
        message: expect.stringContaining('/api/v1/not-a-route'),
      },
    });
  });

  it('never leaks a stack trace to the client', async () => {
    const response = await client.get(`${API_PREFIX}/not-a-route`);

    expect(JSON.stringify(response.body)).not.toMatch(/\.ts:\d+|at Object|node_modules/);
  });
});

/**
 * A throwaway app is used to exercise failure paths no real route exposes yet.
 * It wires the same middleware the application does.
 */
function buildErrorApp() {
  const app = express();
  app.use(express.json());

  app.post(
    '/validated',
    validate({ body: z.object({ email: z.string().email() }) }),
    (_req, res) => {
      res.json({ success: true, data: null });
    },
  );

  app.get('/conflict', (_req, _res, next) => next(new ConflictError('Email already registered')));

  app.get('/boom', () => {
    throw new Error('database socket exploded');
  });

  app.use(notFoundMiddleware);
  app.use(errorMiddleware);
  return app;
}

describe('error middleware', () => {
  const client = request(buildErrorApp());

  it('reports validation failures as 422 with per-field details', async () => {
    const response = await client.post('/validated').send({ email: 'not-an-email' });

    expect(response.status).toBe(422);
    expect(response.body.error.code).toBe('VALIDATION_ERROR');
    expect(response.body.error.details).toEqual([
      { path: 'email', message: expect.any(String) },
    ]);
  });

  it('maps an application error to its status and code', async () => {
    const response = await client.get('/conflict');

    expect(response.status).toBe(409);
    expect(response.body).toEqual({
      success: false,
      error: { code: 'CONFLICT', message: 'Email already registered' },
    });
  });

  it('converts an unexpected throw into a generic 500', async () => {
    const response = await client.get('/boom');

    expect(response.status).toBe(500);
    expect(response.body.error.code).toBe('INTERNAL_SERVER_ERROR');
  });
});
