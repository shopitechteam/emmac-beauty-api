import { randomBytes } from 'node:crypto';
import { env } from '@config/env.config';
import { logger } from '@utils/logger';

/**
 * The seam between the orders module and a real payment processor.
 *
 * Orders depend on this interface, never on Daraja directly, so wiring M-Pesa
 * for real is a matter of adding an implementation and selecting it here — no
 * changes to the order state machine, the schema or the callback route.
 */
export interface PaymentChargeRequest {
  orderReference: string;
  amount: number;
  phone: string;
}

export interface PaymentChargeResult {
  /** Provider handle for the request, correlated back by the callback. */
  providerRef: string;
  /** True when the provider accepted the request and will call back. */
  accepted: boolean;
  message: string;
}

export interface PaymentProvider {
  readonly name: string;
  /** Asks the provider to collect `amount` from `phone`. */
  charge(request: PaymentChargeRequest): Promise<PaymentChargeResult>;
}

/**
 * Stand-in used until Daraja credentials are wired.
 *
 * It accepts every request and returns a synthetic reference; nothing is
 * charged and no callback arrives on its own, so payments stay `pending` until
 * something calls the confirmation endpoint. That is deliberate — a fake that
 * silently marked orders paid would hide the fact that no money moved.
 */
export class StubMpesaProvider implements PaymentProvider {
  readonly name = 'mpesa-stub';

  async charge(request: PaymentChargeRequest): Promise<PaymentChargeResult> {
    const providerRef = `STUB-${randomBytes(8).toString('hex').toUpperCase()}`;

    logger.warn(
      { orderReference: request.orderReference, amount: request.amount, providerRef },
      'M-Pesa provider is a stub: no STK push was sent and no money will move',
    );

    return {
      providerRef,
      accepted: true,
      message: 'Payment request accepted (stub provider — no STK push was sent)',
    };
  }
}

/**
 * Selected once at startup. When a real provider lands it is chosen here,
 * behind the same interface, so callers never learn which one is in use.
 */
export const paymentProvider: PaymentProvider = new StubMpesaProvider();

/** Surfaced on responses so a caller can tell a stubbed charge from a real one. */
export const isPaymentProviderStubbed = paymentProvider instanceof StubMpesaProvider;

export { env };
