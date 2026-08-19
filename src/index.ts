import type { Server } from 'node:http';
import { createApp } from './app';
import { env } from '@config/env.config';
import { connectDatabase, disconnectDatabase } from '@database/connection';
import { redisService } from '@services/redis.service';
import { queueManager, workerManager } from '@queues/index';
import { logger } from '@utils/logger';

const SHUTDOWN_TIMEOUT_MS = 15_000;

/**
 * API entry point: connect infrastructure, start listening, shut down cleanly.
 */
async function bootstrap(): Promise<void> {
  await connectDatabase();
  await redisService.connect();

  queueManager.initialize();

  // In-process workers are a development convenience; production runs
  // `yarn worker` as its own process (see src/worker.ts).
  if (env.workers.enabledInApi) {
    workerManager.start();
    logger.info('Background workers started inside the API process');
  }

  const app = createApp();

  const server: Server = app.listen(env.port, env.host, () => {
    logger.info(
      { port: env.port, host: env.host, env: env.nodeEnv },
      `Emmac API listening on http://${env.host}:${env.port}${env.apiPrefix}`,
    );
  });

  registerShutdownHandlers(server);
}

/**
 * Graceful shutdown: stop accepting connections, let in-flight requests and
 * jobs finish, then close infrastructure. A hard timeout guarantees the
 * process eventually exits even if something hangs.
 */
function registerShutdownHandlers(server: Server): void {
  let shuttingDown = false;

  const shutdown = async (signal: string): Promise<void> => {
    if (shuttingDown) return;
    shuttingDown = true;
    logger.info({ signal }, 'Shutting down Emmac API');

    const forceExit = setTimeout(() => {
      logger.error('Graceful shutdown timed out — forcing exit');
      process.exit(1);
    }, SHUTDOWN_TIMEOUT_MS);
    forceExit.unref();

    try {
      await new Promise<void>((resolve, reject) => {
        server.close((err) => (err ? reject(err) : resolve()));
      });

      // Workers before queues: in-flight jobs must be able to ack.
      await workerManager.closeAll();
      await queueManager.closeAll();
      await redisService.disconnect();
      await disconnectDatabase();

      clearTimeout(forceExit);
      logger.info('Shutdown complete');
      process.exit(0);
    } catch (err) {
      logger.error({ err }, 'Error during shutdown');
      process.exit(1);
    }
  };

  process.on('SIGTERM', () => void shutdown('SIGTERM'));
  process.on('SIGINT', () => void shutdown('SIGINT'));

  process.on('unhandledRejection', (reason) => {
    logger.error({ err: reason }, 'Unhandled promise rejection');
    void shutdown('unhandledRejection');
  });
  process.on('uncaughtException', (err) => {
    // Process state is unknown after this point — exit rather than continue.
    logger.fatal({ err }, 'Uncaught exception');
    process.exit(1);
  });
}

bootstrap().catch((err) => {
  logger.fatal({ err }, 'API bootstrap failed');
  process.exit(1);
});
