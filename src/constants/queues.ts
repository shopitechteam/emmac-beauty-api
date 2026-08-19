/**
 * Queue names are declared centrally so producers and workers can never drift
 * apart on a string literal.
 *
 * Business queues (email, notifications, orders, inventory, media) are added
 * here as the matching modules are implemented.
 */
export const QUEUE_NAMES = {
  /** Infrastructure smoke queue — proves the worker process is alive. */
  SYSTEM: 'system',
} as const;

export type QueueName = (typeof QUEUE_NAMES)[keyof typeof QUEUE_NAMES];

export const ALL_QUEUE_NAMES: QueueName[] = Object.values(QUEUE_NAMES);
