import { Schema, model, models, type Model, type Types } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

export type OrderStatus = 'pending' | 'processing' | 'shipped' | 'delivered' | 'cancelled';
export type PaymentMethod = 'mpesa' | 'cod';
export type PaymentStatus = 'pending' | 'paid' | 'failed' | 'refunded';

/**
 * A line as it was at the moment of purchase.
 *
 * Everything the shopper saw is copied in rather than referenced. A price
 * rise, a rename or a delisted product must not rewrite what someone already
 * bought — an order is a record of a transaction, not a live view of the
 * catalogue. `product` and `variant` are kept only to link back and to return
 * stock on cancellation.
 */
export interface OrderItem {
  _id?: Types.ObjectId;
  product: Types.ObjectId;
  variant: Types.ObjectId;
  sku: string;
  name: string;
  brand: string;
  slug: string;
  imageUrl: string;
  attributes: Array<{ name: string; value: string; unit?: string }>;
  unitPrice: number;
  quantity: number;
  lineTotal: number;
}

/** Where it is going. Copied, not referenced, for the same reason as the lines. */
export interface DeliveryAddress {
  firstName: string;
  lastName: string;
  phone: string;
  addressLine: string;
  town: string;
  county: string;
  notes?: string;
}

export interface OrderDelivery {
  optionId: string;
  label: string;
  eta: string;
  fee: number;
  isPickup: boolean;
  address: DeliveryAddress;
  trackingNumber?: string;
}

export interface OrderPayment {
  method: PaymentMethod;
  status: PaymentStatus;
  /** The number the STK push was sent to; may differ from the contact phone. */
  phone?: string;
  /** Provider handle for the request, e.g. a Daraja CheckoutRequestID. */
  providerRef?: string;
  /** The confirmed transaction id, e.g. an M-Pesa receipt number. */
  receipt?: string;
  paidAt?: Date | null;
  failureReason?: string;
}

export interface OrderTotals {
  subtotal: number;
  discountTotal: number;
  deliveryFee: number;
  total: number;
  /** VAT contained in `total`, recorded so a receipt can be reproduced. */
  vatIncluded: number;
}

export interface OrderStatusEvent {
  status: OrderStatus;
  at: Date;
  note?: string;
  /** Null for automated transitions such as a payment callback. */
  by?: Types.ObjectId | null;
}

export interface Order extends Timestamps {
  /** Human-readable handle: what the shopper quotes to support. */
  reference: string;
  user: Types.ObjectId;
  email?: string;
  items: OrderItem[];
  totals: OrderTotals;
  delivery: OrderDelivery;
  payment: OrderPayment;
  status: OrderStatus;
  /** Append-only audit of status changes. */
  timeline: OrderStatusEvent[];
  /** Set when stock has been decremented, so a cancel returns it exactly once. */
  stockCommitted: boolean;
  cancelledAt?: Date | null;
  cancellationReason?: string;
}

const orderItemSchema = new Schema<OrderItem>(
  {
    product: { type: Schema.Types.ObjectId, ref: 'Product', required: true },
    variant: { type: Schema.Types.ObjectId, required: true },
    sku: { type: String, required: true },
    name: { type: String, required: true },
    brand: { type: String, default: '' },
    slug: { type: String, default: '' },
    imageUrl: { type: String, default: '' },
    attributes: {
      type: [
        new Schema(
          {
            name: { type: String, required: true },
            value: { type: String, required: true },
            unit: { type: String },
          },
          { _id: false },
        ),
      ],
      default: [],
    },
    unitPrice: { type: Number, required: true, min: 0 },
    quantity: { type: Number, required: true, min: 1 },
    lineTotal: { type: Number, required: true, min: 0 },
  },
  { _id: true },
);

const deliveryAddressSchema = new Schema<DeliveryAddress>(
  {
    firstName: { type: String, required: true, trim: true },
    lastName: { type: String, required: true, trim: true },
    phone: { type: String, required: true, trim: true },
    addressLine: { type: String, required: true, trim: true },
    town: { type: String, required: true, trim: true },
    county: { type: String, required: true, trim: true },
    notes: { type: String, trim: true },
  },
  { _id: false },
);

const orderSchema = new Schema<Order>(
  {
    reference: { type: String, required: true, unique: true, index: true },
    user: { type: Schema.Types.ObjectId, ref: 'User', required: true, index: true },
    email: { type: String, trim: true, lowercase: true },
    items: { type: [orderItemSchema], default: [] },
    totals: {
      subtotal: { type: Number, required: true, min: 0 },
      discountTotal: { type: Number, default: 0, min: 0 },
      deliveryFee: { type: Number, required: true, min: 0 },
      total: { type: Number, required: true, min: 0 },
      vatIncluded: { type: Number, default: 0, min: 0 },
    },
    delivery: {
      optionId: { type: String, required: true },
      label: { type: String, required: true },
      eta: { type: String, default: '' },
      fee: { type: Number, required: true, min: 0 },
      isPickup: { type: Boolean, default: false },
      address: { type: deliveryAddressSchema, required: true },
      trackingNumber: { type: String, trim: true },
    },
    payment: {
      method: { type: String, enum: ['mpesa', 'cod'], required: true },
      status: {
        type: String,
        enum: ['pending', 'paid', 'failed', 'refunded'],
        default: 'pending',
        index: true,
      },
      phone: { type: String, trim: true },
      providerRef: { type: String, trim: true, index: true },
      receipt: { type: String, trim: true },
      paidAt: { type: Date, default: null },
      failureReason: { type: String, trim: true },
    },
    status: {
      type: String,
      enum: ['pending', 'processing', 'shipped', 'delivered', 'cancelled'],
      default: 'pending',
      index: true,
    },
    timeline: {
      type: [
        new Schema<OrderStatusEvent>(
          {
            status: { type: String, required: true },
            at: { type: Date, default: () => new Date() },
            note: { type: String },
            by: { type: Schema.Types.ObjectId, ref: 'User', default: null },
          },
          { _id: false },
        ),
      ],
      default: [],
    },
    stockCommitted: { type: Boolean, default: false },
    cancelledAt: { type: Date, default: null },
    cancellationReason: { type: String, trim: true },
  },
  baseSchemaOptions,
);

// The shopper's order history, newest first.
orderSchema.index({ user: 1, createdAt: -1 });
// The admin queue, filtered by status.
orderSchema.index({ status: 1, createdAt: -1 });

export const OrderModel =
  (models.Order as Model<Order> | undefined) ?? model<Order>('Order', orderSchema);
