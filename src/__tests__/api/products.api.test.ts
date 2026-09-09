import { afterAll, afterEach, beforeAll, describe, expect, it } from 'vitest';
import { UserModel } from '@modules/auth';
import { API_PREFIX, createTestClient } from '../helpers';
import {
  clearTestDatabase,
  connectTestDatabase,
  disconnectTestDatabase,
} from '../helpers/database.helper';

const client = createTestClient();

const adminCredentials = { email: 'admin@emmac.co.ke', password: 'Password123' };
const customerCredentials = { email: 'shopper@emmac.co.ke', password: 'Password123' };

async function createAdmin(): Promise<string> {
  await client.post(`${API_PREFIX}/auth/register`).send({
    ...adminCredentials,
    firstName: 'Admin',
  });
  await UserModel.updateOne({ email: adminCredentials.email }, { roles: ['admin'] }).exec();

  const login = await client.post(`${API_PREFIX}/auth/admin/login`).send(adminCredentials);
  return login.body.data.tokens.accessToken as string;
}

async function createCustomerToken(): Promise<string> {
  const register = await client.post(`${API_PREFIX}/auth/register`).send({
    ...customerCredentials,
    firstName: 'Shopper',
  });
  return register.body.data.tokens.accessToken as string;
}

function asAdmin(token: string) {
  return { Authorization: `Bearer ${token}` };
}

async function createCategory(token: string, name = 'Skincare'): Promise<string> {
  const response = await client
    .post(`${API_PREFIX}/admin/categories`)
    .set(asAdmin(token))
    .send({ name });
  return response.body.data.id as string;
}

/** A minimal valid product body; images are omitted so nothing touches R2. */
function productBody(categoryId: string, overrides: Record<string, unknown> = {}) {
  return {
    name: 'Vitamin C Brightening Serum',
    description: 'A daily brightening serum with 15% L-ascorbic acid.',
    brand: 'The Ordinary',
    categoryId,
    variants: [
      { sku: 'VC-30', price: 2500, stock: 10, attributes: [{ name: 'Size', value: '30ml' }] },
      { sku: 'VC-60', price: 4200, stock: 3, attributes: [{ name: 'Size', value: '60ml' }] },
    ],
    status: 'active',
    ...overrides,
  };
}

