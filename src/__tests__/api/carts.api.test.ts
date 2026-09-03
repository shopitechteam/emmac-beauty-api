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

async function createAdmin(): Promise<string> {
  await client
    .post(`${API_PREFIX}/auth/register`)
    .send({ ...adminCredentials, firstName: 'Admin' });
  await UserModel.updateOne({ email: adminCredentials.email }, { roles: ['admin'] }).exec();
  const login = await client.post(`${API_PREFIX}/auth/admin/login`).send(adminCredentials);
  return login.body.data.tokens.accessToken as string;
}

async function createShopper(email = 'shopper@emmac.co.ke'): Promise<string> {
  const register = await client
    .post(`${API_PREFIX}/auth/register`)
    .send({ email, password: 'Password123', firstName: 'Shopper' });
  return register.body.data.tokens.accessToken as string;
}

function bearer(token: string) {
  return { Authorization: `Bearer ${token}` };
}

/** Seeds one product and returns the ids needed to add it to a cart. */
async function seedProduct(
  adminToken: string,
  overrides: Record<string, unknown> = {},
): Promise<{ productId: string; variantId: string; secondVariantId: string }> {
  const category = await client
    .post(`${API_PREFIX}/admin/categories`)
    .set(bearer(adminToken))
    .send({ name: 'Skincare' });

  const product = await client
    .post(`${API_PREFIX}/admin/products`)
    .set(bearer(adminToken))
    .send({
      name: 'Vitamin C Serum',
      description: 'A daily brightening serum.',
      brand: 'The Ordinary',
      categoryId: category.body.data.id,
      status: 'active',
      variants: [
        { sku: 'VC-30', price: 2500, stock: 10 },
        { sku: 'VC-60', price: 4200, stock: 2 },
      ],
      ...overrides,
    });

  return {
    productId: product.body.data.id,
    variantId: product.body.data.variants[0].id,
    secondVariantId: product.body.data.variants[1]?.id,
  };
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

describe(`GET ${API_PREFIX}/cart`, () => {
  it('returns an empty cart for a visitor who has never added anything', async () => {
    const response = await client.get(`${API_PREFIX}/cart`);

    expect(response.status).toBe(200);
    expect(response.body.data.lines).toHaveLength(0);
    expect(response.body.data.totals.subtotal).toBe(0);
    expect(response.body.data.isCheckoutable).toBe(false);
  });
});

describe(`POST ${API_PREFIX}/cart/items`, () => {
  it('lets a guest add an item and hands back a cart token', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const response = await client
      .post(`${API_PREFIX}/cart/items`)
      .send({ productId, variantId, quantity: 2 });

    expect(response.status).toBe(201);
    expect(response.headers['x-cart-token']).toBeTruthy();
    expect(response.body.data.lines).toHaveLength(1);
    expect(response.body.data.lines[0]).toMatchObject({
      unitPrice: 2500,
      quantity: 2,
      lineTotal: 5000,
    });
  });

  it('keeps a guest cart across requests via the token', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const first = await client.post(`${API_PREFIX}/cart/items`).send({ productId, variantId });
    const token = first.headers['x-cart-token'];

    const response = await client.get(`${API_PREFIX}/cart`).set({ 'X-Cart-Token': token });

    expect(response.body.data.lines).toHaveLength(1);
  });

  it('tops up the quantity when the same variant is added twice', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();

    await client
      .post(`${API_PREFIX}/cart/items`)
      .set(bearer(shopper))
      .send({ productId, variantId, quantity: 2 });
    const response = await client
      .post(`${API_PREFIX}/cart/items`)
      .set(bearer(shopper))
      .send({ productId, variantId, quantity: 3 });

    expect(response.body.data.lines).toHaveLength(1);
    expect(response.body.data.lines[0].quantity).toBe(5);
  });

  it('refuses to add more than the stock on hand', async () => {
    const adminToken = await createAdmin();
    const { productId, secondVariantId } = await seedProduct(adminToken);

    const response = await client
      .post(`${API_PREFIX}/cart/items`)
      .send({ productId, variantId: secondVariantId, quantity: 5 });

    expect(response.status).toBe(400);
  });

  it('counts what is already in the cart when checking stock', async () => {
    const adminToken = await createAdmin();
    const { productId, secondVariantId } = await seedProduct(adminToken);
    const shopper = await createShopper();

    await client
      .post(`${API_PREFIX}/cart/items`)
      .set(bearer(shopper))
      .send({ productId, variantId: secondVariantId, quantity: 2 });

    const response = await client
      .post(`${API_PREFIX}/cart/items`)
      .set(bearer(shopper))
      .send({ productId, variantId: secondVariantId, quantity: 1 });

    expect(response.status).toBe(400);
  });

  it('404s a product that is not active', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken, { status: 'draft' });

    const response = await client.post(`${API_PREFIX}/cart/items`).send({ productId, variantId });

    expect(response.status).toBe(404);
  });
});

