import type { Request, Response } from 'express';
import { env } from '@config/env.config';
import { sendNoContent, sendSuccess } from '@utils/api-response';
import { authService } from './auth.service';
import type { RefreshInput, RegisterInput } from './auth.schema';

export class AuthController {
  register = async (req: Request, res: Response): Promise<Response> => {
    const auth = await authService.register(req.body as RegisterInput);
    return sendSuccess(res, auth, 201);
  };

  login = async (req: Request, res: Response): Promise<Response> => {
    const auth = await authService.issueTokensForUser(req.user?.id ?? '');
    return sendSuccess(res, auth);
  };

  adminLogin = async (req: Request, res: Response): Promise<Response> => {
    const auth = await authService.adminLogin(req.user?.id ?? '');
    return sendSuccess(res, auth);
  };

  refresh = async (req: Request, res: Response): Promise<Response> => {
    const auth = await authService.refresh((req.body as RefreshInput).refreshToken);
    return sendSuccess(res, auth);
  };

  logout = async (req: Request, res: Response): Promise<Response> => {
    // `req.user` is optional here: the route uses optionalAuth, because the
    // access token has usually expired by the time somebody signs out.
    await authService.logout((req.body as RefreshInput).refreshToken, req.user?.id);
    return sendNoContent(res);
  };

  oauthCallback = async (req: Request, res: Response): Promise<void> => {
    const auth = await authService.issueTokensForUser(req.user?.id ?? '');
    const fragment = new URLSearchParams({
      accessToken: auth.tokens.accessToken,
      refreshToken: auth.tokens.refreshToken,
      user: Buffer.from(JSON.stringify(auth.user)).toString('base64url'),
    });

    res.redirect(`${env.frontend.authCallbackUrl}#${fragment.toString()}`);
  };

  me = async (req: Request, res: Response): Promise<Response> => {
    const user = await authService.getMe(req.user?.id ?? '');
    return sendSuccess(res, user);
  };
}

export const authController = new AuthController();
