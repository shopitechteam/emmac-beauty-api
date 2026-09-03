import { ExtractJwt, Strategy as JwtStrategy, type StrategyOptions } from 'passport-jwt';
import { env } from '@config/env.config';
import { authService } from '@modules/auth/auth.service';

interface AccessTokenPayload {
  sub: string;
  type: 'access';
}

export function registerJwtStrategy(passport: import('passport').PassportStatic): void {
  const options: StrategyOptions = {
    jwtFromRequest: ExtractJwt.fromExtractors([
      ExtractJwt.fromAuthHeaderAsBearerToken(),
      (req) => req?.header('x-access-token') ?? null,
    ]),
    secretOrKey: env.jwt.secret,
  };

  passport.use(
    'jwt',
    new JwtStrategy(options, async (payload: AccessTokenPayload, done) => {
      try {
        if (payload.type !== 'access') return done(null, false);
        const user = await authService.verifyAccessTokenSubject(payload.sub);
        return done(null, user);
      } catch (err) {
        return done(err, false);
      }
    }),
  );
}
