import type { CheckinConfig, CheckinRewardPolicy, CheckinRewardPreset } from '@/api/admin/checkin'

export const MAX_CHECKIN_REWARD_TIERS = 20
const probabilityScale = 10000

// Match the server's currency syntax; do not round invalid draft inputs.
export function checkinMoneyCents(value: number, max = 100): number | null {
  if (!Number.isFinite(value) || value < 0 || value > max) return null
  const match = /^(\d+)(?:\.(\d{1,2}))?$/.exec(String(value))
  if (!match) return null
  return Number(match[1]) * 100 + Number((match[2] ?? '').padEnd(2, '0'))
}

export function cloneCheckinRewardPolicy(policy: CheckinRewardPolicy): CheckinRewardPolicy {
  return { ...policy, tiers: policy.tiers.map(tier => ({ ...tier })) }
}

export function cloneCheckinConfig(config: CheckinConfig): CheckinConfig {
  return { ...config, reward_policy: cloneCheckinRewardPolicy(config.reward_policy) }
}

// The existing qualification threshold is not part of the preset.
export function applyCheckinRewardPreset(config: CheckinConfig, preset: CheckinRewardPreset): CheckinConfig {
  return {
    ...config,
    veteran_min: preset.veteran_min,
    veteran_max: preset.veteran_max,
    reward_policy: {
      ...cloneCheckinRewardPolicy(preset.reward_policy),
      tiers: preset.reward_policy.tiers.filter(tier => tier.min_recharge > config.veteran_threshold).map(tier => ({ ...tier })),
    },
  }
}

type PreviewError = { key: string; row?: number }
type Preview =
  | { valid: false; error: PreviewError }
  | { valid: true; meanCents: number[] }

function invalid(key: string, row?: number): Preview {
  return { valid: false, error: { key, row } }
}

// All cross-field checks use the same integer inequalities as the server.
// Preview uses the target mean, not a second random or statistical estimator.
export function checkinRewardPreview(config: CheckinConfig): Preview {
  const p = config.reward_policy
  const L = checkinMoneyCents(config.veteran_min)
  const H = checkinMoneyCents(config.veteran_max)
  const threshold = checkinMoneyCents(config.veteran_threshold, 1000000)
  if (L === null || H === null || L > H || threshold === null) return invalid('invalidRange')
  const base = checkinMoneyCents(p.base_mean)
  const luckyMin = checkinMoneyCents(p.lucky_min)
  const probability = checkinMoneyCents(p.lucky_probability)
  if (base === null || luckyMin === null || probability === null ||
      !Number.isInteger(p.concentration) || p.concentration < 2 || p.concentration > 100 ||
      p.tiers.length >= MAX_CHECKIN_REWARD_TIERS) return invalid('invalidInput')

  const tiers = p.tiers.map(tier => ({
    threshold: checkinMoneyCents(tier.min_recharge, 1000000),
    mean: checkinMoneyCents(tier.mean),
  }))
  for (let i = 0; i < tiers.length; i++) {
    if (tiers[i].threshold === null || tiers[i].mean === null) return invalid('invalidTier', i + 2)
  }
  if (!p.enabled) return { valid: true, meanCents: [(L + H) / 2] }

  const q = p.lucky_enabled ? probability : 0
  const upper = p.lucky_enabled ? luckyMin - 1 : H
  if (p.lucky_enabled && (q <= 0 || q >= probabilityScale || luckyMin <= L || luckyMin > H))
    return invalid('invalidLucky')

  const d = 2 * (probabilityScale - q)
  const b = d * (upper - L)
  const validMean = (mean: number) => {
    const a = 2 * probabilityScale * mean - q * (luckyMin + H) - d * L
    return a >= 0 && a <= b
  }
  if (!validMean(base)) return invalid('impossibleMean', 1)
  let prevThreshold = threshold
  let prevMean = base
  const means = [base]
  for (let i = 0; i < tiers.length; i++) {
    const tier = tiers[i]
    // Basic validation above already excludes null.
    if (tier.threshold === null || tier.mean === null) return invalid('invalidTier', i + 2)
    if (tier.threshold <= prevThreshold) return invalid('thresholdOrder', i + 2)
    if (tier.mean < prevMean) return invalid('meanOrder', i + 2)
    if (!validMean(tier.mean)) return invalid('impossibleMean', i + 2)
    prevThreshold = tier.threshold
    prevMean = tier.mean
    means.push(tier.mean)
  }
  return { valid: true, meanCents: means }
}

export function formatCheckinExpected(cents: number): string {
  return (cents / 100).toFixed(Number.isInteger(cents) ? 2 : 3)
}
