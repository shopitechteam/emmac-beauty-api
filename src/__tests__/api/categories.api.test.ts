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

/** Registers a user, then promotes them, since /register only makes customers. */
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

beforeAll(async () => {
  await connectTestDatabase();
});

afterEach(async () => {
  await clearTestDatabase();
});

afterAll(async () => {
  await disconnectTestDatabase();
});

describe(`POST ${API_PREFIX}/auth/admin/login`, () => {
  it('issues tokens for a user holding the admin role', async () => {
    const token = await createAdmin();
    expect(token).toEqual(expect.any(String));
  });

  it('refuses a valid customer, so the admin panel never holds their session', async () => {
    await client.post(`${API_PREFIX}/auth/register`).send({
      ...customerCredentials,
      firstName: 'Shopper',
    });

    const response = await client.post(`${API_PREFIX}/auth/admin/login`).send(customerCredentials);

    expect(response.status).toBe(401);
    // Same wording as a wrong password: never confirm who is an administrator.
    expect(response.body.error.message).toBe('Invalid email or password');
  });
});

describe(`${API_PREFIX}/admin/categories`, () => {
  it('rejects an unauthenticated request', async () => {
    const response = await client.post(`${API_PREFIX}/admin/categories`).send({ name: 'Skincare' });
    expect(response.status).toBe(401);
  });

  it('rejects a signed-in customer with 403', async () => {
    const token = await createCustomerToken();
    const response = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });

    expect(response.status).toBe(403);
  });

  it('creates a top-level category and derives its slug', async () => {
    const token = await createAdmin();

    const response = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Health & Beauty', icon: '✨' });

    expect(response.status).toBe(201);
    expect(response.body.data).toMatchObject({
      name: 'Health & Beauty',
      slug: 'health-beauty',
      level: 1,
      parentId: null,
      isActive: true,
    });
  });

  it('refuses a duplicate slug', async () => {
    const token = await createAdmin();
    await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });

    const response = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });

    expect(response.status).toBe(409);
  });

  it('nests a child under a parent and marks it level 2', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Health & Beauty' });

    const child = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare', parentId: parent.body.data.id });

    expect(child.status).toBe(201);
    expect(child.body.data).toMatchObject({ level: 2, parentId: parent.body.data.id });
  });

  it('refuses a third level', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Health & Beauty' });
    const child = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare', parentId: parent.body.data.id });

    const grandchild = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Moisturisers', parentId: child.body.data.id });

    expect(grandchild.status).toBe(400);
  });

  it('refuses to delete a category that still has children', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Health & Beauty' });
    await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare', parentId: parent.body.data.id });

    const response = await client
      .delete(`${API_PREFIX}/admin/categories/${parent.body.data.id}`)
      .set(asAdmin(token));

    expect(response.status).toBe(409);
  });

  it('refuses to make a category its own parent', async () => {
    const token = await createAdmin();
    const created = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });

    const response = await client
      .patch(`${API_PREFIX}/admin/categories/${created.body.data.id}`)
      .set(asAdmin(token))
      .send({ parentId: created.body.data.id });

    expect(response.status).toBe(400);
  });
});

describe(`GET ${API_PREFIX}/categories`, () => {
  it('is public and nests children under their parent', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Health & Beauty' });
    await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare', parentId: parent.body.data.id });

    const response = await client.get(`${API_PREFIX}/categories/tree`);

    expect(response.status).toBe(200);
    expect(response.body.data).toHaveLength(1);
    expect(response.body.data[0].children).toHaveLength(1);
    expect(response.body.data[0].children[0].name).toBe('Skincare');
  });

  it('hides inactive categories from the storefront but not from the admin', async () => {
    const token = await createAdmin();
    const created = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare', isActive: false });

    expect(created.status).toBe(201);

    const publicList = await client.get(`${API_PREFIX}/categories`);
    expect(publicList.body.data).toHaveLength(0);

    const adminList = await client.get(`${API_PREFIX}/admin/categories`).set(asAdmin(token));
    expect(adminList.body.data).toHaveLength(1);
  });

  it('never exposes the R2 object key', async () => {
    const token = await createAdmin();
    await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });

    const response = await client.get(`${API_PREFIX}/categories`);

    expect(response.body.data[0]).toHaveProperty('imageUrl');
    expect(response.body.data[0]).not.toHaveProperty('imageKey');
  });
});

describe(`POST ${API_PREFIX}/admin/uploads/sign`, () => {
  it('requires the admin role', async () => {
    const token = await createCustomerToken();
    const response = await client
      .post(`${API_PREFIX}/admin/uploads/sign`)
      .set(asAdmin(token))
      .send({ folder: 'categories', contentType: 'image/webp' });

    expect(response.status).toBe(403);
  });

  it('rejects a folder outside the known list', async () => {
    const token = await createAdmin();
    const response = await client
      .post(`${API_PREFIX}/admin/uploads/sign`)
      .set(asAdmin(token))
      .send({ folder: '../secrets', contentType: 'image/webp' });

    expect(response.status).toBe(422);
  });
});
