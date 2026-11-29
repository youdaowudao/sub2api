import type { PublicSettings } from '@/types'
import { FeatureFlags, resolveFeatureFlag } from './featureFlags'

export function canRechargeBalance(settings: Partial<PublicSettings> | null | undefined): boolean {
  return resolveFeatureFlag(settings, FeatureFlags.payment) && settings?.payment_balance_disabled !== true
}
