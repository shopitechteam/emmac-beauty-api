/** What the REST layer returns. Never the raw document — `imageKey` is an
 *  internal detail and clients only ever need the resolved URL. */
export interface PublicCategory {
  id: string;
  name: string;
  slug: string;
  description?: string;
  parentId: string | null;
  level: 1 | 2;
  icon?: string;
  imageUrl: string;
  imageAlt?: string;
  seoTitle?: string;
  seoDescription?: string;
  seoKeywords: string[];
  position: number;
  isActive: boolean;
  createdAt: Date;
  updatedAt: Date;
}

/** A level-1 category with its children attached, for the storefront's strip. */
export interface CategoryTreeNode extends PublicCategory {
  children: PublicCategory[];
}
