import { connectDatabase, disconnectDatabase } from '@database/connection';
import { CollectionModel } from '@modules/collections';
import { logger } from '@utils/logger';

/**
 * Seeds the home page's merchandising shelves.
 *
 * These mirror the four shelves the storefront already renders, but as rows
 * rather than hardcoded queries: their order, size, window and copy are all
 * editable, and a fifth shelf needs no deploy. Each is `automatic`, so
 * membership keeps up with the catalogue on its own.
 *
 * Idempotent: matched on slug with no overwrite, so a merchandiser's edits
 * survive a re-run.
 */
const SHELVES = [
  {
    name: 'New arrivals',
    slug: 'new-arrivals',
    subtitle: 'Just landed in skincare, haircare, fragrance and makeup.',
    rule: 'newest' as const,
    // A month is long enough to fill the shelf while a new store is stocking
    // up, and short enough that "new" stays honest.
    ruleWindowDays: 30,
    position: 0,
  },
  {
    name: 'Bestsellers',
    slug: 'bestsellers',
    subtitle: 'The products Kenyan shoppers keep coming back for.',
    rule: 'best_selling' as const,
    // A quarter, so a single big week cannot own the shelf for a year.
    ruleWindowDays: 90,
    position: 1,
  },
  {
    name: 'On sale now',
    slug: 'on-sale',
    subtitle: 'Genuine stock from top brands, reduced while it lasts.',
    rule: 'on_sale' as const,
    ruleWindowDays: null,
    position: 2,
  },
  {
    name: 'Trending this week',
    slug: 'trending',
    subtitle: 'Moving fastest across Nairobi and beyond right now.',
    rule: 'trending' as const,
    // Matches the shelf's own promise to the shopper.
    ruleWindowDays: 7,
    position: 3,
  },
];

export async function seedCollections(): Promise<{ created: number; existing: number }> {
  const counts = { created: 0, existing: 0 };

  for (const shelf of SHELVES) {
    const existing = await CollectionModel.findOne({ slug: shelf.slug }).exec();
    if (existing) {
      counts.existing += 1;
      continue;
    }

    await CollectionModel.create({
      ...shelf,
      type: 'automatic',
      limit: 12,
      members: [],
      pinned: [],
      isActive: true,
    });
    counts.created += 1;
  }

  logger.info(counts, 'Collection seed complete');
  return counts;
}

// `npm run seed:collections`
if (require.main === module) {
  connectDatabase()
    .then(seedCollections)
    .then(() => disconnectDatabase())
    .then(() => process.exit(0))
    .catch((error) => {
      logger.error({ error }, 'Collection seed failed');
      process.exit(1);
    });
}
