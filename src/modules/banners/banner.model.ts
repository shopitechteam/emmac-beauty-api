import { Schema, model, models, type Model } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

/**
 * Where a banner appears. One collection rather than one per slot: they carry
 * the same fields and the same lifecycle, and splitting them would mean two
 * admin screens to say the same thing twice.
 */
export type BannerPlacement = 'hero' | 'promo';

export interface Banner extends Timestamps {
  placement: BannerPlacement;
  /** Small line above the headline — "Sale ends Sunday". */
  eyebrow?: string;
  title: string;
  subtitle?: string;
  imageKey?: string;
  imageAlt?: string;
  ctaLabel?: string;
  ctaHref?: string;
  secondaryCtaLabel?: string;
  secondaryCtaHref?: string;
  /**
   * Campaign window. Null on either side means open-ended, and the storefront
   * query filters on it — so a Ramadan banner appears and retires on its own
   * rather than needing someone to remember at midnight.
   */
  startsAt?: Date | null;
  endsAt?: Date | null;
  isActive: boolean;
  /** Carousel order. Lower shows first. */
  position: number;
}

const bannerSchema = new Schema<Banner>(
  {
    placement: { type: String, enum: ['hero', 'promo'], required: true, index: true },
    eyebrow: { type: String, trim: true, maxlength: 80 },
    title: { type: String, required: true, trim: true, maxlength: 160 },
    subtitle: { type: String, trim: true, maxlength: 400 },
    imageKey: { type: String, trim: true },
    imageAlt: { type: String, trim: true, maxlength: 200 },
    ctaLabel: { type: String, trim: true, maxlength: 60 },
    ctaHref: { type: String, trim: true, maxlength: 500 },
    secondaryCtaLabel: { type: String, trim: true, maxlength: 60 },
    secondaryCtaHref: { type: String, trim: true, maxlength: 500 },
    startsAt: { type: Date, default: null },
    endsAt: { type: Date, default: null },
    isActive: { type: Boolean, default: true, index: true },
    position: { type: Number, default: 0, index: true },
  },
  baseSchemaOptions,
);

// The storefront's hot path: live banners for one slot, in display order.
bannerSchema.index({ placement: 1, isActive: 1, position: 1 });

export const BannerModel =
  (models.Banner as Model<Banner> | undefined) ?? model<Banner>('Banner', bannerSchema);
