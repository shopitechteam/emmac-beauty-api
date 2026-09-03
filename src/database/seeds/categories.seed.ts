import { connectDatabase, disconnectDatabase } from '@database/connection';
import { logger } from '@utils/logger';
import { CategoryModel } from '@modules/categories';

/**
 * Seeds the storefront taxonomy: aisle › shelf › type.
 *
 * The nine level-1 rows are what the homepage's "Shop by category" strip
 * renders, replacing the hardcoded array the frontend used to ship. Level 2 is
 * the category landing page, level 3 the filter rail beneath it.
 *
 * Images are Unsplash URLs rather than R2 keys. `storageService.publicUrl`
 * passes an absolute URL straight through, so these render immediately and an
 * admin can replace any of them with a real upload later without a migration.
 * Only level 1 carries photography — that is the only level currently shown as
 * a picture tile; deeper levels use their icon.
 *
 * Idempotent: matched on slug with `$setOnInsert`, so re-running never
 * overwrites an edit made in the admin panel.
 */

interface SeedCategory {
  name: string;
  slug: string;
  icon: string;
  description?: string;
  imageKey?: string;
  imageAlt?: string;
  children?: SeedCategory[];
}

const unsplash = (id: string) =>
  `https://images.unsplash.com/${id}?w=480&h=640&fit=crop&q=80`;

