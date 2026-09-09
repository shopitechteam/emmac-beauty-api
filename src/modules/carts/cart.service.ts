import { randomBytes } from 'node:crypto';
import type { HydratedDocument } from 'mongoose';
import { BadRequestError, NotFoundError } from '@common/errors';
import {
  DEFAULT_DELIVERY_OPTION_ID,
  FREE_DELIVERY_THRESHOLD,
  deliveryFeeFor,
  findDeliveryOption,
  vatIncludedIn,
} from '@modules/delivery';
import {
  productMetricsService,
  productRepository,
  type Product,
  type ProductVariant,
} from '@modules/products';
import { storageService } from '@services/storage.service';
import type { Cart, CartItem } from './cart.model';
import { cartRepository } from './cart.repository';
import type { CartIssue, CartLine, CartTotals, PublicCart } from './cart.types';

/** Guest carts are swept after this long; a signed-in cart never expires. */
const GUEST_CART_TTL_DAYS = 30;

function guestExpiry(): Date {
  return new Date(Date.now() + GUEST_CART_TTL_DAYS * 24 * 60 * 60 * 1000);
}

/** Who the request is acting as: a signed-in shopper or a guest token. */
export interface CartIdentity {
  userId?: string;
  token?: string;
}

export class CartService {
  // ── Resolution ───────────────────────────────────────────────────────────

  /**
   * Finds the caller's cart, creating one only when asked.
   *
   * Reads pass `create: false` so that merely viewing an empty cart does not
   * litter the collection with a document per anonymous visitor.
   */
  private async resolveCart(
    identity: CartIdentity,
    { create }: { create: boolean },
  ): Promise<HydratedDocument<Cart> | null> {
    if (identity.userId) {
      const existing = await cartRepository.findByUser(identity.userId);
      if (existing) return existing;
      if (!create) return null;
      return cartRepository.create({ user: identity.userId as never, items: [] });
    }

    if (identity.token) {
      const existing = await cartRepository.findByToken(identity.token);
      if (existing) return existing;
    }

    if (!create) return null;

    return cartRepository.create({
      token: randomBytes(24).toString('hex'),
      items: [],
      expiresAt: guestExpiry(),
    });
  }

  /**
   * Moves a guest cart onto the account at sign-in.
   *
   * Quantities are summed rather than replaced: a shopper who added a serum
   * before logging in and already had one saved means two, and silently
   * dropping either side loses an item they chose.
   */
  async mergeGuestCart(userId: string, token: string): Promise<void> {
    const guest = await cartRepository.findByToken(token);
    if (!guest || guest.items.length === 0) return;

    const existing = await cartRepository.findByUser(userId);

    if (!existing) {
      // No cart to merge into: claim the guest cart wholesale.
      await cartRepository.updateById(guest.id as string, {
        user: userId,
        token: null,
        expiresAt: null,
      } as never);
      return;
    }

    for (const item of guest.items) {
      const match = existing.items.find(
        (line) =>
          String(line.product) === String(item.product) &&
          String(line.variant) === String(item.variant),
      );
      if (match) match.quantity = Math.min(match.quantity + item.quantity, 99);
      else existing.items.push(item);
    }

    await existing.save();
    await cartRepository.deleteById(guest.id as string);
  }

  // ── Pricing ──────────────────────────────────────────────────────────────

