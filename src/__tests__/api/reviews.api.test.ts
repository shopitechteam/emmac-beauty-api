import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it } from 'vitest';
import { UserModel } from '@modules/auth';
import { OrderModel } from '@modules/orders';
import { ProductModel } from '@modules/products';
import { ReviewModel } from '@modules/reviews';
import { API_PREFIX, createTestClient } from '../helpers';
import {
  clearTestDatabase,
  connectTestDatabase,
  disconnectTestDatabase,
} from '../helpers/database.helper';

const client = createTestClient();
const adminCredentials = { email: 'admin@emmac.co.ke', password: 'Password123' };

function bearer(token: string) {
  return { Authorization: `Bearer ${token}` };
}

async function createAdmin(): Promise<string> {
  await client
    .post(`${API_PREFIX}/auth/register`)
    .send({ ...adminCredentials, firstName: 'Admin' });
  await UserModel.updateOne({ email: adminCredentials.email }, { roles: ['admin'] }).exec();
  const login = await client.post(`${API_PREFIX}/auth/admin/login`).send(adminCredentials);
  return login.body.data.tokens.accessToken as string;
}

/** A shopper account, returned with its token and id. */
async function createShopper(
  email: string,
  firstName = 'Wanjiru',
  lastName = 'Kamau',
): Promise<{ token: string; id: string }> {
  const response = await client
    .post(`${API_PREFIX}/auth/register`)
    .send({ email, password: 'Password123', firstName, lastName });
  return {
    token: response.body.data.tokens.accessToken as string,
    id: response.body.data.user.id as string,
  };
}

let adminToken = '';
let categoryId = '';
let productId = '';
let variantId = '';

async function makeProduct(name = 'Vitamin C Serum'): Promise<void> {
  const category = await client
    .post(`${API_PREFIX}/admin/categories`)
    .set(bearer(adminToken))
    .send({ name: 'Skincare' });
  categoryId = category.body.data.id as string;

  const product = await client
    .post(`${API_PREFIX}/admin/products`)
    .set(bearer(adminToken))
    .send({
      name,
      description: `${name} description.`,
      brand: 'The Ordinary',
      categoryId,
      status: 'active',
      variants: [{ sku: 'VCS-30', price: 1200, stock: 10, attributes: [] }],
    });
  productId = product.body.data.id as string;
  variantId = product.body.data.variants[0].id as string;
}

/** A delivered order for `userId` containing the product, so a review verifies. */
async function givePurchase(userId: string): Promise<void> {
  await OrderModel.create({
    reference: `EM-${Math.random().toString(36).slice(2, 8).toUpperCase()}`,
    user: userId,
    items: [
      {
        product: productId,
        variant: variantId,
        sku: 'VCS-30',
        name: 'Vitamin C Serum',
        brand: 'The Ordinary',
        slug: 'vitamin-c-serum',
        imageUrl: '',
        attributes: [],
        unitPrice: 1200,
        quantity: 1,
        lineTotal: 1200,
      },
    ],
    totals: {
      subtotal: 1200,
      discountTotal: 0,
      deliveryFee: 0,
      total: 1200,
      vatIncluded: 0,
    },
    delivery: {
      optionId: 'standard',
      label: 'Standard',
      eta: '2-3 days',
      fee: 0,
      isPickup: false,
      address: {
        firstName: 'Wanjiru',
        lastName: 'Kamau',
        phone: '0700000000',
        addressLine: '1 Ngong Road',
        town: 'Nairobi',
        county: 'Nairobi',
      },
    },
    payment: { method: 'cod', status: 'pending' },
    status: 'delivered',
    timeline: [{ status: 'delivered', at: new Date() }],
    stockCommitted: true,
  });
}

beforeAll(async () => {
  await connectTestDatabase();
});

beforeEach(async () => {
  adminToken = await createAdmin();
  await makeProduct();
});

afterEach(async () => {
  await clearTestDatabase();
});

afterAll(async () => {
  await disconnectTestDatabase();
});