const TAXONOMY: SeedCategory[] = [
  {
    name: 'Skincare',
    slug: 'skincare',
    icon: '✨',
    description:
      'Cleansers, serums, moisturisers and sunscreen for every skin type and concern.',
    imageKey: unsplash('photo-1620916566398-39f1143ab7be'),
    imageAlt: 'A white body lotion tube resting on soft linen',
    children: [
      {
        name: 'Cleansers',
        slug: 'cleansers',
        icon: '🧼',
        children: [
          { name: 'Foaming Cleansers', slug: 'foaming-cleansers', icon: '🫧' },
          { name: 'Cream Cleansers', slug: 'cream-cleansers', icon: '🥛' },
          { name: 'Micellar Water', slug: 'micellar-water', icon: '💧' },
          { name: 'Cleansing Oils & Balms', slug: 'cleansing-oils-balms', icon: '🫒' },
          { name: 'Exfoliating Cleansers', slug: 'exfoliating-cleansers', icon: '🧽' },
        ],
      },
      {
        name: 'Serums & Treatments',
        slug: 'serums-treatments',
        icon: '💧',
        children: [
          { name: 'Vitamin C Serums', slug: 'vitamin-c-serums', icon: '🍊' },
          { name: 'Hyaluronic Acid', slug: 'hyaluronic-acid', icon: '💦' },
          { name: 'Retinol & Retinoids', slug: 'retinol-retinoids', icon: '🌙' },
          { name: 'Niacinamide', slug: 'niacinamide', icon: '🧪' },
          { name: 'Face Oils', slug: 'face-oils', icon: '🫗' },
        ],
      },
      {
        name: 'Moisturisers',
        slug: 'moisturisers',
        icon: '🧴',
        children: [
          { name: 'Day Creams', slug: 'day-creams', icon: '☀️' },
          { name: 'Night Creams', slug: 'night-creams', icon: '🌜' },
          { name: 'Gel Moisturisers', slug: 'gel-moisturisers', icon: '💠' },
          { name: 'Face Mists', slug: 'face-mists', icon: '🌫️' },
        ],
      },
      {
        name: 'Sunscreen',
        slug: 'sunscreen',
        icon: '☀️',
        children: [
          { name: 'Face Sunscreen', slug: 'face-sunscreen', icon: '🧴' },
          { name: 'Body Sunscreen', slug: 'body-sunscreen', icon: '🏖️' },
          { name: 'Tinted SPF', slug: 'tinted-spf', icon: '🎨' },
        ],
      },
      {
        name: 'Masks & Exfoliators',
        slug: 'masks-exfoliators',
        icon: '🧖',
        children: [
          { name: 'Sheet Masks', slug: 'sheet-masks', icon: '📄' },
          { name: 'Clay Masks', slug: 'clay-masks', icon: '🟤' },
          { name: 'Chemical Exfoliants', slug: 'chemical-exfoliants', icon: '⚗️' },
          { name: 'Face Scrubs', slug: 'face-scrubs', icon: '🧽' },
        ],
      },
      {
        name: 'Eye Care',
        slug: 'eye-care',
        icon: '👁️',
        children: [
          { name: 'Eye Creams', slug: 'eye-creams', icon: '🫙' },
          { name: 'Eye Masks & Patches', slug: 'eye-masks-patches', icon: '🩹' },
        ],
      },
    ],
  },
  {
    name: 'Haircare',
    slug: 'haircare',
    icon: '💆',
    description: 'Shampoo, conditioner, treatments and styling for every hair type.',
    imageKey: unsplash('photo-1527799820374-dcf8d9d4a388'),
    imageAlt: 'Hair straightener, paddle brush and combs on a white surface',
    children: [
      {
        name: 'Shampoo',
        slug: 'shampoo',
        icon: '🧴',
        children: [
          { name: 'Sulphate-Free', slug: 'sulphate-free-shampoo', icon: '🌿' },
          { name: 'Clarifying', slug: 'clarifying-shampoo', icon: '💧' },
          { name: 'Anti-Dandruff', slug: 'anti-dandruff-shampoo', icon: '❄️' },
          { name: 'Colour-Safe', slug: 'colour-safe-shampoo', icon: '🎨' },
        ],
      },
      {
        name: 'Conditioner',
        slug: 'conditioner',
        icon: '🫧',
        children: [
          { name: 'Rinse-Out', slug: 'rinse-out-conditioner', icon: '🚿' },
          { name: 'Leave-In', slug: 'leave-in-conditioner', icon: '🌊' },
          { name: 'Co-Wash', slug: 'co-wash', icon: '🧴' },
        ],
      },
      {
        name: 'Treatments & Masks',
        slug: 'hair-treatments',
        icon: '💊',
        children: [
          { name: 'Deep Conditioners', slug: 'deep-conditioners', icon: '🫙' },
          { name: 'Protein Treatments', slug: 'protein-treatments', icon: '🥚' },
          { name: 'Scalp Treatments', slug: 'scalp-treatments', icon: '🌱' },
          { name: 'Hair Oils', slug: 'hair-oils', icon: '🫒' },
        ],
      },
      {
        name: 'Styling',
        slug: 'hair-styling',
        icon: '💇',
        children: [
          { name: 'Gels & Custards', slug: 'gels-custards', icon: '🍮' },
          { name: 'Mousse & Foam', slug: 'mousse-foam', icon: '☁️' },
          { name: 'Edge Control', slug: 'edge-control', icon: '🖌️' },
          { name: 'Heat Protectants', slug: 'heat-protectants', icon: '🛡️' },
        ],
      },
      {
        name: 'Extensions & Wigs',
        slug: 'extensions-wigs',
        icon: '👩',
        children: [
          { name: 'Human Hair', slug: 'human-hair', icon: '💁' },
          { name: 'Synthetic Hair', slug: 'synthetic-hair', icon: '🎀' },
          { name: 'Braiding Hair', slug: 'braiding-hair', icon: '🪢' },
          { name: 'Wig Care', slug: 'wig-care', icon: '🧷' },
        ],
      },
    ],
  },
  {
    name: 'Makeup',
    slug: 'makeup',
    icon: '💄',
    description: 'Face, eye and lip colour from the brands Kenyan shoppers trust.',
    imageKey: unsplash('photo-1596462502278-27bfdc403348'),
    imageAlt: 'Rose-gold makeup brushes, lipstick and bronzer on a cream background',
    children: [
      {
        name: 'Face',
        slug: 'face-makeup',
        icon: '🧑',
        children: [
          { name: 'Foundation', slug: 'foundation', icon: '🎨' },
          { name: 'Concealer', slug: 'concealer', icon: '🖊️' },
          { name: 'Powder', slug: 'powder', icon: '⚪' },
          { name: 'Blush', slug: 'blush', icon: '🌺' },
          { name: 'Bronzer & Highlighter', slug: 'bronzer-highlighter', icon: '✨' },
          { name: 'Primer', slug: 'primer', icon: '🧴' },
        ],
      },
      {
        name: 'Eyes',
        slug: 'eye-makeup',
        icon: '👁️',
        children: [
          { name: 'Mascara', slug: 'mascara', icon: '🖤' },
          { name: 'Eyeshadow', slug: 'eyeshadow', icon: '🎨' },
          { name: 'Eyeliner', slug: 'eyeliner', icon: '✒️' },
          { name: 'Brows', slug: 'brows', icon: '🪶' },
          { name: 'Lashes', slug: 'lashes', icon: '👀' },
        ],
      },
      {
        name: 'Lips',
        slug: 'lips',
        icon: '💋',
        children: [
          { name: 'Lipstick', slug: 'lipstick', icon: '💄' },
          { name: 'Lip Gloss', slug: 'lip-gloss', icon: '✨' },
          { name: 'Lip Liner', slug: 'lip-liner', icon: '✏️' },
          { name: 'Lip Balm & Care', slug: 'lip-balm-care', icon: '🫦' },
        ],
      },
      {
        name: 'Brushes & Tools',
        slug: 'makeup-brushes-tools',
        icon: '🖌️',
        children: [
          { name: 'Face Brushes', slug: 'face-brushes', icon: '🖌️' },
          { name: 'Eye Brushes', slug: 'eye-brushes', icon: '🖊️' },
          { name: 'Sponges & Blenders', slug: 'sponges-blenders', icon: '🥚' },
          { name: 'Brush Cleaners', slug: 'brush-cleaners', icon: '🧼' },
        ],
      },
    ],
  },
  {
    name: 'Fragrance',
    slug: 'fragrance',
    icon: '🌸',
    description: 'Sealed, genuine perfume and body mists for women, men and unisex.',
    imageKey: unsplash('photo-1594035910387-fea47794261f'),
    imageAlt: 'A dark glass perfume bottle in front of deep red roses',
    children: [
      {
        name: "Women's Fragrance",
        slug: 'womens-fragrance',
        icon: '👗',
        children: [
          { name: 'Eau de Parfum', slug: 'womens-eau-de-parfum', icon: '💎' },
          { name: 'Eau de Toilette', slug: 'womens-eau-de-toilette', icon: '🌼' },
          { name: 'Body Mists', slug: 'womens-body-mists', icon: '🌫️' },
        ],
      },
      {
        name: "Men's Fragrance",
        slug: 'mens-fragrance',
        icon: '🕴️',
        children: [
          { name: 'Eau de Parfum', slug: 'mens-eau-de-parfum', icon: '💎' },
          { name: 'Eau de Toilette', slug: 'mens-eau-de-toilette', icon: '🌊' },
          { name: 'Aftershave', slug: 'aftershave', icon: '🪒' },
        ],
      },
      {
        name: 'Unisex & Oud',
        slug: 'unisex-oud',
        icon: '🪵',
        children: [
          { name: 'Oud & Attar', slug: 'oud-attar', icon: '🪔' },
          { name: 'Niche Fragrance', slug: 'niche-fragrance', icon: '🎩' },
        ],
      },
      { name: 'Gift Sets', slug: 'fragrance-gift-sets', icon: '🎁' },
    ],
  },
  {
    name: 'Bath & Body',
    slug: 'bath-body',
    icon: '🛁',
    description: 'Shower, lotion, scrubs and deodorant for skin from the neck down.',
    imageKey: unsplash('photo-1556228720-195a672e8a03'),
    imageAlt: 'Bottles of body wash and lotion beside a folded towel',
    children: [
      {
        name: 'Shower & Bath',
        slug: 'shower-bath',
        icon: '🚿',
        children: [
          { name: 'Shower Gels', slug: 'shower-gels', icon: '🧴' },
          { name: 'Bar Soaps', slug: 'bar-soaps', icon: '🧼' },
          { name: 'Bath Salts & Bombs', slug: 'bath-salts-bombs', icon: '🛀' },
        ],
      },
      {
        name: 'Body Moisturisers',
        slug: 'body-moisturisers',
        icon: '🧴',
        children: [
          { name: 'Body Lotions', slug: 'body-lotions', icon: '🫙' },
          { name: 'Body Butters', slug: 'body-butters', icon: '🧈' },
          { name: 'Body Oils', slug: 'body-oils', icon: '🫗' },
        ],
      },
      {
        name: 'Body Treatments',
        slug: 'body-treatments',
        icon: '💫',
        children: [
          { name: 'Body Scrubs', slug: 'body-scrubs', icon: '🧽' },
          { name: 'Stretch Mark Care', slug: 'stretch-mark-care', icon: '🌙' },
          { name: 'Cellulite & Firming', slug: 'cellulite-firming', icon: '💪' },
        ],
      },
      {
        name: 'Deodorant',
        slug: 'deodorant',
        icon: '🌬️',
        children: [
          { name: 'Roll-On', slug: 'roll-on-deodorant', icon: '🎱' },
          { name: 'Spray', slug: 'spray-deodorant', icon: '💨' },
          { name: 'Natural & Aluminium-Free', slug: 'natural-deodorant', icon: '🌿' },
        ],
      },
      { name: 'Hand & Foot Care', slug: 'hand-foot-care', icon: '🤲' },
    ],
  },
  {
    name: 'Vitamins & Supplements',
    slug: 'vitamins-supplements',
    icon: '💊',
    description: 'Collagen, multivitamins and wellness supplements for skin, hair and health.',
    imageKey: unsplash('photo-1587854692152-cbe660dbde88'),
    imageAlt: 'Orange and white supplement capsules on a warm coral background',
    children: [
      {
        name: 'Beauty Supplements',
        slug: 'beauty-supplements',
        icon: '✨',
        children: [
          { name: 'Collagen', slug: 'collagen', icon: '🧬' },
          { name: 'Biotin', slug: 'biotin', icon: '💇' },
          { name: 'Hair, Skin & Nails', slug: 'hair-skin-nails', icon: '💅' },
        ],
      },
      {
        name: 'Vitamins & Minerals',
        slug: 'vitamins-minerals',
        icon: '🍊',
        children: [
          { name: 'Multivitamins', slug: 'multivitamins', icon: '🌈' },
          { name: 'Vitamin C', slug: 'vitamin-c-supplements', icon: '🍋' },
          { name: 'Vitamin D', slug: 'vitamin-d', icon: '☀️' },
          { name: 'Iron & Zinc', slug: 'iron-zinc', icon: '⚙️' },
        ],
      },
      {
        name: 'Wellness',
        slug: 'wellness',
        icon: '🌿',
        children: [
          { name: 'Omega & Fish Oil', slug: 'omega-fish-oil', icon: '🐟' },
          { name: 'Probiotics', slug: 'probiotics', icon: '🦠' },
          { name: 'Immunity', slug: 'immunity', icon: '🛡️' },
          { name: 'Herbal & Teas', slug: 'herbal-teas', icon: '🍵' },
        ],
      },
    ],
  },
  {
    name: "Men's Grooming",
    slug: 'mens-grooming',
    icon: '🪒',
    description: 'Shaving, beard care and skincare built for men.',
    imageKey: unsplash('photo-1621607512214-68297480165e'),
    imageAlt: 'A hairdryer, comb and pomade in a leather barber case',
    children: [
      {
        name: 'Shaving',
        slug: 'shaving',
        icon: '🪒',
        children: [
          { name: 'Razors & Blades', slug: 'razors-blades', icon: '🔪' },
          { name: 'Shaving Cream & Gel', slug: 'shaving-cream-gel', icon: '🫧' },
          { name: 'Aftershave Balm', slug: 'aftershave-balm', icon: '🧴' },
        ],
      },
      {
        name: 'Beard Care',
        slug: 'beard-care',
        icon: '🧔',
        children: [
          { name: 'Beard Oils', slug: 'beard-oils', icon: '🫗' },
          { name: 'Beard Balms', slug: 'beard-balms', icon: '🫙' },
          { name: 'Beard Shampoo', slug: 'beard-shampoo', icon: '🧼' },
        ],
      },
      { name: "Men's Skincare", slug: 'mens-skincare', icon: '🧴' },
      { name: "Men's Haircare", slug: 'mens-haircare', icon: '💈' },
    ],
  },
  {
    name: 'Nail Care',
    slug: 'nail-care',
    icon: '💅',
    description: 'Polish, gel, treatments and the tools for a salon finish at home.',
    imageKey: unsplash('photo-1610992015732-2449b76344bc'),
    imageAlt: 'Close-up of softly manicured natural nails',
    children: [
      {
        name: 'Polish',
        slug: 'nail-polish',
        icon: '💅',
        children: [
          { name: 'Regular Polish', slug: 'regular-polish', icon: '🎨' },
          { name: 'Gel Polish', slug: 'gel-polish', icon: '💎' },
          { name: 'Base & Top Coats', slug: 'base-top-coats', icon: '🪞' },
        ],
      },
      {
        name: 'Nail Treatments',
        slug: 'nail-treatments',
        icon: '🧪',
        children: [
          { name: 'Strengtheners', slug: 'nail-strengtheners', icon: '💪' },
          { name: 'Cuticle Care', slug: 'cuticle-care', icon: '🫒' },
        ],
      },
      {
        name: 'Nail Tools',
        slug: 'nail-tools',
        icon: '✂️',
        children: [
          { name: 'Clippers & Files', slug: 'clippers-files', icon: '✂️' },
          { name: 'UV & LED Lamps', slug: 'uv-led-lamps', icon: '💡' },
          { name: 'Press-On Nails', slug: 'press-on-nails', icon: '💅' },
        ],
      },
    ],
  },
  {
    name: 'Tools & Accessories',
    slug: 'tools-accessories',
    icon: '🪮',
    description: 'Styling tools, applicators and the accessories that go with them.',
    imageKey: unsplash('photo-1522335789203-aabd1fc54bc9'),
    imageAlt: 'Beauty tools and accessories arranged on a marble surface',
    children: [
      {
        name: 'Hair Tools',
        slug: 'hair-tools',
        icon: '💈',
        children: [
          { name: 'Hair Dryers', slug: 'hair-dryers', icon: '💨' },
          { name: 'Straighteners', slug: 'straighteners', icon: '➖' },
          { name: 'Curling Wands', slug: 'curling-wands', icon: '🌀' },
          { name: 'Combs & Brushes', slug: 'combs-brushes', icon: '🪮' },
        ],
      },
      {
        name: 'Skincare Tools',
        slug: 'skincare-tools',
        icon: '🪨',
        children: [
          { name: 'Gua Sha & Rollers', slug: 'gua-sha-rollers', icon: '🪨' },
          { name: 'Cleansing Devices', slug: 'cleansing-devices', icon: '🔄' },
        ],
      },
      { name: 'Mirrors & Organisers', slug: 'mirrors-organisers', icon: '🪞' },
      { name: 'Travel & Minis', slug: 'travel-minis', icon: '🧳' },
    ],
  },
];

