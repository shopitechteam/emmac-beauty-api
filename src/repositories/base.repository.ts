import type {
  FilterQuery,
  HydratedDocument,
  Model,
  PipelineStage,
  ProjectionType,
  QueryOptions,
  SortOrder,
  UpdateQuery,
} from 'mongoose';
import type { PaginatedResult, PaginationParams } from '@/types/api.types';
import { buildPaginationMeta, normalizePagination } from '@utils/pagination';

/**
 * Generic data-access base for module repositories.
 *
 * This is the only layer that talks to Mongoose. Services call repositories;
 * controllers never do. Repositories hold queries, not business rules.
 */
export abstract class BaseRepository<T> {
  protected constructor(protected readonly model: Model<T>) {}

  async findById(id: string, projection?: ProjectionType<T>): Promise<HydratedDocument<T> | null> {
    return this.model.findById(id, projection).exec();
  }

  async findOne(
    filter: FilterQuery<T>,
    projection?: ProjectionType<T>,
  ): Promise<HydratedDocument<T> | null> {
    return this.model.findOne(filter, projection).exec();
  }

  async findMany(
    filter: FilterQuery<T> = {},
    options: QueryOptions<T> = {},
  ): Promise<HydratedDocument<T>[]> {
    return this.model.find(filter, null, options).exec();
  }

  /**
   * Offset paging. The count runs in parallel with the page query, so a list
   * endpoint costs one round trip's worth of latency rather than two.
   */
  async findPaginated(
    filter: FilterQuery<T> = {},
    pagination: Partial<PaginationParams> = {},
    sort: Record<string, SortOrder> = { createdAt: -1 },
  ): Promise<PaginatedResult<HydratedDocument<T>>> {
    const { page, limit, skip } = normalizePagination(pagination);

    const [data, total] = await Promise.all([
      this.model.find(filter).sort(sort).skip(skip).limit(limit).exec(),
      this.model.countDocuments(filter).exec(),
    ]);

    return {
      // sort/skip/limit widen the query's result type; the documents are the
      // model's own, so the narrowing back to HydratedDocument<T> is safe.
      data: data as HydratedDocument<T>[],
      meta: buildPaginationMeta(total, page, limit),
    };
  }

  async create(data: Partial<T>): Promise<HydratedDocument<T>> {
    const doc = new this.model(data);
    return (await doc.save()) as HydratedDocument<T>;
  }

  async insertMany(data: Partial<T>[]): Promise<HydratedDocument<T>[]> {
    return this.model.insertMany(data) as unknown as Promise<HydratedDocument<T>[]>;
  }

  async updateById(
    id: string,
    update: UpdateQuery<T>,
    options: QueryOptions<T> = {},
  ): Promise<HydratedDocument<T> | null> {
    return this.model.findByIdAndUpdate(id, update, { new: true, ...options }).exec();
  }

  async updateOne(
    filter: FilterQuery<T>,
    update: UpdateQuery<T>,
    options: QueryOptions<T> = {},
  ): Promise<HydratedDocument<T> | null> {
    return this.model.findOneAndUpdate(filter, update, { new: true, ...options }).exec();
  }

  async deleteById(id: string): Promise<boolean> {
    const result = await this.model.findByIdAndDelete(id).exec();
    return result !== null;
  }

  async deleteMany(filter: FilterQuery<T>): Promise<number> {
    const result = await this.model.deleteMany(filter).exec();
    return result.deletedCount ?? 0;
  }

  /** Existence check via a covered index lookup rather than a full document read. */
  async exists(filter: FilterQuery<T>): Promise<boolean> {
    return (await this.model.exists(filter).exec()) !== null;
  }

  async count(filter: FilterQuery<T> = {}): Promise<number> {
    return this.model.countDocuments(filter).exec();
  }

  /** Aggregation pipeline. The caller declares the row shape it expects. */
  async aggregate<R>(pipeline: PipelineStage[]): Promise<R[]> {
    return this.model.aggregate<R>(pipeline).exec();
  }
}