  private lineFor(
    item: CartItem,
    product: HydratedDocument<Product> | undefined,
    variant: ProductVariant | undefined,
  ): CartLine {
    const issues: CartIssue[] = [];

    // A product pulled from sale, or a variant retired from it, leaves the line
    // in the cart so the shopper can see what was removed and why.
    if (!product || product.status !== 'active') issues.push('product_unavailable');
    if (product && !variant) issues.push('variant_unavailable');
    if (variant && !variant.isActive) issues.push('variant_unavailable');

    const available = variant?.stock ?? 0;
    if (variant?.isActive && !variant.isOnRequest) {
      if (available === 0) issues.push('out_of_stock');
      else if (available < item.quantity) issues.push('insufficient_stock');
    }

    const unitPrice = variant?.price ?? 0;
    // The chosen variant's own picture. There is no product-level gallery to
    // fall back to any more, and falling back would have been wrong anyway:
    // a bag line should show the shade the shopper actually picked.
    const heroKey = variant?.imageKeys?.[0];

    return {
      id: String(item._id),
      productId: String(item.product),
      variantId: String(item.variant),
      slug: product?.slug ?? '',
      sku: variant?.sku ?? '',
      name: product?.name ?? 'Unavailable product',
      brand: product?.brand ?? '',
      imageUrl: storageService.publicUrl(heroKey),
      attributes: variant?.attributes ?? [],
      unitPrice,
      compareAtPrice: variant?.compareAtPrice,
      quantity: item.quantity,
      lineTotal: unitPrice * item.quantity,
      availableStock: available,
      isOnRequest: variant?.isOnRequest ?? false,
      issues,
    };
  }

  /** Resolves every line against the live catalogue in one query. */
  private async priceLines(items: CartItem[]): Promise<CartLine[]> {
    if (items.length === 0) return [];

    const products = await productRepository.findMany({
      _id: { $in: items.map((item) => item.product) },
    });
    const byId = new Map(products.map((doc) => [String(doc._id), doc]));

    return items.map((item) => {
      const product = byId.get(String(item.product));
      const variant = product?.variants.find((v) => String(v._id) === String(item.variant));
      return this.lineFor(item, product, variant);
    });
  }

  private totalsFor(lines: CartLine[], deliveryOptionId: string): CartTotals {
    // Unavailable lines are excluded from the total — the shopper is not being
    // quoted for something that cannot ship.
    const sellable = lines.filter((line) => !line.issues.includes('product_unavailable'));
    const subtotal = sellable.reduce((sum, line) => sum + line.lineTotal, 0);
    const itemCount = sellable.reduce((sum, line) => sum + line.quantity, 0);

    const option = findDeliveryOption(deliveryOptionId) ?? findDeliveryOption(DEFAULT_DELIVERY_OPTION_ID);
    const deliveryFee = option ? deliveryFeeFor(subtotal, option) : 0;
    const total = subtotal + deliveryFee;

    return {
      subtotal,
      discountTotal: 0,
      deliveryFee,
      total,
      vatIncluded: vatIncludedIn(total),
      itemCount,
      amountToFreeDelivery: Math.max(0, FREE_DELIVERY_THRESHOLD - subtotal),
    };
  }

  private async toPublic(
    doc: HydratedDocument<Cart> | null,
    deliveryOptionId: string,
  ): Promise<PublicCart> {
    if (!doc) {
      // An empty shape rather than a 404: "no cart yet" and "an empty cart"
      // are the same thing to the shopper looking at the page.
      return {
        id: '',
        lines: [],
        totals: this.totalsFor([], deliveryOptionId),
        deliveryOptionId,
        isCheckoutable: false,
      };
    }

    const lines = await this.priceLines(doc.items);

    return {
      id: doc.id as string,
      token: doc.token ?? undefined,
      lines,
      totals: this.totalsFor(lines, deliveryOptionId),
      deliveryOptionId,
      isCheckoutable: lines.length > 0 && lines.every((line) => line.issues.length === 0),
    };
  }

  // ── Reads ────────────────────────────────────────────────────────────────

  async get(identity: CartIdentity, deliveryOptionId: string = DEFAULT_DELIVERY_OPTION_ID) {
    const doc = await this.resolveCart(identity, { create: false });
    return this.toPublic(doc, deliveryOptionId);
  }

  // ── Writes ───────────────────────────────────────────────────────────────

