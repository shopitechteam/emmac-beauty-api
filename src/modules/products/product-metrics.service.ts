import { logger } from '@utils/logger';
import { ProductModel } from './product.model';
import { ProductDailyStatModel, statDay } from './product-daily-stat.model';

/**
 * Demand tracking: what sold, what was viewed, and what is moving right now.
 *
 * Every event is written twice — once as an `$inc` on the product's lifetime
 * counters, and once into that product's row for the day. The first makes
 * "bestsellers of all time" a single indexed sort; the second is what makes
 * any *window* answerable at all.
 */

/** How far back "trending" looks. A week matches the shelf's own promise. */
export const TRENDING_WINDOW_DAYS = 7;

/**
 * What each signal is worth in the trending score.
 *
 * A purchase is the strongest statement of demand, an add-to-cart is
 * intent, and a view is curiosity. Weighting them apart stops a product that
 * merely gets clicked from outranking one that actually sells.
 */
const SIGNAL_WEIGHTS = { unitsSold: 10, addToCarts: 3, views: 1 } as const;

/**
 * Recency multiplier applied per day of age within the window.
 *
 * Without decay, a spike six days ago counts the same as one this morning and
 * the shelf lags a week behind reality. 0.85 halves a signal's weight roughly
 * every four days, which keeps the shelf visibly fresh.
 */
const DAILY_DECAY = 0.85;

interface SoldLine {
  productId: string;
  quantity: number;
  lineTotal: number;
}

export class ProductMetricsService {
  /**
   * Records a page view.
   *
   * Deliberately fire-and-forget at the call site: a metrics write must never
   * fail a product page, and a lost view is worth far less than an error page.
   */
  async recordView(productId: string, at: Date = new Date()): Promise<void> {
    try {
      await Promise.all([
        ProductModel.updateOne({ _id: productId }, { $inc: { 'stats.viewCount': 1 } }).exec(),
        ProductDailyStatModel.updateOne(
          { product: productId, date: statDay(at) },
          { $inc: { views: 1 } },
          { upsert: true },
        ).exec(),
      ]);
    } catch (error) {
      logger.warn({ err: error, productId }, 'Failed to record product view');
    }
  }

  async recordAddToCart(productId: string, quantity = 1, at: Date = new Date()): Promise<void> {
    try {
      await ProductDailyStatModel.updateOne(
        { product: productId, date: statDay(at) },
        { $inc: { addToCarts: quantity } },
        { upsert: true },
      ).exec();
    } catch (error) {
      logger.warn({ err: error, productId }, 'Failed to record add to cart');
    }
  }

  /**
   * Records a completed sale, one call per order.
   *
   * Called when an order is placed rather than when it is delivered: the
   * demand signal is the purchase decision, and waiting days for fulfilment
   * would make "trending this week" describe last week. Cancellations are
   * reversed by {@link reverseSale}.
   */
  async recordSale(lines: SoldLine[], at: Date = new Date()): Promise<void> {
    const day = statDay(at);

    await Promise.all(
      lines.map(async (line) => {
        try {
          await Promise.all([
            ProductModel.updateOne(
              { _id: line.productId },
              {
                $inc: {
                  'stats.unitsSold': line.quantity,
                  'stats.orderCount': 1,
                  'stats.revenue': line.lineTotal,
                },
                $set: { 'stats.lastOrderedAt': at },
              },
            ).exec(),
            ProductDailyStatModel.updateOne(
              { product: line.productId, date: day },
              {
                $inc: { unitsSold: line.quantity, orders: 1, revenue: line.lineTotal },
              },
              { upsert: true },
            ).exec(),
          ]);
        } catch (error) {
          logger.warn({ err: error, productId: line.productId }, 'Failed to record sale');
        }
      }),
    );
  }

