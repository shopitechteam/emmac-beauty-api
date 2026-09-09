import { Types, type FilterQuery, type HydratedDocument, type SortOrder } from 'mongoose';
import { BadRequestError, ConflictError, ForbiddenError, NotFoundError } from '@common/errors';
import { OrderModel } from '@modules/orders';
import { ProductModel } from '@modules/products';
import { storageService } from '@services/storage.service';
import type { PaginatedResult } from '@/types/api.types';
import { ReviewModel, type Review, type ReviewReply, type ReviewStatus } from './review.model';
import { reviewRepository } from './review.repository';
import type {
  AdminListReviewsQuery,
  BulkModerateInput,
  CreateReplyInput,
  CreateReviewInput,
  ListReviewsQuery,
  ModerateReviewInput,
  MyReviewsQuery,
  ReviewSort,
  ShowcaseReviewsQuery,
  UpdateReviewInput,
} from './review.schema';
import type {
  PublicReview,
  PublicReviewAuthor,
  PublicReviewReply,
  ReviewEligibility,
  ReviewModerationCounts,
  ReviewStats,
} from './review.types';

/**
 * The order states that count as a completed purchase.
 *
 * `shipped` and `delivered` cover cash on delivery, where no payment is
 * recorded until the courier hands the parcel over; a paid M-Pesa order is
 * treated as a purchase from the moment the money lands, which is checked
 * separately. A `pending` order is not a purchase — it may never be paid.
 */
const FULFILLED_STATUSES = ['shipped', 'delivered'] as const;

/** What a populated `user` looks like once Mongoose has resolved it. */
interface PopulatedAuthor {
  _id: Types.ObjectId;
  id?: string;
  firstName?: string;
  lastName?: string;
  avatarUrl?: string;
}

function isPopulated(value: unknown): value is PopulatedAuthor {
  return Boolean(value) && typeof value === 'object' && 'firstName' in (value as object);
}

/** The reviewed product, once `populate('product', 'name slug')` has run. */
interface PopulatedProduct {
  _id: Types.ObjectId;
  name: string;
  slug: string;
}

function isPopulatedProduct(value: unknown): value is PopulatedProduct {
  return Boolean(value) && typeof value === 'object' && 'slug' in (value as object);
}

export class ReviewService {
  // ── Serialization ────────────────────────────────────────────────────────

  /**
   * The reviewer as the storefront shows them.
   *
   * The surname is reduced to an initial. A full name against a public opinion
   * is more identification than a shopper agreed to when they left a review,
   * and every marketplace this page was modelled on does the same.
   */
  private toAuthor(user: unknown): PublicReviewAuthor {
    if (!isPopulated(user)) {
      return { id: String(user ?? ''), name: 'Emmac shopper', picture: null };
    }

    const first = (user.firstName ?? '').trim();
    const lastInitial = (user.lastName ?? '').trim().charAt(0);
    const name = [first, lastInitial ? `${lastInitial}.` : ''].filter(Boolean).join(' ');

    return {
      id: String(user._id ?? user.id ?? ''),
      name: name || 'Emmac shopper',
      familyName: lastInitial ? `${lastInitial}.` : undefined,
      picture: user.avatarUrl ?? null,
    };
  }

  private toPublicReply(reply: ReviewReply, viewerId?: string): PublicReviewReply {
    const likes = reply.likes ?? [];
    return {
      id: String(reply._id ?? ''),
      userId: String(isPopulated(reply.user) ? reply.user._id : reply.user),
      userType: reply.authorType,
      comment: reply.comment,
      likes: reply.likeCount ?? likes.length,
      likeCount: reply.likeCount ?? likes.length,
      isEdited: reply.isEdited ?? false,
      userHasLiked: viewerId ? likes.some((id) => String(id) === viewerId) : false,
      user: this.toAuthor(reply.user),
      createdAt: reply.createdAt,
    };
  }