async function createProduct(
  token: string,
  categoryId: string,
  overrides: Record<string, unknown> = {},
) {
  return client
    .post(`${API_PREFIX}/admin/products`)
    .set(asAdmin(token))
    .send(productBody(categoryId, overrides));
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

describe(`POST ${API_PREFIX}/admin/products`, () => {
  it('creates a product and derives the price range from its variants', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId);

    expect(response.status).toBe(201);
    expect(response.body.data).toMatchObject({
      name: 'Vitamin C Brightening Serum',
      slug: 'vitamin-c-brightening-serum',
      brand: 'The Ordinary',
      brandSlug: 'the-ordinary',
      minPrice: 2500,
      maxPrice: 4200,
      inStock: true,
    });
    expect(response.body.data.variants).toHaveLength(2);
  });

  it('reports the low-stock state for a variant under its threshold', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId);
    const [thirtyMl, sixtyMl] = response.body.data.variants;

    expect(thirtyMl.stockState).toBe('in');
    // Stock 3 against the default threshold of 5.
    expect(sixtyMl.stockState).toBe('low');
  });

  it('distinguishes an on-request variant from one that is simply out', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId, {
      variants: [
        { sku: 'OUT-1', price: 1000, stock: 0 },
        { sku: 'REQ-1', price: 1200, stock: 0, isOnRequest: true },
      ],
    });

    const [out, onRequest] = response.body.data.variants;
    expect(out.stockState).toBe('out');
    expect(onRequest.stockState).toBe('onRequest');
    // On-request stock is still sellable, so the product is not out of stock.
    expect(response.body.data.inStock).toBe(true);
  });

  it('computes the discount from compareAtPrice', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId, {
      variants: [{ sku: 'SALE-1', price: 1500, compareAtPrice: 2000, stock: 5 }],
    });

    expect(response.body.data.variants[0]).toMatchObject({
      discount: 500,
      discountPercent: 25,
    });
  });

  it('gives a variant with no clip a null video', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId);

    // Null rather than absent, so a client can tell "no clip" from "not asked".
    // Media hangs off variants now, so this is asked of the variant.
    expect(response.body.data.variants[0].video).toBeNull();
    expect(response.status).toBe(201);
  });

  it('reports no hero image until a variant has one', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId);

    // Products own no gallery of their own; the hero is borrowed from the
    // first variant that has a picture, and none of them do here.
    expect(response.body.data.heroImageUrl).toBe('');
  });

  it('reports hasVideo on the card shape', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);

    const response = await client.get(`${API_PREFIX}/products`);

    // A grid badges the card from this without fetching the whole product.
    expect(response.body.data.items[0].hasVideo).toBe(false);
  });

  it("refuses a variant video key that was never uploaded", async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId, {
      variants: [
        {
          sku: 'VC-30',
          price: 2500,
          stock: 10,
          attributes: [],
          videoKey: 'products/not-a-real-upload.mp4',
        },
      ],
    });

    // The key is checked against R2, so an invented one cannot be stored.
    expect(response.status).toBe(400);
  });

  it('refuses a poster with no clip behind it', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId, {
      variants: [
        {
          sku: 'VC-30',
          price: 2500,
          stock: 10,
          attributes: [],
          videoPosterKey: 'products/poster.jpg',
        },
      ],
    });

    expect(response.status).toBe(422);
  });

  it('rejects a was-price that is not above the price', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId, {
      variants: [{ sku: 'BAD-1', price: 2000, compareAtPrice: 1500, stock: 1 }],
    });

    expect(response.status).toBe(422);
  });

  it('rejects a product with no variants', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId, { variants: [] });

    expect(response.status).toBe(422);
  });

  it('rejects a fractional price', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId, {
      variants: [{ sku: 'FRAC-1', price: 1999.99, stock: 1 }],
    });

    expect(response.status).toBe(422);
  });

  it('refuses a SKU already used by another product', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);

    const response = await createProduct(token, categoryId, {
      name: 'Another Serum',
      variants: [{ sku: 'VC-30', price: 999, stock: 1 }],
    });

    expect(response.status).toBe(409);
  });

  it('refuses a SKU repeated inside the same product', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);

    const response = await createProduct(token, categoryId, {
      variants: [
        { sku: 'DUP-1', price: 100, stock: 1 },
        { sku: 'DUP-1', price: 200, stock: 1 },
      ],
    });

    expect(response.status).toBe(400);
  });

  it('refuses a category that does not exist', async () => {
    const token = await createAdmin();

    const response = await createProduct(token, '507f1f77bcf86cd799439011');

    expect(response.status).toBe(400);
  });

  it('requires the admin role', async () => {
    const adminToken = await createAdmin();
    const categoryId = await createCategory(adminToken);
    const customerToken = await createCustomerToken();

    const response = await client
      .post(`${API_PREFIX}/admin/products`)
      .set(asAdmin(customerToken))
      .send(productBody(categoryId));

    expect(response.status).toBe(403);
  });
});

