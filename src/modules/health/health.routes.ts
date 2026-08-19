import { Router } from 'express';
import { healthController } from './health.controller';

const router = Router();

/** GET /api/v1/health — liveness probe. */
router.get('/', healthController.getHealth);

/** GET /api/v1/health/ready — readiness probe including infrastructure state. */
router.get('/ready', healthController.getReadiness);

export const healthRoutes = router;
