import { Schema, model, models, type Model, type Types } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

/**
 * The shop taxonomy: three levels — aisle, shelf, then the specific type.
 *
 * "Skincare › Cleansers › Micellar Water" is the shape a beauty catalogue
 * needs; two levels forced either the aisle or the specific type to be dropped.
 *
 * `level` is derived from `parent` and stored rather than computed on read —
 * the storefront's most common query is "every level-1 category", and an
 * indexed field answers it without a lookup.
 */
export interface Category extends Timestamps {
  name: string;
  slug: string;
  description?: string;
  parent?: Types.ObjectId | null;
  level: 1 | 2 | 3;
  /** Emoji or short glyph shown when there is no image yet. */
  icon?: string;
  /** R2 object key, never a URL. The URL is derived at read time. */
  imageKey?: string;
  imageAlt?: string;
  seoTitle?: string;
  seoDescription?: string;
  seoKeywords: string[];
  /** Manual ordering within a level. Lower sorts first. */
  position: number;
  isActive: boolean;
}

const categorySchema = new Schema<Category>(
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
    description: { type: String, trim: true, maxlength: 2000 },
    parent: {
      type: Schema.Types.ObjectId,
      ref: 'Category',
      default: null,
      index: true,
    },
    level: { type: Number, enum: [1, 2, 3], default: 1, index: true },
    icon: { type: String, trim: true, maxlength: 16 },
    imageKey: { type: String, trim: true },
    imageAlt: { type: String, trim: true, maxlength: 200 },
    seoTitle: { type: String, trim: true, maxlength: 200 },
    seoDescription: { type: String, trim: true, maxlength: 400 },
    seoKeywords: { type: [String], default: [] },
    position: { type: Number, default: 0, index: true },
    isActive: { type: Boolean, default: true, index: true },
  },
  baseSchemaOptions,
);

// The storefront's hot path: active categories of a level, in display order.
categorySchema.index({ level: 1, isActive: 1, position: 1 });
// And the children of one parent, in display order.
categorySchema.index({ parent: 1, position: 1 });

export const CategoryModel =
  (models.Category as Model<Category> | undefined) ?? model<Category>('Category', categorySchema);
