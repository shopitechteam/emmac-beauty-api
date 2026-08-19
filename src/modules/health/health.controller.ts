import type { Request, Response } from 'express';
import { sendSuccess } from '@utils/api-response';
import { healthService } from './health.service';

/**
 * HTTP concerns only — no business logic. The controller reads the request,
 * calls the service and chooses a status code.
 */
export class HealthController {
  getHealth = (_req: Request, res: Response): Response => {
    return sendSuccess(res, healthService.getHealth());
  };

  getReadiness = (_req: Request, res: Response): Response => {
    const readiness = healthService.getReadiness();
    // 503 lets an orchestrator pull this instance out of rotation.
    return sendSuccess(res, readiness, readiness.status === 'unavailable' ? 503 : 200);
  };
}

export const healthController = new HealthController();
