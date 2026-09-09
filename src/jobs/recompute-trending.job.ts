import { connectDatabase, disconnectDatabase } from '@database/connection';
import { productMetricsService } from '@modules/products';
import { logger } from '@utils/logger';

/**
 * Recomputes every product's trending score from the last week of activity.
 *
 * Intended for a scheduler — hourly is ample for a shelf that promises "this
 * week". Kept as a standalone entry point rather than an in-process timer so a
 * multi-instance deployment runs it once, not once per instance.
 *
 * `npm run job:trending`
 */
if (require.main === module) {
  connectDatabase()
    .then(() => productMetricsService.recomputeTrendingScores())
    .then((result) => logger.info(result, 'Trending recompute finished'))
    .then(() => disconnectDatabase())
    .then(() => process.exit(0))
    .catch((error) => {
      logger.error({ error }, 'Trending recompute failed');
      process.exit(1);
    });
}
