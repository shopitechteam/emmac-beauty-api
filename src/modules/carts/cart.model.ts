import { Schema, model, models, type Model, type Types } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

/**
 * A line in a cart holds references and a quantity — never a price.
 *
 * Pricing is resolved from the product on every read, which is the point of
 * keeping the cart on the server: a price change or a sell-out is reflected
 * the next time the shopper looks, instead of being carried in a stale copy
 * until checkout surprises them.
 */
export interface CartItem {
  _id?: Types.ObjectId;
  product: Types.ObjectId;
  /** Identifies the subdocument inside `product.variants`. */
  variant: Types.ObjectId;
  quantity: number;
  addedAt: Date;
}

export interface Cart extends Timestamps {
  /** Set once the shopper signs in. Exactly one of `user`/`token` is present. */
  user?: Types.ObjectId | null;
  /**
   * Opaque handle for a signed-out shopper, returned in the response and sent
   * back as `X-Cart-Token`. A guest cart is claimed by the user on login.
   */
  token?: string | null;
  items: CartItem[];
  /** Guest carts are swept by a TTL index; a user's cart never expires. */
  expiresAt?: Date | null;
}

const cartItemSchema = new Schema<CartItem>(
  {
    product: { type: Schema.Types.ObjectId, ref: 'Product', required: true },
    variant: { type: Schema.Types.ObjectId, required: true },
    quantity: { type: Number, required: true, min: 1, default: 1 },
    addedAt: { type: Date, default: () => new Date() },
  },
  { _id: true },
);

const cartSchema = new Schema<Cart>(
  {
    user: {
      type: Schema.Types.ObjectId,
      ref: 'User',
      default: null,
      index: true,
      // Sparse, because every guest cart would otherwise collide on null.
      unique: true,
      sparse: true,
    },
    token: { type: String, default: null, index: true, unique: true, sparse: true },
    items: { type: [cartItemSchema], default: [] },
    expiresAt: { type: Date, default: null },
  },
  baseSchemaOptions,
);

// Mongo removes the document once `expiresAt` passes. Only guest carts set it.
cartSchema.index({ expiresAt: 1 }, { expireAfterSeconds: 0 });

export const CartModel = (models.Cart as Model<Cart> | undefined) ?? model<Cart>('Cart', cartSchema);
