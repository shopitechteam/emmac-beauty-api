import { Schema, model, models, type Model, type Types } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';

/**
 * Where a review sits in moderation.
 *
 * `pending` is the holding state, not a soft delete: it is visible to its own
 * author and to staff, and to nobody else. `rejected` keeps the row so the
 * same shopper cannot simply repost the thing that was taken down.
 */
export type ReviewStatus = 'pending' | 'published' | 'rejected';

/**
 * Who wrote a reply. `seller` is the shop answering a buyer, which the
 * storefront badges differently — a reply from staff carries different weight
 * to one from another shopper, and hiding that difference would be misleading.
 */
export type ReplyAuthorType = 'buyer' | 'seller';

export interface ReviewReply {
  _id?: Types.ObjectId;
  user: Types.ObjectId;
  authorType: ReplyAuthorType;
  comment: string;
  /** Who liked it. The array is the truth; `likeCount` is its cached length. */
  likes: Types.ObjectId[];
  likeCount: number;
  isEdited: boolean;
  editedAt?: Date | null;
  createdAt: Date;
}

export interface Review extends Timestamps {
  product: Types.ObjectId;
  /** Which variant was bought, when the review came from an order line. */
  variant?: Types.ObjectId | null;
  user: Types.ObjectId;
  /** The order that proves the purchase. Null for an unverified review. */
  order?: Types.ObjectId | null;
  rating: number;
  comment: string;
  /** R2 object keys, never URLs — the public URL is derived at read time. */
  imageKeys: string[];
  videoKeys: string[];
  verifiedPurchase: boolean;
  status: ReviewStatus;
  /** Pinned to the top of the product's reviews by a merchandiser. */
  isFeatured: boolean;
  likes: Types.ObjectId[];
  dislikes: Types.ObjectId[];
  /**
   * Cached lengths of `likes` / `dislikes`, and their difference.
   *
   * Stored rather than derived because "most helpful" sorts on it, and Mongo
   * cannot index the size of an array. Every write that touches the arrays
   * recomputes all three in the same update.
   */
  likeCount: number;
  dislikeCount: number;
  helpfulScore: number;
  replies: ReviewReply[];
  replyCount: number;
  isEdited: boolean;
  editedAt?: Date | null;
  moderatedBy?: Types.ObjectId | null;
  moderatedAt?: Date | null;
  moderationNote?: string;
}

const replySchema = new Schema<ReviewReply>(
  {
    user: { type: Schema.Types.ObjectId, ref: 'User', required: true },
    authorType: { type: String, enum: ['buyer', 'seller'], default: 'buyer' },
    comment: { type: String, required: true, trim: true, maxlength: 1000 },
    likes: { type: [Schema.Types.ObjectId], ref: 'User', default: [] },
    likeCount: { type: Number, min: 0, default: 0 },
    isEdited: { type: Boolean, default: false },
    editedAt: { type: Date, default: null },
    createdAt: { type: Date, default: Date.now },
  },
  { _id: true },
);

const reviewSchema = new Schema<Review>(
  {
    product: { type: Schema.Types.ObjectId, ref: 'Product', required: true, index: true },
    variant: { type: Schema.Types.ObjectId, default: null },
    user: { type: Schema.Types.ObjectId, ref: 'User', required: true, index: true },
    order: { type: Schema.Types.ObjectId, ref: 'Order', default: null },
    rating: {
      type: Number,
      required: true,
      min: 1,
      max: 5,
      validate: {
        validator: Number.isInteger,
        message: 'Rating is a whole number of stars',
      },
    },
    comment: { type: String, required: true, trim: true, minlength: 10, maxlength: 2000 },
    imageKeys: { type: [String], default: [] },
    videoKeys: { type: [String], default: [] },
    verifiedPurchase: { type: Boolean, default: false, index: true },
    status: {
      type: String,
      enum: ['pending', 'published', 'rejected'],
      default: 'pending',
      index: true,
    },
    isFeatured: { type: Boolean, default: false },
    likes: { type: [Schema.Types.ObjectId], ref: 'User', default: [] },
    dislikes: { type: [Schema.Types.ObjectId], ref: 'User', default: [] },
    likeCount: { type: Number, min: 0, default: 0 },
    dislikeCount: { type: Number, min: 0, default: 0 },
    helpfulScore: { type: Number, default: 0 },
    replies: { type: [replySchema], default: [] },
    replyCount: { type: Number, min: 0, default: 0 },
    isEdited: { type: Boolean, default: false },
    editedAt: { type: Date, default: null },
    moderatedBy: { type: Schema.Types.ObjectId, ref: 'User', default: null },
    moderatedAt: { type: Date, default: null },
    moderationNote: { type: String, trim: true, maxlength: 500 },
  },
  baseSchemaOptions,
);

/**
 * One review per shopper per product.
 *
 * A second opinion is an edit of the first, not a new row — otherwise one
 * account can move a product's average on its own, which is the cheapest way
 * to game a rating.
 */
reviewSchema.index({ product: 1, user: 1 }, { unique: true });

// The PDP's three sorts. Each is the product's published set, ordered the way
// the shopper asked, so none of them falls back to an in-memory sort.
reviewSchema.index({ product: 1, status: 1, createdAt: -1 });
reviewSchema.index({ product: 1, status: 1, helpfulScore: -1, createdAt: -1 });
reviewSchema.index({ product: 1, status: 1, rating: -1, createdAt: -1 });

// Featured reviews lead the list regardless of the chosen sort.
reviewSchema.index({ product: 1, status: 1, isFeatured: -1 });

// The admin moderation queue: oldest pending first, so nothing is left behind.
reviewSchema.index({ status: 1, createdAt: -1 });

// "My reviews" in the account area.
reviewSchema.index({ user: 1, createdAt: -1 });

export const ReviewModel =
  (models.Review as Model<Review> | undefined) ?? model<Review>('Review', reviewSchema);
