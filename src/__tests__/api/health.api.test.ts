import { describe, expect, it } from 'vitest';
import { API_PREFIX, createTestClient } from '../helpers';

/**
 * API tests drive the real Express application through supertest — routing,
 * middleware, controller and error handling included.
 */
const client = createTestClient();

describe(`GET ${API_PREFIX}/health`, () => {
  it('returns the documented success envelope', async () => {
    const response = await client.get(`${API_PREFIX}/health`);

    expect(response.status).toBe(200);
    expect(response.body).toEqual({ success: true, data: { status: 'ok' } });
  });

  it('answers with JSON', async () => {
    const response = await client.get(`${API_PREFIX}/health`);

    expect(response.headers['content-type']).toMatch(/application\/json/);
  });

  it('assigns a request id for log correlation', async () => {
    const response = await client.get(`${API_PREFIX}/health`);

    expect(response.headers['x-request-id']).toMatch(/[0-9a-f-]{36}/);
  });

  it('reuses an inbound request id so a trace survives the proxy', async () => {
    const response = await client
      .get(`${API_PREFIX}/health`)
      .set('x-request-id', 'trace-from-gateway');

    expect(response.headers['x-request-id']).toBe('trace-from-gateway');
  });

  it('does not advertise the server technology', async () => {
    const response = await client.get(`${API_PREFIX}/health`);

    expect(response.headers['x-powered-by']).toBeUndefined();
  });

  it('sets the security headers Helmet provides', async () => {
    const response = await client.get(`${API_PREFIX}/health`);

    expect(response.headers['x-content-type-options']).toBe('nosniff');
  });
});

describe(`GET ${API_PREFIX}/health/ready`, () => {
  it('reports the state of each backing service', async () => {
    const response = await client.get(`${API_PREFIX}/health/ready`);

    expect(response.body.success).toBe(true);
    expect(response.body.data).toMatchObject({
      services: { mongodb: expect.any(String), redis: expect.any(String) },
      version: 'v1',
      uptimeSeconds: expect.any(Number),
    });
  });

  it('is unavailable while MongoDB is not connected, so it can be rotated out', async () => {
    // Nothing is connected in an API test — that is exactly the failure mode a
    // readiness probe exists to report.
    const response = await client.get(`${API_PREFIX}/health/ready`);

    expect(response.status).toBe(503);
    expect(response.body.data.status).toBe('unavailable');
  });
});
