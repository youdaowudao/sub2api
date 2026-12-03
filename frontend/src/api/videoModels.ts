import { apiClient, type SessionRequestOptions } from './client'
import type { VideoModelSpec } from './modelPlaza'
import type { ChannelModelPricing } from './admin/channels'
import type { OpenAIVideoSettings, VideoRelayModelOverride } from '@/components/account/openAIVideoSettings'

export type VideoPresentation = { note?: string; rank?: number }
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
  id: string
  video: VideoModelSpec
  source?: { price_card_index: number; accounts: VideoSettingsSource[] }
}
export interface VideoCatalogGroup extends VideoGroupRef {
  models: VideoCatalogModel[]
  video_catalog?: 'temporarily_unavailable'
}
export interface AdminVideoCatalogGroup extends VideoCatalogGroup {
  updated_at: string
  rate_multiplier: number
  video_rate_independent: boolean
  enabled: boolean
  price_cards: ChannelModelPricing[]
  presentation: Record<string, VideoPresentation> | null
}
export type VideoSettingsSave = {
  group_id: number
  expected_revision: string
} & (
  | { target: 'defaults'; spec: Partial<OpenAIVideoSettings>; base_model?: never }
  | { target: 'override'; spec: VideoRelayModelOverride; base_model: string }
)
export const videoModelsAPI = {
  async user(options?: SessionRequestOptions) {
    return (await apiClient.get<{ groups: VideoCatalogGroup[] }>('/user/video-models', options)).data
  },
  async admin(groupId?: number, options?: SessionRequestOptions) {
    return (await apiClient.get<{ groups: VideoGroupRef[]; selected: AdminVideoCatalogGroup | null }>('/admin/video-models', { params: groupId ? { group_id: groupId } : {}, ...options })).data
  },
  async repairAccounts(groupId: number, page: number, options?: SessionRequestOptions) {
    return (await apiClient.get<{ accounts: VideoSettingsSource[]; has_more: boolean }>('/admin/video-models/repair-accounts', { params: { group_id: groupId, page, page_size: 20 }, ...options })).data
  },
  async saveGroup(id: number, fields: { expected_updated_at: string; video_presentation_patch?: { notes?: Record<string, string>; order?: string[] }; model_pricing_patch?: { create_only?: true; upsert: ChannelModelPricing[] } }, options?: SessionRequestOptions) {
    return (await apiClient.patch<{ id: number; updated_at: string; video_presentation?: Record<string, VideoPresentation> | null }>('/admin/groups/' + id, fields, options)).data
  },
  async saveSpec(id: number, fields: VideoSettingsSave, options?: SessionRequestOptions) {
    return (await apiClient.patch<{ account_id: number; updated_at: string; current_spec: Partial<OpenAIVideoSettings> | VideoRelayModelOverride; expected_revision: string }>('/admin/accounts/' + id + '/video-settings', fields, options)).data
  }
}
