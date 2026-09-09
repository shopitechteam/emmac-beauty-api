import type { Request, Response } from 'express';
import { UnauthorizedError } from '@common/errors';
import { sendNoContent, sendPaginated, sendSuccess } from '@utils/api-response';
import { reviewService } from './review.service';
import type {
  AdminListReviewsQuery,
  BulkModerateInput,
  CreateReplyInput,
  CreateReviewInput,
  FeatureReviewInput,
  ListReviewsQuery,
  ModerateReviewInput,
  MyReviewsQuery,
  ShowcaseReviewsQuery,
  UpdateReviewInput,
} from './review.schema';

/**
 * The signed-in caller's id, for routes that require one.
 *
 * `requireAuth` has already rejected the request by the time this runs, so the
 * throw is a type narrowing rather than a real branch.
 */
function requireUserId(req: Request): string {
  const id = req.user?.id;
  if (!id) throw new UnauthorizedError('Authentication required');
  return id;
}

export class ReviewController {
  // ── Public ───────────────────────────────────────────────────────────────

  /** One product's published reviews. Signed-in callers get their own votes. */
  listForProduct = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as ListReviewsQuery;
    const { data, meta } = await reviewService.listForProduct(
      req.params.productId as string,
      query,
      req.user?.id,
    );
    return sendPaginated(res, data, meta);
  };

  statsForProduct = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await reviewService.statsForProduct(req.params.productId as string),
    );
  };

  /**
   * Published reviews from across the catalogue, for the home page strip.
   * Each row names the product it is about.
   */
  showcase = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as ShowcaseReviewsQuery;
    const { data, meta } = await reviewService.listShowcase(query, req.user?.id);
    return sendPaginated(res, data, meta);
  };

  /** The whole store's rating. Every published review, nothing filtered out. */
  storeStats = async (_req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await reviewService.statsForProduct());
  };

  /** Whether this visitor can write a review, and why not if they cannot. */
  eligibility = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await reviewService.eligibility(req.params.productId as string, req.user?.id),
    );
  };

  // ── Authenticated ────────────────────────────────────────────────────────

  listMine = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as MyReviewsQuery;
    const { data, meta } = await reviewService.listMine(requireUserId(req), query);
    return sendPaginated(res, data, meta);
  };

  create = async (req: Request, res: Response): Promise<Response> => {
    const review = await reviewService.create(
      requireUserId(req),
      req.body as CreateReviewInput,
    );
    return sendSuccess(res, review, 201);
  };

  update = async (req: Request, res: Response): Promise<Response> => {
    const review = await reviewService.update(
      req.params.id as string,
      requireUserId(req),
      req.body as UpdateReviewInput,
    );
    return sendSuccess(res, review);
  };

  remove = async (req: Request, res: Response): Promise<Response> => {
    await reviewService.remove(req.params.id as string, requireUserId(req));
    return sendNoContent(res);
  };

  like = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await reviewService.toggleReaction(req.params.id as string, requireUserId(req), 'like'),
    );
  };

  dislike = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await reviewService.toggleReaction(
        req.params.id as string,
        requireUserId(req),
        'dislike',
      ),
    );
  };

  addReply = async (req: Request, res: Response): Promise<Response> => {
    const review = await reviewService.addReply(
      req.params.id as string,
      requireUserId(req),
      req.body as CreateReplyInput,
    );
    return sendSuccess(res, review, 201);
  };

  likeReply = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await reviewService.toggleReplyLike(
        req.params.id as string,
        req.params.replyId as string,
        requireUserId(req),
      ),
    );
  };

  removeReply = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await reviewService.removeReply(
        req.params.id as string,
        req.params.replyId as string,
        requireUserId(req),
      ),
    );
  };

  // ── Admin ────────────────────────────────────────────────────────────────

  adminList = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as AdminListReviewsQuery;
    const { data, meta } = await reviewService.adminList(query);
    return sendPaginated(res, data, meta);
  };

  adminCounts = async (_req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await reviewService.moderationCounts());
  };

  adminGetById = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await reviewService.getById(req.params.id as string));
  };

  moderate = async (req: Request, res: Response): Promise<Response> => {
    const review = await reviewService.moderate(
      req.params.id as string,
      requireUserId(req),
      req.body as ModerateReviewInput,
    );
    return sendSuccess(res, review);
  };

  bulkModerate = async (req: Request, res: Response): Promise<Response> => {
    const updated = await reviewService.bulkModerate(
      requireUserId(req),
      req.body as BulkModerateInput,
    );
    return sendSuccess(res, { updated });
  };

  setFeatured = async (req: Request, res: Response): Promise<Response> => {
    const { isFeatured } = req.body as FeatureReviewInput;
    return sendSuccess(
      res,
      await reviewService.setFeatured(req.params.id as string, isFeatured),
    );
  };

  /** The shop answering a buyer. Badged differently from a shopper's reply. */
  adminReply = async (req: Request, res: Response): Promise<Response> => {
    const review = await reviewService.addReply(
      req.params.id as string,
      requireUserId(req),
      req.body as CreateReplyInput,
      'seller',
    );
    return sendSuccess(res, review, 201);
  };

  adminRemoveReply = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await reviewService.removeReply(
        req.params.id as string,
        req.params.replyId as string,
        requireUserId(req),
        { asAdmin: true },
      ),
    );
  };

  adminRemove = async (req: Request, res: Response): Promise<Response> => {
    await reviewService.adminRemove(req.params.id as string);
    return sendNoContent(res);
  };

  resync = async (_req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, { products: await reviewService.resyncAllRatings() });
  };
}

export const reviewController = new ReviewController();
