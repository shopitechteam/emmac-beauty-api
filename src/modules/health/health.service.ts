import { isDatabaseConnected } from '@database/connection';
import { redisService } from '@services/redis.service';
import { env } from '@config/env.config';
import type { HealthStatus, ReadinessStatus } from './health.types';

/**
 * Liveness and readiness checks.
 *
 * No repository is involved: health inspects infrastructure state that is
 * already in memory, so the endpoint stays cheap enough for load balancers to
 * poll frequently.
 */
export class HealthService {
  /** Liveness — the process is up and serving. */
  getHealth(): HealthStatus {
    return { status: 'ok' };
  }

  /** Readiness — the process can serve real traffic right now. */
  getReadiness(): ReadinessStatus {
    const mongodb = isDatabaseConnected() ? 'ok' : 'unavailable';
    const redis = redisService.isAvailable ? 'ok' : 'unavailable';

    return {
      // MongoDB is required to serve traffic; Redis degrades rather than fails,
      // because caching and rate limiting fail open.
      status: mongodb === 'ok' ? (redis === 'ok' ? 'ok' : 'degraded') : 'unavailable',
      uptimeSeconds: Math.floor(process.uptime()),
      version: env.apiVersion,
      services: { mongodb, redis },
      timestamp: new Date().toISOString(),
    };
  }
}

export const healthService = new HealthService();
