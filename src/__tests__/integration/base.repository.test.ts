import { Schema, model, type Model } from 'mongoose';
import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';
import { BaseRepository } from '@repositories/base.repository';
import { clearTestDatabase, connectTestDatabase, disconnectTestDatabase } from '../helpers';

/**
 * Integration test against a real (in-memory) MongoDB.
 *
 * The fixture below is a throwaway model that exists only to prove the shared
 * repository behaviour every business repository will inherit — it is not a
 * business model.
 */
interface Widget extends Timestamps {
  name: string;
  price: number;
}

const widgetSchema = new Schema<Widget>(
  {
    name: { type: String, required: true },
    price: { type: Number, required: true },
  },
  baseSchemaOptions,
);

let WidgetModel: Model<Widget>;

class WidgetRepository extends BaseRepository<Widget> {
  constructor(widgetModel: Model<Widget>) {
    super(widgetModel);
  }
}

let repository: WidgetRepository;

beforeAll(async () => {
  await connectTestDatabase();
  WidgetModel = model<Widget>('Widget', widgetSchema);
  repository = new WidgetRepository(WidgetModel);
});

afterEach(async () => {
  await clearTestDatabase();
});

afterAll(async () => {
  await disconnectTestDatabase();
});

describe('BaseRepository', () => {
  it('creates a document and stamps it with timestamps', async () => {
    const widget = await repository.create({ name: 'Vitamin C Serum', price: 2500 });

    expect(widget.id).toBeTruthy();
    expect(widget.createdAt).toBeInstanceOf(Date);
    expect(widget.updatedAt).toBeInstanceOf(Date);
  });

  it('serializes to JSON with a string id and no Mongo internals', async () => {
    const widget = await repository.create({ name: 'Cleanser', price: 1200 });
    const json = widget.toJSON() as Record<string, unknown>;

    expect(typeof json.id).toBe('string');
    expect(json._id).toBeUndefined();
    expect(json.__v).toBeUndefined();
  });

  it('finds a document by id and returns null for a missing one', async () => {
    const created = await repository.create({ name: 'Toner', price: 900 });

    expect(await repository.findById(created.id)).not.toBeNull();
    expect(await repository.findById('507f1f77bcf86cd799439011')).toBeNull();
  });

  it('updates a document and returns the new version', async () => {
    const created = await repository.create({ name: 'Mask', price: 500 });
    const updated = await repository.updateById(created.id, { price: 750 });

    expect(updated?.price).toBe(750);
  });

  it('deletes a document and reports whether anything was removed', async () => {
    const created = await repository.create({ name: 'Balm', price: 300 });

    expect(await repository.deleteById(created.id)).toBe(true);
    expect(await repository.deleteById(created.id)).toBe(false);
  });

  it('paginates with accurate metadata', async () => {
    await repository.insertMany(
      Array.from({ length: 25 }, (_, index) => ({ name: `Widget ${index}`, price: index })),
    );

    const page = await repository.findPaginated({}, { page: 2, limit: 10 });

    expect(page.data).toHaveLength(10);
    expect(page.meta).toMatchObject({
      total: 25,
      page: 2,
      limit: 10,
      pages: 3,
      hasNextPage: true,
      hasPreviousPage: true,
    });
  });

  it('applies the filter to both the page and its total', async () => {
    await repository.insertMany([
      { name: 'Cheap', price: 100 },
      { name: 'Mid', price: 500 },
      { name: 'Expensive', price: 5000 },
    ]);

    const page = await repository.findPaginated({ price: { $gte: 500 } }, { page: 1, limit: 10 });

    expect(page.meta.total).toBe(2);
    expect(page.data).toHaveLength(2);
  });

  it('checks existence and counts without loading documents', async () => {
    await repository.create({ name: 'Oil', price: 1500 });

    expect(await repository.exists({ name: 'Oil' })).toBe(true);
    expect(await repository.exists({ name: 'Nothing' })).toBe(false);
    expect(await repository.count()).toBe(1);
  });

  it('runs an aggregation pipeline', async () => {
    await repository.insertMany([
      { name: 'A', price: 100 },
      { name: 'B', price: 300 },
    ]);

    const [result] = await repository.aggregate<{ total: number }>([
      { $group: { _id: null, total: { $sum: '$price' } } },
    ]);

    expect(result?.total).toBe(400);
  });
});
