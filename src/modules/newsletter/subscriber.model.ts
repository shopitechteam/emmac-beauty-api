import { Schema, model, models, type Model } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

/**
 * A newsletter subscriber.
 *
 * Unsubscribing sets `isActive: false` rather than deleting the row. Two
 * reasons: re-subscribing should not look like a brand-new signup in the
 * numbers, and a deleted row would let a mailing list re-add someone who
 * asked to be left alone.
 */
export interface Subscriber extends Timestamps {
  email: string;
  name?: string;
  /** Where they signed up — "homepage", "checkout", "footer". */
  source: string;
  isActive: boolean;
  subscribedAt: Date;
  unsubscribedAt?: Date | null;
}

const subscriberSchema = new Schema<Subscriber>(
  {
    email: {
      type: String,
      required: true,
      trim: true,
      lowercase: true,
      unique: true,
      index: true,
    },
    name: { type: String, trim: true, maxlength: 120 },
    source: { type: String, trim: true, default: 'homepage', maxlength: 60 },
    isActive: { type: Boolean, default: true, index: true },
    subscribedAt: { type: Date, default: () => new Date() },
    unsubscribedAt: { type: Date, default: null },
  },
  baseSchemaOptions,
);

// The admin list: current subscribers, newest first.
subscriberSchema.index({ isActive: 1, subscribedAt: -1 });

export const SubscriberModel =
  (models.Subscriber as Model<Subscriber> | undefined) ??
  model<Subscriber>('Subscriber', subscriberSchema);
