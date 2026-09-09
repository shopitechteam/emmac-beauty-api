import { Types, type FilterQuery, type HydratedDocument, type SortOrder } from 'mongoose';
import { BaseRepository } from '@repositories/base.repository';
import { buildPaginationMeta, normalizePagination } from '@utils/pagination';
import type { PaginatedResult, PaginationParams } from '@/types/api.types';
import { ReviewModel, type Review, type ReviewStatus } from './review.model';

/** One row of the star histogram, straight out of the group stage. */
interface RatingBucketRow {
  _id: number;
  count: number;
}

export interface RatingRollup {
  averageRating: number;
  totalReviews: number;
  buckets: Record<1 | 2 | 3 | 4 | 5, number>;
  verifiedCount: number;
  withPhotos: number;
}

export class ReviewRepository extends BaseRepository<Review> {
  constructor() {
    super(ReviewModel);
  }

  /**
   * A page of reviews with the author resolved.
   *
   * The populate is what stops the storefront needing a second request per
   * review to draw a name and an avatar. Only the three fields the card shows
   * are selected — a review page must not carry a user's email.
   */
  async findPageWithAuthor(
    filter: FilterQuery<Review>,
    pagination: Partial<PaginationParams>,
    sort: Record<string, SortOrder>,
    { populateProduct = false }: { populateProduct?: boolean } = {},
  ): Promise<PaginatedResult<HydratedDocument<Review>>> {
    const { page, limit, skip } = normalizePagination(pagination);

    const query = this.model
      .find(filter)
      .populate('user', 'firstName lastName avatarUrl')
      .populate('replies.user', 'firstName lastName avatarUrl');

    // The moderation queue mixes reviews from across the catalogue, so each row
    // has to say which product it is about — and link to it by slug, since
    // that is what the storefront routes on. The storefront's own list is
    // already scoped to one product and does not pay for this.
    if (populateProduct) query.populate('product', 'name slug');

    const [data, total] = await Promise.all([
      query.sort(sort).skip(skip).limit(limit).exec(),
      this.model.countDocuments(filter).exec(),
    ]);

    return {
      data: data as HydratedDocument<Review>[],
      meta: buildPaginationMeta(total, page, limit),
    };
  }

  findByIdWithAuthor(id: string): Promise<HydratedDocument<Review> | null> {
    return this.model
      .findById(id)
      .populate('user', 'firstName lastName avatarUrl')
      .populate('replies.user', 'firstName lastName avatarUrl')
      .exec();
  }

  findByUserAndProduct(
    userId: string,
    productId: string,
  ): Promise<HydratedDocument<Review> | null> {
    return this.model.findOne({ user: userId, product: productId }).exec();
  }

  /**
   * Every number the rating summary needs, in one pass over the product's
   * published reviews.
   *
   * A `$facet` rather than four queries: the histogram, the average and the
   * verified/photo counts all read the same rows, and running them separately
   * would scan that set four times for a panel that renders as one block.
   */
  /**
   * `productId` omitted rolls up the whole catalogue, which is what the home
   * page's "what our customers say" headline quotes. That number has to be the
   * true average across every published review, not the average of whichever
   * flattering handful the section happens to display.
   */
  async ratingRollup(productId?: string): Promise<RatingRollup> {
    const match: FilterQuery<Review> = { status: 'published' };
    if (productId) match.product = new Types.ObjectId(productId);

    const [result] = await this.model
      .aggregate<{
        buckets: RatingBucketRow[];
        summary: Array<{ averageRating: number; totalReviews: number }>;
        verified: Array<{ count: number }>;
        photos: Array<{ count: number }>;
      }>([
        { $match: match },
        {
          $facet: {
            buckets: [{ $group: { _id: '$rating', count: { $sum: 1 } } }],
            summary: [
              {
                $group: {
                  _id: null,
                  averageRating: { $avg: '$rating' },
                  totalReviews: { $sum: 1 },
                },
              },
            ],
            verified: [{ $match: { verifiedPurchase: true } }, { $count: 'count' }],
            photos: [
              { $match: { 'imageKeys.0': { $exists: true } } },
              { $count: 'count' },
            ],
          },
        },
      ])
      .exec();

    const buckets: Record<1 | 2 | 3 | 4 | 5, number> = { 1: 0, 2: 0, 3: 0, 4: 0, 5: 0 };
    for (const row of result?.buckets ?? []) {
      if (row._id >= 1 && row._id <= 5) {
        buckets[row._id as 1 | 2 | 3 | 4 | 5] = row.count;
      }
    }

    const summary = result?.summary?.[0];

    return {
      // One decimal is what the storefront prints; carrying more precision
      // than that only invites the product row and the panel to disagree.
      averageRating: summary ? Math.round(summary.averageRating * 10) / 10 : 0,
      totalReviews: summary?.totalReviews ?? 0,
      buckets,
      verifiedCount: result?.verified?.[0]?.count ?? 0,
      withPhotos: result?.photos?.[0]?.count ?? 0,
    };
  }

