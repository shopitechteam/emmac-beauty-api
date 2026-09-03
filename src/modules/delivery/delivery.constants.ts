/**
 * Commerce rules shared by the cart and the orders module.
 *
 * These are business constants rather than a collection: they change on a
 * pricing decision, not through the admin panel, and both the cart preview and
 * the order total have to read exactly the same numbers or the shopper is
 * quoted one price and charged another.
 */

export type DeliveryOptionId =
  | 'nairobi-same-day'
  | 'nairobi-standard'
  | 'nationwide'
  | 'pickup';

export interface DeliveryOption {
  id: DeliveryOptionId;
  label: string;
  description: string;
  /** Whole shillings, matching the rest of the catalogue. */
  price: number;
  eta: string;
  isPickup: boolean;
}

export const DELIVERY_OPTIONS: readonly DeliveryOption[] = [
  {
    id: 'nairobi-same-day',
    label: 'Nairobi Same Day',
    description: 'Order before 2pm — delivered today',
    price: 200,
    eta: 'Today',
    isPickup: false,
  },
  {
    id: 'nairobi-standard',
    label: 'Nairobi Standard',
    description: 'Delivered within 1–2 business days',
    price: 150,
    eta: '1–2 days',
    isPickup: false,
  },
  {
    id: 'nationwide',
    label: 'Nationwide Courier',
    description: 'G4S / DHL — all 47 counties covered',
    price: 350,
    eta: '2–4 days',
    isPickup: false,
  },
  {
    id: 'pickup',
    label: 'Pick-Up Point',
    description: 'Collect from our Westlands or Kilimani depot',
    price: 0,
    eta: 'Next day',
    isPickup: true,
  },
] as const;

export const DEFAULT_DELIVERY_OPTION_ID: DeliveryOptionId = 'nairobi-same-day';

/** Subtotal at or above which delivery is free. */
export const FREE_DELIVERY_THRESHOLD = 1500;

/**
 * Kenyan prices are quoted VAT-inclusive, so VAT is reported out of the total
 * rather than added to it. Storing the rate here keeps that arithmetic in one
 * place — the storefront shows the same figure under the order summary.
 */
export const VAT_RATE = 0.16;

/** The VAT already contained in a VAT-inclusive amount. */
export function vatIncludedIn(amount: number): number {
  return Math.round((amount * VAT_RATE) / (1 + VAT_RATE));
}

export function findDeliveryOption(id: string): DeliveryOption | undefined {
  return DELIVERY_OPTIONS.find((option) => option.id === id);
}

/**
 * Free over the threshold, otherwise the option's own price.
 *
 * Pickup is already zero, so the threshold never has to special-case it.
 */
export function deliveryFeeFor(subtotal: number, option: DeliveryOption): number {
  return subtotal >= FREE_DELIVERY_THRESHOLD ? 0 : option.price;
}
