import { describe, expect, it, vi, beforeEach } from 'vitest';
import { healthService } from '@modules/health/health.service';
import * as database from '@database/connection';
import { redisService } from '@services/redis.service';

/**
 * Service-level unit test: infrastructure state is stubbed so each readiness
 * combination can be asserted without a real MongoDB or Redis.
 */
describe('HealthService', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
  });

  it('reports liveness independently of any dependency', () => {
    expect(healthService.getHealth()).toEqual({ status: 'ok' });
  });

  it('is ready when MongoDB and Redis are both connected', () => {
    vi.spyOn(database, 'isDatabaseConnected').mockReturnValue(true);
    vi.spyOn(redisService, 'isAvailable', 'get').mockReturnValue(true);

    expect(healthService.getReadiness()).toMatchObject({
      status: 'ok',
      services: { mongodb: 'ok', redis: 'ok' },
    });
  });

  it('degrades — but keeps serving — when only Redis is down', () => {
    vi.spyOn(database, 'isDatabaseConnected').mockReturnValue(true);
    vi.spyOn(redisService, 'isAvailable', 'get').mockReturnValue(false);

    expect(healthService.getReadiness()).toMatchObject({
      status: 'degraded',
      services: { mongodb: 'ok', redis: 'unavailable' },
    });
  });

  it('is unavailable without MongoDB, which no request can be served without', () => {
    vi.spyOn(database, 'isDatabaseConnected').mockReturnValue(false);
    vi.spyOn(redisService, 'isAvailable', 'get').mockReturnValue(true);

    expect(healthService.getReadiness().status).toBe('unavailable');
  });
});
