import type { NextFunction, Request, Response } from 'express';
import { describe, expect, it, vi } from 'vitest';
import { requireRoles } from '@auth/auth.middleware';
import { ForbiddenError, UnauthorizedError } from '@common/errors';

function fakeRequest(user?: Express.User): Request {
  return { user } as Request;
}

const noopResponse = {} as Response;

/**
 * The role gate ships before the auth module, so its failure modes are locked
 * down now: no user is a 401, the wrong role is a 403.
 */
describe('requireRoles', () => {
  it('rejects an unauthenticated request', () => {
    const next = vi.fn() as unknown as NextFunction;

    requireRoles('admin')(fakeRequest(), noopResponse, next);

    expect(vi.mocked(next).mock.calls[0]?.[0]).toBeInstanceOf(UnauthorizedError);
  });

  it('rejects a user without the required role', () => {
    const next = vi.fn() as unknown as NextFunction;

    requireRoles('admin')(fakeRequest({ id: '1', roles: ['customer'] }), noopResponse, next);

    expect(vi.mocked(next).mock.calls[0]?.[0]).toBeInstanceOf(ForbiddenError);
  });

  it('rejects a user carrying no roles at all', () => {
    const next = vi.fn() as unknown as NextFunction;

    requireRoles('admin')(fakeRequest({ id: '1' }), noopResponse, next);

    expect(vi.mocked(next).mock.calls[0]?.[0]).toBeInstanceOf(ForbiddenError);
  });

  it('allows a user holding any one of the accepted roles', () => {
    const next = vi.fn() as unknown as NextFunction;

    requireRoles('admin', 'staff')(
      fakeRequest({ id: '1', roles: ['staff'] }),
      noopResponse,
      next,
    );

    expect(next).toHaveBeenCalledWith();
  });
});
