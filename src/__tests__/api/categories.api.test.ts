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

  it('returns a category with its children and breadcrumb trail', async () => {
    const token = await createAdmin();
    const skincare = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });
    const cleansers = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Cleansers', parentId: skincare.body.data.id });
    await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Micellar Water', parentId: cleansers.body.data.id });

    const response = await client.get(`${API_PREFIX}/categories/cleansers`);

    expect(response.status).toBe(200);
    expect(response.body.data.name).toBe('Cleansers');
    // Children are what the landing page drills into next.
    expect(response.body.data.children.map((c: { name: string }) => c.name)).toEqual([
      'Micellar Water',
    ]);
    // Ancestors are root-first, so the breadcrumb renders in order.
    expect(response.body.data.ancestors.map((c: { name: string }) => c.name)).toEqual([
      'Skincare',
    ]);
  });

  it('gives a level-one category no ancestors', async () => {
    const token = await createAdmin();
    await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });

    const response = await client.get(`${API_PREFIX}/categories/skincare`);

    expect(response.body.data.ancestors).toEqual([]);
    expect(response.body.data.children).toEqual([]);
  });

  it('hides an inactive child from the landing page', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });
    const child = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Cleansers', parentId: parent.body.data.id });
    await client
      .patch(`${API_PREFIX}/admin/categories/${child.body.data.id}`)
      .set(asAdmin(token))
      .send({ isActive: false });

    const response = await client.get(`${API_PREFIX}/categories/skincare`);

    expect(response.body.data.children).toEqual([]);
  });

  it('allows a third level', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });
    const child = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Cleansers', parentId: parent.body.data.id });

    const grandchild = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Micellar Water', parentId: child.body.data.id });

    expect(grandchild.status).toBe(201);
    expect(grandchild.body.data.level).toBe(3);
  });

  it('refuses a fourth level', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });
    const child = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Cleansers', parentId: parent.body.data.id });
    const grandchild = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Micellar Water', parentId: child.body.data.id });

    const fourth = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Too Deep', parentId: grandchild.body.data.id });

    expect(fourth.status).toBe(400);
  });

  it('nests the tree three levels deep', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare', icon: '✨' });
    const child = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Cleansers', parentId: parent.body.data.id });
    await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Micellar Water', parentId: child.body.data.id });

    const response = await client.get(`${API_PREFIX}/categories/tree`);

    expect(response.body.data[0].name).toBe('Skincare');
    expect(response.body.data[0].children[0].name).toBe('Cleansers');
    expect(response.body.data[0].children[0].children[0].name).toBe('Micellar Water');
  });

  it('trims the tree to the requested depth', async () => {
    const token = await createAdmin();
    const parent = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });
    const child = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Cleansers', parentId: parent.body.data.id });
    await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Micellar Water', parentId: child.body.data.id });

    // The homepage strip draws level-1 tiles and should not pay for the rest.
    const shallow = await client.get(`${API_PREFIX}/categories/tree?depth=1`);
    expect(shallow.body.data[0].children).toHaveLength(0);

    const twoDeep = await client.get(`${API_PREFIX}/categories/tree?depth=2`);
    expect(twoDeep.body.data[0].children[0].children).toHaveLength(0);
  });

  it('re-levels descendants when a category is moved', async () => {
    const token = await createAdmin();
    const skincare = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });
    const haircare = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Haircare' });
    const cleansers = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Cleansers', parentId: skincare.body.data.id });
    const micellar = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Micellar Water', parentId: cleansers.body.data.id });

    // Moving Cleansers to another level-1 parent keeps it at level 2, so its
    // child stays at level 3 and the branch travels intact.
    const moved = await client
      .patch(`${API_PREFIX}/admin/categories/${cleansers.body.data.id}`)
      .set(asAdmin(token))
      .send({ parentId: haircare.body.data.id });

    expect(moved.status).toBe(200);

    const grandchild = await client
      .get(`${API_PREFIX}/admin/categories/${micellar.body.data.id}`)
      .set(asAdmin(token));
    expect(grandchild.body.data.level).toBe(3);
  });

  it('refuses a move that would push a branch past three levels', async () => {
    const token = await createAdmin();
    const skincare = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Skincare' });
    const cleansers = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Cleansers', parentId: skincare.body.data.id });
    const micellar = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set(asAdmin(token))
      .send({ name: 'Micellar Water', parentId: cleansers.body.data.id });

    // Cleansers is two levels deep on its own; hanging it off a level-2 node
    // would put Micellar Water at level 4.
    const response = await client
      .patch(`${API_PREFIX}/admin/categories/${cleansers.body.data.id}`)
      .set(asAdmin(token))
      .send({ parentId: micellar.body.data.id });

    expect(response.status).toBe(400);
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

describe('admin category auth headers', () => {

  it('accepts the admin panel x-access-token header for category CRUD', async () => {
    const token = await createAdmin();

    const response = await client
      .post(`${API_PREFIX}/admin/categories`)
      .set({ 'X-Access-Token': token })
      .send({ name: 'Fragrance' });

    expect(response.status).toBe(201);
    expect(response.body.data.slug).toBe('fragrance');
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
