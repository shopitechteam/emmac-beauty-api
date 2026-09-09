import { connectDatabase, disconnectDatabase } from '@database/connection';
import { CategoryModel } from '@modules/categories';

async function main() {
  const total = await CategoryModel.countDocuments();
  const withParent = await CategoryModel.countDocuments({ parent: { $ne: null } });
  console.log({ total, withParent });
  const sample = await CategoryModel.find({
    slug: { $in: ['skincare', 'mens-skincare', 'concealer'] },
  })
    .select('name slug parent level')
    .lean();
  console.log(JSON.stringify(sample, null, 2));
}

connectDatabase()
  .then(main)
  .then(disconnectDatabase)
  .then(() => process.exit(0));
