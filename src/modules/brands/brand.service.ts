import type { FilterQuery, HydratedDocument } from 'mongoose';
import { BadRequestError, ConflictError, NotFoundError } from '@common/errors';
import { slugify } from '@modules/categories';
import { ProductModel } from '@modules/products';
import { storageService } from '@services/storage.service';
import { BrandModel, type Brand } from './brand.model';
import type { CreateBrandInput, UpdateBrandInput } from './brand.schema';
import type { PublicBrand } from './brand.types';

export class BrandService {
  toPublic(doc: HydratedDocument<Brand>, productCount?: number): PublicBrand {
    return {
      id: doc.id as string,
      name: doc.name,
      slug: doc.slug,
      description: doc.description,
      logoUrl: storageService.publicUrl(doc.logoKey),
      logoAlt: doc.logoAlt,
      website: doc.website,
      isFeatured: doc.isFeatured,
      isActive: doc.isActive,
      position: doc.position,
      seoTitle: doc.seoTitle,
      seoDescription: doc.seoDescription,
      ...(productCount === undefined ? {} : { productCount }),
    };
  }

  /**
   * Counts live products per brand slug in one aggregation.
   *
   * The admin list shows a count per row; doing it per brand would be a query
   * each, and the answer lives in the products collection, not here.
   */
  private async productCounts(): Promise<Map<string, number>> {
    const rows = await ProductModel.aggregate<{ _id: string; count: number }>([
      { $match: { status: 'active' } },
      { $group: { _id: '$brandSlug', count: { $sum: 1 } } },
    ]).exec();
    return new Map(rows.map((row) => [row._id, row.count]));
  }

  async list({
    featured,
    includeInactive = false,
    withCounts = false,
  }: {
    featured?: boolean;
    includeInactive?: boolean;
    withCounts?: boolean;
  } = {}): Promise<PublicBrand[]> {
    const filter: FilterQuery<Brand> = {};
    if (!includeInactive) filter.isActive = true;
    if (featured !== undefined) filter.isFeatured = featured;

    const docs = await BrandModel.find(filter).sort({ position: 1, name: 1 }).exec();
    const counts = withCounts ? await this.productCounts() : undefined;

    return docs.map((doc) => this.toPublic(doc, counts?.get(doc.slug) ?? (withCounts ? 0 : undefined)));
  }

  async getBySlug(slug: string): Promise<PublicBrand> {
    const doc = await BrandModel.findOne({ slug: slug.toLowerCase() }).exec();
    if (!doc) throw new NotFoundError('Brand');
    if (!doc.isActive) throw new NotFoundError('Brand');

    const counts = await this.productCounts();
    return this.toPublic(doc, counts.get(doc.slug) ?? 0);
  }

  async getById(id: string): Promise<PublicBrand> {
    const doc = await BrandModel.findById(id).exec();
    if (!doc) throw new NotFoundError('Brand');
    return this.toPublic(doc);
  }

  private async resolveSlug(
    name: string,
    requested: string | undefined,
    exceptId?: string,
  ): Promise<string> {
    const base = requested ?? slugify(name);
    if (!base) throw new BadRequestError('Could not derive a slug from that name');

    const clash: FilterQuery<Brand> = { slug: base };
    if (exceptId) clash._id = { $ne: exceptId };
    if (await BrandModel.countDocuments(clash).exec()) {
      throw new ConflictError(`The slug "${base}" is already in use`);
    }
    return base;
  }

  private async nextPosition(): Promise<number> {
    const last = await BrandModel.findOne().sort({ position: -1 }).select('position').exec();
    return (last?.position ?? -1) + 1;
  }

  async create(input: CreateBrandInput): Promise<PublicBrand> {
    const slug = await this.resolveSlug(input.name, input.slug);
    if (input.logoKey) await storageService.assertUploadedImage(input.logoKey);

    const doc = await BrandModel.create({
      ...input,
      slug,
      position: input.position ?? (await this.nextPosition()),
    });
    return this.toPublic(doc);
  }

  async update(id: string, input: UpdateBrandInput): Promise<PublicBrand> {
    const existing = await BrandModel.findById(id).exec();
    if (!existing) throw new NotFoundError('Brand');

    const patch: Record<string, unknown> = { ...input };
    if (input.name !== undefined || input.slug !== undefined) {
      patch.slug = await this.resolveSlug(
        input.name ?? existing.name,
        input.slug ?? (input.name ? undefined : existing.slug),
        id,
      );
    }
    if (input.logoKey && input.logoKey !== existing.logoKey) {
      await storageService.assertUploadedImage(input.logoKey);
    }

    const updated = await BrandModel.findByIdAndUpdate(id, patch, { new: true }).exec();
    if (!updated) throw new NotFoundError('Brand');

    if (input.logoKey && existing.logoKey && input.logoKey !== existing.logoKey) {
      await storageService.deleteObject(existing.logoKey);
    }
    return this.toPublic(updated);
  }

  /**
   * Deletes a brand row.
   *
   * Products are untouched: they carry the brand as text, so they keep their
   * label and their filter still works. What is lost is the logo and the
   * brand page — which is what deleting a brand should mean.
   */
  async remove(id: string): Promise<void> {
    const existing = await BrandModel.findById(id).exec();
    if (!existing) throw new NotFoundError('Brand');
    await BrandModel.findByIdAndDelete(id).exec();
    await storageService.deleteObject(existing.logoKey);
  }

  async reorder(ids: string[]): Promise<void> {
    await Promise.all(
      ids.map((id, index) => BrandModel.findByIdAndUpdate(id, { position: index }).exec()),
    );
  }
}

export const brandService = new BrandService();
