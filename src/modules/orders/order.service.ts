import { randomBytes } from 'node:crypto';
import type { FilterQuery, HydratedDocument } from 'mongoose';
import { BadRequestError, ConflictError, ForbiddenError, NotFoundError } from '@common/errors';
import { cartService, type CartIdentity, type PublicCart } from '@modules/carts';
import { deliveryFeeFor, findDeliveryOption, vatIncludedIn } from '@modules/delivery';
import { productMetricsService, productRepository } from '@modules/products';
import { logger } from '@utils/logger';
import type { PaginatedResult } from '@/types/api.types';
import {
  OrderModel,
  type Order,
  type OrderItem,
  type OrderStatus,
} from './order.model';
import { orderRepository } from './order.repository';
import type {
  AdminListOrdersQuery,
  CreateOrderInput,
  ListOrdersQuery,
  UpdateOrderStatusInput,
} from './order.schema';
import type { OrderListItem, PlaceOrderResult, PublicOrder } from './order.types';
import { isPaymentProviderStubbed, paymentProvider } from './payment.provider';

/**
 * Which status may follow which.
 *
 * Encoded rather than left to the caller so an order cannot jump from
 * `pending` straight to `delivered`, or come back to life after cancellation.
 */
const ALLOWED_TRANSITIONS: Record<OrderStatus, OrderStatus[]> = {
  pending: ['processing', 'cancelled'],
  processing: ['shipped', 'cancelled'],
  shipped: ['delivered'],
  delivered: [],
  cancelled: [],
};

/** Statuses a shopper may cancel from themselves. */
const CUSTOMER_CANCELLABLE: OrderStatus[] = ['pending', 'processing'];

export class OrderService {
  // ── Reference ────────────────────────────────────────────────────────────

  /**
   * A short, quotable handle: EM-20260903-4F2A.
   *
   * The random tail rather than a daily counter avoids a read-then-write race
   * between two simultaneous checkouts landing on the same number; the unique
   * index is the backstop and a collision simply retries.
   */
  private async nextReference(): Promise<string> {
    const now = new Date();
    const stamp = [
      now.getFullYear(),
      String(now.getMonth() + 1).padStart(2, '0'),
      String(now.getDate()).padStart(2, '0'),
    ].join('');

    for (let attempt = 0; attempt < 5; attempt += 1) {
      const tail = randomBytes(2).toString('hex').toUpperCase();
      const reference = `EM-${stamp}-${tail}`;
      if (!(await orderRepository.findByReference(reference))) return reference;
    }

    throw new ConflictError('Could not allocate an order reference. Please try again.');
  }

  // ── Stock ────────────────────────────────────────────────────────────────

  /**
   * Decrements stock for every line, rolling back if any one fails.
   *
   * Mongo has no multi-document transaction here without a replica set, so the
   * compensation is explicit: whatever was already taken is put back before
   * the error propagates, rather than leaving a half-committed order.
   */
  private async commitStock(items: OrderItem[]): Promise<void> {
    const applied: OrderItem[] = [];

    for (const item of items) {
      const product = await productRepository.findById(String(item.product));
      const variant = product?.variants.find((v) => String(v._id) === String(item.variant));

      // Made-to-order lines are not held in stock, so there is nothing to take.
      if (variant?.isOnRequest) continue;

      const updated = await productRepository.adjustVariantStock(
        String(item.product),
        String(item.variant),
        -item.quantity,
      );

      if (!updated) {
        await this.releaseStock(applied);
        throw new ConflictError(
          `${item.name} sold out while you were checking out. Please review your cart.`,
        );
      }
      applied.push(item);
    }
  }

  /** Puts stock back — on a failed commit, a cancellation or a failed payment. */
  private async releaseStock(items: OrderItem[]): Promise<void> {
    for (const item of items) {
      const product = await productRepository.findById(String(item.product));
      const variant = product?.variants.find((v) => String(v._id) === String(item.variant));
      if (variant?.isOnRequest) continue;

      await productRepository
        .adjustVariantStock(String(item.product), String(item.variant), item.quantity)
        .catch((error: unknown) => {
          // Never let a restock failure mask the cancellation itself; the order
          // is already cancelled and this needs a human, not a 500.
          logger.error(
            { err: error, product: String(item.product), variant: String(item.variant) },
            'Failed to return stock for a cancelled order line',
          );
        });
    }
  }

  // ── Serialization ────────────────────────────────────────────────────────