  /** Counts per moderation state, for the admin queue's tabs. */
  async countsByStatus(): Promise<Record<ReviewStatus, number>> {
    const rows = await this.model
      .aggregate<{ _id: ReviewStatus; count: number }>([
        { $group: { _id: '$status', count: { $sum: 1 } } },
      ])
      .exec();

    const counts: Record<ReviewStatus, number> = { pending: 0, published: 0, rejected: 0 };
    for (const row of rows) {
      if (row._id in counts) counts[row._id] = row.count;
    }
    return counts;
  }

  /**
   * Toggles one user's reaction to a review atomically.
   *
   * `likes` and `dislikes` are mutually exclusive, so adding to one always
   * pulls from the other, and all three cached counters are rewritten from the
   * arrays in the same pipeline. Doing this as an update pipeline rather than
   * read-modify-write is what keeps two taps arriving together from each
   * saving a count computed before the other's change.
   */
  async toggleReaction(
    reviewId: string,
    userId: string,
    reaction: 'like' | 'dislike',
  ): Promise<HydratedDocument<Review> | null> {
    const uid = new Types.ObjectId(userId);
    const on = reaction === 'like' ? '$likes' : '$dislikes';
    const off = reaction === 'like' ? '$dislikes' : '$likes';
    const onField = reaction === 'like' ? 'likes' : 'dislikes';
    const offField = reaction === 'like' ? 'dislikes' : 'likes';

    return this.model
      .findByIdAndUpdate(
        reviewId,
        [
          {
            $set: {
              [onField]: {
                $cond: [
                  { $in: [uid, { $ifNull: [on, []] }] },
                  // Already reacted — the tap removes it.
                  { $setDifference: [{ $ifNull: [on, []] }, [uid]] },
                  { $concatArrays: [{ $ifNull: [on, []] }, [uid]] },
                ],
              },
              // The opposite reaction is always withdrawn: nobody both likes
              // and dislikes the same review.
              [offField]: { $setDifference: [{ $ifNull: [off, []] }, [uid]] },
            },
          },
          {
            $set: {
              likeCount: { $size: { $ifNull: ['$likes', []] } },
              dislikeCount: { $size: { $ifNull: ['$dislikes', []] } },
            },
          },
          { $set: { helpfulScore: { $subtract: ['$likeCount', '$dislikeCount'] } } },
        ],
        { new: true },
      )
      .populate('user', 'firstName lastName avatarUrl')
      .populate('replies.user', 'firstName lastName avatarUrl')
      .exec();
  }

  /** The same toggle, for a like on one reply inside a review. */
  async toggleReplyLike(
    reviewId: string,
    replyId: string,
    userId: string,
  ): Promise<HydratedDocument<Review> | null> {
    const uid = new Types.ObjectId(userId);
    const rid = new Types.ObjectId(replyId);

    return this.model
      .findByIdAndUpdate(
        reviewId,
        [
          {
            $set: {
              replies: {
                $map: {
                  input: '$replies',
                  as: 'reply',
                  in: {
                    $cond: [
                      { $eq: ['$$reply._id', rid] },
                      {
                        $mergeObjects: [
                          '$$reply',
                          {
                            likes: {
                              $cond: [
                                { $in: [uid, { $ifNull: ['$$reply.likes', []] }] },
                                { $setDifference: [{ $ifNull: ['$$reply.likes', []] }, [uid]] },
                                { $concatArrays: [{ $ifNull: ['$$reply.likes', []] }, [uid]] },
                              ],
                            },
                          },
                        ],
                      },
                      '$$reply',
                    ],
                  },
                },
              },
            },
          },
          {
            // Recomputed from the arrays after the map, so the cached count
            // can never drift from the list it summarises.
            $set: {
              replies: {
                $map: {
                  input: '$replies',
                  as: 'reply',
                  in: {
                    $mergeObjects: [
                      '$$reply',
                      { likeCount: { $size: { $ifNull: ['$$reply.likes', []] } } },
                    ],
                  },
                },
              },
            },
          },
        ],
        { new: true },
      )
      .populate('user', 'firstName lastName avatarUrl')
      .populate('replies.user', 'firstName lastName avatarUrl')
      .exec();
  }

  countByProduct(productId: string, status?: ReviewStatus): Promise<number> {
    const filter: FilterQuery<Review> = { product: productId };
    if (status) filter.status = status;
    return this.model.countDocuments(filter).exec();
  }
}

export const reviewRepository = new ReviewRepository();