describe(`GET ${API_PREFIX}/products`, () => {
  it('lists active products with pagination meta', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);

    const response = await client.get(`${API_PREFIX}/products`);

    expect(response.status).toBe(200);
    expect(response.body.data.items).toHaveLength(1);
    expect(response.body.data.meta).toMatchObject({ total: 1, page: 1 });
  });

  it('hides draft products from the storefront', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId, { status: 'draft' });

    const response = await client.get(`${API_PREFIX}/products`);

    expect(response.body.data.items).toHaveLength(0);
  });

  /**
   * `ids` backs the shelves whose membership lives in the browser — recently
   * viewed and saved — which would otherwise need a request per product.
   */
  describe('?ids=', () => {
    /**
     * SKUs are unique across the whole catalogue, so a second product built
     * from the shared helper needs its own — otherwise the create 409s and the
     * test silently measures a catalogue with one product in it.
     */
    function otherProduct(name: string, prefix: string) {
      return {
        name,
        variants: [
          {
            sku: `${prefix}-30`,
            price: 2500,
            stock: 10,
            attributes: [{ name: 'Size', value: '30ml' }],
          },
        ],
      };
    }

    it('returns only the products asked for', async () => {
      const token = await createAdmin();
      const categoryId = await createCategory(token);
      const wanted = await createProduct(token, categoryId);
      const ignored = await createProduct(
        token,
        categoryId,
        otherProduct('Ignored Serum', 'IGN'),
      );

      // Both really exist, so the filter is doing the work here.
      expect(ignored.status).toBe(201);

      const response = await client.get(
        `${API_PREFIX}/products?ids=${wanted.body.data.id}`,
      );

      expect(response.body.data.items).toHaveLength(1);
      expect(response.body.data.items[0].id).toBe(wanted.body.data.id);
    });

    it('accepts several ids at once', async () => {
      const token = await createAdmin();
      const categoryId = await createCategory(token);
      const first = await createProduct(token, categoryId);
      const second = await createProduct(
        token,
        categoryId,
        otherProduct('Second Serum', 'SEC'),
      );

      const response = await client.get(
        `${API_PREFIX}/products?ids=${first.body.data.id},${second.body.data.id}`,
      );

      expect(response.body.data.meta.total).toBe(2);
    });

    // Asking for a product by id must not be a way around the status filter.
    it('still refuses a draft product', async () => {
      const token = await createAdmin();
      const categoryId = await createCategory(token);
      const draft = await createProduct(token, categoryId, { status: 'draft' });

      const response = await client.get(
        `${API_PREFIX}/products?ids=${draft.body.data.id}`,
      );

      expect(response.body.data.items).toHaveLength(0);
    });

    it('rejects an id that is not one', async () => {
      const response = await client.get(`${API_PREFIX}/products?ids=not-an-id`);
      expect(response.status).toBe(422);
    });

    it('ignores an id that matches nothing', async () => {
      const token = await createAdmin();
      const categoryId = await createCategory(token);
      await createProduct(token, categoryId);

      const response = await client.get(
        `${API_PREFIX}/products?ids=64b7f9c2e1a3d5f7a9b1c2d3`,
      );

      expect(response.status).toBe(200);
      expect(response.body.data.items).toHaveLength(0);
    });
  });

  it('shows draft products to an admin', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId, { status: 'draft' });

    const response = await client.get(`${API_PREFIX}/admin/products`).set(asAdmin(token));

    expect(response.body.data.items).toHaveLength(1);
  });

  it('returns a card-sized shape rather than the full product', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);

    const response = await client.get(`${API_PREFIX}/products`);
    const card = response.body.data.items[0];

    expect(card).toMatchObject({ minPrice: 2500, maxPrice: 4200, variantCount: 2 });
    // The grid never needs every variant's specs.
    expect(card).not.toHaveProperty('variants');
    expect(card).not.toHaveProperty('description');
  });

  it('returns whole products with variants when an admin asks for view=full', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);

    const response = await client
      .get(`${API_PREFIX}/admin/products?view=full`)
      .set(asAdmin(token));

    const item = response.body.data.items[0];
    // The admin table edits variants inline, so they must arrive with the list.
    expect(item.variants).toHaveLength(2);
    expect(item.description).toBeTruthy();
    // And the category is resolved, or every row would read "Uncategorised".
    expect(item.category).toMatchObject({ name: 'Skincare', slug: 'skincare' });
  });

  it('never serves the full view to the storefront', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);

    const response = await client.get(`${API_PREFIX}/products?view=full`);

    expect(response.body.data.items[0]).not.toHaveProperty('variants');
  });

  it('filters by price range against the from-price', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);
    await createProduct(token, categoryId, {
      name: 'Budget Cleanser',
      variants: [{ sku: 'BC-1', price: 400, stock: 5 }],
    });

    const response = await client.get(`${API_PREFIX}/products?maxPrice=1000`);

    expect(response.body.data.items).toHaveLength(1);
    expect(response.body.data.items[0].name).toBe('Budget Cleanser');
  });

  it('sorts by price ascending', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);
    await createProduct(token, categoryId, {
      name: 'Budget Cleanser',
      variants: [{ sku: 'BC-1', price: 400, stock: 5 }],
    });

    const response = await client.get(`${API_PREFIX}/products?sort=price_asc`);

    expect(response.body.data.items.map((p: { minPrice: number }) => p.minPrice)).toEqual([
      400, 2500,
    ]);
  });

  it('filters by brand using the slug', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);
    await createProduct(token, categoryId, {
      name: 'Argan Hair Mask',
      brand: 'OGX',
      variants: [{ sku: 'OGX-1', price: 1800, stock: 4 }],
    });

    const response = await client.get(`${API_PREFIX}/products?brand=The%20Ordinary`);

    expect(response.body.data.items).toHaveLength(1);
    expect(response.body.data.items[0].brand).toBe('The Ordinary');
  });

  it('returns nothing for a category slug that does not exist', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);

    const response = await client.get(`${API_PREFIX}/products?categorySlug=not-a-category`);

    expect(response.body.data.items).toHaveLength(0);
  });
});