  toPublic(doc: HydratedDocument<Order>): PublicOrder {
    return {
      id: doc.id as string,
      reference: doc.reference,
      status: doc.status,
      items: (doc.items ?? []).map((item) => ({
        id: String(item._id),
        productId: String(item.product),
        variantId: String(item.variant),
        sku: item.sku,
        name: item.name,
        brand: item.brand,
        slug: item.slug,
        imageUrl: item.imageUrl,
        attributes: item.attributes ?? [],
        unitPrice: item.unitPrice,
        quantity: item.quantity,
        lineTotal: item.lineTotal,
      })),
      totals: doc.totals,
      delivery: {
        optionId: doc.delivery.optionId,
        label: doc.delivery.label,
        eta: doc.delivery.eta,
        fee: doc.delivery.fee,
        isPickup: doc.delivery.isPickup,
        address: doc.delivery.address,
        trackingNumber: doc.delivery.trackingNumber,
      },
      payment: {
        method: doc.payment.method,
        status: doc.payment.status,
        phone: doc.payment.phone,
        providerRef: doc.payment.providerRef,
        receipt: doc.payment.receipt,
        paidAt: doc.payment.paidAt,
        failureReason: doc.payment.failureReason,
        isStubbed: doc.payment.method === 'mpesa' && isPaymentProviderStubbed,
      },
      timeline: (doc.timeline ?? []).map((event) => ({
        status: event.status,
        at: event.at,
        note: event.note,
      })),
      cancelledAt: doc.cancelledAt,
      cancellationReason: doc.cancellationReason,
      createdAt: doc.createdAt,
      updatedAt: doc.updatedAt,
    };
  }

  toListItem(doc: HydratedDocument<Order>): OrderListItem {
    const first = doc.items?.[0];
    return {
      id: doc.id as string,
      reference: doc.reference,
      status: doc.status,
      paymentStatus: doc.payment.status,
      paymentMethod: doc.payment.method,
      total: doc.totals.total,
      itemCount: (doc.items ?? []).reduce((sum, item) => sum + item.quantity, 0),
      previewImageUrl: first?.imageUrl ?? '',
      previewName: first?.name ?? '',
      previewBrand: first?.brand ?? '',
      trackingNumber: doc.delivery?.trackingNumber,
      createdAt: doc.createdAt,
    };
  }

  // ── Checkout ─────────────────────────────────────────────────────────────

  private snapshotItems(priced: PublicCart): OrderItem[] {
    return priced.lines.map((line) => ({
      product: line.productId as never,
      variant: line.variantId as never,
      sku: line.sku,
      name: line.name,
      brand: line.brand,
      slug: line.slug,
      imageUrl: line.imageUrl,
      attributes: line.attributes.map((a) => ({
        name: a.name,
        value: a.value,
        unit: a.unit,
      })),
      unitPrice: line.unitPrice,
      quantity: line.quantity,
      lineTotal: line.lineTotal,
    }));
  }

  /**
   * Turns the caller's cart into an order.
   *
   * Totals are recomputed here from the live catalogue rather than trusted
   * from the client: the price charged has to be the API's own, not a number
   * posted by the browser.
   */
  async placeOrder(
    identity: CartIdentity & { userId: string },
    input: CreateOrderInput,
    email?: string,
  ): Promise<PlaceOrderResult> {
    const option = findDeliveryOption(input.deliveryOptionId);
    if (!option) throw new BadRequestError('Unknown delivery option');

    const { cart, priced } = await cartService.requireCheckoutableCart(
      identity,
      input.deliveryOptionId,
    );

    const items = this.snapshotItems(priced);
    const subtotal = items.reduce((sum, item) => sum + item.lineTotal, 0);
    const deliveryFee = deliveryFeeFor(subtotal, option);
    const total = subtotal + deliveryFee;

    // Stock is taken before the order exists, so a sell-out during checkout is
    // a clean failure rather than an order that can never be fulfilled.
    await this.commitStock(items);

    let doc: HydratedDocument<Order>;
    try {
      doc = await orderRepository.create({
        reference: await this.nextReference(),
        user: identity.userId as never,
        email,
        items,
        totals: {
          subtotal,
          discountTotal: 0,
          deliveryFee,
          total,
          vatIncluded: vatIncludedIn(total),
        },
        delivery: {
          optionId: option.id,
          label: option.label,
          eta: option.eta,
          fee: deliveryFee,
          isPickup: option.isPickup,
          address: input.address,
        },
        payment: {
          method: input.paymentMethod,
          // Cash is collected at the door, so it stays pending until delivery.
          status: 'pending',
          phone: input.paymentMethod === 'mpesa' ? input.mpesaPhone : undefined,
        },
        status: 'pending',
        timeline: [{ status: 'pending', at: new Date(), note: 'Order placed' }],
        stockCommitted: true,
      } as never);
    } catch (error) {
      await this.releaseStock(items);
      throw error;
    }

    // The cart is only emptied once the order is safely persisted.
    await cartService.clearById(cart.id as string);

    // Demand is recorded at the moment of purchase, not at delivery: the
    // signal is the decision to buy, and waiting days for fulfilment would
    // make "trending this week" describe last week.
    await productMetricsService.recordSale(
      items.map((item) => ({
        productId: String(item.product),
        quantity: item.quantity,
        lineTotal: item.lineTotal,
      })),
    );

    let payment = {
      accepted: true,
      message: 'Cash on delivery — pay when your order arrives',
      isStubbed: false,
    };

    if (input.paymentMethod === 'mpesa') {
      const result = await paymentProvider.charge({
        orderReference: doc.reference,
        amount: total,
        phone: input.mpesaPhone as string,
      });

      doc.payment.providerRef = result.providerRef;
      if (!result.accepted) {
        doc.payment.status = 'failed';
        doc.payment.failureReason = result.message;
      }
      await doc.save();

      payment = {
        accepted: result.accepted,
        message: result.message,
        isStubbed: isPaymentProviderStubbed,
      };
    }

    return { order: this.toPublic(doc), payment };
  }

