import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest';
import { UserModel } from '@modules/auth';
import { ProductDailyStatModel, ProductModel, productMetricsService } from '@modules/products';
import { API_PREFIX, createTestClient } from '../helpers';
import {
  clearTestDatabase,
  connectTestDatabase,
  disconnectTestDatabase,
} from '../helpers/database.helper';

const client = createTestClient();
const adminCredentials = { email: 'admin@emmac.co.ke', password: 'Password123' };

async function createAdmin(): Promise<string> {
  await client
    .post(`${API_PREFIX}/auth/register`)
    .send({ ...adminCredentials, firstName: 'Admin' });
  await UserModel.updateOne({ email: adminCredentials.email }, { roles: ['admin'] }).exec();
  const login = await client.post(`${API_PREFIX}/auth/admin/login`).send(adminCredentials);
  return login.body.data.tokens.accessToken as string;
}

function bearer(token: string) {
  return { Authorization: `Bearer ${token}` };
}

async function createCategory(token: string): Promise<string> {
  const response = await client
    .post(`${API_PREFIX}/admin/categories`)
    .set(bearer(token))
    .send({ name: 'Skincare' });
  return response.body.data.id as string;
}

let categoryId = '';

/** Creates an active product; `variants` controls price and sale state. */
async function makeProduct(
  token: string,
  name: string,
  variants: Array<Record<string, unknown>>,
  overrides: Record<string, unknown> = {},
) {
  const response = await client
    .post(`${API_PREFIX}/admin/products`)
    .set(bearer(token))
    .send({
      name,
      description: `${name} description.`,
      brand: 'The Ordinary',
      categoryId,
      status: 'active',
      variants,
      ...overrides,
    });
  return response.body.data;
}

async function makeCollection(token: string, body: Record<string, unknown>) {
  return client.post(`${API_PREFIX}/admin/collections`).set(bearer(token)).send(body);
}

beforeAll(async () => {
  await connectTestDatabase();
});

afterEach(async () => {
  await clearTestDatabase();
});

afterAll(async () => {
  await disconnectTestDatabase();
});

describe('product merchandising fields', () => {
  it('stamps publishedAt only when the product goes live', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const draft = await makeProduct(token, 'Draft Serum', [{ sku: 'D-1', price: 1000, stock: 5 }], {
      status: 'draft',
    });
    expect(draft.publishedAt).toBeNull();

    const live = await makeProduct(token, 'Live Serum', [{ sku: 'L-1', price: 1000, stock: 5 }]);
    expect(live.publishedAt).toBeTruthy();
  });

  it('stamps publishedAt on first publish and never re-stamps it', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const draft = await makeProduct(token, 'Draft Serum', [{ sku: 'D-1', price: 1000, stock: 5 }], {
      status: 'draft',
    });

    const published = await client
      .patch(`${API_PREFIX}/admin/products/${draft.id}`)
      .set(bearer(token))
      .send({ status: 'active' });
    const first = published.body.data.publishedAt;
    expect(first).toBeTruthy();

    // An unrelated edit must not send an old product back to "new arrivals".
    const edited = await client
      .patch(`${API_PREFIX}/admin/products/${draft.id}`)
      .set(bearer(token))
      .send({ name: 'Draft Serum (typo fixed)' });
    expect(edited.body.data.publishedAt).toBe(first);
  });

  it('derives an indexable sale state from the variants', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const onSale = await makeProduct(token, 'Discounted', [
      { sku: 'S-1', price: 1500, compareAtPrice: 2000, stock: 5 },
      { sku: 'S-2', price: 900, compareAtPrice: 3000, stock: 5 },
    ]);

    expect(onSale.isOnSale).toBe(true);
    // The deepest markdown across variants: 900 off 3000 is 70%.
    expect(onSale.maxDiscountPercent).toBe(70);

    const full = await makeProduct(token, 'Full Price', [{ sku: 'F-1', price: 1500, stock: 5 }]);
    expect(full.isOnSale).toBe(false);
    expect(full.maxDiscountPercent).toBe(0);
  });
});