  /**
   * Undoes a recorded sale when an order is cancelled or its payment fails.
   *
   * Counters are floored at zero on read rather than trusted blindly: a sale
   * recorded before an expiry and reversed after it would otherwise drive a
   * daily row negative.
   */
  async reverseSale(lines: SoldLine[], at: Date = new Date()): Promise<void> {
    const day = statDay(at);

    await Promise.all(
      lines.map(async (line) => {
        try {
          await Promise.all([
            ProductModel.updateOne(
              { _id: line.productId },
              {
                $inc: {
                  'stats.unitsSold': -line.quantity,
                  'stats.orderCount': -1,
                  'stats.revenue': -line.lineTotal,
                },
              },
            ).exec(),
            ProductDailyStatModel.updateOne(
              { product: line.productId, date: day },
              { $inc: { unitsSold: -line.quantity, orders: -1, revenue: -line.lineTotal } },
            ).exec(),
          ]);
        } catch (error) {
          logger.warn({ err: error, productId: line.productId }, 'Failed to reverse sale');
        }
      }),
    );

    // A reversal can drive a counter below zero when the sale predates it;
    // clamping keeps "sold -2" out of the storefront.
    await ProductModel.updateMany(
      { 'stats.unitsSold': { $lt: 0 } },
      { $set: { 'stats.unitsSold': 0 } },
    ).exec();
    await ProductModel.updateMany(
      { 'stats.orderCount': { $lt: 0 } },
      { $set: { 'stats.orderCount': 0 } },
    ).exec();
  }

  /**
   * Recomputes every product's trending score from the last week of rows.
   *
   * One aggregation over a bounded, indexed date range, then one bulk write —
   * rather than a score recalculated on every read, which would make the home
   * page pay for a week of history on each render. Intended to run on a
   * schedule; hourly is ample for a shelf that promises "this week".
   */
  async recomputeTrendingScores(
    { windowDays = TRENDING_WINDOW_DAYS }: { windowDays?: number } = {},
  ): Promise<{ scored: number }> {
    const today = statDay();
    const since = new Date(today.getTime() - (windowDays - 1) * 24 * 60 * 60 * 1000);

    const rows = await ProductDailyStatModel.aggregate<{
      _id: unknown;
      score: number;
    }>([
      { $match: { date: { $gte: since } } },
      {
        $addFields: {
          // Whole days between this row and today, oldest weighted least.
          ageDays: {
            $floor: {
              $divide: [{ $subtract: [today, '$date'] }, 1000 * 60 * 60 * 24],
            },
          },
        },
      },
      {
        $addFields: {
          weighted: {
            $multiply: [
              {
                $add: [
                  { $multiply: ['$unitsSold', SIGNAL_WEIGHTS.unitsSold] },
                  { $multiply: ['$addToCarts', SIGNAL_WEIGHTS.addToCarts] },
                  { $multiply: ['$views', SIGNAL_WEIGHTS.views] },
                ],
              },
              { $pow: [DAILY_DECAY, '$ageDays'] },
            ],
          },
        },
      },
      { $group: { _id: '$product', score: { $sum: '$weighted' } } },
    ]).exec();

    const scoredAt = new Date();
    const scored = new Set(rows.map((row) => String(row._id)));

    const operations = rows.map((row) => ({
      updateOne: {
        filter: { _id: row._id },
        update: {
          $set: {
            'stats.trendingScore': Math.round(row.score * 100) / 100,
            'stats.trendingScoreAt': scoredAt,
          },
        },
      },
    }));

    if (operations.length > 0) {
      await ProductModel.bulkWrite(operations, { ordered: false });
    }

    // Anything with no activity in the window falls off the shelf. Without
    // this, a product that trended last month keeps a stale score forever.
    await ProductModel.updateMany(
      {
        'stats.trendingScore': { $gt: 0 },
        ...(scored.size > 0 ? { _id: { $nin: [...scored] } } : {}),
      },
      { $set: { 'stats.trendingScore': 0, 'stats.trendingScoreAt': scoredAt } },
    ).exec();

    logger.info({ scored: operations.length, windowDays }, 'Trending scores recomputed');
    return { scored: operations.length };
  }

  /** Units sold per product within a window — the honest bestsellers query. */
  async bestSellersWithin(
    windowDays: number,
    limit = 20,
  ): Promise<Array<{ productId: string; unitsSold: number }>> {
    const since = new Date(statDay().getTime() - (windowDays - 1) * 24 * 60 * 60 * 1000);

    const rows = await ProductDailyStatModel.aggregate<{ _id: unknown; unitsSold: number }>([
      { $match: { date: { $gte: since } } },
      { $group: { _id: '$product', unitsSold: { $sum: '$unitsSold' } } },
      { $match: { unitsSold: { $gt: 0 } } },
      { $sort: { unitsSold: -1 } },
      { $limit: limit },
    ]).exec();

    return rows.map((row) => ({ productId: String(row._id), unitsSold: row.unitsSold }));
  }
}

export const productMetricsService = new ProductMetricsService();
