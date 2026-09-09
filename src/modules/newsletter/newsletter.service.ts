import type { FilterQuery, HydratedDocument } from 'mongoose';
import { NotFoundError } from '@common/errors';
import type { PaginatedResult } from '@/types/api.types';
import { buildPaginationMeta, normalizePagination } from '@utils/pagination';
import { SubscriberModel, type Subscriber } from './subscriber.model';
import type { ListSubscribersQuery, SubscribeInput } from './newsletter.schema';

export interface PublicSubscriber {
  id: string;
  email: string;
  name?: string;
  source: string;
  isActive: boolean;
  subscribedAt: Date;
  unsubscribedAt?: Date | null;
}

export class NewsletterService {
  toPublic(doc: HydratedDocument<Subscriber>): PublicSubscriber {
    return {
      id: doc.id as string,
      email: doc.email,
      name: doc.name,
      source: doc.source,
      isActive: doc.isActive,
      subscribedAt: doc.subscribedAt,
      unsubscribedAt: doc.unsubscribedAt,
    };
  }

  /**
   * Signs someone up, idempotently.
   *
   * A repeat signup is not an error the shopper should see — they asked to be
   * on the list and they are. An upsert also revives a previously
   * unsubscribed address, which is exactly what re-subscribing means.
   */
  async subscribe(input: SubscribeInput): Promise<PublicSubscriber> {
    const doc = await SubscriberModel.findOneAndUpdate(
      { email: input.email },
      {
        $set: {
          isActive: true,
          unsubscribedAt: null,
          ...(input.name ? { name: input.name } : {}),
        },
        $setOnInsert: {
          email: input.email,
          source: input.source ?? 'homepage',
          subscribedAt: new Date(),
        },
      },
      { upsert: true, new: true, setDefaultsOnInsert: true },
    ).exec();

    return this.toPublic(doc);
  }

  /**
   * Honours an unsubscribe.
   *
   * Silent when the address is unknown: telling a caller whether an email is
   * on the list would turn this into a membership oracle.
   */
  async unsubscribe(email: string): Promise<void> {
    await SubscriberModel.updateOne(
      { email: email.toLowerCase() },
      { $set: { isActive: false, unsubscribedAt: new Date() } },
    ).exec();
  }

  async list(query: ListSubscribersQuery): Promise<PaginatedResult<PublicSubscriber>> {
    const filter: FilterQuery<Subscriber> = {};
    if (query.status === 'active') filter.isActive = true;
    if (query.status === 'unsubscribed') filter.isActive = false;
    if (query.q) {
      const term = new RegExp(query.q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'i');
      filter.$or = [{ email: term }, { name: term }];
    }

    const { page, limit, skip } = normalizePagination(query);
    const [docs, total] = await Promise.all([
      SubscriberModel.find(filter).sort({ subscribedAt: -1 }).skip(skip).limit(limit).exec(),
      SubscriberModel.countDocuments(filter).exec(),
    ]);

    return {
      data: docs.map((doc) => this.toPublic(doc)),
      meta: buildPaginationMeta(total, page, limit),
    };
  }

  async remove(id: string): Promise<void> {
    const existing = await SubscriberModel.findByIdAndDelete(id).exec();
    if (!existing) throw new NotFoundError('Subscriber');
  }

  /** Headline counts for the admin screen. */
  async stats(): Promise<{ active: number; unsubscribed: number; total: number }> {
    const [active, total] = await Promise.all([
      SubscriberModel.countDocuments({ isActive: true }).exec(),
      SubscriberModel.countDocuments().exec(),
    ]);
    return { active, unsubscribed: total - active, total };
  }
}

export const newsletterService = new NewsletterService();
