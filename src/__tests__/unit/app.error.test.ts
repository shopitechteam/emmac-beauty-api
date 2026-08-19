import { describe, expect, it } from 'vitest';
import {
  AppError,
  ConflictError,
  ErrorCode,
  ForbiddenError,
  NotFoundError,
  TooManyRequestsError,
  UnauthorizedError,
  ValidationError,
} from '@common/errors';

describe('AppError', () => {
  it('maps each error code to its HTTP status', () => {
    const cases: [AppError, number, ErrorCode][] = [
      [new ValidationError(), 422, ErrorCode.VALIDATION_ERROR],
      [new UnauthorizedError(), 401, ErrorCode.UNAUTHORIZED],
      [new ForbiddenError(), 403, ErrorCode.FORBIDDEN],
      [new NotFoundError('Product'), 404, ErrorCode.NOT_FOUND],
      [new ConflictError(), 409, ErrorCode.CONFLICT],
      [new TooManyRequestsError(), 429, ErrorCode.TOO_MANY_REQUESTS],
    ];

    for (const [error, statusCode, code] of cases) {
      expect(error.statusCode).toBe(statusCode);
      expect(error.code).toBe(code);
    }
  });

  it('marks deliberate errors as operational so they are safe to describe', () => {
    expect(new NotFoundError('Order').isOperational).toBe(true);
  });

  it('names the error after its subclass, which is what logs report', () => {
    expect(new NotFoundError('Order').name).toBe('NotFoundError');
  });

  it('builds a readable message for a missing resource', () => {
    expect(new NotFoundError('Product').message).toBe('Product not found');
  });

  it('carries structured details for the client', () => {
    const error = new ValidationError('Validation failed', [{ path: 'email', message: 'Invalid' }]);
    expect(error.details).toEqual([{ path: 'email', message: 'Invalid' }]);
  });

  it('is catchable as an Error and as an AppError', () => {
    const error = new ConflictError();
    expect(error).toBeInstanceOf(Error);
    expect(error).toBeInstanceOf(AppError);
  });
});