describe('POST /api/v1/reviews', () => {
  it('publishes a review from a confirmed purchase immediately', async () => {
    const shopper = await createShopper('buyer@example.com');
    await givePurchase(shopper.id);

    const response = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({
        productId,
        rating: 5,
        comment: 'Arrived sealed and exactly as described. Genuine product.',
      });

    expect(response.status).toBe(201);
    expect(response.body.data.status).toBe('published');
    expect(response.body.data.verifiedPurchase).toBe(true);
  });

  it('holds a review from someone who has not bought the product', async () => {
    const shopper = await createShopper('nobuy@example.com');

    const response = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 5, comment: 'Looks great from the pictures.' });

    expect(response.status).toBe(201);
    expect(response.body.data.status).toBe('pending');
    expect(response.body.data.verifiedPurchase).toBe(false);
  });

  it('keeps a pending review out of the public list', async () => {
    const shopper = await createShopper('hidden@example.com');
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 1, comment: 'This should not be public yet.' });

    const list = await client.get(`${API_PREFIX}/reviews/product/${productId}`);
    expect(list.body.data.items).toHaveLength(0);
    expect(list.body.data.meta.total).toBe(0);
  });

  it('refuses a second review of the same product from the same shopper', async () => {
    const shopper = await createShopper('twice@example.com');
    await givePurchase(shopper.id);

    const body = { productId, rating: 4, comment: 'A perfectly good first review.' };
    await client.post(`${API_PREFIX}/reviews`).set(bearer(shopper.token)).send(body);
    const second = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send(body);

    expect(second.status).toBe(409);
  });

  it('rejects an anonymous review', async () => {
    const response = await client
      .post(`${API_PREFIX}/reviews`)
      .send({ productId, rating: 5, comment: 'Signed out and still reviewing.' });

    expect(response.status).toBe(401);
  });

  it('rejects a rating outside one to five', async () => {
    const shopper = await createShopper('badrating@example.com');
    const response = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 6, comment: 'Six stars is not a thing here.' });

    expect(response.status).toBe(422);
  });
});

describe("the product's cached rating", () => {
  it('is recomputed from the published reviews', async () => {
    const first = await createShopper('one@example.com', 'Amina', 'Hassan');
    const second = await createShopper('two@example.com', 'Brian', 'Otieno');
    await givePurchase(first.id);
    await givePurchase(second.id);

    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(first.token))
      .send({ productId, rating: 5, comment: 'Excellent, would buy this again.' });
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(second.token))
      .send({ productId, rating: 4, comment: 'Good product, delivery was quick.' });

    const product = await ProductModel.findById(productId).exec();
    expect(product?.reviewCount).toBe(2);
    expect(product?.ratingAverage).toBe(4.5);
  });

  it('excludes a review still in moderation', async () => {
    const shopper = await createShopper('pending@example.com');
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 1, comment: 'Not counted until it is approved.' });

    const product = await ProductModel.findById(productId).exec();
    expect(product?.reviewCount).toBe(0);
    expect(product?.ratingAverage).toBe(0);
  });

  it('moves when an admin publishes a held review', async () => {
    const shopper = await createShopper('held@example.com');
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 3, comment: 'Middling, but honest enough.' });

    await client
      .patch(`${API_PREFIX}/admin/reviews/${created.body.data.id}/status`)
      .set(bearer(adminToken))
      .send({ status: 'published' });

    const product = await ProductModel.findById(productId).exec();
    expect(product?.reviewCount).toBe(1);
    expect(product?.ratingAverage).toBe(3);
  });

  it('drops back when a published review is rejected', async () => {
    const shopper = await createShopper('gone@example.com');
    await givePurchase(shopper.id);
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 5, comment: 'Published first, taken down after.' });

    await client
      .patch(`${API_PREFIX}/admin/reviews/${created.body.data.id}/status`)
      .set(bearer(adminToken))
      .send({ status: 'rejected', note: 'Spam' });

    const product = await ProductModel.findById(productId).exec();
    expect(product?.reviewCount).toBe(0);
    expect(product?.ratingAverage).toBe(0);
  });
});

