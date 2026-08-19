/**
 * Express request augmentation.
 *
 * `user` stays intentionally minimal until the auth module lands — it is the
 * shape Passport strategies will attach to the request.
 */
declare global {
  namespace Express {
    interface AuthenticatedUser {
      id: string;
      email?: string;
      roles?: string[];
    }

    // eslint-disable-next-line @typescript-eslint/no-empty-object-type
    interface User extends AuthenticatedUser {}

    interface Request {
      /** Correlation id assigned by the request-id middleware. */
      id: string;
    }
  }
}

export {};
