import type { Request, Response } from 'express';
import { sendNoContent, sendSuccess } from '@utils/api-response';
import { collectionService } from './collection.service';
import type {
  CollectionQuery,
  PinProductInput,
  CreateCollectionInput,
  ReorderCollectionsInput,
  UpdateCollectionInput,
} from './collection.schema';

export class CollectionController {
  /** The shelves themselves, without their products. */
  list = async (_req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await collectionService.list());
  };

  /**
   * Every live shelf with its products — the home page's single call.
   */
  home = async (req: Request, res: Response): Promise<Response> => {
    const { limit } = req.query as unknown as CollectionQuery;
    return sendSuccess(res, await collectionService.homeShelves({ limit }));
  };

  getBySlug = async (req: Request, res: Response): Promise<Response> => {
    const { limit } = req.query as unknown as CollectionQuery;
    return sendSuccess(
      res,
      await collectionService.getBySlug(req.params.slug as string, { limit }),
    );
  };

  // ── Admin ────────────────────────────────────────────────────────────────

  adminList = async (_req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await collectionService.list({ includeInactive: true }));
  };

  create = async (req: Request, res: Response): Promise<Response> => {
    const collection = await collectionService.create(req.body as CreateCollectionInput);
    return sendSuccess(res, collection, 201);
  };

  update = async (req: Request, res: Response): Promise<Response> => {
    const collection = await collectionService.update(
      req.params.id as string,
      req.body as UpdateCollectionInput,
    );
    return sendSuccess(res, collection);
  };

  remove = async (req: Request, res: Response): Promise<Response> => {
    await collectionService.remove(req.params.id as string);
    return sendNoContent(res);
  };

  /** Pins a product to the front of a shelf. */
  pin = async (req: Request, res: Response): Promise<Response> => {
    const { productId } = req.body as PinProductInput;
    return sendSuccess(
      res,
      await collectionService.pinProduct(req.params.id as string, productId),
    );
  };

  unpin = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await collectionService.unpinProduct(
        req.params.id as string,
        req.params.productId as string,
      ),
    );
  };

  /** Which shelves a product is pinned to, for the catalogue row's state. */
  shelvesForProduct = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, {
      collectionIds: await collectionService.shelvesForProduct(
        req.params.productId as string,
      ),
    });
  };

  reorder = async (req: Request, res: Response): Promise<Response> => {
    await collectionService.reorder((req.body as ReorderCollectionsInput).ids);
    return sendNoContent(res);
  };
}

export const collectionController = new CollectionController();