  /**
   * `viewerId` is what makes `userHasLiked` mean anything.
   *
   * Without it every review comes back unreacted, and a shopper who liked one
   * a moment ago sees an empty thumb after a refresh.
   */
  toPublic(doc: HydratedDocument<Review>, viewerId?: string): PublicReview {
    const likes = doc.likes ?? [];
    const dislikes = doc.dislikes ?? [];
    const images = (doc.imageKeys ?? []).map((key) => storageService.publicUrl(key));
    const videos = (doc.videoKeys ?? []).map((key) => storageService.publicUrl(key));

    const product = doc.product;

    return {
      id: doc.id as string,
      userId: String(isPopulated(doc.user) ? doc.user._id : doc.user),
      productId: String(isPopulatedProduct(product) ? product._id : product),
      ...(isPopulatedProduct(product) && {
        product: {
          id: String(product._id),
          name: product.name,
          slug: product.slug,
        },
      }),
      variantId: doc.variant ? String(doc.variant) : null,
      rating: doc.rating,
      comment: doc.comment,
      likes: doc.likeCount ?? likes.length,
      dislikes: doc.dislikeCount ?? dislikes.length,
      likeCount: doc.likeCount ?? likes.length,
      dislikeCount: doc.dislikeCount ?? dislikes.length,
      helpfulScore: doc.helpfulScore ?? 0,
      userHasLiked: viewerId ? likes.some((id) => String(id) === viewerId) : false,
      userHasDisliked: viewerId ? dislikes.some((id) => String(id) === viewerId) : false,
      verifiedPurchase: doc.verifiedPurchase,
      isFeatured: doc.isFeatured,
      images,
      videos,
      hasMedia: images.length > 0 || videos.length > 0,
      replies: (doc.replies ?? []).map((reply) => this.toPublicReply(reply, viewerId)),
      replyCount: doc.replyCount ?? (doc.replies ?? []).length,
      isEdited: doc.isEdited ?? false,
      user: this.toAuthor(doc.user),
      status: doc.status,
      createdAt: doc.createdAt,
      updatedAt: doc.updatedAt,
    };
  }

  // ── Rating rollup ────────────────────────────────────────────────────────

  /**
   * Rewrites the product's cached `ratingAverage` and `reviewCount`.
   *
   * The catalogue keeps its own copy because every grid card shows a rating,
   * and joining reviews into a 24-card shelf would be the most expensive query
   * on the home page. That copy is only ever written here, from the published
   * set, after anything that could change it.
   */
  private async syncProductRating(productId: string): Promise<void> {
    const rollup = await reviewRepository.ratingRollup(productId);
    await ProductModel.updateOne(
      { _id: productId },
      { $set: { ratingAverage: rollup.averageRating, reviewCount: rollup.totalReviews } },
    ).exec();
  }

  // ── Reads ────────────────────────────────────────────────────────────────

  /**
   * Featured reviews lead every ordering.
   *
   * `photos` is absent deliberately: "with pictures" is a filter, not an
   * order — sorting on the presence of an array cannot be indexed, so the
   * query narrows to reviews that have photos and orders them by helpfulness.
   */
  private sortFor(sort: ReviewSort = 'recent'): Record<string, SortOrder> {
    switch (sort) {
      case 'oldest':
        return { isFeatured: -1, createdAt: 1 };
      case 'helpful':
      case 'photos':
        return { isFeatured: -1, helpfulScore: -1, createdAt: -1 };
      case 'rating_high':
        return { isFeatured: -1, rating: -1, createdAt: -1 };
      case 'rating_low':
        return { isFeatured: -1, rating: 1, createdAt: -1 };
      default:
        return { isFeatured: -1, createdAt: -1 };
    }
  }

  /** The public list for one product. Published rows only, whatever is asked. */
  async listForProduct(
    productId: string,
    query: ListReviewsQuery,
    viewerId?: string,
  ): Promise<PaginatedResult<PublicReview>> {
    const filter: FilterQuery<Review> = { product: productId, status: 'published' };
    if (query.rating) filter.rating = query.rating;
    if (query.verifiedOnly) filter.verifiedPurchase = true;
    // Asking for the photo sort is asking for the photo filter — see `sortFor`.
    if (query.withPhotos || query.sort === 'photos') {
      filter['imageKeys.0'] = { $exists: true };
    }

    const { data, meta } = await reviewRepository.findPageWithAuthor(
      filter,
      { page: query.page, limit: query.limit },
      this.sortFor(query.sort),
    );

    return { data: data.map((doc) => this.toPublic(doc, viewerId)), meta };
  }

