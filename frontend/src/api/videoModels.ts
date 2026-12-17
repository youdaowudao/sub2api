import { apiClient, type SessionRequestOptions } from './client'
import type { VideoModelSpec, VideoModelCombination, VideoSuccessDisplay } from './modelPlaza'
import type { ChannelModelPricing } from './admin/channels'
import type { OpenAIVideoSettings, VideoRelayModelOverride } from '@/components/account/openAIVideoSettings'

export interface VideoOfficialExample { output_seconds: number; reference_seconds: number; aspect_ratio?: string; amount?: number; output_unit?: "per_second" | "per_item"; output_price?: number; reference_price_per_second?: number }
export interface VideoOfficialComparison { amount?: number; discount?: number; examples?: VideoOfficialExample[]; unavailable?: boolean }
export interface VideoOfficialContext extends VideoOfficialPosition { mismatch?: boolean; examples?: (VideoOfficialExample & { amount:number; discount: number })[]; unavailable?: boolean }
export interface VideoOfficialPosition { combination_index: number; seconds?: number }
export interface VideoOfficialSlot extends VideoOfficialPosition { key: string }
export interface VideoOfficialOffer extends VideoOfficialPosition { amount: number; discount?: number }
export type VideoSuccessRecord = Omit<VideoSuccessDisplay, 'scope' | 'percent' | 'source' | 'kind'> & { scope: string; kind: 'output' | 'accepted'; real_only?: boolean; percent?: number }
export type VideoSuccessManual = { supply: string; manual: VideoSuccessRecord[] }
type VideoStatsSite = { host: string; metric: 'output' | 'success' }
export type VideoStatsSiteInput = VideoStatsSite & { query_secret?: string; clear_secret?: boolean }
export type VideoStatsSiteView = VideoStatsSite & {
  secret_configured: boolean
  last_at?: string
  last_result?: 'success' | 'failed'
  last_reason?: string
  http_status?: number
}
type VideoSuccessSettings = { statistics_url: string; enabled: boolean; daily_runs?: number; show_counts_to_users?: boolean }
export type VideoSuccessSource = VideoSuccessSettings & { video_stats_sources?: VideoStatsSiteView[] }
export type VideoSuccessSourceInput = VideoSuccessSettings & { video_stats_sources?: VideoStatsSiteInput[] }
export type VideoStatsMatch = { total: number; matched: number; collected_at: string }
export type VideoSpecPause = { resolution:string; min_seconds:number; max_seconds:number; with_video:boolean }
export type VideoCategory = { family?: string; variant?: string }
export type VideoPresentation = VideoCategory & { paused_specs?:VideoSpecPause[]; slot_notes?:Record<string,string>; paused?:boolean; success?: VideoSuccessManual; note?: string; rank?: number; official_comparisons?: Record<string, VideoOfficialComparison> }
export type VideoPresentationPatch = {
  categories?:Record<string,VideoCategory|null>
  slot_notes?:Record<string,Record<string,string|null>>
  success?: Record<string, VideoSuccessManual | null>
  notes?: Record<string, string>
  order?: string[]
  official_comparisons?: Record<string, Record<string, VideoOfficialComparison | null>>
}
export interface VideoGroupRef { id: number; name: string; status: string; sort_order: number }
export interface VideoSettingsSource {
  account_id: number
  name: string
  status: string
  base_model?: string
  group_ids?: number[]
  groups?: VideoGroupRef[]
  videos_configured: boolean
  has_settings_object: boolean
  has_valid_route: boolean
  spec_state: 'valid' | 'missing' | 'invalid'
  spec_issue?: string
  defaults: Partial<OpenAIVideoSettings>
  overrides: Record<string, VideoRelayModelOverride>
  base_models?: string[]
  expected_revision: string
}
export interface VideoCatalogModel {
  supply?: string
  success_scopes?: string[]
  id: string
  video: VideoModelSpec
  source?: { price_card_index: number; accounts: VideoSettingsSource[] }
  official_contexts?: VideoOfficialContext[]
  official_slots?: VideoOfficialSlot[]
  official_comparisons?: VideoOfficialOffer[]
}
export interface VideoCatalogGroup extends VideoGroupRef {
  models: VideoCatalogModel[]
  video_catalog?: 'temporarily_unavailable' | 'price_access_required'
}
export interface VideoCatalogCost { unit: 'per_output_second' | 'per_item' | 'mixed'; min: number; max: number }
export interface VideoCatalogLineCost {
 account_id: number; cost: VideoCatalogCost | null; margin_percent: number | null
 reference_cost_per_second: number | null; reference_margin_percent: number | null
 cost_reason?: 'missing' | 'uncovered' | 'invalid' | 'ambiguous'
}
export interface VideoCatalogLine {
 expected_cost_revision?:string; cost_explicit?:boolean
 account_id: number; account_name: string; base_model: string
 cost_rules: NonNullable<ChannelModelPricing['video_rules']> | null
 reference_upstream_limits: NonNullable<VideoModelCombination['references']['upstream_duration_limits']> | null
}
export interface VideoCatalogModelCost { lines: VideoCatalogLine[]; combinations: VideoCatalogLineCost[][] }
export interface VideoCatalogIssue {
 kind: 'no_route' | 'no_sellable' | 'restricted' | 'missing_price' | 'shadowed'
 model: string; price_card_index: number; restriction?: 'allowlist' | 'channel' | 'partial'
 lines: Pick<VideoCatalogLine, 'account_id' | 'account_name' | 'base_model'>[]; sources: VideoSettingsSource[]
}
export interface AdminVideoCatalogGroup extends VideoCatalogGroup {
  stats_matches?: Record<string, VideoStatsMatch>
  show_counts_to_users?: boolean
  paused_models?:VideoCatalogModel[]
  before_pause?:Record<string,VideoModelCombination[]>
  price_warning_margin_percent: number
  cost_unavailable?: boolean
  model_costs: Record<string, VideoCatalogModelCost>
  issues: VideoCatalogIssue[]
  updated_at: string
  rate_multiplier: number
  video_rate_independent: boolean
  enabled: boolean
  missing_price_checked?: boolean
  presentation_invalid?: boolean
  price_cards: ChannelModelPricing[]
  presentation: Record<string, VideoPresentation> | null
}
export type VideoSettingsSave = {
  expected_group_ids?:number[]
  group_id: number
  expected_revision: string
} & (
  | { target: 'cost_override'; base_model:string; expected_cost_revision:string; cost_rules:NonNullable<VideoCatalogLine['cost_rules']>; spec?:never }
  | { target: 'defaults'; spec: Partial<OpenAIVideoSettings>; base_model?: never }
  | { target: 'override'; spec: VideoRelayModelOverride; base_model: string }
)
export const videoModelsAPI = {
  async getSource(options?: SessionRequestOptions) {
    return (await apiClient.get<VideoSuccessSource>('/admin/video-success', options)).data
  },
  async saveSource(source: VideoSuccessSourceInput, options?: SessionRequestOptions) {
    return (await apiClient.put<VideoSuccessSource>('/admin/video-success', source, options)).data
  },
  async refreshSource(options?: SessionRequestOptions, host?: string) {
    return (await apiClient.post<VideoSuccessSource>('/admin/video-success/refresh', host ? { host } : {}, options)).data
  },
  async user(options?: SessionRequestOptions) {
    return (await apiClient.get<{ groups: VideoCatalogGroup[] }>('/user/video-models', options)).data
  },
  async admin(groupId?: number, options?: SessionRequestOptions, includeStats?: boolean) {
    const params = { ...(groupId ? { group_id: groupId } : {}), ...(includeStats ? { stats_match: 1 } : {}) }
    return (await apiClient.get<{ groups: VideoGroupRef[]; selected: AdminVideoCatalogGroup | null }>('/admin/video-models', { params, ...options })).data
  },
  async repairAccounts(groupId: number, page: number, options?: SessionRequestOptions) {
    return (await apiClient.get<{ accounts: VideoSettingsSource[]; has_more: boolean }>('/admin/video-models/repair-accounts', { params: { group_id: groupId, page, page_size: 20 }, ...options })).data
  },
  async saveGroup(id: number, fields: { expected_updated_at: string; video_sale_patch?:{spec?:VideoSpecPause;model:string;action:'pause'|'resume'|'delist'}; video_presentation_patch?: VideoPresentationPatch; model_pricing_patch?: { create_only?: true; upsert?: ChannelModelPricing[]; remove?: { platform: string; models: string[] }[] } }, options?: SessionRequestOptions) {
    return (await apiClient.patch<{ id: number; updated_at: string; video_presentation?: Record<string, VideoPresentation> | null }>('/admin/groups/' + id, fields, options)).data
  },
  async saveSpec(id: number, fields: VideoSettingsSave, options?: SessionRequestOptions) {
    return (await apiClient.patch<{ account_id: number; updated_at: string; expected_cost_revision?:string; current_spec: Partial<OpenAIVideoSettings> | VideoRelayModelOverride; expected_revision: string }>('/admin/accounts/' + id + '/video-settings', fields, options)).data
  }
}