describe(`GET ${API_PREFIX}/collections`, () => {
  it('creates an automatic shelf and lists it', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const created = await makeCollection(token, {
      name: 'New arrivals',
      rule: 'newest',
      ruleWindowDays: 30,
    });

    expect(created.status).toBe(201);
    expect(created.body.data.slug).toBe('new-arrivals');

    const list = await client.get(`${API_PREFIX}/collections`);
    expect(list.body.data).toHaveLength(1);
  });

  it('refuses an automatic shelf with no rule', async () => {
    const token = await createAdmin();

    const response = await makeCollection(token, { name: 'Nonsense', type: 'automatic' });

    expect(response.status).toBe(400);
  });

  it('requires the admin role to create a shelf', async () => {
    await createAdmin();
    const shopper = await client
      .post(`${API_PREFIX}/auth/register`)
      .send({ email: 'shopper@emmac.co.ke', password: 'Password123', firstName: 'S' });

    const response = await client
      .post(`${API_PREFIX}/admin/collections`)
      .set(bearer(shopper.body.data.tokens.accessToken))
      .send({ name: 'Mine', rule: 'newest' });

    expect(response.status).toBe(403);
  });
});

describe('automatic collection rules', () => {
  it('newest returns recently published products, newest first', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const first = await makeProduct(token, 'Older', [{ sku: 'O-1', price: 1000, stock: 5 }]);
    const second = await makeProduct(token, 'Newer', [{ sku: 'N-1', price: 1000, stock: 5 }]);

    // Backdate the first so the ordering is unambiguous.
    await ProductModel.updateOne(
      { _id: first.id },
      { $set: { publishedAt: new Date(Date.now() - 3 * 86_400_000) } },
    ).exec();

    await makeCollection(token, { name: 'New arrivals', rule: 'newest', ruleWindowDays: 30 });

    const response = await client.get(`${API_PREFIX}/collections/new-arrivals`);
    expect(response.body.data.products.map((p: { id: string }) => p.id)).toEqual([
      second.id,
      first.id,
    ]);
  });

  it('newest excludes products published outside the window', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const old = await makeProduct(token, 'Ancient', [{ sku: 'A-1', price: 1000, stock: 5 }]);
    await ProductModel.updateOne(
      { _id: old.id },
      { $set: { publishedAt: new Date(Date.now() - 90 * 86_400_000) } },
    ).exec();

    await makeCollection(token, { name: 'New arrivals', rule: 'newest', ruleWindowDays: 30 });

    const response = await client.get(`${API_PREFIX}/collections/new-arrivals`);
    expect(response.body.data.products).toHaveLength(0);
  });

  it('on_sale returns only discounted products, deepest discount first', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    await makeProduct(token, 'Full Price', [{ sku: 'F-1', price: 1000, stock: 5 }]);
    const small = await makeProduct(token, 'Small Discount', [
      { sku: 'SD-1', price: 900, compareAtPrice: 1000, stock: 5 },
    ]);
    const big = await makeProduct(token, 'Big Discount', [
      { sku: 'BD-1', price: 500, compareAtPrice: 2000, stock: 5 },
    ]);

    await makeCollection(token, { name: 'On sale now', slug: 'on-sale', rule: 'on_sale' });

    const response = await client.get(`${API_PREFIX}/collections/on-sale`);
    expect(response.body.data.products.map((p: { id: string }) => p.id)).toEqual([
      big.id,
      small.id,
    ]);
  });

  it('on_sale hides a promotion that has not started yet', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const future = new Date(Date.now() + 7 * 86_400_000).toISOString();
    await makeProduct(token, 'Scheduled Sale', [
      { sku: 'SS-1', price: 500, compareAtPrice: 2000, stock: 5, saleStartsAt: future },
    ]);

    await makeCollection(token, { name: 'On sale now', slug: 'on-sale', rule: 'on_sale' });

    const response = await client.get(`${API_PREFIX}/collections/on-sale`);
    expect(response.body.data.products).toHaveLength(0);
  });

  it('on_sale hides a promotion that has already ended', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const past = new Date(Date.now() - 86_400_000).toISOString();
    await makeProduct(token, 'Expired Sale', [
      { sku: 'ES-1', price: 500, compareAtPrice: 2000, stock: 5, saleEndsAt: past },
    ]);

    await makeCollection(token, { name: 'On sale now', slug: 'on-sale', rule: 'on_sale' });

    const response = await client.get(`${API_PREFIX}/collections/on-sale`);
    expect(response.body.data.products).toHaveLength(0);
  });

  it('best_selling ranks by units sold', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const slow = await makeProduct(token, 'Slow Mover', [{ sku: 'SM-1', price: 1000, stock: 50 }]);
    const fast = await makeProduct(token, 'Fast Mover', [{ sku: 'FM-1', price: 1000, stock: 50 }]);

    await productMetricsService.recordSale([
      { productId: slow.id, quantity: 2, lineTotal: 2000 },
    ]);
    await productMetricsService.recordSale([
      { productId: fast.id, quantity: 9, lineTotal: 9000 },
    ]);

    await makeCollection(token, { name: 'Bestsellers', rule: 'best_selling' });

    const response = await client.get(`${API_PREFIX}/collections/bestsellers`);
    expect(response.body.data.products.map((p: { id: string }) => p.id)).toEqual([
      fast.id,
      slow.id,
    ]);
    expect(response.body.data.products[0].unitsSold).toBe(9);
  });

  it('excludes drafts from every shelf', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    await makeProduct(token, 'Hidden Sale', [
      { sku: 'HS-1', price: 500, compareAtPrice: 2000, stock: 5 },
    ], { status: 'draft' });

    await makeCollection(token, { name: 'On sale now', slug: 'on-sale', rule: 'on_sale' });

    const response = await client.get(`${API_PREFIX}/collections/on-sale`);
    expect(response.body.data.products).toHaveLength(0);
  });
});