  /**
   * The rating summary block: average, histogram, and the two badges.
   *
   * Without a `productId` this is the whole store's rating, which the home
   * page quotes as its headline figure.
   */
  async statsForProduct(productId?: string): Promise<ReviewStats> {
    const rollup = await reviewRepository.ratingRollup(productId);
    const total = rollup.totalReviews;

    // Guarding the divide keeps an unrated product at zeroes rather than NaN,
    // which would render as "NaN%" in the histogram.
    const pct = (count: number): number =>
      total > 0 ? Math.round((count / total) * 100) : 0;

    return {
      productId,
      averageRating: rollup.averageRating,
      totalReviews: total,
      oneStar: rollup.buckets[1],
      twoStars: rollup.buckets[2],
      threeStars: rollup.buckets[3],
      fourStars: rollup.buckets[4],
      fiveStars: rollup.buckets[5],
      oneStarPercentage: pct(rollup.buckets[1]),
      twoStarsPercentage: pct(rollup.buckets[2]),
      threeStarsPercentage: pct(rollup.buckets[3]),
      fourStarsPercentage: pct(rollup.buckets[4]),
      fiveStarsPercentage: pct(rollup.buckets[5]),
      verifiedCount: rollup.verifiedCount,
      withPhotos: rollup.withPhotos,
      recommendPercent: pct(rollup.buckets[4] + rollup.buckets[5]),
    };
  }

  /**
   * Published reviews from across the whole catalogue.
   *
   * What the home page's "what our customers say" strip is built from. Each
   * row carries the product it is about, because a testimonial detached from
   * what was bought tells a shopper nothing and cannot be linked anywhere.
   *
   * `minRating` exists so the strip can lead with the good ones, which is
   * ordinary merchandising. It stays honest because the headline average
   * beside it comes from `statsForProduct()` with no product — every published
   * review, not just the ones on display.
   */
  async listShowcase(
    query: ShowcaseReviewsQuery,
    viewerId?: string,
  ): Promise<PaginatedResult<PublicReview>> {
    const filter: FilterQuery<Review> = { status: 'published' };
    if (query.minRating) filter.rating = { $gte: query.minRating };
    if (query.withPhotos) filter['imageKeys.0'] = { $exists: true };
    if (query.verifiedOnly) filter.verifiedPurchase = true;

    const { data, meta } = await reviewRepository.findPageWithAuthor(
      filter,
      { page: query.page, limit: query.limit },
      this.sortFor(query.sort),
      // The product name and slug: the card names what was bought and links to
      // it, which is the whole value of a testimonial on a shop's front page.
      { populateProduct: true },
    );

    return { data: data.map((doc) => this.toPublic(doc, viewerId)), meta };
  }

  /** The signed-in shopper's own reviews, in every moderation state. */
  async listMine(
    userId: string,
    query: MyReviewsQuery,
  ): Promise<PaginatedResult<PublicReview>> {
    const filter: FilterQuery<Review> = { user: userId };
    if (query.status) filter.status = query.status;

    const { data, meta } = await reviewRepository.findPageWithAuthor(
      filter,
      { page: query.page, limit: query.limit },
      { createdAt: -1 },
    );
    return { data: data.map((doc) => this.toPublic(doc, userId)), meta };
  }

  // ── Purchase verification ────────────────────────────────────────────────

  /**
   * Whether this shopper has actually received this product.
   *
   * A verified badge is the only thing separating a review a buyer trusts from
   * one anybody could have written, so it is derived from the order history
   * rather than claimed by the client.
   */
  private async findPurchase(
    userId: string,
    productId: string,
  ): Promise<{ orderId: string; variantId?: string } | null> {
    const order = await OrderModel.findOne({
      user: userId,
      'items.product': productId,
      $or: [
        { status: { $in: FULFILLED_STATUSES } },
        { 'payment.status': 'paid' },
      ],
    })
      .sort({ createdAt: -1 })
      .select('items._id items.product items.variant')
      .exec();

    if (!order) return null;

    const line = order.items.find((item) => String(item.product) === String(productId));
    return {
      orderId: String(order._id),
      variantId: line ? String(line.variant) : undefined,
    };
  }

