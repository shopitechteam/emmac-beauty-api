import { connectDatabase, disconnectDatabase } from '@database/connection';
import { redisService } from '@services/redis.service';
import { queueManager, workerManager } from '@queues/index';
import { env } from '@config/env.config';
import { logger } from '@utils/logger';

const SHUTDOWN_TIMEOUT_MS = 30_000;

/**
 * Background worker entry point.
 *
 * A separate process from the API, sharing the same codebase, configuration
 * and infrastructure. Jobs are registered in `src/queues/worker.manager.ts`.
 */
async function bootstrapWorker(): Promise<void> {
  logger.info({ env: env.nodeEnv, redisHost: env.redis.host }, 'Starting Emmac workers');

  // Jobs read and write domain data, so MongoDB is connected here too.
  await connectDatabase();

  // Unlike the API, a worker without Redis has nothing to do — fail loudly.
  await redisService.connect();

  queueManager.initialize();
  workerManager.start();

  logger.info('Emmac workers ready');

  registerShutdownHandlers();
}

function registerShutdownHandlers(): void {
  let shuttingDown = false;

  const shutdown = async (signal: string): Promise<void> => {
    if (shuttingDown) return;
    shuttingDown = true;
    logger.info({ signal }, 'Shutting down Emmac workers');

    // Jobs can be long-running, so workers get a more generous window than the
    // API before the process is forced down.
    const forceExit = setTimeout(() => {
      logger.error('Worker shutdown timed out — forcing exit');
      process.exit(1);
    }, SHUTDOWN_TIMEOUT_MS);
    forceExit.unref();

    try {
      await workerManager.closeAll();
      await queueManager.closeAll();
      await redisService.disconnect();
      await disconnectDatabase();

      clearTimeout(forceExit);
      logger.info('Worker shutdown complete');
      process.exit(0);
    } catch (err) {
      logger.error({ err }, 'Error during worker shutdown');
      process.exit(1);
    }
  };

  process.on('SIGTERM', () => void shutdown('SIGTERM'));
  process.on('SIGINT', () => void shutdown('SIGINT'));

  process.on('unhandledRejection', (reason) => {
    logger.error({ err: reason }, 'Unhandled promise rejection in worker process');
    void shutdown('unhandledRejection');
  });
  process.on('uncaughtException', (err) => {
    logger.fatal({ err }, 'Uncaught exception in worker process');
    process.exit(1);
  });
}

bootstrapWorker().catch((err) => {
  logger.fatal({ err }, 'Worker bootstrap failed');
  process.exit(1);
});
