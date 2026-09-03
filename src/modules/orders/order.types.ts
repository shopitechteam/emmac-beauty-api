import type {
  DeliveryAddress,
  OrderItem,
  OrderStatus,
  OrderTotals,
  PaymentMethod,
  PaymentStatus,
} from './order.model';

export interface PublicOrderItem extends Omit<OrderItem, '_id' | 'product' | 'variant'> {
  id: string;
  productId: string;
  variantId: string;
}

export interface PublicOrder {
  id: string;
  reference: string;
  status: OrderStatus;
  items: PublicOrderItem[];
  totals: OrderTotals;
  delivery: {
    optionId: string;
    label: string;
    eta: string;
    fee: number;
    isPickup: boolean;
    address: DeliveryAddress;
    trackingNumber?: string;
  };
  payment: {
    method: PaymentMethod;
    status: PaymentStatus;
    phone?: string;
    /** Provider correlation handle; what a callback is matched on. */
    providerRef?: string;
    receipt?: string;
    paidAt?: Date | null;
    failureReason?: string;
    /** True while the provider is a stand-in and no money actually moves. */
    isStubbed: boolean;
  };
  timeline: Array<{ status: OrderStatus; at: Date; note?: string }>;
  cancelledAt?: Date | null;
  cancellationReason?: string;
  createdAt: Date;
  updatedAt: Date;
}

/** The trimmed shape for the account's order list. */
export interface OrderListItem {
  id: string;
  reference: string;
  status: OrderStatus;
  paymentStatus: PaymentStatus;
  paymentMethod: PaymentMethod;
  total: number;
  itemCount: number;
  /** First line's image and name, for the card. */
  previewImageUrl: string;
  previewName: string;
  previewBrand: string;
  trackingNumber?: string;
  createdAt: Date;
}

/** What POST /orders returns: the order plus how the payment leg went. */
export interface PlaceOrderResult {
  order: PublicOrder;
  payment: {
    accepted: boolean;
    message: string;
    isStubbed: boolean;
  };
}
