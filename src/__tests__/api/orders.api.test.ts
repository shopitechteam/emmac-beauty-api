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

const ADDRESS = {
  firstName: 'Amina',
  lastName: 'Wanjiru',
  phone: '0712345678',
  addressLine: '14 Riverside Drive, Apt 3B',
  town: 'Westlands',
  county: 'Nairobi',
};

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

async function seedProduct(
  adminToken: string,
  variants: Array<Record<string, unknown>> = [{ sku: 'VC-30', price: 2500, stock: 10 }],
): Promise<{ productId: string; variantId: string }> {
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
      variants,
    });

  return {
    productId: product.body.data.id,
    variantId: product.body.data.variants[0].id,
  };
}

/** Fills a shopper's cart with one line, ready to check out. */
async function fillCart(
  shopperToken: string,
  productId: string,
  variantId: string,
  quantity = 1,
): Promise<void> {
  await client
    .post(`${API_PREFIX}/cart/items`)
    .set(bearer(shopperToken))
    .send({ productId, variantId, quantity });
}

function orderBody(overrides: Record<string, unknown> = {}) {
  return {
    deliveryOptionId: 'nairobi-same-day',
    address: ADDRESS,
    paymentMethod: 'cod',
    ...overrides,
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

describe(`POST ${API_PREFIX}/orders`, () => {
  it('turns the cart into an order with a reference and line items', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId, 2);

    const response = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    expect(response.status).toBe(201);
    const { order } = response.body.data;
    expect(order.reference).toMatch(/^EM-\d{8}-[0-9A-F]{4}$/);
    expect(order.status).toBe('pending');
    expect(order.items).toHaveLength(1);
    expect(order.items[0]).toMatchObject({
      sku: 'VC-30',
      name: 'Vitamin C Serum',
      unitPrice: 2500,
      quantity: 2,
      lineTotal: 5000,
    });
  });

  it('computes totals from the catalogue, not from the client', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);

    const response = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      // A client-supplied total must be ignored entirely.
      .send(orderBody({ total: 1, subtotal: 1 }));

    expect(response.body.data.order.totals).toMatchObject({
      subtotal: 2500,
      deliveryFee: 0,
      total: 2500,
      vatIncluded: 345,
    });
  });

  it('charges delivery when the subtotal is under the free threshold', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken, [
      { sku: 'LB-1', price: 500, stock: 10 },
    ]);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);

    const response = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    expect(response.body.data.order.totals).toMatchObject({
      subtotal: 500,
      deliveryFee: 200,
      total: 700,
    });
  });

  it('decrements stock when the order is placed', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId, 3);

    await client.post(`${API_PREFIX}/orders`).set(bearer(shopper)).send(orderBody());

    const product = await client
      .get(`${API_PREFIX}/admin/products/${productId}`)
      .set(bearer(adminToken));

    expect(product.body.data.variants[0].stock).toBe(7);
  });

  it('empties the cart once the order exists', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);

    await client.post(`${API_PREFIX}/orders`).set(bearer(shopper)).send(orderBody());

    const cart = await client.get(`${API_PREFIX}/cart`).set(bearer(shopper));
    expect(cart.body.data.lines).toHaveLength(0);
  });

  it('snapshots the price so a later change does not rewrite the order', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);

    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    await client
      .patch(`${API_PREFIX}/admin/products/${productId}`)
      .set(bearer(adminToken))
      .send({ variants: [{ sku: 'VC-30', price: 9999, stock: 5 }] });

    const response = await client
      .get(`${API_PREFIX}/orders/${placed.body.data.order.reference}`)
      .set(bearer(shopper));

    expect(response.body.data.items[0].unitPrice).toBe(2500);
    expect(response.body.data.totals.total).toBe(2500);
  });

  it('refuses to check out an empty cart', async () => {
    await createAdmin();
    const shopper = await createShopper();

    const response = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    expect(response.status).toBe(400);
  });

  it('requires a sign-in', async () => {
    const response = await client.post(`${API_PREFIX}/orders`).send(orderBody());

    expect(response.status).toBe(401);
  });

  it('rejects an unknown delivery option', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);

    const response = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody({ deliveryOptionId: 'teleport' }));

    expect(response.status).toBe(400);
  });

  it('rejects a non-Kenyan phone number', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);

    const response = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody({ address: { ...ADDRESS, phone: '+1 555 0100' } }));

    expect(response.status).toBe(422);
  });

  it('requires an M-Pesa number when paying by M-Pesa', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);

    const response = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody({ paymentMethod: 'mpesa' }));

    expect(response.status).toBe(422);
  });

  it('flags an M-Pesa charge as stubbed so nobody mistakes it for a real one', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);

    const response = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody({ paymentMethod: 'mpesa', mpesaPhone: '0712345678' }));

    expect(response.status).toBe(201);
    expect(response.body.data.payment.isStubbed).toBe(true);
    // No money moved, so the payment must not read as settled.
    expect(response.body.data.order.payment.status).toBe('pending');
  });
});

