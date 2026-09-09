import crypto from 'node:crypto';
import bcrypt from 'bcryptjs';
import jwt, { type SignOptions } from 'jsonwebtoken';
import type { HydratedDocument } from 'mongoose';
import { env } from '@config/env.config';
import { BadRequestError, ConflictError, UnauthorizedError } from '@common/errors';
import { userRepository } from './user.repository';
import type { RegisterInput } from './auth.schema';
import type { AuthResponse, OAuthProfileInput, PublicUser, TokenPair } from './auth.types';
import type { User } from './user.model';

interface AccessTokenPayload {
  sub: string;
  email: string;
  roles: string[];
  type: 'access';
}

function tokenHash(token: string): string {
  return crypto.createHash('sha256').update(token).digest('hex');
}

function parseDurationMs(value: string): number {
  const match = /^(\d+)([smhdw])?$/.exec(value.trim());
  if (!match) throw new Error(`Unsupported duration: ${value}`);

  const amount = Number(match[1]);
  const unit = match[2] ?? 's';
  const multipliers: Record<string, number> = {
    s: 1000,
    m: 60_000,
    h: 3_600_000,
    d: 86_400_000,
    w: 604_800_000,
  };

  const multiplier = multipliers[unit];
  if (!multiplier) throw new Error(`Unsupported duration: ${value}`);
  return amount * multiplier;
}

function publicUser(user: HydratedDocument<User>): PublicUser {
  return {
    id: user.id,
    email: user.email,
    firstName: user.firstName,
    lastName: user.lastName,
    phone: user.phone,
    roles: user.roles,
    status: user.status,
    emailVerified: user.emailVerified,
    createdAt: user.createdAt,
    updatedAt: user.updatedAt,
  };
}

function passportUser(user: HydratedDocument<User>): Express.User {
  return {
    id: user.id,
    email: user.email,
    roles: user.roles,
  };
}

export class AuthService {
  async register(input: RegisterInput): Promise<AuthResponse> {
    if (await userRepository.exists({ email: input.email })) {
      throw new ConflictError('Email is already registered');
    }

    const passwordHash = await bcrypt.hash(input.password, env.auth.bcryptCost);
    const user = await userRepository.create({
      email: input.email,
      passwordHash,
      firstName: input.firstName,
      lastName: input.lastName,
      phone: input.phone,
      roles: ['customer'],
      status: 'active',
      emailVerified: false,
      providers: [{ provider: 'local', providerId: input.email, email: input.email }],
    });

    return this.buildAuthResponse(user);
  }

  async validateLocalCredentials(email: string, password: string): Promise<Express.User | false> {
    const user = await userRepository.findByEmailWithSecrets(email);
    if (!user || user.status !== 'active' || !user.passwordHash) return false;

    const passwordMatches = await bcrypt.compare(password, user.passwordHash);
    if (!passwordMatches) return false;

    await userRepository.touchLastLogin(user.id);
    return passportUser(user);
  }

  async issueTokensForUser(userId: string): Promise<AuthResponse> {
    const user = await userRepository.findById(userId);
    if (!user || user.status !== 'active') throw new UnauthorizedError('Authentication required');
    return this.buildAuthResponse(user);
  }

  /**
   * Sign-in for the admin panel.
   *
   * Same users, same password hashing — but the role is checked here, at the
   * door, rather than only on the first protected call. A customer who types
   * valid credentials into the admin panel is refused outright and never holds
   * an admin-panel session, so the UI has no signed-in-but-useless state to
   * handle.
   *
   * The failure message is identical to the wrong-password one on purpose:
   * distinguishing them would confirm which addresses are administrators.
   */
  async adminLogin(userId: string): Promise<AuthResponse> {
    const user = await userRepository.findById(userId);
    if (!user || user.status !== 'active' || !user.roles.includes('admin')) {
      throw new UnauthorizedError('Invalid email or password');
    }
    return this.buildAuthResponse(user);
  }