describe('trending', () => {
  it('scores recent demand and ranks by it', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const quiet = await makeProduct(token, 'Quiet', [{ sku: 'Q-1', price: 1000, stock: 50 }]);
    const hot = await makeProduct(token, 'Hot', [{ sku: 'H-1', price: 1000, stock: 50 }]);

    await productMetricsService.recordView(quiet.id);
    await productMetricsService.recordSale([{ productId: hot.id, quantity: 4, lineTotal: 4000 }]);

    const result = await productMetricsService.recomputeTrendingScores();
    expect(result.scored).toBe(2);

    await makeCollection(token, { name: 'Trending', rule: 'trending', ruleWindowDays: 7 });

    const response = await client.get(`${API_PREFIX}/collections/trending`);
    // A purchase outweighs a view, so the sold product leads.
    expect(response.body.data.products[0].id).toBe(hot.id);
  });

  it('drops a product that has gone quiet out of the window', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const stale = await makeProduct(token, 'Stale', [{ sku: 'ST-1', price: 1000, stock: 50 }]);
    await productMetricsService.recordSale([
      { productId: stale.id, quantity: 5, lineTotal: 5000 },
    ]);
    await productMetricsService.recomputeTrendingScores();

    // Push the activity outside the seven-day window.
    await ProductDailyStatModel.updateMany(
      {},
      { $set: { date: new Date(Date.now() - 30 * 86_400_000) } },
    ).exec();
    await productMetricsService.recomputeTrendingScores();

    await makeCollection(token, { name: 'Trending', rule: 'trending', ruleWindowDays: 7 });

    const response = await client.get(`${API_PREFIX}/collections/trending`);
    expect(response.body.data.products).toHaveLength(0);
  });

  it('writes a daily row per product per day', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);
    const product = await makeProduct(token, 'Tracked', [{ sku: 'T-1', price: 1000, stock: 50 }]);

    await productMetricsService.recordView(product.id);
    await productMetricsService.recordView(product.id);
    await productMetricsService.recordSale([
      { productId: product.id, quantity: 3, lineTotal: 3000 },
    ]);

    const rows = await ProductDailyStatModel.find({ product: product.id }).exec();
    // Two views and a sale on the same day share one row.
    expect(rows).toHaveLength(1);
    expect(rows[0]?.views).toBe(2);
    expect(rows[0]?.unitsSold).toBe(3);
    expect(rows[0]?.revenue).toBe(3000);
  });

  it('reverses demand when an order is cancelled', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);
    const product = await makeProduct(token, 'Returned', [{ sku: 'R-1', price: 1000, stock: 50 }]);

    const line = { productId: product.id, quantity: 4, lineTotal: 4000 };
    await productMetricsService.recordSale([line]);
    await productMetricsService.reverseSale([line]);

    const doc = await ProductModel.findById(product.id).exec();
    expect(doc?.stats.unitsSold).toBe(0);
    expect(doc?.stats.orderCount).toBe(0);
  });
});