describe('GET /api/v1/reviews/product/:productId/stats', () => {
  it('reports the histogram and the recommend share', async () => {
    const ratings = [5, 5, 4, 2];
    for (const [index, rating] of ratings.entries()) {
      const shopper = await createShopper(`stat${index}@example.com`);
      await givePurchase(shopper.id);
      await client
        .post(`${API_PREFIX}/reviews`)
        .set(bearer(shopper.token))
        .send({ productId, rating, comment: `Review number ${index} with enough text.` });
    }

    const response = await client.get(`${API_PREFIX}/reviews/product/${productId}/stats`);
    const stats = response.body.data;

    expect(stats.totalReviews).toBe(4);
    expect(stats.averageRating).toBe(4);
    expect(stats.fiveStars).toBe(2);
    expect(stats.fourStars).toBe(1);
    expect(stats.twoStars).toBe(1);
    // Four- and five-star reviews are three of the four.
    expect(stats.recommendPercent).toBe(75);
  });

  it('returns zeroes rather than NaN for an unreviewed product', async () => {
    const response = await client.get(`${API_PREFIX}/reviews/product/${productId}/stats`);
    expect(response.body.data.totalReviews).toBe(0);
    expect(response.body.data.averageRating).toBe(0);
    expect(response.body.data.fiveStarsPercentage).toBe(0);
  });
});

describe('helpfulness votes', () => {
  it('toggles a like on and off, keeping the counts in step', async () => {
    const author = await createShopper('author@example.com');
    await givePurchase(author.id);
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(author.token))
      .send({ productId, rating: 5, comment: 'A review other people can vote on.' });
    const reviewId = created.body.data.id;

    const voter = await createShopper('voter@example.com');

    const liked = await client
      .post(`${API_PREFIX}/reviews/${reviewId}/like`)
      .set(bearer(voter.token));
    expect(liked.body.data.likeCount).toBe(1);
    expect(liked.body.data.userHasLiked).toBe(true);
    expect(liked.body.data.helpfulScore).toBe(1);

    const unliked = await client
      .post(`${API_PREFIX}/reviews/${reviewId}/like`)
      .set(bearer(voter.token));
    expect(unliked.body.data.likeCount).toBe(0);
    expect(unliked.body.data.userHasLiked).toBe(false);
  });

  it('withdraws the opposite reaction rather than holding both', async () => {
    const author = await createShopper('author2@example.com');
    await givePurchase(author.id);
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(author.token))
      .send({ productId, rating: 5, comment: 'Another review to vote on here.' });
    const reviewId = created.body.data.id;

    const voter = await createShopper('voter2@example.com');
    await client.post(`${API_PREFIX}/reviews/${reviewId}/like`).set(bearer(voter.token));
    const disliked = await client
      .post(`${API_PREFIX}/reviews/${reviewId}/dislike`)
      .set(bearer(voter.token));

    expect(disliked.body.data.likeCount).toBe(0);
    expect(disliked.body.data.dislikeCount).toBe(1);
    expect(disliked.body.data.userHasLiked).toBe(false);
    expect(disliked.body.data.userHasDisliked).toBe(true);
    expect(disliked.body.data.helpfulScore).toBe(-1);
  });

  it('refuses a vote on your own review', async () => {
    const author = await createShopper('selfvote@example.com');
    await givePurchase(author.id);
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(author.token))
      .send({ productId, rating: 5, comment: 'Voting this one up myself, surely.' });

    const response = await client
      .post(`${API_PREFIX}/reviews/${created.body.data.id}/like`)
      .set(bearer(author.token));

    expect(response.status).toBe(400);
  });

  it('reports another shopper’s vote as not the caller’s own', async () => {
    const author = await createShopper('a3@example.com');
    await givePurchase(author.id);
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(author.token))
      .send({ productId, rating: 4, comment: 'A review with one vote on it.' });
    const reviewId = created.body.data.id;

    const voter = await createShopper('v3@example.com');
    await client.post(`${API_PREFIX}/reviews/${reviewId}/like`).set(bearer(voter.token));

    const bystander = await createShopper('b3@example.com');
    const list = await client
      .get(`${API_PREFIX}/reviews/product/${productId}`)
      .set(bearer(bystander.token));

    expect(list.body.data.items[0].likeCount).toBe(1);
    expect(list.body.data.items[0].userHasLiked).toBe(false);
  });
});

