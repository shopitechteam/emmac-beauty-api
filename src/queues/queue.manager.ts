import { Queue, QueueEvents, type QueueOptions } from 'bullmq';
import { getBullConnectionOptions } from '@config/redis.config';
import { createLogger } from '@utils/logger';
import type { QueueName } from '@constants/queues';

const log = createLogger('queue-manager');

const defaultQueueOptions: QueueOptions = {
  connection: getBullConnectionOptions(),
  defaultJobOptions: {
    attempts: 3,
    backoff: { type: 'exponential', delay: 1_000 },
    removeOnComplete: { count: 100 },
    removeOnFail: { count: 500 },
  },
};

/**
 * Owns every BullMQ `Queue` and `QueueEvents` instance in the process.
 *
 * Queues are created lazily on first use and cached, so producers can ask for
 * a queue anywhere without worrying about duplicate connections.
 */
class QueueManager {
  private readonly queues = new Map<QueueName, Queue>();
  private readonly events = new Map<QueueName, QueueEvents>();
  private available = false;

  /** Called once Redis is known to be reachable. */
  initialize(): void {
    this.available = true;
    log.info('Queue manager initialized');
  }

  get isAvailable(): boolean {
    return this.available;
  }

  getQueue(name: QueueName): Queue | null {
    if (!this.available) return null;

    const existing = this.queues.get(name);
    if (existing) return existing;

    const queue = new Queue(name, defaultQueueOptions);
    queue.on('error', (err: NodeJS.ErrnoException) => {
      if (err.code === 'ECONNRESET' || err.code === 'ECONNREFUSED' || err.code === 'ETIMEDOUT') {
        log.warn({ queue: name, code: err.code }, 'Queue temporarily unavailable');
        return;
      }
      log.error({ queue: name, err }, 'Queue error');
    });

    this.queues.set(name, queue);
    log.debug({ queue: name }, 'Queue registered');
    return queue;
  }

  /**
   * Event stream for a queue — completions, failures and progress.
   * Each `QueueEvents` holds its own blocking connection, so one is created
   * only for queues that are actually observed.
   */
  getQueueEvents(name: QueueName): QueueEvents | null {
    if (!this.available) return null;

    const existing = this.events.get(name);
    if (existing) return existing;

    const events = new QueueEvents(name, { connection: getBullConnectionOptions() });
    events.on('failed', ({ jobId, failedReason }) =>
      log.warn({ queue: name, jobId, failedReason }, 'Job failed'),
    );
    events.on('error', (err) => log.error({ queue: name, err }, 'Queue events error'));

    this.events.set(name, events);
    return events;
  }

  async closeAll(): Promise<void> {
    await Promise.all([
      ...[...this.queues.values()].map((queue) => queue.close()),
      ...[...this.events.values()].map((events) => events.close()),
    ]);
    this.queues.clear();
    this.events.clear();
    this.available = false;
    log.info('All queues closed');
  }
}

export const queueManager = new QueueManager();
