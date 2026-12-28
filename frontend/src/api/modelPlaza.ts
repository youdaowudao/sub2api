/**
 * Model Plaza API（公开端点，可匿名访问）
 * 以分组为中心的模型价目：分组信息 + 模型渠道定价 + LiteLLM 官方参考价。
 * 带 token 请求时后端会额外返回专属分组与用户专属倍率。
 */

import { apiClient } from './client'
import type { UserPricingInterval, UserSupportedModelPricing } from './channels'

/** 官方参考价（USD per token，与计费目录同源；字段缺失 = 目录未覆盖）。 */
export interface PlazaOfficialPricing {
  input_price: number | null
  output_price: number | null
  /** 5m 缓存写入（= LiteLLM cache_creation）。 */
  cache_write_price: number | null
  /** 1h 缓存写入（LiteLLM cache_creation_above_1hr），多数模型缺失。 */
  cache_write_1h_price?: number | null
  cache_write_12h_price?: number | null
  cache_read_price: number | null
  /** 官方长上下文阶梯（多档模型才有），不受分组开关影响。 */
  intervals?: UserPricingInterval[]
}

/**
 * 多档时的计价基准：
 * - whole_request：整单按所在档单价计价（目录阶梯、渠道区间）；
 * - marginal：仅超出阈值的部分按该档单价计价（平台旧规则）。
 */
export type PlazaLongContextBasis = 'whole_request' | 'marginal'

/** 分时倍率时段：配置时区当天 [start_time, end_time) 内整单实付乘 multiplier。 */
export interface PlazaTimePricingPeriod {
  start_time: string
  end_time: string
  multiplier: number
}

/** 计费会生效的分时倍率（仅倍率 ≠ 1 的时段，已按开始时间升序）。 */
export interface PlazaTimePricing {
  /** IANA 时区名，如 Asia/Shanghai。 */
  timezone: string
  /** true 时时段仅周一至周五生效，周末整天按标准价计费。 */
  weekdays_only?: boolean
  periods: PlazaTimePricingPeriod[]
}

export interface VideoSuccessDisplay {
  source?: 'feed' | 'manual'
  scope: 'spec' | 'resolution' | 'model'
  kind: 'output' | 'accepted' | 'success'
  start: string
  end: string
  updated_at: string
  expires_at: string
  successes?: number
  requests?: number
  percent: number
}
export interface VideoModelCombination {
  notes?: Record<number,string>
  required_aspect_ratios?: string[]
  upstream_success?: VideoSuccessDisplay
  resolution: string
  seconds: { min: number; max: number; values?: never } | { values: number[]; min?: never; max?: never }
  references: {
    max_images?: number
    max_audios?: number
    max_videos?: number
    max_total?: number
    single_video_url_required?: boolean
    min_videos: number
    allow_first_frame?: boolean
    allow_last_frame?: boolean
    allow_frames_with_references?: boolean
    allow_last_frame_without_first?: boolean
    count_frames_as_images?: boolean
    allow_previous_video?: boolean
    allow_mute_voice?: boolean
    allow_image_base64?: boolean
    allow_audio_only?: boolean
    require_image_or_video?: boolean
    image_base64_max_bytes?: number
    base64_total_max_bytes?: number
    upstream_duration_limits?: {
      video_min_seconds?: number
      video_max_seconds?: number
      video_total_max_seconds?: number
      video_total_le_output?: boolean
      audio_total_max_seconds?: number
    }
  }
  reference_video_status?: 'not_open_for_group' | 'unsupported' | 'unknown'
  price: { unit: 'per_output_second' | 'per_item'; amount: number; reference_billing_mode?: 'reference_seconds'; reference_price_per_second?: number }
}

export interface VideoModelSpec {
  protocol: 'openai_video_relay'
  operations: ('create' | 'status' | 'download' | 'list')[]
  max_create_body_bytes: number
  combinations: VideoModelCombination[]
  sale_notices?: { resolution:string; with_video:boolean; seconds:VideoModelCombination['seconds'] }[]
  presentation?: { note?: string; rank?: number; family?:string; variant?:string }
}

export interface PlazaModel {
  official_comparisons?: import('./videoModels').VideoOfficialOffer[]
  official_contexts?: import('./videoModels').VideoOfficialContext[]
  name: string
  video?: VideoModelSpec
  endpoint?: string
  platform: string
  /** 实收口径的展示定价：档位可提供绝对单价或相对基础价倍率；均为标准时段价。 */
  pricing: UserSupportedModelPricing | null
  official_pricing: PlazaOfficialPricing | null
  /** 仅多档模型返回。 */
  long_context_basis?: PlazaLongContextBasis
  /** 仅配置了分时倍率的模型返回。 */
  time_pricing?: PlazaTimePricing
}

export interface ModelPlazaGroup {
  sort_order?: number
  id: number
  name: string
  description: string
  platform: string
  display_icon?: string
  display_category?: string
  /** 'standard' | 'subscription' */
  subscription_type: string
  rate_multiplier: number
  /** 登录且管理员为该用户配了专属倍率时返回；生效倍率 = user_rate ?? rate_multiplier。 */
  user_rate_multiplier?: number
  peak_rate_enabled: boolean
  peak_start: string
  peak_end: string
  peak_rate_multiplier: number
  is_exclusive: boolean
  /** 生图独立倍率：true 时图片计费模型的实付倍率取 image_rate_multiplier，不取分组/专属倍率。 */
  image_rate_independent: boolean
  image_rate_multiplier: number
  /** 视频独立倍率开启时，覆盖视频模型的分组/用户专属倍率。 */
  video_rate_independent: boolean
  video_rate_multiplier: number
  /** 分组是否启用长上下文阶梯计费；false 时实付列只展示最低档，官方阶梯仅供参考。 */
  long_context_pricing_enabled: boolean
  catalog_unavailable?: boolean
  video_catalog?: 'temporarily_unavailable'
  models: PlazaModel[]
}

export interface ModelPlazaResponse {
  /** 管理员配置的全局价格说明（Markdown）。 */
  description: string
  groups: ModelPlazaGroup[]
}

/** 获取模型广场数据。开关未启用时后端返回 404。 */
export async function getModelPlaza(options?: { signal?: AbortSignal }): Promise<ModelPlazaResponse> {
  const { data } = await apiClient.get<ModelPlazaResponse>('/model-plaza', {
    signal: options?.signal
  })
  return data
}

export const modelPlazaAPI = { getModelPlaza }

export default modelPlazaAPI
