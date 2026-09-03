export { adminCategoryRoutes, categoryRoutes } from './category.routes';
export { categoryService, CategoryService, slugify, MAX_CATEGORY_DEPTH } from './category.service';
export { categoryRepository, CategoryRepository } from './category.repository';
export { CategoryModel } from './category.model';
export type { Category } from './category.model';
export type { CategoryDetail, CategoryTreeNode, PublicCategory } from './category.types';
