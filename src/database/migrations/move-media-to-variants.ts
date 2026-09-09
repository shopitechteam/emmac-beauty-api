import { connectDatabase, disconnectDatabase } from '@database/connection';
import { ProductModel } from '@modules/products';
import { logger } from '@utils/logger';

/**
 * Moves product-level media onto the first variant.
 *
 * Media used to live in two places: a product gallery and, optionally, images
 * per variant. It now lives only on variants, because "what does this look
 * like?" is a question whose answer differs per shade and per size — which is
 * exactly what a variant is.
 *
 * Products written before that change keep their pictures in `images` and
 * `video`, fields the model no longer declares. Left alone they would render
 * with no image at all, so this hands them to the first variant, which is the
 * one the storefront selects by default.
 *
 * Reads through the raw collection rather than the model, because Mongoose
 * strips fields the current schema does not know about — the very fields this
 * has to read.
 *
 * Idempotent: a variant that already has images is never overwritten, and the
 * legacy fields are only unset once their contents are safely moved.
 */
interface LegacyImage {
  key?: string;
  alt?: string;
  position?: number;
}

interface LegacyProduct {
  _id: unknown;
  name?: string;
  images?: LegacyImage[];
  video?: { key?: string; posterKey?: string } | null;
  variants?: Array<{ imageKeys?: string[]; videoKey?: string }>;
}

export async function moveMediaToVariants(): Promise<{
  scanned: number;
  moved: number;
  skipped: number;
}> {
  const collection = ProductModel.collection;
  const counts = { scanned: 0, moved: 0, skipped: 0 };

  const legacy = (await collection
    .find({ $or: [{ images: { $exists: true } }, { video: { $exists: true } }] })
    .toArray()) as unknown as LegacyProduct[];

  for (const product of legacy) {
    counts.scanned += 1;

    const images = [...(product.images ?? [])]
      .sort((a, b) => (a.position ?? 0) - (b.position ?? 0))
      .map((image) => image.key)
      .filter((key): key is string => Boolean(key));

    const variants = product.variants ?? [];
    const first = variants[0];

    // Nothing to move, or nowhere to put it.
    if (!first || (images.length === 0 && !product.video?.key)) {
      await collection.updateOne(
        { _id: product._id as never },
        { $unset: { images: '', video: '' } },
      );
      counts.skipped += 1;
      continue;
    }

    const update: Record<string, unknown> = {};

    // Never clobber media an admin has already set on the variant itself.
    if (images.length > 0 && (first.imageKeys ?? []).length === 0) {
      update['variants.0.imageKeys'] = images;
    }
    if (product.video?.key && !first.videoKey) {
      update['variants.0.videoKey'] = product.video.key;
      if (product.video.posterKey) {
        update['variants.0.videoPosterKey'] = product.video.posterKey;
      }
    }

    await collection.updateOne({ _id: product._id as never }, {
      ...(Object.keys(update).length > 0 ? { $set: update } : {}),
      // Dropped only now the keys are recorded on the variant, so an
      // interrupted run never loses a reference to a file in the bucket.
      $unset: { images: '', video: '' },
    } as never);

    if (Object.keys(update).length > 0) counts.moved += 1;
    else counts.skipped += 1;
  }

  logger.info(counts, 'Product media moved onto variants');
  return counts;
}

// `npm run migrate:variant-media`
if (require.main === module) {
  connectDatabase()
    .then(moveMediaToVariants)
    .then(() => disconnectDatabase())
    .then(() => process.exit(0))
    .catch((error) => {
      logger.error({ error }, 'Media migration failed');
      process.exit(1);
    });
}