interface SeedCounts {
  created: number;
  existing: number;
}

/** Upserts one node, then recurses into its children. */
async function seedNode(
  node: SeedCategory,
  parentId: string | null,
  level: 1 | 2 | 3,
  position: number,
  counts: SeedCounts,
): Promise<void> {
  // Looked up first rather than upserted blind, so the summary can report
  // honestly what this run actually created on a re-run.
  const existing = await CategoryModel.findOne({ slug: node.slug }).exec();

  const doc =
    existing ??
    (await CategoryModel.create({
      name: node.name,
      slug: node.slug,
      icon: node.icon,
      ...(node.description ? { description: node.description } : {}),
      ...(node.imageKey ? { imageKey: node.imageKey } : {}),
      ...(node.imageAlt ? { imageAlt: node.imageAlt } : {}),
      parent: parentId,
      level,
      position,
      isActive: true,
      seoKeywords: [],
    }));

  if (existing) counts.existing += 1;
  else counts.created += 1;

  const id = String(doc._id);

  for (const [index, child] of (node.children ?? []).entries()) {
    await seedNode(child, id, (level + 1) as 1 | 2 | 3, index, counts);
  }
}

export async function seedCategories(): Promise<SeedCounts> {
  const counts: SeedCounts = { created: 0, existing: 0 };

  for (const [index, root] of TAXONOMY.entries()) {
    await seedNode(root, null, 1, index, counts);
  }

  logger.info(counts, 'Category seed complete');
  return counts;
}

// `npm run seed:categories`
if (require.main === module) {
  connectDatabase()
    .then(seedCategories)
    .then(() => disconnectDatabase())
    .then(() => process.exit(0))
    .catch((error) => {
      logger.error({ error }, 'Category seed failed');
      process.exit(1);
    });
}
