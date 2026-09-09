import { randomUUID } from 'node:crypto';
import {
  DeleteObjectCommand,
  HeadObjectCommand,
  PutObjectCommand,
  S3Client,
} from '@aws-sdk/client-s3';
import { getSignedUrl } from '@aws-sdk/s3-request-presigner';
import { env } from '@config/env.config';
import { BadRequestError, ServiceUnavailableError } from '@common/errors';

/**
 * Cloudflare R2, through its S3-compatible API.
 *
 * The API never carries image bytes. It signs a short-lived PUT URL, the
 * browser uploads straight to R2, and only the resulting key comes back to be
 * stored on the record. That keeps BODY_LIMIT small, keeps large uploads off
 * the API's event loop, and means a slow upload on a Kenyan mobile connection
 * ties up no server resources at all.
 *
 * Only the key is persisted. Public URLs are derived at read time from
 * `R2_PUBLIC_BASE_URL`, so moving buckets or putting a CDN domain in front is
 * a config change rather than a database migration.
 */

/** What a browser is allowed to upload, and what extension each maps to. */
const ALLOWED_IMAGE_TYPES: Record<string, string> = {
  'image/jpeg': 'jpg',
  'image/png': 'png',
  'image/webp': 'webp',
  'image/avif': 'avif',
};

/**
 * Product video. Deliberately narrow: these three cover every browser and
 * phone camera worth supporting, and an open list would let an admin upload a
 * container no shopper's browser can play.
 */
const ALLOWED_VIDEO_TYPES: Record<string, string> = {
  'video/mp4': 'mp4',
  'video/webm': 'webm',
  'video/quicktime': 'mov',
};

const ALLOWED_CONTENT_TYPES: Record<string, string> = {
  ...ALLOWED_IMAGE_TYPES,
  ...ALLOWED_VIDEO_TYPES,
};

export function isVideoType(contentType: string): boolean {
  return contentType in ALLOWED_VIDEO_TYPES;
}

/**
 * 8 MB. Advisory: it is returned to the client so the admin UI can reject an
 * oversized file before uploading, and it is enforced again when the category
 * is saved by refusing a key whose object exceeds it. A presigned PUT cannot
 * itself cap the body size — only a presigned POST policy can, which R2 does
 * not support — so treat a bucket-side lifecycle/size rule as the backstop.
 */
export const MAX_UPLOAD_BYTES = 8 * 1024 * 1024;

/**
 * 120 MB for video. A product clip is short, but a phone shooting 4K produces
 * far more per second than any still, so the image cap would reject almost
 * every real recording.
 */
export const MAX_VIDEO_BYTES = 120 * 1024 * 1024;

/** The cap that applies to a given upload. */
export function maxBytesFor(contentType: string): number {
  return isVideoType(contentType) ? MAX_VIDEO_BYTES : MAX_UPLOAD_BYTES;
}

let client: S3Client | undefined;

function getClient(): S3Client {
  if (!env.r2.configured) {
    throw new ServiceUnavailableError('Object storage is not configured');
  }
  if (!client) {
    client = new S3Client({
      region: 'auto',
      endpoint: env.r2.endpoint,
      credentials: {
        accessKeyId: env.r2.accessKeyId,
        secretAccessKey: env.r2.secretAccessKey,
      },
    });
  }
  return client;
}

export interface SignedUpload {
  /** Presigned PUT the browser sends the file to. Expires quickly. */
  uploadUrl: string;
  /** Persist this on the record — not the URL. */
  key: string;
  /** Where the object will be readable once the PUT succeeds. */
  publicUrl: string;
  expiresInSeconds: number;
  maxBytes: number;
  /** The browser must send exactly this Content-Type or the signature fails. */
  contentType: string;
}

export class StorageService {
  /**
   * Uploads bytes the process already holds, and returns the stored key.
   *
   * The browser path deliberately never sends bytes through the API, but a
   * seed or a migration has the file in hand and no browser to hand it to.
   * Same key shape and same type allowlist as the presigned path, so an object
   * put here is indistinguishable from one an admin uploaded.
   */
  async putObject(folder: string, body: Buffer, contentType: string): Promise<string> {
    const extension = ALLOWED_CONTENT_TYPES[contentType];
    if (!extension) {
      throw new BadRequestError(
        `Unsupported image type. Allowed: ${Object.keys(ALLOWED_CONTENT_TYPES).join(', ')}`,
      );
    }
    const cap = maxBytesFor(contentType);
    if (body.byteLength > cap) {
      throw new BadRequestError(
        `File is too large. Maximum ${Math.round(cap / (1024 * 1024))}MB`,
      );
    }

    const safeFolder = folder.replace(/[^a-z0-9-]/gi, '').toLowerCase();
    if (!safeFolder) throw new BadRequestError('Invalid upload folder');

    const key = `${safeFolder}/${randomUUID()}.${extension}`;

    await getClient().send(
      new PutObjectCommand({
        Bucket: env.r2.bucket,
        Key: key,
        Body: body,
        ContentType: contentType,
      }),
    );

    return key;
  }

