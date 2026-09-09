import type { FilterQuery, HydratedDocument } from 'mongoose';
import { NotFoundError } from '@common/errors';
import { storageService } from '@services/storage.service';
import { BannerModel, type Banner, type BannerPlacement } from './banner.model';
import type { CreateBannerInput, UpdateBannerInput } from './banner.schema';
import type { PublicBanner } from './banner.types';

export class BannerService {
  /** Whether the campaign window has this banner live at `at`. */
  private isLive(doc: HydratedDocument<Banner>, at = new Date()): boolean {
    if (!doc.isActive) return false;
    if (doc.startsAt && doc.startsAt > at) return false;
    if (doc.endsAt && doc.endsAt < at) return false;
    return true;
  }

  toPublic(doc: HydratedDocument<Banner>): PublicBanner {
    return {
      id: doc.id as string,
      placement: doc.placement,
      eyebrow: doc.eyebrow,
      title: doc.title,
      subtitle: doc.subtitle,
      imageUrl: storageService.publicUrl(doc.imageKey),
      imageAlt: doc.imageAlt,
      ctaLabel: doc.ctaLabel,
      ctaHref: doc.ctaHref,
      secondaryCtaLabel: doc.secondaryCtaLabel,
      secondaryCtaHref: doc.secondaryCtaHref,
      startsAt: doc.startsAt,
      endsAt: doc.endsAt,
      isActive: doc.isActive,
      position: doc.position,
      isLive: this.isLive(doc),
    };
  }

  /**
   * The banners a shopper should see now.
   *
   * The window is applied in the query rather than by a job flipping
   * `isActive` on a schedule — a campaign starts and ends on time even if
   * nothing is running at midnight.
   */
  async listPublic(placement?: BannerPlacement): Promise<PublicBanner[]> {
    const now = new Date();
    const filter: FilterQuery<Banner> = {
      isActive: true,
      $and: [
        { $or: [{ startsAt: null }, { startsAt: { $lte: now } }] },
        { $or: [{ endsAt: null }, { endsAt: { $gte: now } }] },
      ],
    };
    if (placement) filter.placement = placement;

    const docs = await BannerModel.find(filter).sort({ position: 1, createdAt: -1 }).exec();
    return docs.map((doc) => this.toPublic(doc));
  }

  /** Admin listing: scheduled and expired banners included. */
  async listAll(placement?: BannerPlacement): Promise<PublicBanner[]> {
    const filter: FilterQuery<Banner> = placement ? { placement } : {};
    const docs = await BannerModel.find(filter)
      .sort({ placement: 1, position: 1, createdAt: -1 })
      .exec();
    return docs.map((doc) => this.toPublic(doc));
  }

  async getById(id: string): Promise<PublicBanner> {
    const doc = await BannerModel.findById(id).exec();
    if (!doc) throw new NotFoundError('Banner');
    return this.toPublic(doc);
  }

  /** Next free slot, so a new banner lands at the end of its carousel. */
  private async nextPosition(placement: BannerPlacement): Promise<number> {
    const last = await BannerModel.findOne({ placement })
      .sort({ position: -1 })
      .select('position')
      .exec();
    return (last?.position ?? -1) + 1;
  }

  async create(input: CreateBannerInput): Promise<PublicBanner> {
    // Confirm the image really landed in R2, so a failed upload cannot leave
    // the home page rendering a broken hero.
    if (input.imageKey) await storageService.assertUploadedImage(input.imageKey);

    const doc = await BannerModel.create({
      ...input,
      position: input.position ?? (await this.nextPosition(input.placement)),
      isActive: input.isActive ?? true,
    });
    return this.toPublic(doc);
  }

  async update(id: string, input: UpdateBannerInput): Promise<PublicBanner> {
    const existing = await BannerModel.findById(id).exec();
    if (!existing) throw new NotFoundError('Banner');

    if (input.imageKey && input.imageKey !== existing.imageKey) {
      await storageService.assertUploadedImage(input.imageKey);
    }

    const updated = await BannerModel.findByIdAndUpdate(id, input, { new: true }).exec();
    if (!updated) throw new NotFoundError('Banner');

    // Only once the new key is safely persisted — a failed save must not have
    // deleted the image still in use.
    if (input.imageKey && existing.imageKey && input.imageKey !== existing.imageKey) {
      await storageService.deleteObject(existing.imageKey);
    }

    return this.toPublic(updated);
  }

  async remove(id: string): Promise<void> {
    const existing = await BannerModel.findById(id).exec();
    if (!existing) throw new NotFoundError('Banner');
    await BannerModel.findByIdAndDelete(id).exec();
    await storageService.deleteObject(existing.imageKey);
  }

  /** Persists a drag-and-drop reorder: array index becomes `position`. */
  async reorder(ids: string[]): Promise<void> {
    await Promise.all(
      ids.map((id, index) => BannerModel.findByIdAndUpdate(id, { position: index }).exec()),
    );
  }
}

export const bannerService = new BannerService();