describe(`GET ${API_PREFIX}/orders`, () => {
  it('lists only the caller’s own orders', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const first = await createShopper('one@emmac.co.ke');
    await fillCart(first, productId, variantId);
    await client.post(`${API_PREFIX}/orders`).set(bearer(first)).send(orderBody());

    const second = await createShopper('two@emmac.co.ke');
    const response = await client.get(`${API_PREFIX}/orders`).set(bearer(second));

    expect(response.body.data.items).toHaveLength(0);
  });

  it('404s another shopper’s order rather than revealing it exists', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);

    const first = await createShopper('one@emmac.co.ke');
    await fillCart(first, productId, variantId);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(first))
      .send(orderBody());

    const second = await createShopper('two@emmac.co.ke');
    const response = await client
      .get(`${API_PREFIX}/orders/${placed.body.data.order.reference}`)
      .set(bearer(second));

    expect(response.status).toBe(404);
  });
});

describe(`POST ${API_PREFIX}/orders/:reference/cancel`, () => {
  it('cancels a pending order and returns the stock', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId, 3);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const response = await client
      .post(`${API_PREFIX}/orders/${placed.body.data.order.reference}/cancel`)
      .set(bearer(shopper))
      .send({ reason: 'Ordered the wrong size' });

    expect(response.status).toBe(200);
    expect(response.body.data.status).toBe('cancelled');

    const product = await client
      .get(`${API_PREFIX}/admin/products/${productId}`)
      .set(bearer(adminToken));
    expect(product.body.data.variants[0].stock).toBe(10);
  });

  it('refuses to cancel an order that has already shipped', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const orderId = placed.body.data.order.id;
    await client
      .patch(`${API_PREFIX}/admin/orders/${orderId}/status`)
      .set(bearer(adminToken))
      .send({ status: 'processing' });
    await client
      .patch(`${API_PREFIX}/admin/orders/${orderId}/status`)
      .set(bearer(adminToken))
      .send({ status: 'shipped' });

    const response = await client
      .post(`${API_PREFIX}/orders/${placed.body.data.order.reference}/cancel`)
      .set(bearer(shopper))
      .send({});

    expect(response.status).toBe(409);
  });

  it('does not return stock twice when cancelled again', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId, 2);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const reference = placed.body.data.order.reference;
    await client.post(`${API_PREFIX}/orders/${reference}/cancel`).set(bearer(shopper)).send({});
    const second = await client
      .post(`${API_PREFIX}/orders/${reference}/cancel`)
      .set(bearer(shopper))
      .send({});

    expect(second.status).toBe(409);

    const product = await client
      .get(`${API_PREFIX}/admin/products/${productId}`)
      .set(bearer(adminToken));
    expect(product.body.data.variants[0].stock).toBe(10);
  });
});

describe(`PATCH ${API_PREFIX}/admin/orders/:id/status`, () => {
  it('advances the status and records it on the timeline', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const response = await client
      .patch(`${API_PREFIX}/admin/orders/${placed.body.data.order.id}/status`)
      .set(bearer(adminToken))
      .send({ status: 'processing', note: 'Picked and packed' });

    expect(response.body.data.status).toBe('processing');
    expect(response.body.data.timeline).toHaveLength(2);
    expect(response.body.data.timeline[1]).toMatchObject({
      status: 'processing',
      note: 'Picked and packed',
    });
  });

  it('refuses to skip from pending straight to delivered', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const response = await client
      .patch(`${API_PREFIX}/admin/orders/${placed.body.data.order.id}/status`)
      .set(bearer(adminToken))
      .send({ status: 'delivered' });

    expect(response.status).toBe(409);
  });

  it('settles a cash order when it is delivered', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const orderId = placed.body.data.order.id;
    for (const status of ['processing', 'shipped', 'delivered']) {
      await client
        .patch(`${API_PREFIX}/admin/orders/${orderId}/status`)
        .set(bearer(adminToken))
        .send({ status });
    }

    const response = await client
      .get(`${API_PREFIX}/admin/orders/${orderId}`)
      .set(bearer(adminToken));

    expect(response.body.data.payment.status).toBe('paid');
    expect(response.body.data.payment.paidAt).toBeTruthy();
  });

  it('records a tracking number', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const orderId = placed.body.data.order.id;
    await client
      .patch(`${API_PREFIX}/admin/orders/${orderId}/status`)
      .set(bearer(adminToken))
      .send({ status: 'processing' });

    const response = await client
      .patch(`${API_PREFIX}/admin/orders/${orderId}/status`)
      .set(bearer(adminToken))
      .send({ status: 'shipped', trackingNumber: 'KE2204819KE' });

    expect(response.body.data.delivery.trackingNumber).toBe('KE2204819KE');
  });

  it('requires the admin role', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const response = await client
      .patch(`${API_PREFIX}/admin/orders/${placed.body.data.order.id}/status`)
      .set(bearer(shopper))
      .send({ status: 'processing' });

    expect(response.status).toBe(403);
  });
});

