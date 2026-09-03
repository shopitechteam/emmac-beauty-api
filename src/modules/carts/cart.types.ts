import type { VariantAttribute } from '@modules/products';

/**
 * Why a line cannot be bought as it stands.
 *
 * Surfaced per line rather than failing the whole cart: the shopper should see
 * which item is the problem and fix that one, not be told "something is wrong".
 */
export type CartIssue =
  | 'product_unavailable'
  | 'variant_unavailable'
  | 'out_of_stock'
  | 'insufficient_stock'
  | 'price_changed';

export interface CartLine {
  id: string;
  productId: string;
  variantId: string;
  slug: string;
  sku: string;
  name: string;
  brand: string;
  imageUrl: string;
  attributes: VariantAttribute[];
  /** Live unit price, re-read from the product on every cart load. */
  unitPrice: number;
  compareAtPrice?: number;
  quantity: number;
  lineTotal: number;
  /** What is actually on hand, so the UI can offer to reduce the quantity. */
  availableStock: number;
  isOnRequest: boolean;
  issues: CartIssue[];
}

export interface CartTotals {
  subtotal: number;
  /** Reserved for the coupon module; always 0 until it lands. */
  discountTotal: number;
  deliveryFee: number;
  total: number;
  /** VAT already contained in `total`, not added to it. */
  vatIncluded: number;
  itemCount: number;
  /** How much more to spend to reach free delivery; 0 once reached. */
  amountToFreeDelivery: number;
}

export interface PublicCart {
  id: string;
  /** Present only for guest carts — the client sends it back as X-Cart-Token. */
  token?: string;
  lines: CartLine[];
  totals: CartTotals;
  /**
   * Delivery is previewed against an option so the cart can show a realistic
   * total; the binding choice is made at checkout.
   */
  deliveryOptionId: string;
  /** True when every line is purchasable at the quantity requested. */
  isCheckoutable: boolean;
}
