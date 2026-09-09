import type { ProductListItem } from '@modules/products';
import type { CollectionRule, CollectionType } from './collection.model';

/** What the REST layer returns for a shelf. R2 keys never leave the API. */
export interface PublicCollection {
  id: string;
  name: string;
  slug: string;
  subtitle?: string;
  description?: string;
  type: CollectionType;
  rule?: CollectionRule;
  ruleWindowDays?: number;
  limit: number;
  heroImageUrl: string;
  isActive: boolean;
  position: number;
  seoTitle?: string;
  seoDescription?: string;
  /** Only meaningful for manual shelves; an automatic one is unbounded. */
  productCount?: number;
}

export interface PublicCollectionWithProducts extends PublicCollection {
  products: ProductListItem[];
}
