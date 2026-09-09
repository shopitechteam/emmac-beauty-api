export { adminProductRoutes, productRoutes } from './product.routes';
export { productService, ProductService } from './product.service';
export { productRepository, ProductRepository } from './product.repository';
export { ProductModel } from './product.model';
export { ProductDailyStatModel, statDay } from './product-daily-stat.model';
export {
  productMetricsService,
  ProductMetricsService,
  TRENDING_WINDOW_DAYS,
} from './product-metrics.service';
export type { Product, ProductStats, ProductVariant, VariantAttribute } from './product.model';
export type {
  ProductListItem,
  PublicProduct,
  PublicVariant,
  StockState,
} from './product.types';