describe(`POST ${API_PREFIX}/payments/callback`, () => {
  /** Places an M-Pesa order and returns its provider reference. */
  async function placeMpesaOrder(adminToken: string, shopper: string, productId: string, variantId: string) {
    await fillCart(shopper, productId, variantId, 2);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody({ paymentMethod: 'mpesa', mpesaPhone: '0712345678' }));

    const admin = await client
      .get(`${API_PREFIX}/admin/orders/${placed.body.data.order.id}`)
      .set(bearer(adminToken));

    return { placed, orderId: placed.body.data.order.id, admin };
  }

  it('marks the order paid and moves it into processing', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    const { orderId } = await placeMpesaOrder(adminToken, shopper, productId, variantId);

    // The stub issues a providerRef; read it back the way a provider would.
    const order = await client
      .get(`${API_PREFIX}/admin/orders/${orderId}`)
      .set(bearer(adminToken));
    const providerRef = order.body.data.payment.providerRef;

    const response = await client
      .post(`${API_PREFIX}/payments/callback`)
      .send({ providerRef, success: true, receipt: 'SLJ7ABCDEF' });

    expect(response.status).toBe(200);
    expect(response.body.data.paymentStatus).toBe('paid');

    const settled = await client
      .get(`${API_PREFIX}/admin/orders/${orderId}`)
      .set(bearer(adminToken));
    expect(settled.body.data.status).toBe('processing');
    expect(settled.body.data.payment.receipt).toBe('SLJ7ABCDEF');
  });

  it('cancels the order and returns stock when the payment fails', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    const { orderId } = await placeMpesaOrder(adminToken, shopper, productId, variantId);

    const order = await client
      .get(`${API_PREFIX}/admin/orders/${orderId}`)
      .set(bearer(adminToken));

    await client.post(`${API_PREFIX}/payments/callback`).send({
      providerRef: order.body.data.payment.providerRef,
      success: false,
      failureReason: 'Request cancelled by user',
    });

    const settled = await client
      .get(`${API_PREFIX}/admin/orders/${orderId}`)
      .set(bearer(adminToken));
    expect(settled.body.data.status).toBe('cancelled');
    expect(settled.body.data.payment.status).toBe('failed');

    const product = await client
      .get(`${API_PREFIX}/admin/products/${productId}`)
      .set(bearer(adminToken));
    expect(product.body.data.variants[0].stock).toBe(10);
  });

  it('ignores a repeated success callback rather than settling twice', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    const { orderId } = await placeMpesaOrder(adminToken, shopper, productId, variantId);

    const order = await client
      .get(`${API_PREFIX}/admin/orders/${orderId}`)
      .set(bearer(adminToken));
    const providerRef = order.body.data.payment.providerRef;

    await client
      .post(`${API_PREFIX}/payments/callback`)
      .send({ providerRef, success: true, receipt: 'FIRST' });
    const second = await client
      .post(`${API_PREFIX}/payments/callback`)
      .send({ providerRef, success: true, receipt: 'SECOND' });

    expect(second.status).toBe(200);

    const settled = await client
      .get(`${API_PREFIX}/admin/orders/${orderId}`)
      .set(bearer(adminToken));
    // The first receipt stands; a retry must not overwrite it.
    expect(settled.body.data.payment.receipt).toBe('FIRST');
  });

  it('does not resurrect stock for an order already cancelled by a failure', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    const { orderId } = await placeMpesaOrder(adminToken, shopper, productId, variantId);

    const order = await client
      .get(`${API_PREFIX}/admin/orders/${orderId}`)
      .set(bearer(adminToken));
    const providerRef = order.body.data.payment.providerRef;

    await client.post(`${API_PREFIX}/payments/callback`).send({ providerRef, success: false });
    await client.post(`${API_PREFIX}/payments/callback`).send({ providerRef, success: false });

    const product = await client
      .get(`${API_PREFIX}/admin/products/${productId}`)
      .set(bearer(adminToken));
    expect(product.body.data.variants[0].stock).toBe(10);
  });

  it('404s a provider reference it does not recognise', async () => {
    const response = await client
      .post(`${API_PREFIX}/payments/callback`)
      .send({ providerRef: 'STUB-NOTAREALREF', success: true });

    expect(response.status).toBe(404);
  });
});

describe(`GET ${API_PREFIX}/admin/orders`, () => {
  it('lists every order and filters by status', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);
    await client.post(`${API_PREFIX}/orders`).set(bearer(shopper)).send(orderBody());

    const all = await client.get(`${API_PREFIX}/admin/orders`).set(bearer(adminToken));
    expect(all.body.data.items).toHaveLength(1);

    const shipped = await client
      .get(`${API_PREFIX}/admin/orders?status=shipped`)
      .set(bearer(adminToken));
    expect(shipped.body.data.items).toHaveLength(0);
  });

  it('finds an order by its reference', async () => {
    const adminToken = await createAdmin();
    const { productId, variantId } = await seedProduct(adminToken);
    const shopper = await createShopper();
    await fillCart(shopper, productId, variantId);
    const placed = await client
      .post(`${API_PREFIX}/orders`)
      .set(bearer(shopper))
      .send(orderBody());

    const response = await client
      .get(`${API_PREFIX}/admin/orders?q=${placed.body.data.order.reference}`)
      .set(bearer(adminToken));

    expect(response.body.data.items).toHaveLength(1);
  });
});