  /**
   * Adds a line, or tops up the quantity when the same variant is already
   * there — the shopper expects a second "add" to mean two, not a duplicate row.
   */
  async addItem(
    identity: CartIdentity,
    input: { productId: string; variantId: string; quantity: number },
  ): Promise<PublicCart> {
    const product = await productRepository.findById(input.productId);
    if (!product || product.status !== 'active') throw new NotFoundError('Product');

    const variant = product.variants.find((v) => String(v._id) === input.variantId);
    if (!variant || !variant.isActive) throw new NotFoundError('Variant');

    const cart = (await this.resolveCart(identity, { create: true })) as HydratedDocument<Cart>;

    const existing = cart.items.find(
      (line) =>
        String(line.product) === input.productId && String(line.variant) === input.variantId,
    );
    const requested = (existing?.quantity ?? 0) + input.quantity;

    // On-request variants are not stock-limited; they are ordered in.
    if (!variant.isOnRequest && requested > variant.stock) {
      throw new BadRequestError(
        variant.stock === 0
          ? 'That option is out of stock'
          : `Only ${variant.stock} left; you already have ${existing?.quantity ?? 0} in your cart`,
      );
    }

    if (existing) existing.quantity = Math.min(requested, 99);
    else {
      cart.items.push({
        product: product._id as never,
        variant: variant._id as never,
        quantity: input.quantity,
        addedAt: new Date(),
      });
    }

    await cart.save();

    // Intent, weighted below a purchase but above a view, in the trending
    // score. Not awaited into the response path — a metrics hiccup must not
    // fail an add to cart.
    void productMetricsService.recordAddToCart(input.productId, input.quantity);

    return this.toPublic(cart, DEFAULT_DELIVERY_OPTION_ID);
  }

  async updateItem(
    identity: CartIdentity,
    itemId: string,
    quantity: number,
  ): Promise<PublicCart> {
    const cart = await this.resolveCart(identity, { create: false });
    if (!cart) throw new NotFoundError('Cart');

    const item = cart.items.find((line) => String(line._id) === itemId);
    if (!item) throw new NotFoundError('Cart item');

    const product = await productRepository.findById(String(item.product));
    const variant = product?.variants.find((v) => String(v._id) === String(item.variant));

    if (variant && !variant.isOnRequest && quantity > variant.stock) {
      throw new BadRequestError(`Only ${variant.stock} left`);
    }

    item.quantity = quantity;
    await cart.save();
    return this.toPublic(cart, DEFAULT_DELIVERY_OPTION_ID);
  }

  async removeItem(identity: CartIdentity, itemId: string): Promise<PublicCart> {
    const cart = await this.resolveCart(identity, { create: false });
    if (!cart) throw new NotFoundError('Cart');

    const before = cart.items.length;
    cart.items = cart.items.filter((line) => String(line._id) !== itemId);
    if (cart.items.length === before) throw new NotFoundError('Cart item');

    await cart.save();
    return this.toPublic(cart, DEFAULT_DELIVERY_OPTION_ID);
  }

  async clear(identity: CartIdentity): Promise<PublicCart> {
    const cart = await this.resolveCart(identity, { create: false });
    if (!cart) return this.toPublic(null, DEFAULT_DELIVERY_OPTION_ID);

    cart.items = [];
    await cart.save();
    return this.toPublic(cart, DEFAULT_DELIVERY_OPTION_ID);
  }

  /** Emptied by the orders module once a cart has been converted to an order. */
  async clearById(cartId: string): Promise<void> {
    await cartRepository.updateById(cartId, { items: [] } as never);
  }

  /** The priced view the orders module checks out against. */
  async requireCheckoutableCart(
    identity: CartIdentity,
    deliveryOptionId: string,
  ): Promise<{ cart: HydratedDocument<Cart>; priced: PublicCart }> {
    const cart = await this.resolveCart(identity, { create: false });
    if (!cart || cart.items.length === 0) throw new BadRequestError('Your cart is empty');

    const priced = await this.toPublic(cart, deliveryOptionId);
    if (!priced.isCheckoutable) {
      throw new BadRequestError(
        'Some items in your cart are no longer available. Review your cart and try again.',
      );
    }

    return { cart, priced };
  }
}

export const cartService = new CartService();
