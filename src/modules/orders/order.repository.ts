import type { HydratedDocument } from 'mongoose';
import { BaseRepository } from '@repositories/base.repository';
import { OrderModel, type Order } from './order.model';

export class OrderRepository extends BaseRepository<Order> {
  constructor() {
    super(OrderModel);
  }

  findByReference(reference: string): Promise<HydratedDocument<Order> | null> {
    return this.model.findOne({ reference: reference.toUpperCase() }).exec();
  }

  findByProviderRef(providerRef: string): Promise<HydratedDocument<Order> | null> {
    return this.model.findOne({ 'payment.providerRef': providerRef }).exec();
  }

  /** Orders placed today, used to number the day's references sequentially. */
  countCreatedSince(since: Date): Promise<number> {
    return this.model.countDocuments({ createdAt: { $gte: since } }).exec();
  }
}

export const orderRepository = new OrderRepository();
