/** What the REST layer returns. The R2 key never leaves the API. */
export interface PublicBrand {
  id: string;
  name: string;
  slug: string;
  description?: string;
  logoUrl: string;
  logoAlt?: string;
  website?: string;
  isFeatured: boolean;
  isActive: boolean;
  position: number;
  seoTitle?: string;
  seoDescription?: string;
  /** How many live products carry this brand. Present on admin listings. */
  productCount?: number;
}
