import type { Request, Response } from 'express';
import { sendNoContent, sendSuccess } from '@utils/api-response';
import { categoryService } from './category.service';
import type {
  CategoryTreeQuery,
  CreateCategoryInput,
  ListCategoriesQuery,
  ReorderCategoriesInput,
  UpdateCategoryInput,
} from './category.schema';

export class CategoryController {
  /** Storefront: the taxonomy in one call, nested as deep as asked for. */
  tree = async (req: Request, res: Response): Promise<Response> => {
    const { depth } = req.query as unknown as CategoryTreeQuery;
    return sendSuccess(res, await categoryService.getTree(false, depth));
  };

  list = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as ListCategoriesQuery;
    return sendSuccess(res, await categoryService.list(query));
  };

  /** Powers the category landing page: the category, its children and its trail. */
  getBySlug = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await categoryService.getDetailBySlug(req.params.slug as string));
  };

  // ── Admin ────────────────────────────────────────────────────────────────

  /** Admin list: includes the inactive rows the storefront hides. */
  adminList = async (req: Request, res: Response): Promise<Response> => {
    const query = req.query as unknown as ListCategoriesQuery;
    return sendSuccess(res, await categoryService.list({ ...query, includeInactive: true }));
  };

  adminTree = async (req: Request, res: Response): Promise<Response> => {
    const { depth } = req.query as unknown as CategoryTreeQuery;
    return sendSuccess(res, await categoryService.getTree(true, depth));
  };

  getById = async (req: Request, res: Response): Promise<Response> => {
    return sendSuccess(res, await categoryService.getById(req.params.id as string));
  };

  create = async (req: Request, res: Response): Promise<Response> => {
    const category = await categoryService.create(req.body as CreateCategoryInput);
    return sendSuccess(res, category, 201);
  };

  update = async (req: Request, res: Response): Promise<Response> => {
    const category = await categoryService.update(
      req.params.id as string,
      req.body as UpdateCategoryInput,
    );
    return sendSuccess(res, category);
  };

  remove = async (req: Request, res: Response): Promise<Response> => {
    await categoryService.remove(req.params.id as string);
    return sendNoContent(res);
  };

  reorder = async (req: Request, res: Response): Promise<Response> => {
    await categoryService.reorder((req.body as ReorderCategoriesInput).ids);
    return sendNoContent(res);
  };
}

export const categoryController = new CategoryController();