  // ── Reads ────────────────────────────────────────────────────────────────

  async listForUser(
    userId: string,
    query: ListOrdersQuery,
  ): Promise<PaginatedResult<OrderListItem>> {
    const filter: FilterQuery<Order> = { user: userId };
    if (query.status) filter.status = query.status;

    const result = await orderRepository.findPaginated(
      filter,
      { page: query.page, limit: query.limit },
      { createdAt: -1 },
    );

    return { data: result.data.map((doc) => this.toListItem(doc)), meta: result.meta };
  }

  async getForUser(userId: string, reference: string): Promise<PublicOrder> {
    const doc = await orderRepository.findByReference(reference);
    if (!doc) throw new NotFoundError('Order');
    // Another shopper's order is a 404, not a 403 — whether a reference exists
    // is not something one customer should be able to probe for.
    if (String(doc.user) !== userId) throw new NotFoundError('Order');
    return this.toPublic(doc);
  }

  async adminList(query: AdminListOrdersQuery): Promise<PaginatedResult<OrderListItem>> {
    const filter: FilterQuery<Order> = {};
    if (query.status) filter.status = query.status;
    if (query.paymentStatus) filter['payment.status'] = query.paymentStatus;

    if (query.q) {
      const term = new RegExp(query.q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'i');
      filter.$or = [
        { reference: term },
        { 'delivery.address.firstName': term },
        { 'delivery.address.lastName': term },
        { 'delivery.address.phone': term },
      ];
    }

    const result = await orderRepository.findPaginated(
      filter,
      { page: query.page, limit: query.limit },
      { createdAt: -1 },
    );

    return { data: result.data.map((doc) => this.toListItem(doc)), meta: result.meta };
  }

  async adminGet(id: string): Promise<PublicOrder> {
    const doc = await orderRepository.findById(id);
    if (!doc) throw new NotFoundError('Order');
    return this.toPublic(doc);
  }

  // ── Transitions ──────────────────────────────────────────────────────────

  private assertTransition(from: OrderStatus, to: OrderStatus): void {
    if (from === to) return;
    if (!ALLOWED_TRANSITIONS[from].includes(to)) {
      throw new ConflictError(`An order cannot go from ${from} to ${to}`);
    }
  }

  async updateStatus(
    id: string,
    input: UpdateOrderStatusInput,
    actorId?: string,
  ): Promise<PublicOrder> {
    const doc = await orderRepository.findById(id);
    if (!doc) throw new NotFoundError('Order');

    this.assertTransition(doc.status, input.status);

    if (input.status === 'cancelled' && doc.stockCommitted) {
      await this.releaseStock(doc.items);
      // A cancelled order is not demand; leaving it counted would let a
      // cancelled bulk order park a product at the top of the bestsellers.
      await productMetricsService.reverseSale(
        doc.items.map((item) => ({
          productId: String(item.product),
          quantity: item.quantity,
          lineTotal: item.lineTotal,
        })),
      );
      doc.stockCommitted = false;
      doc.cancelledAt = new Date();
      doc.cancellationReason = input.note;
    }

    // Cash is collected on handover, so delivery is what settles a COD order.
    if (input.status === 'delivered' && doc.payment.method === 'cod') {
      doc.payment.status = 'paid';
      doc.payment.paidAt = new Date();
    }

    if (input.trackingNumber !== undefined) {
      doc.delivery.trackingNumber = input.trackingNumber;
    }

    if (doc.status !== input.status) {
      doc.status = input.status;
      doc.timeline.push({
        status: input.status,
        at: new Date(),
        note: input.note,
        by: (actorId ?? null) as never,
      });
    }

    await doc.save();
    return this.toPublic(doc);
  }

