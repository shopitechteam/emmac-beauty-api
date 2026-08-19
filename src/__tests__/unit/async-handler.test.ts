import express from 'express';
import request from 'supertest';
import { describe, expect, it } from 'vitest';
import { asyncHandler } from '@middleware/async-handler';
import { errorMiddleware } from '@middleware/error.middleware';
import { NotFoundError } from '@common/errors';

/**
 * Express does not catch rejected promises on its own, so every async
 * controller is wrapped in `asyncHandler`. If this regresses, a failed await
 * hangs the request instead of returning an error.
 */
function buildApp() {
  const app = express();

  app.get(
    '/ok',
    asyncHandler(async (_req, res) => {
      res.json({ success: true, data: { done: true } });
    }),
  );

  app.get(
    '/rejects',
    asyncHandler(async () => {
      throw new NotFoundError('Product');
    }),
  );

  app.use(errorMiddleware);
  return app;
}

describe('asyncHandler', () => {
  const client = request(buildApp());

  it('passes a resolved handler through untouched', async () => {
    const response = await client.get('/ok');

    expect(response.status).toBe(200);
    expect(response.body.data).toEqual({ done: true });
  });

  it('routes a rejection to the error middleware instead of hanging', async () => {
    const response = await client.get('/rejects');

    expect(response.status).toBe(404);
    expect(response.body.error.code).toBe('NOT_FOUND');
  });
});
