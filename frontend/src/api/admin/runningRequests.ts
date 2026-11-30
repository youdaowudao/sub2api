import { apiClient } from '../client'

export interface RunningFilter {
  group_id?: number
  account_id?: number
  user_id?: number
  api_key_id?: number
  platform?: string
  model?: string
  q?: string
}
export interface RunningRequestRow {
  execution_id: string
  user_id: number
  user_name: string
  api_key_id: number
  api_key_name: string
  group_id: number | null
  group_name: string
  account_id: number
  account_name: string
  platform: string
  requested_model: string
  requested_model_too_long?: boolean
  upstream_model: string
  upstream_model_too_long?: boolean
  started_at: string
  started_at_approximate?: boolean
  kind: 'request' | 'ws_turn' | 'live' | 'video_operation' | 'token_count' | 'cache_operation'
}
export interface RunningAccountSummary {
  count: number
  models: { model: string; count: number }[]
  other_model_count: number
  oldest_started_at: string | null
  oldest_started_at_approximate?: boolean
}
export interface RunningRequestResult {
  items: RunningRequestRow[]
  total: number | null
  page: number
  page_size: number
  pages: number | null
  available: boolean
  reason?: string
  scope: 'instance'
  collected_at: string
  summary: { running_count: number; user_count: number; oldest_started_at: string | null; oldest_started_at_approximate?: boolean } | null
}
export const RUNNING_FILTER_IDS = ['group_id', 'account_id', 'user_id', 'api_key_id'] as const
export const RUNNING_FILTER_STRINGS = ['platform', 'model', 'q'] as const
export function readRunningFilter(input: Record<string, unknown>): RunningFilter {
  const result: RunningFilter = {}
  for (const key of RUNNING_FILTER_IDS) {
    const raw = input[key]
    const v = typeof raw === 'number' ? raw : typeof raw === 'string' && /^[1-9]\d*$/.test(raw) ? Number(raw) : 0
    if (Number.isSafeInteger(v) && v > 0) result[key] = v
  }
  for (const key of RUNNING_FILTER_STRINGS) {
    const raw = input[key]
    if (typeof raw === 'string' && raw.trim()) result[key] = raw.trim()
  }
  return result
}
export function runningFilterQuery(filter: RunningFilter): Record<string, string> {
  return Object.fromEntries(Object.entries(readRunningFilter(filter as Record<string, unknown>)).map(([key, value]) => [key, String(value)]))
}
export async function getRunningRequests(filter: RunningFilter, page: number, pageSize: number, signal?: AbortSignal) {
  const { data } = await apiClient.get<RunningRequestResult>('/admin/usage/running', {
    params: { ...filter, page, page_size: pageSize }, signal
  })
  return data
}
export function formatRunningElapsed(started: string | null | undefined, nowMs: number, approximate = false): string {
  if (!started || !Number.isFinite(nowMs)) return '—'
  const time = Date.parse(started)
  if (!Number.isFinite(time)) return '—'
  const seconds = Math.max(0, Math.floor((nowMs - time) / 1000))
  const minutes = Math.floor(seconds / 60)
  const hours = Math.floor(minutes / 60)
  const base = hours > 0 ? `${hours}:${String(minutes % 60).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}` : `${String(minutes).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}`
  return (approximate ? '≈ ' : '') + base
}
