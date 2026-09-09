import { Schema, model, models, type Model, type Types } from 'mongoose';

/**
 * One row per product per day of activity.
 *
 * This exists because a lifetime counter cannot answer "trending this week".
 * Summing a single `viewCount` gives the same ranking forever: whatever sold
 * best since launch stays on the shelf, and a product that took off yesterday
 * can never break in. Bucketing by day makes any window — a week, a month,
 * last quarter — a range scan, and keeps the history for later analysis.
 *
 * Rows are written with `$inc` upserts, so a concurrent order and page view on
 * the same product on the same day cannot lose each other.
 */
export interface ProductDailyStat {
  product: Types.ObjectId;
  /** Midnight UTC for the day being counted. One row per product per day. */
  date: Date;
  views: number;
  unitsSold: number;
  /** Distinct orders containing this product that day. */
  orders: number;
  addToCarts: number;
  /** Whole shillings booked that day. */
  revenue: number;
}

const productDailyStatSchema = new Schema<ProductDailyStat>(
  {
    product: { type: Schema.Types.ObjectId, ref: 'Product', required: true },
    date: { type: Date, required: true },
    views: { type: Number, default: 0, min: 0 },
    unitsSold: { type: Number, default: 0, min: 0 },
    orders: { type: Number, default: 0, min: 0 },
    addToCarts: { type: Number, default: 0, min: 0 },
    revenue: { type: Number, default: 0, min: 0 },
  },
  // No timestamps: the row *is* a timestamp, and `createdAt` on an upserted
  // counter only invites confusion with the day it describes.
  { timestamps: false, versionKey: false },
);

// The upsert target, and what makes a product-day unique.
productDailyStatSchema.index({ product: 1, date: 1 }, { unique: true });
// The window scan behind every trending and bestseller recomputation.
productDailyStatSchema.index({ date: -1 });

/**
 * Rows expire after ~13 months, which keeps year-on-year comparisons possible
 * while stopping the collection growing without bound. The lifetime totals on
 * the product survive expiry, so nothing a shopper sees depends on this.
 */
productDailyStatSchema.index({ date: 1 }, { expireAfterSeconds: 400 * 24 * 60 * 60 });

export const ProductDailyStatModel =
  (models.ProductDailyStat as Model<ProductDailyStat> | undefined) ??
  model<ProductDailyStat>('ProductDailyStat', productDailyStatSchema);

/** Normalizes a moment to the UTC day it belongs to. */
export function statDay(at: Date = new Date()): Date {
  return new Date(Date.UTC(at.getUTCFullYear(), at.getUTCMonth(), at.getUTCDate()));
}