  /** Whether the "Write a review" button should be live, and why not if not. */
  async eligibility(productId: string, userId?: string): Promise<ReviewEligibility> {
    if (!userId) {
      return { canReview: false, reason: 'unauthenticated', hasPurchased: false };
    }

    const [existing, purchase] = await Promise.all([
      reviewRepository.findByUserAndProduct(userId, productId),
      this.findPurchase(userId, productId),
    ]);

    if (existing) {
      // An existing review is not a dead end — it is an edit. The reason tells
      // the storefront which of the three messages to show.
      const reason =
        existing.status === 'published'
          ? 'already-reviewed'
          : existing.status === 'pending'
            ? 'awaiting-moderation'
            : 'rejected';

      return {
        canReview: false,
        reason,
        hasPurchased: Boolean(purchase),
        existingReviewId: existing.id as string,
        existingRating: existing.rating,
        existingComment: existing.comment,
      };
    }

    return { canReview: true, reason: 'ok', hasPurchased: Boolean(purchase) };
  }

  // ── Writes ───────────────────────────────────────────────────────────────

  /** Confirms every supplied key really landed in R2 before it is persisted. */
  private async assertImages(keys: string[] = []): Promise<void> {
    await Promise.all(keys.map((key) => storageService.assertUploadedImage(key)));
  }

  /**
   * Files a review.
   *
   * A review from a confirmed purchase publishes straight away — the buyer is
   * known, and holding their words back adds friction without adding safety.
   * Everything else waits in the moderation queue, which is where review spam
   * arrives.
   */
  async create(userId: string, input: CreateReviewInput): Promise<PublicReview> {
    const product = await ProductModel.findById(input.productId).select('_id status').exec();
    if (!product) throw new NotFoundError('Product');
    if (product.status !== 'active') {
      throw new BadRequestError('This product is not available for review');
    }

    const existing = await reviewRepository.findByUserAndProduct(userId, input.productId);
    if (existing) {
      throw new ConflictError('You have already reviewed this product');
    }

    await this.assertImages(input.imageKeys);

    const purchase = await this.findPurchase(userId, input.productId);
    const status: ReviewStatus = purchase ? 'published' : 'pending';

    const doc = await ReviewModel.create({
      product: input.productId,
      variant: input.variantId ?? purchase?.variantId ?? null,
      user: userId,
      order: purchase?.orderId ?? null,
      rating: input.rating,
      comment: input.comment,
      imageKeys: input.imageKeys ?? [],
      verifiedPurchase: Boolean(purchase),
      status,
    });

    if (status === 'published') await this.syncProductRating(input.productId);

    const withAuthor = await reviewRepository.findByIdWithAuthor(doc.id as string);
    return this.toPublic(withAuthor ?? doc, userId);
  }

  /**
   * Edits the caller's own review.
   *
   * A published review that is edited returns to moderation only if its text
   * changed: a shopper correcting a rating should not have their review
   * disappear from the page, but rewritten prose has not been read by anyone.
   */
  async update(
    reviewId: string,
    userId: string,
    input: UpdateReviewInput,
  ): Promise<PublicReview> {
    const doc = await ReviewModel.findById(reviewId).exec();
    if (!doc) throw new NotFoundError('Review');
    if (String(doc.user) !== userId) {
      throw new ForbiddenError('You can only edit your own review');
    }

    if (input.imageKeys) await this.assertImages(input.imageKeys);

    const commentChanged =
      input.comment !== undefined && input.comment.trim() !== doc.comment;

    const removedKeys = input.imageKeys
      ? (doc.imageKeys ?? []).filter((key) => !input.imageKeys?.includes(key))
      : [];

    if (input.rating !== undefined) doc.rating = input.rating;
    if (input.comment !== undefined) doc.comment = input.comment;
    if (input.imageKeys) doc.imageKeys = input.imageKeys;
    doc.isEdited = true;
    doc.editedAt = new Date();
    if (commentChanged && doc.status === 'published' && !doc.verifiedPurchase) {
      doc.status = 'pending';
    }

    await doc.save();
    await this.syncProductRating(String(doc.product));

    // Only after the save: a failed write must not have deleted an image the
    // review still points at.
    await Promise.all(removedKeys.map((key) => storageService.deleteObject(key)));

    const withAuthor = await reviewRepository.findByIdWithAuthor(reviewId);
    return this.toPublic(withAuthor ?? doc, userId);
  }

