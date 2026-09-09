import { Schema, model, models, type Model, type Types } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

/**
 * A merchandising shelf: "New arrivals", "Bestsellers", "On sale now".
 *
 * Modelled as an entity rather than four hardcoded queries so a merchandiser
 * can reorder shelves, retire one, or add "Ramadan picks" without a deploy.
 * The type is the important distinction:
 *
 *   automatic — membership is a stored rule evaluated at read time, so the
 *               shelf stays current on its own as products sell and arrive.
 *   manual    — an ordered, hand-picked list, for editorial shelves where
 *               "what the buyer chose" beats any metric.
 *
 * The two are one entity because the storefront asks the same question of both
 * ("what is on this shelf?") and should not care which kind it is.
 */
export type CollectionType = 'automatic' | 'manual';

/**
 * The rules an automatic collection can be built on.
 *
 * A closed set rather than a query language: every rule has to be answerable
 * by an index that already exists, and an arbitrary filter DSL invites shelves
 * that quietly collection-scan the catalogue.
 */
export type CollectionRule =
  | 'newest'
  | 'best_selling'
  | 'trending'
  | 'on_sale'
  | 'top_rated'
  | 'featured';

export interface CollectionMember {
  product: Types.ObjectId;
  /** Manual ordering within the shelf. Lower sorts first. */
  position: number;
}

export interface Collection extends Timestamps {
  name: string;
  slug: string;
  /** Shown under the shelf heading on the storefront. */
  subtitle?: string;
  description?: string;
  type: CollectionType;
  /** Set for `automatic` collections; ignored for manual ones. */
  rule?: CollectionRule | null;
  /**
   * Window for the rules that are time-sensitive. `newest` reads it as "arrived
   * within N days"; `best_selling` and `trending` as "measured over N days".
   * Null means all-time, which is meaningful for best_selling and not for the
   * others.
   */
  ruleWindowDays?: number | null;
  /** How many products the shelf shows by default. */
  limit: number;
  /** Set for `manual` collections. */
  members: CollectionMember[];
  /**
   * Pinned to the front of an automatic shelf.
   *
   * The reason automatic and manual are not mutually exclusive in practice: a
   * merchandiser almost always wants "the algorithm, but this one first".
   */
  pinned: CollectionMember[];
  heroImageKey?: string;
  isActive: boolean;
  /** Order of the shelves down the home page. */
  position: number;
  seoTitle?: string;
  seoDescription?: string;
}

const memberSchema = new Schema<CollectionMember>(
  {
    product: { type: Schema.Types.ObjectId, ref: 'Product', required: true },
    position: { type: Number, default: 0 },
  },
  { _id: false },
);

const collectionSchema = new Schema<Collection>(
  {
    name: { type: String, required: true, trim: true, maxlength: 120 },
    slug: {
      type: String,
      required: true,
      trim: true,
      lowercase: true,
      unique: true,
      index: true,
    },
    subtitle: { type: String, trim: true, maxlength: 300 },
    description: { type: String, trim: true, maxlength: 2000 },
    type: { type: String, enum: ['automatic', 'manual'], default: 'automatic', index: true },
    rule: {
      type: String,
      enum: ['newest', 'best_selling', 'trending', 'on_sale', 'top_rated', 'featured'],
      default: null,
    },
    ruleWindowDays: { type: Number, min: 1, max: 3650, default: null },
    limit: { type: Number, min: 1, max: 100, default: 12 },
    members: { type: [memberSchema], default: [] },
    pinned: { type: [memberSchema], default: [] },
    heroImageKey: { type: String, trim: true },
    isActive: { type: Boolean, default: true, index: true },
    position: { type: Number, default: 0, index: true },
    seoTitle: { type: String, trim: true, maxlength: 200 },
    seoDescription: { type: String, trim: true, maxlength: 400 },
  },
  baseSchemaOptions,
);

// The storefront's one call: the live shelves, in the order they are shown.
collectionSchema.index({ isActive: 1, position: 1 });

export const CollectionModel =
  (models.Collection as Model<Collection> | undefined) ??
  model<Collection>('Collection', collectionSchema);
