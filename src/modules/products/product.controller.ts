import type { Request, Response } from 'express';
import { sendNoContent, sendPaginated, sendSuccess } from '@utils/api-response';
import { productService } from './product.service';
import type {
  AdjustStockInput,
  AdminListProductsQuery,
  CreateProductInput,
  ListProductsQuery,
  UpdateProductInput,
} from './product.schema';

export class ProductController {
  /** Storefront grids and rails. Active products only. */
  list = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as ListProductsQuery;
    const { data, meta } = await productService.list(query);
    return sendPaginated(res, data, meta);
  };

  getBySlug = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(
      res,
      await productService.getBySlug(req.params.slug as string, { trackView: true }),
    );
  };

  // ── Admin ────────────────────────────────────────────────────────────────

  /** Admin list: drafts and archived rows included. */
  adminList = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as AdminListProductsQuery;
    const { data, meta } = await productService.list(query, { includeHidden: true });
    return sendPaginated(res, data, meta);
  };

  getById = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await productService.getById(req.params.id as string));
  };

  create = async (req: Request, res: Response): Promise<Response> => {
    const product = await productService.create(req.body as CreateProductInput);
    return sendSuccess(res, product, 201);
  };

  update = async (req: Request, res: Response): Promise<Response> => {
    const product = await productService.update(
      req.params.id as string,
      req.body as UpdateProductInput,
    );
    return sendSuccess(res, product);
  };

  remove = async (req: Request, res: Response): Promise<Response> => {
    await productService.remove(req.params.id as string);
    return sendNoContent(res);
  };

  adjustStock = async (req: Request, res: Response): Promise<Response> => {
    const { variantId, delta } = req.body as AdjustStockInput;
    const product = await productService.adjustStock(req.params.id as string, variantId, delta);
    return sendSuccess(res, product);
  };
}

export const productController = new ProductController();