describe('listing, sorting and filtering', () => {
  async function seedThree(): Promise<void> {
    const rows = [
      { email: 's1@example.com', rating: 5, comment: 'Genuine and sealed, very happy indeed.' },
      { email: 's2@example.com', rating: 3, comment: 'It was fine, nothing to complain about.' },
      { email: 's3@example.com', rating: 1, comment: 'Did not work for me at all, sadly.' },
    ];
    for (const row of rows) {
      const shopper = await createShopper(row.email);
      await givePurchase(shopper.id);
      await client
        .post(`${API_PREFIX}/reviews`)
        .set(bearer(shopper.token))
        .send({ productId, rating: row.rating, comment: row.comment });
    }
  }

  it('filters to a single star bucket', async () => {
    await seedThree();
    const response = await client.get(`${API_PREFIX}/reviews/product/${productId}?rating=5`);
    expect(response.body.data.items).toHaveLength(1);
    expect(response.body.data.items[0].rating).toBe(5);
  });

  it('orders highest rated first when asked', async () => {
    await seedThree();
    const response = await client.get(
      `${API_PREFIX}/reviews/product/${productId}?sort=rating_high`,
    );
    const ratings = response.body.data.items.map((r: { rating: number }) => r.rating);
    expect(ratings).toEqual([5, 3, 1]);
  });

  it('puts a featured review at the top of every ordering', async () => {
    await seedThree();
    const oneStar = await ReviewModel.findOne({ rating: 1 }).exec();
    await client
      .patch(`${API_PREFIX}/admin/reviews/${oneStar?.id}/feature`)
      .set(bearer(adminToken))
      .send({ isFeatured: true });

    const response = await client.get(
      `${API_PREFIX}/reviews/product/${productId}?sort=rating_high`,
    );
    expect(response.body.data.items[0].rating).toBe(1);
    expect(response.body.data.items[0].isFeatured).toBe(true);
  });

  it('shortens the reviewer’s surname to an initial', async () => {
    const shopper = await createShopper('privacy@example.com', 'Wanjiru', 'Kamau');
    await givePurchase(shopper.id);
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 5, comment: 'A review that should not name me fully.' });

    const response = await client.get(`${API_PREFIX}/reviews/product/${productId}`);
    expect(response.body.data.items[0].user.name).toBe('Wanjiru K.');
    expect(JSON.stringify(response.body)).not.toContain('privacy@example.com');
  });
});

describe('the store-wide feed behind the home page', () => {
  it('spans products and names the one each review is about', async () => {
    const first = await createShopper('s1@example.com');
    await givePurchase(first.id);
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(first.token))
      .send({ productId, rating: 5, comment: 'A review of the first product.' });

    // A second active product with its own review.
    const other = await client
      .post(`${API_PREFIX}/admin/products`)
      .set(bearer(adminToken))
      .send({
        name: 'Niacinamide Serum',
        description: 'Niacinamide serum description.',
        brand: 'The Ordinary',
        categoryId,
        status: 'active',
        variants: [{ sku: 'NIA-30', price: 900, stock: 5, attributes: [] }],
      });
    const second = await createShopper('s2@example.com');
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(second.token))
      .send({
        productId: other.body.data.id,
        rating: 5,
        comment: 'A review of the second product entirely.',
      });
    // Unverified, so it needs publishing before the feed will carry it.
    const queued = await client
      .get(`${API_PREFIX}/admin/reviews?status=pending`)
      .set(bearer(adminToken));
    await client
      .patch(`${API_PREFIX}/admin/reviews/${queued.body.data.items[0].id}/status`)
      .set(bearer(adminToken))
      .send({ status: 'published' });

    const response = await client.get(`${API_PREFIX}/reviews/showcase`);
    const names = response.body.data.items.map(
      (review: { product: { name: string } }) => review.product.name,
    );

    expect(response.body.data.meta.total).toBe(2);
    expect(names).toContain('Vitamin C Serum');
    expect(names).toContain('Niacinamide Serum');
  });

  it('never carries a review still in moderation', async () => {
    const shopper = await createShopper('held@example.com');
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 5, comment: 'Waiting on a moderator still.' });

    const response = await client.get(`${API_PREFIX}/reviews/showcase`);
    expect(response.body.data.items).toHaveLength(0);
  });

  it('honours minRating so the strip can lead with the good ones', async () => {
    for (const [index, rating] of [5, 2].entries()) {
      const shopper = await createShopper(`mix${index}@example.com`);
      await givePurchase(shopper.id);
      await client
        .post(`${API_PREFIX}/reviews`)
        .set(bearer(shopper.token))
        .send({ productId, rating, comment: `Review number ${index} of two.` });
    }

    const response = await client.get(`${API_PREFIX}/reviews/showcase?minRating=4`);

    expect(response.body.data.items).toHaveLength(1);
    expect(response.body.data.items[0].rating).toBe(5);
  });

  /**
   * The honesty guarantee behind the home page headline: the strip may show a
   * flattering selection, but the average printed beside it counts every
   * published review, including the ones the strip filtered out.
   */
  it('reports the store average over every review, not the displayed ones', async () => {
    for (const [index, rating] of [5, 1].entries()) {
      const shopper = await createShopper(`avg${index}@example.com`);
      await givePurchase(shopper.id);
      await client
        .post(`${API_PREFIX}/reviews`)
        .set(bearer(shopper.token))
        .send({ productId, rating, comment: `Honest review number ${index}.` });
    }

    const shown = await client.get(`${API_PREFIX}/reviews/showcase?minRating=4`);
    const stats = await client.get(`${API_PREFIX}/reviews/stats`);

    // The strip shows only the five-star one …
    expect(shown.body.data.items).toHaveLength(1);
    // … while the headline still admits to both.
    expect(stats.body.data.totalReviews).toBe(2);
    expect(stats.body.data.averageRating).toBe(3);
  });

  it('reports zeroes for a store with no reviews', async () => {
    const response = await client.get(`${API_PREFIX}/reviews/stats`);

    expect(response.body.data.totalReviews).toBe(0);
    expect(response.body.data.averageRating).toBe(0);
  });
});

