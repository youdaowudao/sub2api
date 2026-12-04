import type { OpenAIVideoSettings } from '@/components/account/openAIVideoSettings'
import type { ChannelModelPricing } from '@/api/admin/channels'

export interface VideoRelayPriceRule {
  resolution: string
  min_seconds: number
  max_seconds: number
  unit: 'per_second' | 'per_item'
  price: number | null
  has_reference_video: boolean
  reference_billing_mode?: 'reference_seconds'
  reference_price?: number | null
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
  has_reference_video?: boolean
  component?: 'reference_video'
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

// Unsaved video settings only; no account ID, credential or selling price.
export interface VideoPricingPreviewRequest {
  base_url: string
  proxy_id: number | null
  openai_videos: OpenAIVideoSettings
  models: string[]
  conversion_factor: string
  upstream_group?: string
}

export interface VideoPricingPreviewSegment {
  resolution: string
  min_seconds: number
  max_seconds: number
  final_model: string
  unit?: VideoRelayPriceRule['unit']
  upstream_price?: string
  price?: number
  old_rule?: VideoRelayPriceRule
  reason?: string
}

export interface VideoPricingPreviewRow {
  model: string
  spec: Pick<OpenAIVideoSettings, 'resolutions' | 'min_seconds' | 'max_seconds' | 'default_seconds' | 'allowed_seconds' | 'models_by_seconds'>
  old_cost_rules: VideoRelayPriceRule[] | null
  cost_inherited: boolean
  segments: VideoPricingPreviewSegment[] | null
  removed_cost_rules?: VideoRelayPriceRule[]
  cost_rules?: VideoRelayPriceRule[]
  reason?: string
}

export interface VideoPricingPreviewResult {
  upstream_groups: string[] | null
  upstream_group?: string
  group_ratio?: string
  conversion_factor: string
  fetched_at: string
  reason?: string
  rows: VideoPricingPreviewRow[] | null
  upstream_reference_video_prices?: Record<string, Record<string, string>>
}

// Amounts are decimal strings to preserve the persisted eight-place values.
export interface VideoRelayBilling {
  state: string
  maximum_amount: string
  charged_amount: string | null
  refunded_amount: string | null
  basis: string | null
  reference_seconds: string | null
}
