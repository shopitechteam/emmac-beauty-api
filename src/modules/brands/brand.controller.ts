import type { Request, Response } from 'express';
import { sendNoContent, sendSuccess } from '@utils/api-response';
import { brandService } from './brand.service';
import type { CreateBrandInput, ListBrandsQuery, UpdateBrandInput } from './brand.schema';

export class BrandController {
  list = async (req: Request, res: Response): Promise<Response> => {
    const { featured } = req.query as unknown as ListBrandsQuery;
    return sendSuccess(res, await brandService.list({ featured }));
  };

  getBySlug = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await brandService.getBySlug(req.params.slug as string));
  };

  // ── Admin ────────────────────────────────────────────────────────────────

  adminList = async (_req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await brandService.list({ includeInactive: true, withCounts: true }),
    );
  };

  getById = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await brandService.getById(req.params.id as string));
  };

  create = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await brandService.create(req.body as CreateBrandInput), 201);
  };

  update = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await brandService.update(req.params.id as string, req.body as UpdateBrandInput),
    );
  };

  remove = async (req: Request, res: Response): Promise<Response> => {
    await brandService.remove(req.params.id as string);
    return sendNoContent(res);
  };

  reorder = async (req: Request, res: Response): Promise<Response> => {
    await brandService.reorder((req.body as { ids: string[] }).ids);
    return sendNoContent(res);
  };
}

export const brandController = new BrandController();