describe('eligibility', () => {
  it('tells a signed-out visitor to sign in', async () => {
    const response = await client.get(
      `${API_PREFIX}/reviews/product/${productId}/eligibility`,
    );
    expect(response.body.data.canReview).toBe(false);
    expect(response.body.data.reason).toBe('unauthenticated');
  });

  it('lets a signed-in shopper who has not reviewed yet write one', async () => {
    const shopper = await createShopper('eligible@example.com');
    const response = await client
      .get(`${API_PREFIX}/reviews/product/${productId}/eligibility`)
      .set(bearer(shopper.token));

    expect(response.body.data.canReview).toBe(true);
    expect(response.body.data.reason).toBe('ok');
  });

  it('reports an existing review so the form can open as an edit', async () => {
    const shopper = await createShopper('existing@example.com');
    await givePurchase(shopper.id);
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 4, comment: 'The review I already left here.' });

    const response = await client
      .get(`${API_PREFIX}/reviews/product/${productId}/eligibility`)
      .set(bearer(shopper.token));

    expect(response.body.data.canReview).toBe(false);
    expect(response.body.data.reason).toBe('already-reviewed');
    expect(response.body.data.existingRating).toBe(4);
  });
});

describe('replies', () => {
  it('badges a reply from staff differently to one from a shopper', async () => {
    const author = await createShopper('replied@example.com');
    await givePurchase(author.id);
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(author.token))
      .send({ productId, rating: 2, comment: 'Something the shop will want to answer.' });
    const reviewId = created.body.data.id;

    const staff = await client
      .post(`${API_PREFIX}/admin/reviews/${reviewId}/replies`)
      .set(bearer(adminToken))
      .send({ comment: 'Sorry to hear that — we have emailed you about a return.' });

    expect(staff.status).toBe(201);
    expect(staff.body.data.replies[0].userType).toBe('seller');
    expect(staff.body.data.replyCount).toBe(1);

    const shopper = await createShopper('otherbuyer@example.com');
    const buyerReply = await client
      .post(`${API_PREFIX}/reviews/${reviewId}/replies`)
      .set(bearer(shopper.token))
      .send({ comment: 'I had the same problem with mine.' });

    expect(buyerReply.body.data.replies[1].userType).toBe('buyer');
    expect(buyerReply.body.data.replyCount).toBe(2);
  });
});

