import { connectDatabase, disconnectDatabase } from '@database/connection';
import { CategoryModel } from '@modules/categories';
import { storageService } from '@services/storage.service';
import { logger } from '@utils/logger';

/**
 * Pulls category images that are still remote URLs into our own R2 bucket.
 *
 * The taxonomy seed stores stock photo URLs so the storefront has something to
 * render on day one, but an external URL is not an asset we own: it can rot,
 * it cannot be replaced through the admin panel, and it leaks every page view
 * to a third party. This downloads each one, uploads it under `categories/`,
 * and rewrites `imageKey` to the object key — after which the category is
 * indistinguishable from one whose image an admin uploaded by hand.
 *
 * Idempotent: a category whose `imageKey` is already a key (not a URL) is
 * skipped, so re-running costs nothing and never re-uploads.
 */

/** R2 accepts what the upload allowlist accepts; anything else is skipped. */
const SUPPORTED = new Set(['image/jpeg', 'image/png', 'image/webp', 'image/avif']);

interface Counts {
  migrated: number;
  skipped: number;
  failed: number;
}

function isRemoteUrl(value?: string | null): boolean {
  return Boolean(value && /^https?:\/\//i.test(value));
}

async function download(url: string): Promise<{ body: Buffer; contentType: string }> {
  const response = await fetch(url, {
    // A stock-photo host that hangs must not hang the whole migration.
    signal: AbortSignal.timeout(20_000),
  });

  if (!response.ok) {
    throw new Error(`Download failed with status ${response.status}`);
  }

  // Split off any charset parameter — R2 wants the bare media type.
  const contentType = (response.headers.get('content-type') ?? '').split(';')[0]?.trim() ?? '';
  if (!SUPPORTED.has(contentType)) {
    throw new Error(`Unsupported content type: ${contentType || 'unknown'}`);
  }

  return { body: Buffer.from(await response.arrayBuffer()), contentType };
}

export async function migrateCategoryImages(): Promise<Counts> {
  const counts: Counts = { migrated: 0, skipped: 0, failed: 0 };

  const categories = await CategoryModel.find({
    imageKey: { $exists: true, $ne: null },
  }).exec();

  for (const category of categories) {
    if (!isRemoteUrl(category.imageKey)) {
      counts.skipped += 1;
      continue;
    }

    try {
      const { body, contentType } = await download(category.imageKey as string);
      const key = await storageService.putObject('categories', body, contentType);

      // Only recorded once the object is safely in the bucket, so a failed
      // upload leaves the working stock URL in place rather than a dead key.
      category.imageKey = key;
      await category.save();

      counts.migrated += 1;
      logger.info(
        { slug: category.slug, key, bytes: body.byteLength },
        'Category image migrated to R2',
      );
    } catch (error) {
      counts.failed += 1;
      logger.error(
        { err: error, slug: category.slug },
        'Category image migration failed; the existing URL was left in place',
      );
    }
  }

  logger.info(counts, 'Category image migration complete');
  return counts;
}

// `npm run seed:category-images`
if (require.main === module) {
  connectDatabase()
    .then(migrateCategoryImages)
    .then(() => disconnectDatabase())
    .then(() => process.exit(0))
    .catch((error) => {
      logger.error({ error }, 'Category image migration failed');
      process.exit(1);
    });
}