describe('cart totals', () => {
  it('charges delivery below the free threshold and reports the shortfall', async () => {
    const adminToken = await createAdmin();
    const category = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(bearer(adminToken))
      .send({ name: 'Skincare' });
    const product = await client
      .post(`${API_PREFIX}/admin/products`)
      .set(bearer(adminToken))
      .send({
        name: 'Lip Balm',
        description: 'A small balm.',
        brand: 'Emmac',
        categoryId: category.body.data.id,
        status: 'active',
        variants: [{ sku: 'LB-1', price: 500, stock: 10 }],
      });

    const response = await client.post(`${API_PREFIX}/cart/items`).send({
      productId: product.body.data.id,
      variantId: product.body.data.variants[0].id,
    });

    expect(response.body.data.totals).toMatchObject({
      subtotal: 500,
      deliveryFee: 200,
      total: 700,
      amountToFreeDelivery: 1000,
    });
  });

  it('gives free delivery once the threshold is met', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const response = await client
      .post(`${API_PREFIX}/cart/items`)
      .send({ productId, variantId });

    expect(response.body.data.totals).toMatchObject({
      subtotal: 2500,
      deliveryFee: 0,
      total: 2500,
      amountToFreeDelivery: 0,
    });
  });

  it('reports VAT as contained in the total, not added to it', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const response = await client
      .post(`${API_PREFIX}/cart/items`)
      .send({ productId, variantId });

    const { total, vatIncluded } = response.body.data.totals;
    expect(total).toBe(2500);
    // 2500 inclusive of 16% VAT → 345 of VAT within it.
    expect(vatIncluded).toBe(345);
  });

  it('prices the cart against the delivery option asked for', async () => {
    const adminToken = await createAdmin();
    const category = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(bearer(adminToken))
      .send({ name: 'Skincare' });
    const product = await client
      .post(`${API_PREFIX}/admin/products`)
      .set(bearer(adminToken))
      .send({
        name: 'Lip Balm',
        description: 'A small balm.',
        brand: 'Emmac',
        categoryId: category.body.data.id,
        status: 'active',
        variants: [{ sku: 'LB-1', price: 500, stock: 10 }],
      });

    const added = await client.post(`${API_PREFIX}/cart/items`).send({
      productId: product.body.data.id,
      variantId: product.body.data.variants[0].id,
    });

    const response = await client
      .get(`${API_PREFIX}/cart?deliveryOptionId=pickup`)
      .set({ 'X-Cart-Token': added.headers['x-cart-token'] });

    expect(response.body.data.totals.deliveryFee).toBe(0);
  });
});

