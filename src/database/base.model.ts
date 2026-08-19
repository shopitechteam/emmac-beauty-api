import type { SchemaOptions } from 'mongoose';

/**
 * Options every Emmac schema is built with.
 *
 * Documents serialize with a string `id` and without Mongo internals, so the
 * REST layer never leaks `_id` or `__v` to clients.
 *
 * Deliberately not annotated as `SchemaOptions`: that type is generic over the
 * document, and a widened annotation here would clash with every concrete
 * `new Schema<Product>(…)`. `satisfies` keeps the shape checked without
 * widening it.
 */
export const baseSchemaOptions = {
  timestamps: true,
  versionKey: false,
  id: true,
  toJSON: {
    virtuals: true,
    transform: (_doc: unknown, ret: Record<string, unknown>) => {
      ret.id = String(ret._id);
      delete ret._id;
      return ret;
    },
  },
  toObject: { virtuals: true },
} satisfies SchemaOptions;

/** Timestamps Mongoose maintains on every document. */
export interface Timestamps {
  createdAt: Date;
  updatedAt: Date;
}

/**
 * Fields present on every persisted document. Module document interfaces
 * extend this:
 *
 * ```ts
 * export interface Product extends Timestamps {
 *   name: string;
 *   price: number;
 * }
 *
 * const productSchema = new Schema<Product>({ … }, baseSchemaOptions);
 * export const ProductModel = model<Product>('Product', productSchema);
 * ```
 */
export interface BaseDocumentFields extends Timestamps {
  id: string;
}
