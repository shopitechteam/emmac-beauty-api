import { Worker, type Job, type WorkerOptions } from 'bullmq';
import { getBullConnectionOptions } from '@config/redis.config';
import { createLogger } from '@utils/logger';
import type { QueueName } from '@constants/queues';

/**
 * Base for every BullMQ worker.
 *
 * Subclasses declare the queue they consume and implement `process()`.
 * Lifecycle logging and shutdown are handled here so individual workers stay
 * focused on the job itself.
 */
export abstract class BaseWorker<TData = unknown, TResult = void> {
  protected readonly worker: Worker<TData, TResult>;
  protected readonly log;

  protected constructor(
    public readonly queueName: QueueName,
    options: Partial<WorkerOptions> = {},
  ) {
    this.log = createLogger(`worker:${queueName}`);

    this.worker = new Worker<TData, TResult>(
      queueName,
      async (job) => this.process(job),
      {
        connection: getBullConnectionOptions(),
        concurrency: 5,
        ...options,
      },
    );

    this.worker.on('completed', (job) => this.log.debug({ jobId: job.id }, 'Job completed'));
    this.worker.on('failed', (job, err) =>
      this.log.error({ jobId: job?.id, err }, 'Job failed'),
    );
    this.worker.on('error', (err) => this.log.error({ err }, 'Worker error'));
  }

  abstract process(job: Job<TData, TResult>): Promise<TResult>;

  /**
   * Stops accepting new jobs and waits for in-flight ones to finish, so a
   * deploy never kills a job midway.
   */
  async close(): Promise<void> {
    await this.worker.close();
    this.log.info('Worker closed');
  }
}