  /** Deletes the caller's own review. Admins go through `adminRemove`. */
  async remove(reviewId: string, userId: string): Promise<void> {
    const doc = await ReviewModel.findById(reviewId).exec();
    if (!doc) throw new NotFoundError('Review');
    if (String(doc.user) !== userId) {
      throw new ForbiddenError('You can only delete your own review');
    }

    const productId = String(doc.product);
    const keys = doc.imageKeys ?? [];

    await ReviewModel.findByIdAndDelete(reviewId).exec();
    await this.syncProductRating(productId);
    await Promise.all(keys.map((key) => storageService.deleteObject(key)));
  }

  // ── Reactions ────────────────────────────────────────────────────────────

  async toggleReaction(
    reviewId: string,
    userId: string,
    reaction: 'like' | 'dislike',
  ): Promise<PublicReview> {
    const exists = await ReviewModel.findById(reviewId).select('_id user').exec();
    if (!exists) throw new NotFoundError('Review');
    // Voting your own review up is the one thing helpfulness must not measure.
    if (String(exists.user) === userId) {
      throw new BadRequestError('You cannot react to your own review');
    }

    const updated = await reviewRepository.toggleReaction(reviewId, userId, reaction);
    if (!updated) throw new NotFoundError('Review');
    return this.toPublic(updated, userId);
  }

  async toggleReplyLike(
    reviewId: string,
    replyId: string,
    userId: string,
  ): Promise<PublicReview> {
    const updated = await reviewRepository.toggleReplyLike(reviewId, replyId, userId);
    if (!updated) throw new NotFoundError('Review');
    return this.toPublic(updated, userId);
  }

  // ── Replies ──────────────────────────────────────────────────────────────

  async addReply(
    reviewId: string,
    userId: string,
    input: CreateReplyInput,
    authorType: 'buyer' | 'seller' = 'buyer',
  ): Promise<PublicReview> {
    const doc = await ReviewModel.findById(reviewId).select('_id status').exec();
    if (!doc) throw new NotFoundError('Review');
    // A reply on a review nobody can see would be invisible too, and on a
    // rejected one it would resurrect the thread.
    if (doc.status !== 'published' && authorType === 'buyer') {
      throw new BadRequestError('This review is not open for replies');
    }

    const updated = await ReviewModel.findByIdAndUpdate(
      reviewId,
      {
        $push: {
          replies: {
            user: new Types.ObjectId(userId),
            authorType,
            comment: input.comment,
            likes: [],
            likeCount: 0,
            isEdited: false,
            createdAt: new Date(),
          },
        },
        $inc: { replyCount: 1 },
      },
      { new: true },
    )
      .populate('user', 'firstName lastName avatarUrl')
      .populate('replies.user', 'firstName lastName avatarUrl')
      .exec();

    if (!updated) throw new NotFoundError('Review');
    return this.toPublic(updated, userId);
  }

  /** Removes a reply. The reply's author, or an admin, may do this. */
  async removeReply(
    reviewId: string,
    replyId: string,
    userId: string,
    { asAdmin = false }: { asAdmin?: boolean } = {},
  ): Promise<PublicReview> {
    const doc = await ReviewModel.findById(reviewId).exec();
    if (!doc) throw new NotFoundError('Review');

    const reply = (doc.replies ?? []).find((item) => String(item._id) === replyId);
    if (!reply) throw new NotFoundError('Reply');
    if (!asAdmin && String(reply.user) !== userId) {
      throw new ForbiddenError('You can only delete your own reply');
    }

    const updated = await ReviewModel.findByIdAndUpdate(
      reviewId,
      {
        $pull: { replies: { _id: new Types.ObjectId(replyId) } },
        $inc: { replyCount: -1 },
      },
      { new: true },
    )
      .populate('user', 'firstName lastName avatarUrl')
      .populate('replies.user', 'firstName lastName avatarUrl')
      .exec();

    if (!updated) throw new NotFoundError('Review');
    return this.toPublic(updated, userId);
  }

  // ── Admin ────────────────────────────────────────────────────────────────

