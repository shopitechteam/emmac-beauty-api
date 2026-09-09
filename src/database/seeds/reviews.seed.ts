import { Types } from 'mongoose';
import { connectDatabase, disconnectDatabase } from '@database/connection';
import { UserModel } from '@modules/auth';
import { ProductModel } from '@modules/products';
import { ReviewModel, reviewService } from '@modules/reviews';
import { logger } from '@utils/logger';

/**
 * Seeds a believable spread of reviews across the live catalogue.
 *
 * Development data, not fixtures: the PDP's rating summary, histogram, sort
 * order and helpfulness ranking are all invisible against an empty collection,
 * and reading them wrong is the kind of bug that only shows with real spread.
 *
 * Idempotent — a product that already has reviews is skipped, so a re-run
 * after adding products only fills the gaps.
 */

/** Reviewers, created if absent. Marked so they are obvious in the admin. */
const SEED_REVIEWERS = [
  { email: 'wanjiru.seed@emmac.local', firstName: 'Wanjiru', lastName: 'Kamau' },
  { email: 'brian.seed@emmac.local', firstName: 'Brian', lastName: 'Otieno' },
  { email: 'amina.seed@emmac.local', firstName: 'Amina', lastName: 'Hassan' },
  { email: 'joy.seed@emmac.local', firstName: 'Joy', lastName: 'Njeri' },
  { email: 'kevin.seed@emmac.local', firstName: 'Kevin', lastName: 'Mwangi' },
  { email: 'faith.seed@emmac.local', firstName: 'Faith', lastName: 'Chebet' },
];

/**
 * Comment bodies by star rating.
 *
 * Written per rating rather than pulled from one pool, so a one-star review
 * never reads like praise — which is exactly the mismatch that makes seeded
 * data useless for judging the panel.
 */
const COMMENTS: Record<number, string[]> = {
  5: [
    'Arrived sealed and exactly as described. The scent is lovely and it absorbed fast without leaving my skin greasy. Ordering the bigger size next.',
    'Genuine product, I have used this brand before and this is the real thing. Delivery to Nairobi took two days and the packaging was solid.',
    'Honestly better than I expected for the price. Three weeks in and my skin is noticeably calmer. Would buy again without hesitating.',
  ],
  4: [
    'Works well and the quality is there. Only reason it is not five stars is the pump can be a bit stiff at the start, but that settled after a few uses.',
    'Good product and it does what it promises. Delivery was a day later than the estimate but the seller kept me updated throughout.',
    'Happy with it overall. The scent is stronger than I expected which some people will love, I just use slightly less than the label suggests.',
  ],
  3: [
    'It is fine. Does the job but I did not see a dramatic difference after a month. Packaging and delivery were both good though.',
    'Average for what it costs. Nothing wrong with it, just did not suit my skin type as well as I hoped. Might work better for someone with drier skin.',
  ],
  2: [
    'Not really for me. The texture is heavier than described and it took a long time to absorb. Delivery and packaging were fine.',
    'Expected more at this price. It is genuine and arrived sealed, but the results were not close to what I was hoping for.',
  ],
  1: [
    'Did not work for me at all and it irritated my skin within a few days. Support did respond quickly when I raised it, which I appreciated.',
  ],
};

/**
 * The rating mix a real listing shows.
 *
 * Weighted towards four and five stars because that is what an actual product
 * page looks like — a flat spread would make the histogram look broken and
 * hide any bug in its scaling.
 */
const RATING_MIX = [5, 5, 5, 5, 4, 5, 4, 4, 5, 3, 5, 4, 2, 5, 4, 5, 3, 5, 4, 1];

/** Deterministic pick, so a re-seed of the same product produces the same set. */
function pick<T>(items: T[], seed: number): T {
  return items[seed % items.length] as T;
}

/**
 * Stand-in voter ids for a review's like and dislike arrays.
 *
 * The arrays are the truth — every reaction recomputes `likeCount` from their
 * length — so seeding a bare count would leave the first real tap resetting a
 * "13 people found this helpful" review to 1. There are only a handful of seed
 * shoppers and a believable review has more votes than that, so the extra
 * voters are generated ids: nothing dereferences them, and only their count
 * and the absence of the viewer's own id are ever read.
 */
