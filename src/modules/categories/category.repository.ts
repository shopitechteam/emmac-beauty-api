import type { FilterQuery, HydratedDocument } from 'mongoose';
import { BaseRepository } from '@repositories/base.repository';
import { CategoryModel, type Category } from './category.model';

export class CategoryRepository extends BaseRepository<Category> {
  constructor() {
    super(CategoryModel);
  }

  findBySlug(slug: string): Promise<HydratedDocument<Category> | null> {
    return this.model.findOne({ slug: slug.toLowerCase() }).exec();
  }

  /** Slug uniqueness check that can exclude the row being edited. */
  async slugTaken(slug: string, exceptId?: string): Promise<boolean> {
    const filter: FilterQuery<Category> = { slug: slug.toLowerCase() };
    if (exceptId) filter._id = { $ne: exceptId };
    return (await this.model.countDocuments(filter).exec()) > 0;
  }

  /**
   * Every category in display order, in one query.
   *
   * The tree is assembled in the service rather than with $graphLookup or a
   * query per parent: the taxonomy is two levels and a few dozen rows, so one
   * indexed find beats N round trips by a wide margin.
   */
  findAllOrdered(filter: FilterQuery<Category> = {}): Promise<HydratedDocument<Category>[]> {
    return this.model.find(filter).sort({ level: 1, position: 1, name: 1 }).exec();
  }

  findChildren(parentId: string): Promise<HydratedDocument<Category>[]> {
    return this.model.find({ parent: parentId }).sort({ position: 1, name: 1 }).exec();
  }

  countChildren(parentId: string): Promise<number> {
    return this.model.countDocuments({ parent: parentId }).exec();
  }

  /** Next free position at a level, so a new category lands at the end. */
  async nextPosition(parentId: string | null): Promise<number> {
    const last = await this.model
      .findOne({ parent: parentId })
      .sort({ position: -1 })
      .select('position')
      .exec();
    return (last?.position ?? -1) + 1;
  }
}

export const categoryRepository = new CategoryRepository();
