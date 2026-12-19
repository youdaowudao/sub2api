import type { VideoRelayPriceRule } from '@/types/videoRelay'

export const OPENAI_VIDEO_RESOLUTIONS = ['480p', '720p', '1080p'] as const
export const OPENAI_VIDEO_MAX_SECONDS = 2_147_483_647

export type VideoRelayReferenceFormat = 'arrays' | 'frame_and_references'
export type VideoRelayModelReferenceFormat = VideoRelayReferenceFormat | 'single_video_url' | 'fit_h3'
export type VideoRelayStatusIdentity = 'strict' | 'path_bound'

export interface VideoRelayReferenceLimits {
  max_images: number
  max_videos: number
  max_audios: number
  max_total: number
  allow_first_frame: boolean
  allow_last_frame: boolean
  allow_image_base64: boolean
  image_base64_max_bytes: number
  base64_total_max_bytes: number
  allow_audio_only: boolean
  require_image_or_video: boolean
  reference_resolutions: string[]
  allow_frames_with_references?: boolean
  allow_last_frame_without_first?: boolean
  count_frames_as_images?: boolean
  allow_previous_video?: boolean
  allow_mute_voice?: boolean
}

export interface VideoRelayReferenceUpstreamLimits {
  video_min_seconds?: number | null
  video_max_seconds?: number | null
  video_total_max_seconds?: number | null
  video_total_le_output?: boolean | null
  audio_total_max_seconds?: number | null
}

export interface VideoRelaySpecFields {
  resolutions: string[]
  min_seconds: number
  max_seconds: number
  default_seconds: number
  allowed_seconds?: number[]
  models_by_seconds?: Record<string, string>
  cost_rules?: VideoRelayPriceRule[]
  expected_minutes?: number | null
  longest_observed_minutes?: number | null
  timing_note?: string
  reference_format?: VideoRelayModelReferenceFormat
  reference_limits?: VideoRelayReferenceLimits
  reference_upstream_limits?: VideoRelayReferenceUpstreamLimits
}

export type VideoRelayModelOverride = Partial<VideoRelaySpecFields>

export interface OpenAIVideoSettings extends VideoRelaySpecFields {
  reference_format?: VideoRelayReferenceFormat
  status_identity?: VideoRelayStatusIdentity
  model_overrides?: Record<string, VideoRelayModelOverride>
}

export function defaultOpenAIVideoSettings(): OpenAIVideoSettings {
  return { resolutions: ['480p'], min_seconds: 5, max_seconds: 30, default_seconds: 5 }
}

export function normalizeVideoResolution(raw: string): string | null {
  const value = raw.trim().toLowerCase()
  const aliases: Record<string, string> = {
    sd: '480p', hd: '720p', fhd: '1080p', full_hd: '1080p', 'full-hd': '1080p',
    '2k': '1440p', '4k': '2160p', uhd: '2160p'
  }
  if (aliases[value]) return aliases[value]
  return /^[1-9][0-9]{2,3}p?$/.test(value) ? value.replace(/p?$/, 'p') : null
}

export function readOpenAIVideoSettings(raw: unknown): OpenAIVideoSettings {
  if (!raw || typeof raw !== 'object') return defaultOpenAIVideoSettings()
  const value = raw as OpenAIVideoSettings
  const resolutions = Array.isArray(value.resolutions)
    ? [...new Set(value.resolutions.map(item => typeof item === "string" ? normalizeVideoResolution(item) : null).filter((item): item is string => !!item))]
      .sort((a, b) => parseInt(a) - parseInt(b))
    : []
  const min = value.min_seconds
  const max = value.max_seconds
  const initial = value.default_seconds
  if (
    resolutions.length === 0 || typeof min !== 'number' || typeof max !== 'number' ||
    typeof initial !== 'number' || ![min, max, initial].every(Number.isInteger) ||
    min < 1 || min > initial || initial > max || max > OPENAI_VIDEO_MAX_SECONDS
  ) {
    return defaultOpenAIVideoSettings()
  }
  // A detached draft keeps inherited fields absent and preserves [] / {} /
  // null / zero rather than rebuilding only the old four fields.
  const draft = { ...JSON.parse(JSON.stringify(value)) as OpenAIVideoSettings, resolutions, min_seconds: min, max_seconds: max, default_seconds: initial }
  // Only an explicitly selected, recognized matching protocol opts in.
  if (draft.status_identity !== 'path_bound') delete draft.status_identity
  return draft
}

// The simple form sends only the original four fields; the server preserves
// its stored advanced values. Standard forms omit the default protocol.
export function videoRelaySettingsPayload(settings: OpenAIVideoSettings, advanced: boolean): OpenAIVideoSettings {
  if (!advanced) {
    const { resolutions, min_seconds, max_seconds, default_seconds } = settings
    return { resolutions, min_seconds, max_seconds, default_seconds }
  }
  const payload = { ...settings }
  if (payload.status_identity === 'strict') delete payload.status_identity
  return payload
}


// Preview only the valid mapping that the existing form builder will save.
// A preserved mapping in disabled edit mode is read from the actual credentials.
export function videoRelayMappingRows(raw: unknown): Array<{from:string;to:string}> {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return []
  return Object.entries(raw).flatMap(([from,to])=>typeof to==='string'&&from.trim()&&to.trim()?[{from,to}]:[])
}
