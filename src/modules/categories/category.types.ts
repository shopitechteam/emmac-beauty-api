/** What the REST layer returns. Never the raw document — `imageKey` is an
 *  internal detail and clients only ever need the resolved URL. */
export interface PublicCategory {
  id: string;
  name: string;
  slug: string;
  description?: string;
  parentId: string | null;
  level: 1 | 2 | 3;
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

/**
 * A category with its descendants nested beneath it.
 *
 * Recursive rather than one level deep, so the same node type serves the
 * homepage strip (level 1), a category landing page (level 2) and the filter
 * rail (level 3).
 */
export interface CategoryTreeNode extends PublicCategory {
  children: CategoryTreeNode[];
}

/**
 * One category with everything a landing page needs in a single call.
 *
 * `children` are the tiles the shopper drills into next; `ancestors` are the
 * breadcrumb trail, root first. Both come back together because a category
 * page cannot render without either, and three round trips to draw one header
 * is three chances to be slow.
 */
export interface CategoryDetail extends PublicCategory {
  children: PublicCategory[];
  ancestors: PublicCategory[];
}
