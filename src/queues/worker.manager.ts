import { createLogger } from '@utils/logger';
import type { BaseWorker } from './base.worker';

const log = createLogger('worker-manager');

/** Factory for one worker. Business workers register their factory here. */
export type WorkerFactory = () => BaseWorker<never, never>;

/**
 * Starts and stops every worker running in this process.
 *
 * The registry is empty until business queues exist — `apps/workers` boots
 * cleanly with nothing registered, which is exactly what the foundation needs
 * to prove.
 */
const workerFactories: WorkerFactory[] = [];

class WorkerManager {
  private workers: BaseWorker<never, never>[] = [];

  start(): void {
    this.workers = workerFactories.map((factory) => factory());
    log.info(
      { count: this.workers.length, queues: this.workers.map((w) => w.queueName) },
      'Workers started',
    );
  }

  /** Closes workers before queues, so in-flight jobs can finish and ack. */
  async closeAll(): Promise<void> {
    await Promise.all(this.workers.map((worker) => worker.close()));
    this.workers = [];
    log.info('All workers closed');
  }
}

export const workerManager = new WorkerManager();
