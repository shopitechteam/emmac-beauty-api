import passport from 'passport';
import { createLogger } from '@utils/logger';
import { registerJwtStrategy } from './strategies/jwt.strategy';
import {
  registerFacebookStrategy,
  registerGoogleStrategy,
  registerLocalStrategy,
} from '@modules/auth/strategies';

const log = createLogger('auth');

/**
 * Passport bootstrap.
 *
 * Strategies live in `src/auth/strategies/` (transport-level: JWT) and in the
 * auth module (`src/modules/auth/strategies/`: local, Google) once that module
 * exists. Each strategy exports a `register*Strategy()` function and is added
 * to the list below — nothing else in the app touches passport directly.
 */
type StrategyRegistration = () => void;

const strategyRegistrations: StrategyRegistration[] = [
  () => registerJwtStrategy(passport),
  () => registerLocalStrategy(passport),
  () => registerGoogleStrategy(passport),
  () => registerFacebookStrategy(passport),
];

/** Adds a strategy to the bootstrap list. Called from strategy modules. */
export function registerStrategy(registration: StrategyRegistration): void {
  strategyRegistrations.push(registration);
}

export function initializePassport(): typeof passport {
  strategyRegistrations.forEach((register) => register());
  log.info({ strategies: strategyRegistrations.length }, 'Passport initialized');
  return passport;
}

export { passport };