describe('manual collections and pinning', () => {
  it('returns a manual shelf in the order the merchandiser set', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const a = await makeProduct(token, 'Alpha', [{ sku: 'A-1', price: 1000, stock: 5 }]);
    const b = await makeProduct(token, 'Bravo', [{ sku: 'B-1', price: 1000, stock: 5 }]);

    await makeCollection(token, {
      name: 'Editor picks',
      type: 'manual',
      members: [b.id, a.id],
    });

    const response = await client.get(`${API_PREFIX}/collections/editor-picks`);
    expect(response.body.data.products.map((p: { id: string }) => p.id)).toEqual([b.id, a.id]);
  });

  it('puts a pinned product at the front of an automatic shelf', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const small = await makeProduct(token, 'Small Discount', [
      { sku: 'SD-1', price: 900, compareAtPrice: 1000, stock: 5 },
    ]);
    const big = await makeProduct(token, 'Big Discount', [
      { sku: 'BD-1', price: 500, compareAtPrice: 2000, stock: 5 },
    ]);

    await makeCollection(token, {
      name: 'On sale now',
      slug: 'on-sale',
      rule: 'on_sale',
      // The rule would rank the deeper discount first; the pin overrides it.
      pinned: [small.id],
    });

    const response = await client.get(`${API_PREFIX}/collections/on-sale`);
    expect(response.body.data.products.map((p: { id: string }) => p.id)).toEqual([
      small.id,
      big.id,
    ]);
  });

  it('does not repeat a pinned product further down the shelf', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);

    const pinned = await makeProduct(token, 'Pinned', [
      { sku: 'P-1', price: 500, compareAtPrice: 2000, stock: 5 },
    ]);

    await makeCollection(token, { name: 'On sale now', slug: 'on-sale', rule: 'on_sale', pinned: [pinned.id] });

    const response = await client.get(`${API_PREFIX}/collections/on-sale`);
    expect(response.body.data.products).toHaveLength(1);
  });
});

