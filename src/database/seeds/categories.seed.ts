import { connectDatabase, disconnectDatabase } from '@database/connection';
import { logger } from '@utils/logger';
import { CategoryModel } from '@modules/categories';

/**
 * Seeds the taxonomy the storefront currently hardcodes in
 * `emmac-web/src/features/home/mock-data.ts`, so the shop-by-category strip
 * has real rows to read the day it switches off the mock array.
 *
 * Idempotent: matched on slug, so running it twice changes nothing and it is
 * safe against a database that already has categories. Deliberately seeds no
 * images — those are uploaded through the admin panel, which is the whole
 * point of the module. `icon` carries the strip until then.
 */
const CATEGORIES = [
  {
    name: 'Health & Beauty',
    slug: 'health-beauty',
    icon: '✨',
    children: [
      { name: 'Skincare', slug: 'skincare', icon: '✨' },
      { name: 'Haircare', slug: 'haircare', icon: '💆' },
      { name: 'Fragrance', slug: 'fragrance', icon: '🌸' },
      { name: 'Makeup', slug: 'makeup', icon: '💄' },
      { name: 'Vitamins & Collagen', slug: 'vitamins', icon: '💊' },
      { name: "Men's Grooming", slug: 'mens-grooming', icon: '🪒' },
      { name: 'Nail Care', slug: 'nailcare', icon: '💅' },
      { name: 'Natural & Organic', slug: 'natural-organic', icon: '🌿' },
    ],
  },
];

export async function seedCategories(): Promise<void> {
  let created = 0;

  for (const [index, parent] of CATEGORIES.entries()) {
    const parentDoc = await CategoryModel.findOneAndUpdate(
      { slug: parent.slug },
      {
        $setOnInsert: {
          name: parent.name,
          slug: parent.slug,
          icon: parent.icon,
          parent: null,
          level: 1,
          position: index,
          isActive: true,
          seoKeywords: [],
        },
      },
      { upsert: true, new: true, setDefaultsOnInsert: true },
    ).exec();

    for (const [childIndex, child] of parent.children.entries()) {
      const result = await CategoryModel.updateOne(
        { slug: child.slug },
        {
          $setOnInsert: {
            name: child.name,
            slug: child.slug,
            icon: child.icon,
            parent: parentDoc._id,
            level: 2,
            position: childIndex,
            isActive: true,
            seoKeywords: [],
          },
        },
        { upsert: true, setDefaultsOnInsert: true },
      ).exec();
      if (result.upsertedCount) created += 1;
    }
  }

  logger.info({ created }, 'Category seed complete');
}

// `npm run seed:categories`
if (require.main === module) {
  connectDatabase()
    .then(seedCategories)
    .then(() => disconnectDatabase())
    .then(() => process.exit(0))
    .catch((error) => {
      logger.error({ error }, 'Category seed failed');
      process.exit(1);
    });
}