describe('admin moderation', () => {
  it('refuses a customer token', async () => {
    const shopper = await createShopper('notadmin@example.com');
    const response = await client
      .get(`${API_PREFIX}/admin/reviews`)
      .set(bearer(shopper.token));

    expect(response.status).toBe(403);
  });

  it('names the product on each row so the queue is readable', async () => {
    const shopper = await createShopper('queued@example.com');
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(shopper.token))
      .send({ productId, rating: 5, comment: 'A review waiting in the queue here.' });

    const response = await client
      .get(`${API_PREFIX}/admin/reviews?status=pending`)
      .set(bearer(adminToken));

    expect(response.body.data.items[0].product.name).toBe('Vitamin C Serum');
    expect(response.body.data.items[0].product.slug).toBe('vitamin-c-serum');
  });

  it('publishes a batch in one request and rolls the rating up once', async () => {
    for (const index of [0, 1, 2]) {
      const shopper = await createShopper(`bulk${index}@example.com`);
      await client
        .post(`${API_PREFIX}/reviews`)
        .set(bearer(shopper.token))
        .send({ productId, rating: 4, comment: `Bulk review number ${index} here.` });
    }

    const pending = await client
      .get(`${API_PREFIX}/admin/reviews?status=pending`)
      .set(bearer(adminToken));
    const ids = pending.body.data.items.map((r: { id: string }) => r.id);

    const response = await client
      .patch(`${API_PREFIX}/admin/reviews/bulk`)
      .set(bearer(adminToken))
      .send({ ids, status: 'published' });

    expect(response.body.data.updated).toBe(3);

    const product = await ProductModel.findById(productId).exec();
    expect(product?.reviewCount).toBe(3);
    expect(product?.ratingAverage).toBe(4);
  });

  it('counts the queue by state', async () => {
    const held = await createShopper('c1@example.com');
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(held.token))
      .send({ productId, rating: 3, comment: 'One waiting to be looked at.' });

    const live = await createShopper('c2@example.com');
    await givePurchase(live.id);
    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(live.token))
      .send({ productId, rating: 5, comment: 'One that went straight through.' });

    const response = await client
      .get(`${API_PREFIX}/admin/reviews/counts`)
      .set(bearer(adminToken));

    expect(response.body.data.pending).toBe(1);
    expect(response.body.data.published).toBe(1);
    expect(response.body.data.total).toBe(2);
  });

  it('deleting a review returns the rating to what it was', async () => {
    const first = await createShopper('d1@example.com');
    const second = await createShopper('d2@example.com');
    await givePurchase(first.id);
    await givePurchase(second.id);

    await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(first.token))
      .send({ productId, rating: 5, comment: 'The review that stays behind.' });
    const doomed = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(second.token))
      .send({ productId, rating: 1, comment: 'The review that gets removed.' });

    await client
      .delete(`${API_PREFIX}/admin/reviews/${doomed.body.data.id}`)
      .set(bearer(adminToken));

    const product = await ProductModel.findById(productId).exec();
    expect(product?.reviewCount).toBe(1);
    expect(product?.ratingAverage).toBe(5);
  });
});

describe('editing your own review', () => {
  it('refuses to edit somebody else’s', async () => {
    const author = await createShopper('mine@example.com');
    await givePurchase(author.id);
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(author.token))
      .send({ productId, rating: 5, comment: 'This review belongs to its author.' });

    const stranger = await createShopper('yours@example.com');
    const response = await client
      .patch(`${API_PREFIX}/reviews/${created.body.data.id}`)
      .set(bearer(stranger.token))
      .send({ rating: 1 });

    expect(response.status).toBe(403);
  });

  it('rolls the product rating up after a rating change', async () => {
    const author = await createShopper('changed@example.com');
    await givePurchase(author.id);
    const created = await client
      .post(`${API_PREFIX}/reviews`)
      .set(bearer(author.token))
      .send({ productId, rating: 5, comment: 'Five stars, at least for now.' });

    await client
      .patch(`${API_PREFIX}/reviews/${created.body.data.id}`)
      .set(bearer(author.token))
      .send({ rating: 2 });

    const product = await ProductModel.findById(productId).exec();
    expect(product?.ratingAverage).toBe(2);
    expect(product?.reviewCount).toBe(1);
  });
});
