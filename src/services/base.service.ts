import type { BaseRepository } from '@repositories/base.repository';
import type { PaginatedResult, PaginationParams } from '@/types/api.types';
import type { FilterQuery } from 'mongoose';

/**
 * Optional starting point for module services: it wires a repository and
 * forwards the handful of operations that never carry business rules.
 *
 * Services own business logic; repositories own data access. A module is free
 * to skip this base entirely when it has nothing in common with it.
 */
export abstract class BaseService<T> {
  protected constructor(protected readonly repository: BaseRepository<T>) {}

  async findById(id: string): Promise<T | null> {
    return this.repository.findById(id);
  }

  async findPaginated(
    filter: FilterQuery<T> = {},
    pagination: Partial<PaginationParams> = {},
  ): Promise<PaginatedResult<T>> {
    return this.repository.findPaginated(filter, pagination);
  }

  async exists(filter: FilterQuery<T>): Promise<boolean> {
    return this.repository.exists(filter);
  }
}
