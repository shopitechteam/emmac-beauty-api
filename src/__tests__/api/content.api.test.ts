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

function bearer(token: string) {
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

describe(`${API_PREFIX}/banners`, () => {
  it('creates a hero banner and serves it to the storefront', async () => {
    const token = await createAdmin();

    const created = await client
      .post(`${API_PREFIX}/admin/banners`)
      .set(bearer(token))
      .send({
        placement: 'hero',
        eyebrow: 'Skin, hair & body',
        title: 'Your beauty, delivered.',
        ctaLabel: 'Shop now',
        ctaHref: '/shop',
      });

    expect(created.status).toBe(201);
    expect(created.body.data.isLive).toBe(true);

    const live = await client.get(`${API_PREFIX}/banners?placement=hero`);
    expect(live.body.data).toHaveLength(1);
    expect(live.body.data[0].title).toBe('Your beauty, delivered.');
  });

  it('hides a banner whose campaign has not started', async () => {
    const token = await createAdmin();
    await client
      .post(`${API_PREFIX}/admin/banners`)
      .set(bearer(token))
      .send({
        placement: 'hero',
        title: 'Ramadan picks',
        startsAt: new Date(Date.now() + 7 * 86_400_000).toISOString(),
      });

    const live = await client.get(`${API_PREFIX}/banners`);
    expect(live.body.data).toHaveLength(0);

    // The admin still sees it, or a scheduled campaign could never be edited.
    const all = await client.get(`${API_PREFIX}/admin/banners`).set(bearer(token));
    expect(all.body.data).toHaveLength(1);
    expect(all.body.data[0].isLive).toBe(false);
  });

  it('hides a banner whose campaign has ended', async () => {
    const token = await createAdmin();
    await client
      .post(`${API_PREFIX}/admin/banners`)
      .set(bearer(token))
      .send({
        placement: 'promo',
        title: 'Last week only',
        endsAt: new Date(Date.now() - 86_400_000).toISOString(),
      });

    const live = await client.get(`${API_PREFIX}/banners`);
    expect(live.body.data).toHaveLength(0);
  });

  it('refuses a call to action with a link but no label', async () => {
    const token = await createAdmin();

    const response = await client
      .post(`${API_PREFIX}/admin/banners`)
      .set(bearer(token))
      .send({ placement: 'hero', title: 'Half a button', ctaHref: '/shop' });

    expect(response.status).toBe(422);
  });

  it('separates hero and promo placements', async () => {
    const token = await createAdmin();
    for (const placement of ['hero', 'promo'] as const) {
      await client
        .post(`${API_PREFIX}/admin/banners`)
        .set(bearer(token))
        .send({ placement, title: `${placement} banner` });
    }

    const hero = await client.get(`${API_PREFIX}/banners?placement=hero`);
    expect(hero.body.data).toHaveLength(1);
    expect(hero.body.data[0].placement).toBe('hero');
  });

  it('requires the admin role to create a banner', async () => {
    await createAdmin();
    const shopper = await client
      .post(`${API_PREFIX}/auth/register`)
      .send({ email: 'shopper@emmac.co.ke', password: 'Password123', firstName: 'S' });

    const response = await client
      .post(`${API_PREFIX}/admin/banners`)
      .set(bearer(shopper.body.data.tokens.accessToken))
      .send({ placement: 'hero', title: 'Mine' });

    expect(response.status).toBe(403);
  });
});

describe(`${API_PREFIX}/brands`, () => {
  it('creates a brand and derives its slug', async () => {
    const token = await createAdmin();

    const created = await client
      .post(`${API_PREFIX}/admin/brands`)
      .set(bearer(token))
      .send({ name: 'The Ordinary', isFeatured: true });

    expect(created.status).toBe(201);
    // The slug must match Product.brandSlug, which is how a brand resolves to
    // its products.
    expect(created.body.data.slug).toBe('the-ordinary');
  });

  it('filters the marquee to featured brands', async () => {
    const token = await createAdmin();
    await client
      .post(`${API_PREFIX}/admin/brands`)
      .set(bearer(token))
      .send({ name: 'The Ordinary', isFeatured: true });
    await client
      .post(`${API_PREFIX}/admin/brands`)
      .set(bearer(token))
      .send({ name: 'Quiet Brand' });

    const featured = await client.get(`${API_PREFIX}/brands?featured=true`);
    expect(featured.body.data).toHaveLength(1);
    expect(featured.body.data[0].name).toBe('The Ordinary');
  });

  it('refuses a duplicate slug', async () => {
    const token = await createAdmin();
    await client.post(`${API_PREFIX}/admin/brands`).set(bearer(token)).send({ name: 'CeraVe' });

    const response = await client
      .post(`${API_PREFIX}/admin/brands`)
      .set(bearer(token))
      .send({ name: 'CeraVe' });

    expect(response.status).toBe(409);
  });

  it('hides an inactive brand from the storefront', async () => {
    const token = await createAdmin();
    const created = await client
      .post(`${API_PREFIX}/admin/brands`)
      .set(bearer(token))
      .send({ name: 'Retired Brand' });

    await client
      .patch(`${API_PREFIX}/admin/brands/${created.body.data.id}`)
      .set(bearer(token))
      .send({ isActive: false });

    expect((await client.get(`${API_PREFIX}/brands`)).body.data).toHaveLength(0);
    expect((await client.get(`${API_PREFIX}/brands/retired-brand`)).status).toBe(404);
  });
});

describe(`${API_PREFIX}/newsletter`, () => {
  it('accepts a signup', async () => {
    const response = await client
      .post(`${API_PREFIX}/newsletter/subscribe`)
      .send({ email: 'Shopper@Emmac.co.ke' });

    expect(response.status).toBe(201);
    // Normalised, so the same person cannot sign up twice by changing case.
    expect(response.body.data.email).toBe('shopper@emmac.co.ke');
  });

  it('treats a repeat signup as success rather than an error', async () => {
    await client.post(`${API_PREFIX}/newsletter/subscribe`).send({ email: 'a@emmac.co.ke' });
    const again = await client
      .post(`${API_PREFIX}/newsletter/subscribe`)
      .send({ email: 'a@emmac.co.ke' });

    expect(again.status).toBe(201);

    const token = await createAdmin();
    const list = await client.get(`${API_PREFIX}/admin/newsletter`).set(bearer(token));
    // One row, not two.
    expect(list.body.data.items.filter((s: { email: string }) => s.email === 'a@emmac.co.ke'))
      .toHaveLength(1);
  });

  it('rejects an invalid address', async () => {
    const response = await client
      .post(`${API_PREFIX}/newsletter/subscribe`)
      .send({ email: 'not-an-email' });

    expect(response.status).toBe(422);
  });

  it('unsubscribes without deleting the row, and re-subscribes cleanly', async () => {
    const token = await createAdmin();
    await client.post(`${API_PREFIX}/newsletter/subscribe`).send({ email: 'b@emmac.co.ke' });
    await client.post(`${API_PREFIX}/newsletter/unsubscribe`).send({ email: 'b@emmac.co.ke' });

    const gone = await client
      .get(`${API_PREFIX}/admin/newsletter?status=active`)
      .set(bearer(token));
    expect(gone.body.data.items).toHaveLength(0);

    const kept = await client
      .get(`${API_PREFIX}/admin/newsletter?status=unsubscribed`)
      .set(bearer(token));
    expect(kept.body.data.items).toHaveLength(1);

    await client.post(`${API_PREFIX}/newsletter/subscribe`).send({ email: 'b@emmac.co.ke' });
    const back = await client
      .get(`${API_PREFIX}/admin/newsletter?status=active`)
      .set(bearer(token));
    expect(back.body.data.items).toHaveLength(1);
  });

  it('answers the same way for an unknown unsubscribe, revealing nothing', async () => {
    const response = await client
      .post(`${API_PREFIX}/newsletter/unsubscribe`)
      .send({ email: 'never-signed-up@emmac.co.ke' });

    expect(response.status).toBe(200);
    expect(response.body.data.unsubscribed).toBe(true);
  });

  it('keeps the subscriber list behind the admin role', async () => {
    const shopper = await client
      .post(`${API_PREFIX}/auth/register`)
      .send({ email: 'shopper@emmac.co.ke', password: 'Password123', firstName: 'S' });

    const response = await client
      .get(`${API_PREFIX}/admin/newsletter`)
      .set(bearer(shopper.body.data.tokens.accessToken));

    expect(response.status).toBe(403);
  });
});
