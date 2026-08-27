import type { HydratedDocument } from 'mongoose';
import { BaseRepository } from '@repositories/base.repository';
import { UserModel, type User } from './user.model';
import type { AuthProvider, OAuthProfileInput } from './auth.types';

export class UserRepository extends BaseRepository<User> {
  constructor() {
    super(UserModel);
  }

  findByEmail(email: string): Promise<HydratedDocument<User> | null> {
    return this.model.findOne({ email: email.toLowerCase() }).exec();
  }

  findByEmailWithSecrets(email: string): Promise<HydratedDocument<User> | null> {
    return this.model
      .findOne({ email: email.toLowerCase() })
      .select('+passwordHash +refreshTokens.tokenHash')
      .exec();
  }

  findByRefreshTokenHash(tokenHash: string): Promise<HydratedDocument<User> | null> {
    return this.model
      .findOne({ 'refreshTokens.tokenHash': tokenHash })
      .select('+refreshTokens +refreshTokens.tokenHash')
      .exec();
  }

  findByProvider(
    provider: AuthProvider,
    providerId: string,
  ): Promise<HydratedDocument<User> | null> {
    return this.model.findOne({ providers: { $elemMatch: { provider, providerId } } }).exec();
  }

  async attachOAuthProvider(
    userId: string,
    profile: OAuthProfileInput,
  ): Promise<HydratedDocument<User> | null> {
    return this.model
      .findByIdAndUpdate(
        userId,
        {
          $addToSet: {
            providers: {
              provider: profile.provider,
              providerId: profile.providerId,
              email: profile.email?.toLowerCase(),
            },
          },
          $set: {
            emailVerified: true,
            ...(profile.avatarUrl ? { avatarUrl: profile.avatarUrl } : {}),
          },
        },
        { new: true },
      )
      .exec();
  }

  async addRefreshToken(
    userId: string,
    tokenHash: string,
    expiresAt: Date,
  ): Promise<void> {
    await this.model
      .updateOne({ _id: userId }, { $pull: { refreshTokens: { expiresAt: { $lte: new Date() } } } })
      .exec();

    await this.model
      .updateOne(
        { _id: userId },
        { $push: { refreshTokens: { tokenHash, expiresAt, createdAt: new Date() } } },
      )
      .exec();
  }

  async revokeRefreshToken(userId: string, tokenHash: string): Promise<void> {
    await this.model
      .updateOne({ _id: userId }, { $pull: { refreshTokens: { tokenHash } } })
      .exec();
  }

  async touchLastLogin(userId: string): Promise<void> {
    await this.model.updateOne({ _id: userId }, { $set: { lastLoginAt: new Date() } }).exec();
  }
}

export const userRepository = new UserRepository();
