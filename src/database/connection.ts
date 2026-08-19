import mongoose, { type Connection } from 'mongoose';
import { env } from '@config/env.config';
import { createLogger } from '@utils/logger';

const log = createLogger('database');

const SLOW_QUERY_MS = 100;

let connecting: Promise<Connection> | null = null;

/**
 * Opens the single shared Mongoose connection.
 *
 * Mongoose pools internally, so the whole process — API or worker — reuses one
 * connection. Calling this twice returns the same in-flight promise rather than
 * dialing MongoDB again.
 */
export async function connectDatabase(): Promise<Connection> {
  if (mongoose.connection.readyState === 1) return mongoose.connection;
  if (connecting) return connecting;

  mongoose.connection.on('connected', () => log.info('MongoDB connected'));
  mongoose.connection.on('disconnected', () => log.warn('MongoDB disconnected'));
  mongoose.connection.on('error', (err) => log.error({ err }, 'MongoDB error'));

  if (env.mongodb.debug) {
    mongoose.set('debug', (collection: string, method: string, ...args: unknown[]) => {
      log.debug({ collection, method, args }, 'MongoDB query');
    });
  }

  connecting = mongoose
    .connect(env.mongodb.uri, {
      dbName: env.mongodb.dbName,
      // Index builds are convenient in development but a foot-gun in production.
      autoIndex: !env.isProduction,
      serverSelectionTimeoutMS: 10_000,
      maxPoolSize: 20,
      minPoolSize: 2,
    })
    .then(() => {
      monitorSlowCommands();
      log.info({ dbName: env.mongodb.dbName }, 'MongoDB connection established');
      return mongoose.connection;
    })
    .catch((err: unknown) => {
      connecting = null;
      throw err;
    });

  return connecting;
}

/** The live connection. Throws if called before `connectDatabase()`. */
export function getDatabase(): Connection {
  if (mongoose.connection.readyState !== 1) {
    throw new Error('Database not connected — call connectDatabase() during bootstrap');
  }
  return mongoose.connection;
}

export function isDatabaseConnected(): boolean {
  return mongoose.connection.readyState === 1;
}

/** Closes the connection, letting in-flight operations settle first. */
export async function disconnectDatabase(): Promise<void> {
  connecting = null;
  if (mongoose.connection.readyState === 0) return;
  await mongoose.disconnect();
  log.info('MongoDB disconnected gracefully');
}

/**
 * Times every command and warns on slow ones. Cheap enough to leave on: it is
 * two map operations per command and no extra round trips.
 */
function monitorSlowCommands(): void {
  const started = new Map<number, number>();

  mongoose.connection.on('commandStarted' as never, (event: { requestId: number }) => {
    started.set(event.requestId, Date.now());
  });

  const finish = (event: { requestId: number; commandName: string }) => {
    const startedAt = started.get(event.requestId);
    if (startedAt === undefined) return;
    started.delete(event.requestId);
    const durationMs = Date.now() - startedAt;
    if (durationMs >= SLOW_QUERY_MS) {
      log.warn({ command: event.commandName, durationMs }, 'Slow MongoDB operation');
    }
  };

  mongoose.connection.on('commandSucceeded' as never, finish);
  mongoose.connection.on('commandFailed' as never, finish);
}
