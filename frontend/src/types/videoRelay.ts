import type { ChannelModelPricing } from '@/api/admin/channels'

export interface VideoRelayPriceRule {
  resolution: string
  min_seconds: number
  max_seconds: number
  unit: 'per_second' | 'per_item'
  price: number | null
  has_reference_video: boolean
}

export interface VideoRelayQuoteGroup {
  id: number
  name: string
  platform: string
  rate_multiplier: number
  video_rate_independent: boolean
  video_rate_multiplier: number
  model_pricing: ChannelModelPricing[]
  channel: {
    id: number
    mapping: Record<string, Record<string, string>>
    billing_model_source: string
    restrict_models: boolean
    pricing: Array<Pick<ChannelModelPricing, 'platform' | 'models'>>
  } | null
}

export interface VideoRelayPriceWarning {
  account_id?: number
  account_name?: string
  group_id?: number
  group_name?: string
  model?: string
  resolution?: string
  min_seconds?: number
  max_seconds?: number
  selling_unit?: VideoRelayPriceRule['unit']
  cost_unit?: VideoRelayPriceRule['unit']
  selling_amount?: number
  cost_amount?: number
  count?: number
  missing_reasons?: Record<string, number>
  reason: 'missing_information' | 'below_threshold' | 'missing_price' | 'missing_cost' | 'restricted' | 'invalid_specs' | 'unknown_pattern' | 'comparison_unavailable'
}

export interface VideoPriceSaveResult {
  video_price_warnings?: VideoRelayPriceWarning[]
  video_price_warning_total?: number
  video_price_warning_truncated?: boolean
  video_price_replayed?: boolean
}

export function withVideoPriceReplay<T extends VideoPriceSaveResult>(data: T, headers: Record<string, unknown> | undefined): T {
  if (headers?.['x-idempotency-replayed'] === 'true' || headers?.['x-idempotency-recovered'] === 'true') {
    return { ...data, video_price_replayed: true }
  }
  return data
}