describe(`GET ${API_PREFIX}/products/:slug`, () => {
  it('returns the full product with its category resolved', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId);

    const response = await client.get(`${API_PREFIX}/products/vitamin-c-brightening-serum`);

    expect(response.status).toBe(200);
    expect(response.body.data.category).toMatchObject({ name: 'Skincare', slug: 'skincare' });
    expect(response.body.data.variants).toHaveLength(2);
  });

  it('404s a draft product rather than revealing it exists', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    await createProduct(token, categoryId, { status: 'draft' });

    const response = await client.get(`${API_PREFIX}/products/vitamin-c-brightening-serum`);

    expect(response.status).toBe(404);
  });
});

describe(`PATCH ${API_PREFIX}/admin/products/:id`, () => {
  it('recomputes the price range when variants change', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    const created = await createProduct(token, categoryId);

    const response = await client
      .patch(`${API_PREFIX}/admin/products/${created.body.data.id}`)
      .set(asAdmin(token))
      .send({ variants: [{ sku: 'VC-30', price: 3000, stock: 2 }] });

    expect(response.status).toBe(200);
    expect(response.body.data).toMatchObject({ minPrice: 3000, maxPrice: 3000 });
  });

  it('keeps a product’s own SKUs available to itself on update', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    const created = await createProduct(token, categoryId);

    const response = await client
      .patch(`${API_PREFIX}/admin/products/${created.body.data.id}`)
      .set(asAdmin(token))
      .send({ variants: [{ sku: 'VC-30', price: 2600, stock: 8 }] });

    expect(response.status).toBe(200);
  });

  it('keeps a variant’s id across an update, matched on SKU', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    const created = await createProduct(token, categoryId);
    const originalId = created.body.data.variants[0].id;

    const response = await client
      .patch(`${API_PREFIX}/admin/products/${created.body.data.id}`)
      .set(asAdmin(token))
      .send({ variants: [{ sku: 'VC-30', price: 3000, stock: 4 }] });

    // A fresh id here would orphan every cart line and order item that points
    // at this variant.
    expect(response.body.data.variants[0].id).toBe(originalId);
    expect(response.body.data.variants[0].price).toBe(3000);
  });

  it('rejects an empty patch', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    const created = await createProduct(token, categoryId);

    const response = await client
      .patch(`${API_PREFIX}/admin/products/${created.body.data.id}`)
      .set(asAdmin(token))
      .send({});

    expect(response.status).toBe(422);
  });
});

describe(`POST ${API_PREFIX}/admin/products/:id/stock`, () => {
  it('applies a positive adjustment when receiving stock', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    const created = await createProduct(token, categoryId);
    const variantId = created.body.data.variants[0].id;

    const response = await client
      .post(`${API_PREFIX}/admin/products/${created.body.data.id}/stock`)
      .set(asAdmin(token))
      .send({ variantId, delta: 5 });

    expect(response.status).toBe(200);
    expect(response.body.data.variants[0].stock).toBe(15);
  });

  it('refuses a decrement larger than the stock on hand', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    const created = await createProduct(token, categoryId);
    const variantId = created.body.data.variants[0].id;

    const response = await client
      .post(`${API_PREFIX}/admin/products/${created.body.data.id}/stock`)
      .set(asAdmin(token))
      .send({ variantId, delta: -50 });

    expect(response.status).toBe(409);
  });

  it('marks the product out of stock once every variant is depleted', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    const created = await createProduct(token, categoryId, {
      variants: [{ sku: 'ONLY-1', price: 1000, stock: 2 }],
    });
    const variantId = created.body.data.variants[0].id;

    const response = await client
      .post(`${API_PREFIX}/admin/products/${created.body.data.id}/stock`)
      .set(asAdmin(token))
      .send({ variantId, delta: -2 });

    expect(response.status).toBe(200);
    expect(response.body.data.inStock).toBe(false);
    expect(response.body.data.stockState).toBe('out');
  });
});

describe(`DELETE ${API_PREFIX}/admin/products/:id`, () => {
  it('removes the product', async () => {
    const token = await createAdmin();
    const categoryId = await createCategory(token);
    const created = await createProduct(token, categoryId);

    const response = await client
      .delete(`${API_PREFIX}/admin/products/${created.body.data.id}`)
      .set(asAdmin(token));

    expect(response.status).toBe(204);
    expect((await client.get(`${API_PREFIX}/products`)).body.data.items).toHaveLength(0);
  });
});
