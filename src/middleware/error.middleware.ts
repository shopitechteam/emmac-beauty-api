import type { NextFunction, Request, Response } from 'express';
import { ZodError } from 'zod';
import mongoose from 'mongoose';
import { env } from '@config/env.config';
import { AppError, ErrorCode } from '@common/errors';
import { logger } from '@utils/logger';
import type { ApiErrorResponse } from '@/types/api.types';

interface NormalizedError {
  statusCode: number;
  code: string;
  message: string;
  details?: unknown;
  /** Expected failures are logged at warn; anything else is a bug. */
  isOperational: boolean;
}

function normalize(err: unknown): NormalizedError {
  if (err instanceof AppError) {
    return {
      statusCode: err.statusCode,
      code: err.code,
      message: err.message,
      details: err.details,
      isOperational: true,
    };
  }

  if (err instanceof ZodError) {
    return {
      statusCode: 422,
      code: ErrorCode.VALIDATION_ERROR,
      message: 'Validation failed',
      details: err.issues.map((issue) => ({
        path: issue.path.join('.'),
        message: issue.message,
      })),
      isOperational: true,
    };
  }

  if (err instanceof mongoose.Error.CastError) {
    return {
      statusCode: 400,
      code: ErrorCode.BAD_REQUEST,
      message: `Invalid value for '${err.path}'`,
      isOperational: true,
    };
  }

  // Duplicate key — the only Mongo driver error safe to describe to a client,
  // and then only as a generic conflict.
  if (typeof err === 'object' && err !== null && (err as { code?: number }).code === 11000) {
    return {
      statusCode: 409,
      code: ErrorCode.CONFLICT,
      message: 'Resource already exists',
      isOperational: true,
    };
  }

  return {
    statusCode: 500,
    code: ErrorCode.INTERNAL_SERVER_ERROR,
    message: 'Internal server error',
    isOperational: false,
  };
}

/**
 * The single place an HTTP error response is produced.
 *
 * Stack traces, driver messages and internal details never cross this boundary
 * in production: unexpected errors are logged in full and reported as a bare
 * 500 to the client.
 */
export function errorMiddleware(
  err: unknown,
  req: Request,
  res: Response,
  next: NextFunction,
): void {
  // Express requires the 4-arg signature; delegate if headers are already sent.
  if (res.headersSent) {
    next(err);
    return;
  }

  const normalized = normalize(err);
  const logContext = { err, requestId: req.id, method: req.method, url: req.originalUrl };

  if (normalized.isOperational) {
    logger.warn(logContext, normalized.message);
  } else {
    logger.error(logContext, 'Unhandled error');
  }

  // Outside production the real message is more useful than a stub; in
  // production an unexpected error is described only in the most generic terms.
  const message =
    normalized.isOperational || env.isProduction
      ? normalized.message
      : err instanceof Error
        ? err.message
        : normalized.message;

  const body: ApiErrorResponse = {
    success: false,
    error: {
      code: normalized.code,
      message,
      ...(normalized.details === undefined ? {} : { details: normalized.details }),
    },
  };

  res.status(normalized.statusCode).json(body);
}
