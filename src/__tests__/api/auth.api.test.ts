import jwt from 'jsonwebtoken';
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest';
import { env } from '@config/env.config';
import { API_PREFIX, createTestClient } from '../helpers';
import {
  clearTestDatabase,
  connectTestDatabase,
  disconnectTestDatabase,
} from '../helpers/database.helper';

const client = createTestClient();

const validRegisterPayload = {
  email: 'shopper@example.com',
  password: 'Password123',
  firstName: 'Ada',
  lastName: 'Lovelace',
};

beforeAll(async () => {
  await connectTestDatabase();
});

afterEach(async () => {
  await clearTestDatabase();
  env.security.apiKeys.splice(0);
});

afterAll(async () => {
  await disconnectTestDatabase();
});

describe(`POST ${API_PREFIX}/auth/register`, () => {
  it('creates a customer and returns token credentials', async () => {
    const response = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);

    expect(response.status).toBe(201);
    expect(response.body.success).toBe(true);
    expect(response.body.data.user).toMatchObject({
      email: 'shopper@example.com',
      firstName: 'Ada',
      roles: ['customer'],
      status: 'active',
    });
    expect(response.body.data.user.passwordHash).toBeUndefined();
    expect(response.body.data.tokens).toMatchObject({
      tokenType: 'Bearer',
      expiresIn: '15m',
      accessToken: expect.any(String),
      refreshToken: expect.any(String),
    });
  });

  it('rejects weak passwords before creating a user', async () => {
    const response = await client.post(`${API_PREFIX}/auth/register`).send({
      ...validRegisterPayload,
      password: 'password',
    });

    expect(response.status).toBe(422);
    expect(response.body.error.code).toBe('VALIDATION_ERROR');
  });

  it('does not allow duplicate email accounts', async () => {
    await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);
    const response = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);

    expect(response.status).toBe(409);
    expect(response.body.error.message).toBe('Email is already registered');
  });
});

describe(`POST ${API_PREFIX}/auth/login`, () => {
  it('authenticates with local Passport credentials', async () => {
    await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);

    const response = await client.post(`${API_PREFIX}/auth/login`).send({
      email: validRegisterPayload.email,
      password: validRegisterPayload.password,
    });

    expect(response.status).toBe(200);
    expect(response.body.data.user.email).toBe(validRegisterPayload.email);
    expect(response.body.data.tokens.accessToken).toEqual(expect.any(String));
  });

  it('rejects bad local credentials', async () => {
    await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);

    const response = await client.post(`${API_PREFIX}/auth/login`).send({
      email: validRegisterPayload.email,
      password: 'WrongPassword123',
    });

    expect(response.status).toBe(401);
    expect(response.body.error.message).toBe('Invalid email or password');
  });

  it('gives an unknown email the same message as a bad password', async () => {
    const response = await client.post(`${API_PREFIX}/auth/login`).send({
      email: 'nobody@emmac.co.ke',
      password: 'WrongPassword123',
    });

    expect(response.status).toBe(401);
    expect(response.body.error.message).toBe('Invalid email or password');
  });
});

describe(`GET ${API_PREFIX}/auth/me`, () => {
  it('returns the signed-in user from a bearer token', async () => {
    const register = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);
    const token = register.body.data.tokens.accessToken;

    const response = await client
      .get(`${API_PREFIX}/auth/me`)
      .set('authorization', `Bearer ${token}`);

    expect(response.status).toBe(200);
    expect(response.body.data.email).toBe(validRegisterPayload.email);
  });

  it('requires a bearer token', async () => {
    const response = await client.get(`${API_PREFIX}/auth/me`);

    expect(response.status).toBe(401);
  });
});

describe(`POST ${API_PREFIX}/auth/refresh`, () => {
  it('rotates a refresh token', async () => {
    const register = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);
    const refreshToken = register.body.data.tokens.refreshToken;

    const response = await client.post(`${API_PREFIX}/auth/refresh`).send({ refreshToken });

    expect(response.status).toBe(200);
    expect(response.body.data.tokens.refreshToken).not.toBe(refreshToken);
    expect(response.body.data.tokens.accessToken).toEqual(expect.any(String));
  });

  it('rejects a refresh token after it has been rotated', async () => {
    const register = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);
    const refreshToken = register.body.data.tokens.refreshToken;

    await client.post(`${API_PREFIX}/auth/refresh`).send({ refreshToken });
    const response = await client.post(`${API_PREFIX}/auth/refresh`).send({ refreshToken });

    expect(response.status).toBe(401);
  });
});