describe('pinning from the catalogue', () => {
  it('pins a product to a shelf and reports it back', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);
    const product = await makeProduct(token, 'Hero', [{ sku: 'H-1', price: 1000, stock: 5 }]);
    const shelf = await makeCollection(token, { name: 'Bestsellers', rule: 'best_selling' });

    const pinned = await client
      .post(`${API_PREFIX}/admin/collections/${shelf.body.data.id}/pin`)
      .set(bearer(token))
      .send({ productId: product.id });

    expect(pinned.status).toBe(200);

    // The shelf shows it even though it has sold nothing.
    const shelfNow = await client.get(`${API_PREFIX}/collections/bestsellers`);
    expect(shelfNow.body.data.products.map((p: { id: string }) => p.id)).toEqual([product.id]);

    // And the catalogue row can read its current state in one call.
    const state = await client
      .get(`${API_PREFIX}/admin/collections/pins/${product.id}`)
      .set(bearer(token));
    expect(state.body.data.collectionIds).toEqual([shelf.body.data.id]);
  });

  it('is idempotent, so pinning twice does not duplicate', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);
    const product = await makeProduct(token, 'Hero', [{ sku: 'H-1', price: 1000, stock: 5 }]);
    const shelf = await makeCollection(token, { name: 'Bestsellers', rule: 'best_selling' });

    for (let i = 0; i < 2; i += 1) {
      await client
        .post(`${API_PREFIX}/admin/collections/${shelf.body.data.id}/pin`)
        .set(bearer(token))
        .send({ productId: product.id });
    }

    const shelfNow = await client.get(`${API_PREFIX}/collections/bestsellers`);
    expect(shelfNow.body.data.products).toHaveLength(1);
  });

  it('unpins a product again', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);
    const product = await makeProduct(token, 'Hero', [{ sku: 'H-1', price: 1000, stock: 5 }]);
    const shelf = await makeCollection(token, { name: 'Bestsellers', rule: 'best_selling' });

    await client
      .post(`${API_PREFIX}/admin/collections/${shelf.body.data.id}/pin`)
      .set(bearer(token))
      .send({ productId: product.id });
    await client
      .delete(`${API_PREFIX}/admin/collections/${shelf.body.data.id}/pin/${product.id}`)
      .set(bearer(token));

    const state = await client
      .get(`${API_PREFIX}/admin/collections/pins/${product.id}`)
      .set(bearer(token));
    expect(state.body.data.collectionIds).toEqual([]);
  });

  it('refuses to pin a product that does not exist', async () => {
    const token = await createAdmin();
    const shelf = await makeCollection(token, { name: 'Bestsellers', rule: 'best_selling' });

    const response = await client
      .post(`${API_PREFIX}/admin/collections/${shelf.body.data.id}/pin`)
      .set(bearer(token))
      .send({ productId: '507f1f77bcf86cd799439011' });

    expect(response.status).toBe(404);
  });

  it('requires the admin role to pin', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);
    const product = await makeProduct(token, 'Hero', [{ sku: 'H-1', price: 1000, stock: 5 }]);
    const shelf = await makeCollection(token, { name: 'Bestsellers', rule: 'best_selling' });

    const shopper = await client
      .post(`${API_PREFIX}/auth/register`)
      .send({ email: 'shopper@emmac.co.ke', password: 'Password123', firstName: 'S' });

    const response = await client
      .post(`${API_PREFIX}/admin/collections/${shelf.body.data.id}/pin`)
      .set(bearer(shopper.body.data.tokens.accessToken))
      .send({ productId: product.id });

    expect(response.status).toBe(403);
  });
});

describe(`GET ${API_PREFIX}/collections/home`, () => {
  it('returns every live shelf with its products in one call', async () => {
    const token = await createAdmin();
    categoryId = await createCategory(token);
    await makeProduct(token, 'Anything', [
      { sku: 'X-1', price: 500, compareAtPrice: 2000, stock: 5 },
    ]);

    await makeCollection(token, { name: 'On sale now', slug: 'on-sale', rule: 'on_sale', position: 1 });
    await makeCollection(token, { name: 'New arrivals', rule: 'newest', position: 0 });

    const response = await client.get(`${API_PREFIX}/collections/home`);

    expect(response.status).toBe(200);
    // Ordered by `position`, which is what the home page renders down the page.
    expect(response.body.data.map((c: { slug: string }) => c.slug)).toEqual([
      'new-arrivals',
      'on-sale',
    ]);
    expect(response.body.data[1].products).toHaveLength(1);
  });

  it('hides an inactive shelf from the storefront', async () => {
    const token = await createAdmin();
    const created = await makeCollection(token, { name: 'Draft shelf', rule: 'newest' });

    await client
      .patch(`${API_PREFIX}/admin/collections/${created.body.data.id}`)
      .set(bearer(token))
      .send({ isActive: false });

    const response = await client.get(`${API_PREFIX}/collections/home`);
    expect(response.body.data).toHaveLength(0);

    // The admin still sees it, or it could never be switched back on.
    const admin = await client.get(`${API_PREFIX}/admin/collections`).set(bearer(token));
    expect(admin.body.data).toHaveLength(1);
  });
});
