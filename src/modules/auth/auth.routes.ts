import { Router, type RequestHandler } from 'express';
import { passport } from '@auth/passport';
import { optionalAuth, requireAuth } from '@auth/auth.middleware';
import { env } from '@config/env.config';
import { ServiceUnavailableError } from '@common/errors';
import { asyncHandler, createRateLimiter, validate } from '@middleware/index';
import { authController } from './auth.controller';
import { loginSchema, logoutSchema, refreshSchema, registerSchema } from './auth.schema';

const router = Router();

const authWriteRateLimit = createRateLimiter({
  windowSeconds: 60,
  max: 20,
  keyPrefix: 'auth-write',
});

const oauthEnabled = (provider: 'google' | 'facebook'): RequestHandler => {
  return (_req, _res, next) => {
    const config = env.oauth[provider];
    if (!config.clientID || !config.clientSecret) {
      return next(new ServiceUnavailableError(`${provider} authentication is not configured`));
    }
    return next();
  };
};

router.post(
  '/register',
  authWriteRateLimit,
  validate({ body: registerSchema }),
  asyncHandler(authController.register),
);

router.post(
  '/login',
  authWriteRateLimit,
  validate({ body: loginSchema }),
  // Deliberately one message for both a missing account and a bad password:
  // distinguishing them tells an attacker which emails are registered.
  requireAuth('local', 'Invalid email or password'),
  asyncHandler(authController.login),
);

// Same credentials and same strategy as /login; the service then refuses
// anyone without the admin role, so the admin panel never holds a customer
// session. See AuthService.adminLogin.
router.post(
  '/admin/login',
  authWriteRateLimit,
  validate({ body: loginSchema }),
  requireAuth('local', 'Invalid email or password'),
  asyncHandler(authController.adminLogin),
);

router.post(
  '/refresh',
  authWriteRateLimit,
  validate({ body: refreshSchema }),
  asyncHandler(authController.refresh),
);

// `optionalAuth`, not `requireAuth`: signing out must work from a tab whose
// 15-minute access token expired hours ago. The refresh token in the body is
// the credential, and revoking it is the only thing this endpoint can do.
router.post(
  '/logout',
  validate({ body: logoutSchema }),
  optionalAuth(),
  asyncHandler(authController.logout),
);

router.get('/me', requireAuth(), asyncHandler(authController.me));

router.get(
  '/google',
  oauthEnabled('google'),
  passport.authenticate('google', { session: false, scope: ['profile', 'email'] }),
);
router.get(
  '/google/callback',
  oauthEnabled('google'),
  requireAuth('google'),
  asyncHandler(authController.oauthCallback),
);

router.get(
  '/facebook',
  oauthEnabled('facebook'),
  passport.authenticate('facebook', { session: false, scope: ['email'] }),
);
router.get(
  '/facebook/callback',
  oauthEnabled('facebook'),
  requireAuth('facebook'),
  asyncHandler(authController.oauthCallback),
);

export const authRoutes = router;