  async adminList(query: AdminListReviewsQuery): Promise<PaginatedResult<PublicReview>> {
    const filter: FilterQuery<Review> = {};
    if (query.status) filter.status = query.status;
    if (query.productId) filter.product = query.productId;
    if (query.userId) filter.user = query.userId;
    if (query.rating) filter.rating = query.rating;
    if (query.verifiedOnly) filter.verifiedPurchase = true;
    if (query.withPhotos || query.sort === 'photos') {
      filter['imageKeys.0'] = { $exists: true };
    }
    if (query.q) {
      // Escaped before it reaches the regex: an unescaped "(" from the search
      // box would otherwise throw rather than return no matches.
      const escaped = query.q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      filter.comment = { $regex: escaped, $options: 'i' };
    }

    const { data, meta } = await reviewRepository.findPageWithAuthor(
      filter,
      { page: query.page, limit: query.limit },
      this.sortFor(query.sort),
      { populateProduct: true },
    );
    return { data: data.map((doc) => this.toPublic(doc)), meta };
  }

  async moderationCounts(): Promise<ReviewModerationCounts> {
    const counts = await reviewRepository.countsByStatus();
    return {
      ...counts,
      total: counts.pending + counts.published + counts.rejected,
    };
  }

  async getById(reviewId: string): Promise<PublicReview> {
    const doc = await reviewRepository.findByIdWithAuthor(reviewId);
    if (!doc) throw new NotFoundError('Review');
    return this.toPublic(doc);
  }

  /** Publishes, rejects or returns a review to the queue. */
  async moderate(
    reviewId: string,
    adminId: string,
    input: ModerateReviewInput,
  ): Promise<PublicReview> {
    const doc = await ReviewModel.findByIdAndUpdate(
      reviewId,
      {
        $set: {
          status: input.status,
          moderatedBy: new Types.ObjectId(adminId),
          moderatedAt: new Date(),
          ...(input.note !== undefined && { moderationNote: input.note }),
        },
      },
      { new: true },
    )
      .populate('user', 'firstName lastName avatarUrl')
      .populate('replies.user', 'firstName lastName avatarUrl')
      .exec();

    if (!doc) throw new NotFoundError('Review');

    // The product's cached rating counts published reviews only, so every
    // transition in or out of `published` moves it.
    await this.syncProductRating(String(doc.product));
    return this.toPublic(doc);
  }

  /** Clears a batch of the queue in one request. */
  async bulkModerate(adminId: string, input: BulkModerateInput): Promise<number> {
    const affected = await ReviewModel.find({ _id: { $in: input.ids } })
      .select('product')
      .exec();

    const result = await ReviewModel.updateMany(
      { _id: { $in: input.ids } },
      {
        $set: {
          status: input.status,
          moderatedBy: new Types.ObjectId(adminId),
          moderatedAt: new Date(),
          ...(input.note !== undefined && { moderationNote: input.note }),
        },
      },
    ).exec();

    // One rollup per distinct product, not one per review: a queue cleared for
    // a single product would otherwise recompute the same average 40 times.
    const productIds = [...new Set(affected.map((doc) => String(doc.product)))];
    await Promise.all(productIds.map((id) => this.syncProductRating(id)));

    return result.modifiedCount ?? 0;
  }

  async setFeatured(reviewId: string, isFeatured: boolean): Promise<PublicReview> {
    const doc = await ReviewModel.findByIdAndUpdate(
      reviewId,
      { $set: { isFeatured } },
      { new: true },
    )
      .populate('user', 'firstName lastName avatarUrl')
      .populate('replies.user', 'firstName lastName avatarUrl')
      .exec();

    if (!doc) throw new NotFoundError('Review');
    return this.toPublic(doc);
  }

  async adminRemove(reviewId: string): Promise<void> {
    const doc = await ReviewModel.findById(reviewId).exec();
    if (!doc) throw new NotFoundError('Review');

    const productId = String(doc.product);
    const keys = doc.imageKeys ?? [];

    await ReviewModel.findByIdAndDelete(reviewId).exec();
    await this.syncProductRating(productId);
    await Promise.all(keys.map((key) => storageService.deleteObject(key)));
  }

  /**
   * Recomputes every product's cached rating.
   *
   * A repair tool, not a hot path: it exists because the denormalized copy on
   * the product can only drift through a bug or a direct database edit, and
   * without this the only fix would be touching every review by hand.
   */
  async resyncAllRatings(): Promise<number> {
    const productIds = await ReviewModel.distinct('product').exec();
    await Promise.all(productIds.map((id) => this.syncProductRating(String(id))));
    return productIds.length;
  }
}

export const reviewService = new ReviewService();
