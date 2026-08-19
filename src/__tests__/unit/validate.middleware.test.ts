import type { NextFunction, Request, Response } from 'express';
import { describe, expect, it, vi } from 'vitest';
import { z } from 'zod';
import { validate, parseOrThrow } from '@middleware/validate.middleware';
import { ValidationError } from '@common/errors';

function fakeRequest(overrides: Partial<Request> = {}): Request {
  return { body: {}, params: {}, query: {}, ...overrides } as Request;
}

const noopResponse = {} as Response;

describe('validate middleware', () => {
  it('passes a valid body through', () => {
    const next = vi.fn() as unknown as NextFunction;
    const req = fakeRequest({ body: { email: 'shopper@emmac.com' } });

    validate({ body: z.object({ email: z.string().email() }) })(req, noopResponse, next);

    expect(next).toHaveBeenCalledWith();
  });

  it('replaces the body with the parsed value so controllers get coerced data', () => {
    const next = vi.fn() as unknown as NextFunction;
    const req = fakeRequest({ body: { quantity: '3' } });

    validate({ body: z.object({ quantity: z.coerce.number() }) })(req, noopResponse, next);

    expect(req.body).toEqual({ quantity: 3 });
  });

  it('strips unknown keys instead of trusting client input', () => {
    const next = vi.fn() as unknown as NextFunction;
    const req = fakeRequest({ body: { name: 'Serum', isAdmin: true } });

    validate({ body: z.object({ name: z.string() }) })(req, noopResponse, next);

    expect(req.body).toEqual({ name: 'Serum' });
  });

  it('forwards a ValidationError listing every offending field', () => {
    const next = vi.fn() as unknown as NextFunction;
    const req = fakeRequest({ body: { email: 'nope', age: 'old' } });

    validate({
      body: z.object({ email: z.string().email(), age: z.number() }),
    })(req, noopResponse, next);

    const error = vi.mocked(next).mock.calls[0]?.[0] as unknown as ValidationError;
    expect(error).toBeInstanceOf(ValidationError);
    expect(error.statusCode).toBe(422);
    expect(error.details).toEqual([
      { path: 'email', message: expect.any(String) },
      { path: 'age', message: expect.any(String) },
    ]);
  });

  it('validates query parameters, which arrive as strings', () => {
    const next = vi.fn() as unknown as NextFunction;
    const req = fakeRequest({ query: { page: '2' } as unknown as Request['query'] });

    validate({ query: z.object({ page: z.coerce.number().int().positive() }) })(
      req,
      noopResponse,
      next,
    );

    expect(next).toHaveBeenCalledWith();
    expect(req.query).toEqual({ page: 2 });
  });

  it('validates route parameters', () => {
    const next = vi.fn() as unknown as NextFunction;
    const req = fakeRequest({ params: { id: 'abc' } });

    validate({ params: z.object({ id: z.string().uuid() }) })(req, noopResponse, next);

    expect(vi.mocked(next).mock.calls[0]?.[0]).toBeInstanceOf(ValidationError);
  });
});

describe('parseOrThrow', () => {
  it('returns the parsed value', () => {
    expect(parseOrThrow(z.object({ id: z.string() }), { id: 'sku-1' })).toEqual({ id: 'sku-1' });
  });

  it('throws a ValidationError outside the request pipeline', () => {
    expect(() => parseOrThrow(z.object({ id: z.string() }), {})).toThrow(ValidationError);
  });
});
