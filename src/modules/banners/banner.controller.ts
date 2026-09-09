import type { Request, Response } from 'express';
import { sendNoContent, sendSuccess } from '@utils/api-response';
import { bannerService } from './banner.service';
import type {
  CreateBannerInput,
  ListBannersQuery,
  ReorderBannersInput,
  UpdateBannerInput,
} from './banner.schema';

export class BannerController {
  /** Storefront: only what is live right now. */
  list = async (req: Request, res: Response): Promise<Response> => {
    const { placement } = req.query as unknown as ListBannersQuery;
    return sendSuccess(res, await bannerService.listPublic(placement));
  };

  // ── Admin ────────────────────────────────────────────────────────────────

  adminList = async (req: Request, res: Response): Promise<Response> => {
    const { placement } = req.query as unknown as ListBannersQuery;
    return sendSuccess(res, await bannerService.listAll(placement));
  };

  getById = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await bannerService.getById(req.params.id as string));
  };

  create = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await bannerService.create(req.body as CreateBannerInput), 201);
  };

  update = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await bannerService.update(req.params.id as string, req.body as UpdateBannerInput),
    );
  };

  remove = async (req: Request, res: Response): Promise<Response> => {
    await bannerService.remove(req.params.id as string);
    return sendNoContent(res);
  };

  reorder = async (req: Request, res: Response): Promise<Response> => {
    await bannerService.reorder((req.body as ReorderBannersInput).ids);
    return sendNoContent(res);
  };
}

export const bannerController = new BannerController();