describe('cart re-pricing', () => {
  it('reflects a price change made after the item was added', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const added = await client.post(`${API_PREFIX}/cart/items`).send({ productId, variantId });
    const token = added.headers['x-cart-token'];

    await client
      .patch(`${API_PREFIX}/admin/products/${productId}`)
      .set(bearer(adminToken))
      .send({ variants: [{ sku: 'VC-30', price: 3000, stock: 10 }] });

    const response = await client.get(`${API_PREFIX}/cart`).set({ 'X-Cart-Token': token });

    expect(response.body.data.lines[0].unitPrice).toBe(3000);
  });

  it('flags a line whose product was archived after it was added', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const added = await client.post(`${API_PREFIX}/cart/items`).send({ productId, variantId });
    const token = added.headers['x-cart-token'];

    await client
      .patch(`${API_PREFIX}/admin/products/${productId}`)
      .set(bearer(adminToken))
      .send({ status: 'archived' });

    const response = await client.get(`${API_PREFIX}/cart`).set({ 'X-Cart-Token': token });

    expect(response.body.data.lines[0].issues).toContain('product_unavailable');
    expect(response.body.data.isCheckoutable).toBe(false);
  });
});

describe(`PATCH/DELETE ${API_PREFIX}/cart/items/:itemId`, () => {
  it('updates a line quantity', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();

    const added = await client
      .post(`${API_PREFIX}/cart/items`)
      .set(bearer(shopper))
      .send({ productId, variantId });

    const response = await client
      .patch(`${API_PREFIX}/cart/items/${added.body.data.lines[0].id}`)
      .set(bearer(shopper))
      .send({ quantity: 4 });

    expect(response.body.data.lines[0].quantity).toBe(4);
  });

  it('removes a line', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();

    const added = await client
      .post(`${API_PREFIX}/cart/items`)
      .set(bearer(shopper))
      .send({ productId, variantId });

    const response = await client
      .delete(`${API_PREFIX}/cart/items/${added.body.data.lines[0].id}`)
      .set(bearer(shopper));

    expect(response.body.data.lines).toHaveLength(0);
  });
});

describe(`POST ${API_PREFIX}/cart/merge`, () => {
  it('folds a guest cart into the account on sign-in', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const guest = await client
      .post(`${API_PREFIX}/cart/items`)
      .send({ productId, variantId, quantity: 2 });
    const token = guest.headers['x-cart-token'];

    const shopper = await createShopper();
    const response = await client
      .post(`${API_PREFIX}/cart/merge`)
      .set({ ...bearer(shopper), 'X-Cart-Token': token });

    expect(response.status).toBe(200);
    expect(response.body.data.lines).toHaveLength(1);
    expect(response.body.data.lines[0].quantity).toBe(2);
  });

  it('sums quantities when both carts hold the same variant', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();

    await client
      .post(`${API_PREFIX}/cart/items`)
      .set(bearer(shopper))
      .send({ productId, variantId, quantity: 1 });

    const guest = await client
      .post(`${API_PREFIX}/cart/items`)
      .send({ productId, variantId, quantity: 2 });

    const response = await client
      .post(`${API_PREFIX}/cart/merge`)
      .set({ ...bearer(shopper), 'X-Cart-Token': guest.headers['x-cart-token'] });

    expect(response.body.data.lines).toHaveLength(1);
    expect(response.body.data.lines[0].quantity).toBe(3);
  });

  it('keeps one shopper’s cart separate from another’s', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const first = await createShopper('one@emmac.co.ke');
    const second = await createShopper('two@emmac.co.ke');

    await client
      .post(`${API_PREFIX}/cart/items`)
      .set(bearer(first))
      .send({ productId, variantId });

    const response = await client.get(`${API_PREFIX}/cart`).set(bearer(second));

    expect(response.body.data.lines).toHaveLength(0);
  });
});

describe(`GET ${API_PREFIX}/delivery-options`, () => {
  it('serves the options, threshold and VAT rate the storefront needs', async () => {
    const response = await client.get(`${API_PREFIX}/delivery-options`);

    expect(response.status).toBe(200);
    expect(response.body.data.options).toHaveLength(4);
    expect(response.body.data.freeDeliveryThreshold).toBe(1500);
    expect(response.body.data.vatRate).toBe(0.16);
  });
});
