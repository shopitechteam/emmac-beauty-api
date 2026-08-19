import { describe, expect, it } from 'vitest';
import { buildPaginationMeta, normalizePagination } from '@utils/pagination';

describe('normalizePagination', () => {
  it('applies defaults when nothing is supplied', () => {
    expect(normalizePagination()).toEqual({ page: 1, limit: 20, skip: 0 });
  });

  it('computes skip from page and limit', () => {
    expect(normalizePagination({ page: 3, limit: 25 })).toEqual({ page: 3, limit: 25, skip: 50 });
  });

  it('caps the limit so one caller cannot ask for the whole collection', () => {
    expect(normalizePagination({ page: 1, limit: 5_000 }).limit).toBe(100);
  });

  it('clamps out-of-range paging rather than producing a negative skip', () => {
    expect(normalizePagination({ page: -4, limit: 0 })).toEqual({ page: 1, limit: 1, skip: 0 });
  });
});

describe('buildPaginationMeta', () => {
  it('describes a middle page', () => {
    expect(buildPaginationMeta(95, 2, 20)).toEqual({
      total: 95,
      page: 2,
      limit: 20,
      pages: 5,
      hasNextPage: true,
      hasPreviousPage: true,
    });
  });

  it('reports no next page on the last page', () => {
    expect(buildPaginationMeta(40, 2, 20).hasNextPage).toBe(false);
  });

  it('handles an empty result set', () => {
    expect(buildPaginationMeta(0, 1, 20)).toMatchObject({
      pages: 0,
      hasNextPage: false,
      hasPreviousPage: false,
    });
  });
});
