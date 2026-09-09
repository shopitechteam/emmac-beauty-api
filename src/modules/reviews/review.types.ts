import type { ReplyAuthorType, ReviewStatus } from './review.model';

/**
 * The reviewer, as the storefront shows them.
 *
 * Deliberately not the full user: an email address on a public review page is
 * a data leak, and the PDP only ever renders a name and an avatar.
 */
export interface PublicReviewAuthor {
  id: string;
  name: string;
  familyName?: string;
  picture?: string | null;
}

export interface PublicReviewReply {
  id: string;
  userId: string;
  userType: ReplyAuthorType;
  comment: string;
  /** Kept alongside `likeCount` because the PDP's Review type reads both. */
  likes: number;
  likeCount: number;
  isEdited: boolean;
  /** Whether the caller has liked it. False for signed-out visitors. */
  userHasLiked: boolean;
  user: PublicReviewAuthor;
  createdAt: Date;
}

/**
 * The reviewed product, named.
 *
 * Only populated for the admin queue, which mixes products together and needs
 * a slug to link with. A storefront listing is already scoped to one product,
 * so sending its name on every row would be repeating what the page knows.
 */
export interface PublicReviewProduct {
  id: string;
  name: string;
  slug: string;
}

export interface PublicReview {
  id: string;
  userId: string;
  productId: string;
  product?: PublicReviewProduct;
  variantId?: string | null;
  rating: number;
  comment: string;
  likes: number;
  dislikes: number;
  likeCount: number;
  dislikeCount: number;
  helpfulScore: number;
  /** True only when the caller is the one who reacted. */
  userHasLiked: boolean;
  userHasDisliked: boolean;
  verifiedPurchase: boolean;
  isFeatured: boolean;
  /** Resolved URLs, not R2 keys. */
  images: string[];
  videos: string[];
  hasMedia: boolean;
  replies: PublicReviewReply[];
  replyCount: number;
  isEdited: boolean;
  user: PublicReviewAuthor;
  /**
   * Present so the author can see their own review is still in moderation and
   * the admin queue can render a state chip. Public listings only ever contain
   * `published` rows.
   */
  status: ReviewStatus;
  createdAt: Date;
  updatedAt: Date;
}

/**
 * The rating summary the PDP header renders.
 *
 * Counts and percentages both, because the histogram bars are drawn from the
 * percentages while the labels quote the counts, and computing one from the
 * other in the browser is where rounding drift creeps in.
 */
export interface ReviewStats {
  /** Absent when this is the whole store's rating rather than one product's. */
  productId?: string;
  averageRating: number;
  totalReviews: number;
  oneStar: number;
  twoStars: number;
  threeStars: number;
  fourStars: number;
  fiveStars: number;
  oneStarPercentage: number;
  twoStarsPercentage: number;
  threeStarsPercentage: number;
  fourStarsPercentage: number;
  fiveStarsPercentage: number;
  /** How many came from a confirmed order. */
  verifiedCount: number;
  /** How many carry at least one photo. */
  withPhotos: number;
  /** Share of reviewers who rated four or five stars. */
  recommendPercent: number;
}

/**
 * Why the "Write a review" button is or is not available.
 *
 * The reason is returned rather than a bare boolean so the storefront can say
 * something useful — "you already reviewed this" is a different message from
 * "sign in to review".
 */
export type ReviewBlockReason =
  | 'ok'
  | 'unauthenticated'
  | 'already-reviewed'
  | 'awaiting-moderation'
  | 'rejected';

export interface ReviewEligibility {
  canReview: boolean;
  reason: ReviewBlockReason;
  hasPurchased: boolean;
  /** Set when the shopper already has a review on this product. */
  existingReviewId?: string;
  /** So the write dialog can open pre-filled for an edit. */
  existingRating?: number;
  existingComment?: string;
}

/** Counts per moderation state, for the admin queue's tabs. */
export interface ReviewModerationCounts {
  pending: number;
  published: number;
  rejected: number;
  total: number;
}