describe(`POST ${API_PREFIX}/auth/logout`, () => {
  it('revokes the supplied refresh token', async () => {
    const register = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);
    const { accessToken, refreshToken } = register.body.data.tokens;

    const logout = await client
      .post(`${API_PREFIX}/auth/logout`)
      .set('authorization', `Bearer ${accessToken}`)
      .send({ refreshToken });

    const refresh = await client.post(`${API_PREFIX}/auth/refresh`).send({ refreshToken });

    expect(logout.status).toBe(204);
    expect(refresh.status).toBe(401);
  });

  /**
   * The common case, and the one that used to fail.
   *
   * An access token lives 15 minutes and a refresh token 30 days, so almost
   * every real sign-out happens from a tab whose access token expired long
   * ago. Requiring one meant the button answered 401 and left the session
   * alive on the server.
   */
  it('signs out with an expired access token', async () => {
    const register = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);
    const { refreshToken } = register.body.data.tokens;

    // A structurally valid token for this user that expired an hour ago.
    const expired = jwt.sign(
      { sub: register.body.data.user.id, type: 'access', roles: ['customer'] },
      env.jwt.secret,
      { expiresIn: '-1h' },
    );

    const logout = await client
      .post(`${API_PREFIX}/auth/logout`)
      .set('authorization', `Bearer ${expired}`)
      .send({ refreshToken });

    const refresh = await client.post(`${API_PREFIX}/auth/refresh`).send({ refreshToken });

    expect(logout.status).toBe(204);
    expect(refresh.status).toBe(401);
  });

  it('signs out with no access token at all', async () => {
    const register = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);
    const { refreshToken } = register.body.data.tokens;

    const logout = await client.post(`${API_PREFIX}/auth/logout`).send({ refreshToken });
    const refresh = await client.post(`${API_PREFIX}/auth/refresh`).send({ refreshToken });

    expect(logout.status).toBe(204);
    expect(refresh.status).toBe(401);
  });

  // Idempotent on purpose: reporting "no such token" would tell an attacker
  // which refresh tokens are still live.
  it('succeeds when the token was already revoked', async () => {
    const register = await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);
    const { refreshToken } = register.body.data.tokens;

    await client.post(`${API_PREFIX}/auth/logout`).send({ refreshToken });
    const second = await client.post(`${API_PREFIX}/auth/logout`).send({ refreshToken });

    expect(second.status).toBe(204);
  });

  it('revokes only the session it was given', async () => {
    await client.post(`${API_PREFIX}/auth/register`).send(validRegisterPayload);

    // The same account signed in on two devices.
    const phone = await client
      .post(`${API_PREFIX}/auth/login`)
      .send({ email: validRegisterPayload.email, password: validRegisterPayload.password });
    const laptop = await client
      .post(`${API_PREFIX}/auth/login`)
      .send({ email: validRegisterPayload.email, password: validRegisterPayload.password });

    await client
      .post(`${API_PREFIX}/auth/logout`)
      .send({ refreshToken: phone.body.data.tokens.refreshToken });

    // Signing out of one device must not sign the other out.
    const laptopStillWorks = await client
      .post(`${API_PREFIX}/auth/refresh`)
      .send({ refreshToken: laptop.body.data.tokens.refreshToken });

    expect(laptopStillWorks.status).toBe(200);
  });

  it('refuses a refresh token that belongs to nobody', async () => {
    const response = await client
      .post(`${API_PREFIX}/auth/logout`)
      .send({ refreshToken: 'x'.repeat(64) });

    // Still 204: the endpoint reveals nothing about which tokens exist.
    expect(response.status).toBe(204);
  });
});

describe('API key security gate', () => {
  it('requires x-api-key when API_KEYS is configured', async () => {
    env.security.apiKeys.push('client-key');

    const response = await client.get(`${API_PREFIX}/auth/me`);

    expect(response.status).toBe(401);
    expect(response.body.error.message).toBe('Valid API key required');
  });

  it('leaves health checks public when API_KEYS is configured', async () => {
    env.security.apiKeys.push('client-key');

    const response = await client.get(`${API_PREFIX}/health`);

    expect(response.status).toBe(200);
  });
});
