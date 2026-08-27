import { Strategy as FacebookStrategy, type Profile, type VerifyFunction } from 'passport-facebook';
import { env } from '@config/env.config';
import { authService } from '../auth.service';

export function registerFacebookStrategy(passport: import('passport').PassportStatic): void {
  if (!env.oauth.facebook.clientID || !env.oauth.facebook.clientSecret) return;

  passport.use(
    'facebook',
    new FacebookStrategy(
      {
        clientID: env.oauth.facebook.clientID,
        clientSecret: env.oauth.facebook.clientSecret,
        callbackURL: env.oauth.facebook.callbackURL,
        profileFields: ['id', 'emails', 'name', 'photos'],
      },
      (async (_accessToken, _refreshToken, profile: Profile, done) => {
        try {
          const primaryEmail = profile.emails?.[0]?.value?.toLowerCase();
          const user = await authService.findOrCreateOAuthUser({
            provider: 'facebook',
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
      }) satisfies VerifyFunction,
    ),
  );
}
