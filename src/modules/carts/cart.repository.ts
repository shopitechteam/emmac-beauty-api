import type { HydratedDocument } from 'mongoose';
import { BaseRepository } from '@repositories/base.repository';
import { CartModel, type Cart } from './cart.model';

export class CartRepository extends BaseRepository<Cart> {
  constructor() {
    super(CartModel);
  }

  findByUser(userId: string): Promise<HydratedDocument<Cart> | null> {
    return this.model.findOne({ user: userId }).exec();
  }

  findByToken(token: string): Promise<HydratedDocument<Cart> | null> {
    return this.model.findOne({ token }).exec();
  }
}

export const cartRepository = new CartRepository();