  /**
   * `folder` namespaces the key ("categories", "products"). The filename is
   * always generated: an admin-supplied name could collide, carry a path
   * traversal, or leak something. The original name is not needed — nothing
   * reads keys by hand.
   */
  async createSignedUpload(folder: string, contentType: string): Promise<SignedUpload> {
    const extension = ALLOWED_CONTENT_TYPES[contentType];
    if (!extension) {
      throw new BadRequestError(
        `Unsupported image type. Allowed: ${Object.keys(ALLOWED_CONTENT_TYPES).join(', ')}`,
      );
    }

    const safeFolder = folder.replace(/[^a-z0-9-]/gi, '').toLowerCase();
    if (!safeFolder) throw new BadRequestError('Invalid upload folder');

    const key = `${safeFolder}/${randomUUID()}.${extension}`;

    const uploadUrl = await getSignedUrl(
      getClient(),
      new PutObjectCommand({
        Bucket: env.r2.bucket,
        Key: key,
        // Part of the signature: the browser must send this exact
        // Content-Type or R2 rejects the PUT, so an admin cannot sign for a
        // .webp and upload an executable.
        ContentType: contentType,
      }),
      { expiresIn: env.r2.uploadUrlTtlSeconds },
    );

    return {
      uploadUrl,
      key,
      publicUrl: this.publicUrl(key),
      expiresInSeconds: env.r2.uploadUrlTtlSeconds,
      maxBytes: maxBytesFor(contentType),
      contentType,
    };
  }

  /**
   * Confirms a key really was uploaded before it is persisted on a record.
   *
   * Without this the API would happily store a key the admin invented, or one
   * whose upload failed halfway, and the site would render a broken image. It
   * is also where the size and type limits are actually enforced, since a
   * presigned PUT cannot cap the body itself.
   */
  async assertUploadedImage(key: string): Promise<void> {
    let head: { ContentLength?: number; ContentType?: string };
    try {
      head = await getClient().send(new HeadObjectCommand({ Bucket: env.r2.bucket, Key: key }));
    } catch {
      throw new BadRequestError('That image has not been uploaded yet');
    }

    if (head.ContentType && !ALLOWED_IMAGE_TYPES[head.ContentType]) {
      throw new BadRequestError('That file is not a supported image type');
    }
    if ((head.ContentLength ?? 0) > MAX_UPLOAD_BYTES) {
      throw new BadRequestError(
        `Image is too large. Maximum ${Math.round(MAX_UPLOAD_BYTES / (1024 * 1024))}MB`,
      );
    }
  }

  /**
   * The same guarantee for a video: it really landed, it is a type a browser
   * can play, and it is within the video cap rather than the image one.
   */
  async assertUploadedVideo(key: string): Promise<void> {
    let head: { ContentLength?: number; ContentType?: string };
    try {
      head = await getClient().send(new HeadObjectCommand({ Bucket: env.r2.bucket, Key: key }));
    } catch {
      throw new BadRequestError('That video has not been uploaded yet');
    }

    if (head.ContentType && !ALLOWED_VIDEO_TYPES[head.ContentType]) {
      throw new BadRequestError('That file is not a supported video type');
    }
    if ((head.ContentLength ?? 0) > MAX_VIDEO_BYTES) {
      throw new BadRequestError(
        `Video is too large. Maximum ${Math.round(MAX_VIDEO_BYTES / (1024 * 1024))}MB`,
      );
    }
  }

  /** Key → public URL. Returns empty for an absent key so callers can spread. */
  publicUrl(key?: string | null): string {
    if (!key) return '';
    if (/^https?:\/\//i.test(key)) return key; // already absolute (legacy rows)
    return `${env.r2.publicBaseUrl}/${key.replace(/^\//, '')}`;
  }

  /**
   * Best-effort delete. A category whose image is replaced should not fail to
   * save because the old object had already been removed.
   */
  async deleteObject(key?: string | null): Promise<void> {
    if (!key || !env.r2.configured) return;
    try {
      await getClient().send(new DeleteObjectCommand({ Bucket: env.r2.bucket, Key: key }));
    } catch {
      // Swallowed deliberately — orphaned objects are cheap, a failed save is not.
    }
  }
}

export const storageService = new StorageService();
