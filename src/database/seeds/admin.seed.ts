import bcrypt from 'bcryptjs';
import { env } from '@config/env.config';
import { connectDatabase, disconnectDatabase } from '@database/connection';
import { UserModel } from '@modules/auth/user.model';
import { logger } from '@utils/logger';

const DEFAULT_EMAIL = 'admin@emmac.co.ke';
const DEFAULT_PASSWORD = '36185507Ka@11';

export async function seedAdmin(): Promise<void> {
  const email = (process.env.ADMIN_EMAIL ?? DEFAULT_EMAIL).trim().toLowerCase();
  const password = process.env.ADMIN_PASSWORD ?? DEFAULT_PASSWORD;
  const firstName = process.env.ADMIN_FIRST_NAME ?? 'Admin';
  const lastName = process.env.ADMIN_LAST_NAME;

  if (password.length < 8) {
    throw new Error('ADMIN_PASSWORD must be at least 8 characters');
  }

  const passwordHash = await bcrypt.hash(password, env.auth.bcryptCost);

  await UserModel.findOneAndUpdate(
    { email },
    {
      $set: {
        email,
        passwordHash,
        firstName,
        ...(lastName ? { lastName } : {}),
        roles: ['admin'],
        status: 'active',
        emailVerified: true,
        providers: [{ provider: 'local', providerId: email, email }],
      },
    },
    { upsert: true, new: true, setDefaultsOnInsert: true },
  ).exec();

  logger.info({ email, roles: ['admin'] }, 'Admin seed complete');
}

// `npm run seed:admin`
if (require.main === module) {
  connectDatabase()
    .then(seedAdmin)
    .then(() => disconnectDatabase())
    .then(() => process.exit(0))
    .catch((error) => {
      logger.error({ error }, 'Admin seed failed');
      process.exit(1);
    });
}
