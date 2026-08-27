import { Strategy as LocalStrategy } from 'passport-local';
import { authService } from '../auth.service';

export function registerLocalStrategy(passport: import('passport').PassportStatic): void {
  passport.use(
    'local',
    new LocalStrategy(
      {
        usernameField: 'email',
        passwordField: 'password',
        session: false,
      },
      async (email, password, done) => {
        try {
          const user = await authService.validateLocalCredentials(email, password);
          return done(null, user);
        } catch (err) {
          return done(err);
        }
      },
    ),
  );
}