  async refresh(refreshToken: string): Promise<AuthResponse> {
    const hash = tokenHash(refreshToken);
    const user = await userRepository.findByRefreshTokenHash(hash);
    if (!user || user.status !== 'active') throw new UnauthorizedError('Invalid refresh token');

    const refreshTokens = user.refreshTokens ?? [];
    const matchingToken = refreshTokens.find((token) => token.tokenHash === hash);
    if (!matchingToken || matchingToken.expiresAt.getTime() <= Date.now()) {
      throw new UnauthorizedError('Invalid refresh token');
    }

    await userRepository.revokeRefreshToken(user.id, hash);
    return this.buildAuthResponse(user);
  }

  /**
   * Revokes one refresh token.
   *
   * Deliberately does not need a live access token. An access token lives 15
   * minutes and a refresh token 30 days, so the overwhelmingly common way to
   * sign out is from a tab whose access token expired hours ago — requiring
   * one meant "log out" answered 401 and left the session alive on the server,
   * which is the exact opposite of what the button promises.
   *
   * Presenting the refresh token is itself sufficient proof to revoke it: it
   * is a secret, and the only thing this can do is destroy it. `userId` is
   * used when a valid access token happened to accompany the request, purely
   * to skip the lookup.
   *
   * Idempotent — signing out twice, or with an already-revoked token, is a
   * success. Reporting "no such token" would tell an attacker which refresh
   * tokens are live.
   */
  async logout(refreshToken: string, userId?: string): Promise<void> {
    const hash = tokenHash(refreshToken);
    const owner = userId ?? (await userRepository.findByRefreshTokenHash(hash))?.id;
    if (!owner) return;
    await userRepository.revokeRefreshToken(owner, hash);
  }

  async getMe(userId: string): Promise<PublicUser> {
    const user = await userRepository.findById(userId);
    if (!user || user.status !== 'active') throw new UnauthorizedError('Authentication required');
    return publicUser(user);
  }

  async verifyAccessTokenSubject(userId: string): Promise<Express.User | false> {
    const user = await userRepository.findById(userId);
    if (!user || user.status !== 'active') return false;
    return passportUser(user);
  }

  async findOrCreateOAuthUser(profile: OAuthProfileInput): Promise<Express.User> {
    const existingProviderUser = await userRepository.findByProvider(
      profile.provider,
      profile.providerId,
    );
    if (existingProviderUser) {
      await userRepository.touchLastLogin(existingProviderUser.id);
      return passportUser(existingProviderUser);
    }

    if (!profile.email) throw new BadRequestError('OAuth provider did not return an email');

    const existingEmailUser = await userRepository.findByEmail(profile.email);
    if (existingEmailUser) {
      const linked = await userRepository.attachOAuthProvider(existingEmailUser.id, profile);
      if (!linked) throw new UnauthorizedError('Authentication required');
      return passportUser(linked);
    }

    const created = await userRepository.create({
      email: profile.email,
      firstName: profile.firstName,
      lastName: profile.lastName,
      avatarUrl: profile.avatarUrl,
      roles: ['customer'],
      status: 'active',
      emailVerified: true,
      providers: [
        {
          provider: profile.provider,
          providerId: profile.providerId,
          email: profile.email,
        },
      ],
    });

    return passportUser(created);
  }

  private async buildAuthResponse(user: HydratedDocument<User>): Promise<AuthResponse> {
    const tokens = await this.createTokenPair(user);
    return { user: publicUser(user), tokens };
  }

  private async createTokenPair(user: HydratedDocument<User>): Promise<TokenPair> {
    const payload: AccessTokenPayload = {
      sub: user.id,
      email: user.email,
      roles: user.roles,
      type: 'access',
    };

    const signOptions: SignOptions = {
      expiresIn: env.jwt.accessExpiresIn as SignOptions['expiresIn'],
    };
    const accessToken = jwt.sign(payload, env.jwt.secret, signOptions);
    const refreshToken = crypto.randomBytes(48).toString('base64url');
    const expiresAt = new Date(Date.now() + parseDurationMs(env.jwt.refreshExpiresIn));

    await userRepository.addRefreshToken(user.id, tokenHash(refreshToken), expiresAt);

    return {
      accessToken,
      refreshToken,
      tokenType: 'Bearer',
      expiresIn: env.jwt.accessExpiresIn,
    };
  }
}

export const authService = new AuthService();
