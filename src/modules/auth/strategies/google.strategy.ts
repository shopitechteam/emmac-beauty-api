import { Strategy as GoogleStrategy, type Profile, type VerifyCallback } from 'passport-google-oauth20';
import { env } from '@config/env.config';
import { authService } from '../auth.service';

export function registerGoogleStrategy(passport: import('passport').PassportStatic): void {
  if (!env.oauth.google.clientID || !env.oauth.google.clientSecret) return;

  passport.use(
    'google',
    new GoogleStrategy(
      {
        clientID: env.oauth.google.clientID,
        clientSecret: env.oauth.google.clientSecret,
        callbackURL: env.oauth.google.callbackURL,
      },
      async (_accessToken: string, _refreshToken: string, profile: Profile, done: VerifyCallback) => {
        try {
          const primaryEmail = profile.emails?.[0]?.value?.toLowerCase();
          const user = await authService.findOrCreateOAuthUser({
            provider: 'google',
            providerId: profile.id,
            email: primaryEmail,
            firstName: profile.name?.givenName,
            lastName: profile.name?.familyName,
            avatarUrl: profile.photos?.[0]?.value,
          });
          return done(null, user);
        } catch (err) {
          return done(err as Error);
        }
      },
    ),
  );
}
