export type AuthProvider = 'local' | 'google' | 'facebook';
export type UserRole = 'customer' | 'admin';
export type UserStatus = 'active' | 'blocked';

export interface PublicUser {
  id: string;
  email: string;
  firstName?: string;
  lastName?: string;
  phone?: string;
  roles: UserRole[];
  status: UserStatus;
  emailVerified: boolean;
  createdAt: Date;
  updatedAt: Date;
}

export interface TokenPair {
  accessToken: string;
  refreshToken: string;
  tokenType: 'Bearer';
  expiresIn: string;
}

export interface AuthResponse {
  user: PublicUser;
  tokens: TokenPair;
}

export interface OAuthProfileInput {
  provider: Exclude<AuthProvider, 'local'>;
  providerId: string;
  email?: string;
  firstName?: string;
  lastName?: string;
  avatarUrl?: string;
}