function voters(howMany: number): Types.ObjectId[] {
  return Array.from({ length: Math.max(0, howMany) }, () => new Types.ObjectId());
}

export async function seedReviews(): Promise<{
  products: number;
  reviews: number;
  skipped: number;
}> {
  // Reviewers first: every review needs an author, and the PDP renders their
  // name and initial straight from these rows.
  const reviewers = await Promise.all(
    SEED_REVIEWERS.map(async (person) => {
      const existing = await UserModel.findOne({ email: person.email }).exec();
      if (existing) return existing;
      return UserModel.create({
        ...person,
        roles: ['customer'],
        status: 'active',
        emailVerified: true,
      });
    }),
  );

  // `SEED_REVIEWS_RESET=true` clears what this seed wrote before writing
  // again — only reviews authored by the seed accounts, so a review left by a
  // real shopper during testing is never swept up with them.
  if (process.env.SEED_REVIEWS_RESET === 'true') {
    const removed = await ReviewModel.deleteMany({
      user: { $in: reviewers.map((person) => person._id) },
    }).exec();
    logger.info({ removed: removed.deletedCount }, 'Cleared previously seeded reviews');
  }

  const products = await ProductModel.find({ status: 'active' }).select('_id name').exec();
  const counts = { products: 0, reviews: 0, skipped: 0 };

  for (const [index, product] of products.entries()) {
    const existing = await ReviewModel.countDocuments({ product: product._id }).exec();
    if (existing > 0) {
      counts.skipped += 1;
      continue;
    }

    // Between three and six reviews per product, varying by position so the
    // shelves do not all show the identical count.
    const howMany = Math.min(3 + (index % 4), reviewers.length);
    const now = Date.now();

    const docs = [];
    for (let n = 0; n < howMany; n += 1) {
      const reviewer = reviewers[n];
      if (!reviewer) continue;

      const rating = pick(RATING_MIX, index * 7 + n * 3);
      const comment = pick(COMMENTS[rating] ?? COMMENTS[5] ?? [], index + n);

      // Spread over the last few months, so "most recent" has something to
      // order and the dates do not all read as today.
      const daysAgo = 3 + ((index * 5 + n * 11) % 120);
      const createdAt = new Date(now - daysAgo * 24 * 60 * 60 * 1000);

      // A plausible helpfulness spread: the higher-rated reviews attract more
      // votes, which is what makes the "most helpful" sort visibly different
      // from "most recent".
      const likes = voters((rating >= 4 ? 6 : 1) + ((index + n * 3) % 9));
      const dislikes = voters((rating <= 2 ? 3 : 0) + ((index + n) % 3));

      docs.push({
        product: product._id,
        user: reviewer._id,
        rating,
        comment,
        status: 'published' as const,
        // Seeded reviews carry the badge: an unverified sample would leave the
        // verified filter with nothing to show.
        verifiedPurchase: n % 3 !== 2,
        likes,
        dislikes,
        likeCount: likes.length,
        dislikeCount: dislikes.length,
        helpfulScore: likes.length - dislikes.length,
        replyCount: 0,
        createdAt,
        updatedAt: createdAt,
      });
    }

    // Saved one at a time with `timestamps: false`, which is what lets the
    // backdated `createdAt` survive — Mongoose otherwise stamps every write
    // with the current time, and the whole set would land on today with
    // nothing for the date sort to order. `insertMany` has no such option.
    await Promise.all(docs.map((doc) => new ReviewModel(doc).save({ timestamps: false })));
    counts.reviews += docs.length;
    counts.products += 1;
  }

  // One pass at the end rather than per product: it rewrites every product's
  // cached ratingAverage and reviewCount from the rows just inserted.
  await reviewService.resyncAllRatings();

  logger.info(counts, 'Review seed complete');
  return counts;
}

// `npm run seed:reviews`
if (require.main === module) {
  connectDatabase()
    .then(seedReviews)
    .then(() => disconnectDatabase())
    .then(() => process.exit(0))
    .catch((error) => {
      logger.error({ error }, 'Review seed failed');
      process.exit(1);
    });
}
