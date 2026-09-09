import { Schema, model, models, type Model } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

/**
 * A brand as an entity, with a logo and a page of its own.
 *
 * Products keep carrying `brand` as text and `brandSlug` as the filter key, so
 * this is additive: nothing breaks if a product names a brand that has no row
 * here, and the catalogue does not need a migration. What a row adds is the
 * things text cannot carry — a logo for the marquee, copy for a brand page,
 * and a deliberate running order.
 */
export interface Brand extends Timestamps {
  name: string;
  /** Matches `Product.brandSlug`, which is how a brand resolves to products. */
  slug: string;
  description?: string;
  logoKey?: string;
  logoAlt?: string;
  website?: string;
  /** Shown in the home page's brand marquee. */
  isFeatured: boolean;
  isActive: boolean;
  position: number;
  seoTitle?: string;
  seoDescription?: string;
}

const brandSchema = new Schema<Brand>(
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
    logoKey: { type: String, trim: true },
    logoAlt: { type: String, trim: true, maxlength: 200 },
    website: { type: String, trim: true, maxlength: 500 },
    isFeatured: { type: Boolean, default: false, index: true },
    isActive: { type: Boolean, default: true, index: true },
    position: { type: Number, default: 0, index: true },
    seoTitle: { type: String, trim: true, maxlength: 200 },
    seoDescription: { type: String, trim: true, maxlength: 400 },
  },
  baseSchemaOptions,
);

// The marquee's query: featured, live, in order.
brandSchema.index({ isActive: 1, isFeatured: 1, position: 1 });

export const BrandModel =
  (models.Brand as Model<Brand> | undefined) ?? model<Brand>('Brand', brandSchema);