  /** The shopper's own cancel, allowed only before the order has shipped. */
  async cancelOwn(userId: string, reference: string, reason?: string): Promise<PublicOrder> {
    const doc = await orderRepository.findByReference(reference);
    if (!doc) throw new NotFoundError('Order');
    if (String(doc.user) !== userId) throw new NotFoundError('Order');

    if (!CUSTOMER_CANCELLABLE.includes(doc.status)) {
      throw new ConflictError(
        doc.status === 'cancelled'
          ? 'This order is already cancelled'
          : 'This order has already shipped. Contact support to arrange a return.',
      );
    }

    return this.updateStatus(doc.id as string, { status: 'cancelled', note: reason }, userId);
  }

  // ── Payment ──────────────────────────────────────────────────────────────

  /**
   * Settles the payment leg from a provider callback.
   *
   * A failed payment releases the stock and cancels the order rather than
   * leaving it pending: holding inventory for a charge that never completed
   * makes it unsellable to anyone else, and the shopper can simply order again.
   */
  async handlePaymentCallback(input: {
    providerRef: string;
    success: boolean;
    receipt?: string;
    failureReason?: string;
  }): Promise<PublicOrder> {
    const doc = await orderRepository.findByProviderRef(input.providerRef);
    if (!doc) throw new NotFoundError('Order');

    // Providers retry callbacks; a settled payment must not be settled twice.
    if (doc.payment.status === 'paid' || doc.payment.status === 'refunded') {
      return this.toPublic(doc);
    }

    if (input.success) {
      doc.payment.status = 'paid';
      doc.payment.receipt = input.receipt;
      doc.payment.paidAt = new Date();

      if (doc.status === 'pending') {
        doc.status = 'processing';
        doc.timeline.push({ status: 'processing', at: new Date(), note: 'Payment confirmed' });
      }
      await doc.save();
      return this.toPublic(doc);
    }

    doc.payment.status = 'failed';
    doc.payment.failureReason = input.failureReason ?? 'Payment was not completed';

    if (doc.stockCommitted) {
      await this.releaseStock(doc.items);
      await productMetricsService.reverseSale(
        doc.items.map((item) => ({
          productId: String(item.product),
          quantity: item.quantity,
          lineTotal: item.lineTotal,
        })),
      );
      doc.stockCommitted = false;
    }

    if (doc.status !== 'cancelled') {
      doc.status = 'cancelled';
      doc.cancelledAt = new Date();
      doc.cancellationReason = 'Payment failed';
      doc.timeline.push({ status: 'cancelled', at: new Date(), note: 'Payment failed' });
    }

    await doc.save();
    return this.toPublic(doc);
  }

  /** Manual settlement, for a payment confirmed outside the callback. */
  async markPaid(id: string, receipt?: string): Promise<PublicOrder> {
    const doc = await orderRepository.findById(id);
    if (!doc) throw new NotFoundError('Order');
    if (doc.status === 'cancelled') {
      throw new ConflictError('A cancelled order cannot be marked paid');
    }
    if (doc.payment.status === 'paid') return this.toPublic(doc);

    return this.handlePaymentCallback({
      providerRef: doc.payment.providerRef ?? `MANUAL-${doc.reference}`,
      success: true,
      receipt,
    }).catch(async () => {
      // No providerRef to match on (a COD order settled early): set it directly.
      doc.payment.status = 'paid';
      doc.payment.receipt = receipt;
      doc.payment.paidAt = new Date();
      await doc.save();
      return this.toPublic(doc);
    });
  }

  /** Guards a route that must not run for someone else's order. */
  assertOwner(order: HydratedDocument<Order>, userId: string): void {
    if (String(order.user) !== userId) throw new ForbiddenError('Not your order');
  }
}

export const orderService = new OrderService();
export { OrderModel };
