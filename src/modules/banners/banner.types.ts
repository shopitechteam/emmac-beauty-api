import type { BannerPlacement } from './banner.model';

/** What the REST layer returns. The R2 key never leaves the API. */
export interface PublicBanner {
  id: string;
  placement: BannerPlacement;
  eyebrow?: string;
  title: string;
  subtitle?: string;
  imageUrl: string;
  imageAlt?: string;
  ctaLabel?: string;
  ctaHref?: string;
  secondaryCtaLabel?: string;
  secondaryCtaHref?: string;
  startsAt?: Date | null;
  endsAt?: Date | null;
  isActive: boolean;
  position: number;
  /** True when the campaign window has it live right now. Admin-facing. */
  isLive: boolean;
}
