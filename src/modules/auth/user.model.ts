import { Schema, model, models, type Model } from 'mongoose';
import { baseSchemaOptions, type Timestamps } from '@database/base.model';
import type { AuthProvider, UserRole, UserStatus } from './auth.types';

export interface LinkedAuthProvider {
  provider: AuthProvider;
  providerId: string;
  email?: string;
}

export interface StoredRefreshToken {
  tokenHash: string;
  expiresAt: Date;
  createdAt: Date;
}

export interface User extends Timestamps {
  email: string;
  passwordHash?: string;
  firstName?: string;
  lastName?: string;
  phone?: string;
  avatarUrl?: string;
  roles: UserRole[];
  status: UserStatus;
  emailVerified: boolean;
  providers: LinkedAuthProvider[];
  refreshTokens: StoredRefreshToken[];
  lastLoginAt?: Date;
}

const linkedProviderSchema = new Schema<LinkedAuthProvider>(
  {
    provider: {
      type: String,
      enum: ['local', 'google', 'facebook'],
      required: true,
    },
    providerId: { type: String, required: true },
    email: { type: String, trim: true, lowercase: true },
  },
  { _id: false },
);

const refreshTokenSchema = new Schema<StoredRefreshToken>(
  {
    tokenHash: { type: String, required: true, select: false },
    expiresAt: { type: Date, required: true },
    createdAt: { type: Date, default: Date.now },
  },
  { _id: false },
);

const userSchema = new Schema<User>(
  {
    email: {
      type: String,
      required: true,
      trim: true,
      lowercase: true,
      unique: true,
      index: true,
    },
    passwordHash: { type: String, select: false },
    firstName: { type: String, trim: true },
    lastName: { type: String, trim: true },
    phone: { type: String, trim: true },
    avatarUrl: { type: String, trim: true },
    roles: {
      type: [String],
      enum: ['customer', 'admin'],
      default: ['customer'],
      index: true,
    },
    status: {
      type: String,
      enum: ['active', 'blocked'],
      default: 'active',
      index: true,
    },
    emailVerified: { type: Boolean, default: false },
    providers: { type: [linkedProviderSchema], default: [] },
    refreshTokens: { type: [refreshTokenSchema], default: [], select: false },
    lastLoginAt: Date,
  },
  baseSchemaOptions,
);

userSchema.index({ 'providers.provider': 1, 'providers.providerId': 1 });
userSchema.index({ 'refreshTokens.tokenHash': 1 });

export const UserModel =
  (models.User as Model<User> | undefined) ?? model<User>('User', userSchema);
