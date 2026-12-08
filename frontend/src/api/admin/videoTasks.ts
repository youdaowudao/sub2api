import type { VideoRelayBilling } from '@/types/videoRelay'
import { apiClient, type SessionRequestOptions } from '../client'
import type { PaginatedResponse } from '@/types'

export type VideoTaskStatus = 'processing' | 'confirmation' | 'completed' | 'failed'
export type VideoTaskBillingState = 'held' | 'charged' | 'refunded'
export type VideoTaskFailureReason = '' | 'not_sent' | 'upstream_rejected' | 'upstream_failed' |
  'unconfirmed_unresolvable' | 'tracking_expired' | 'account_deleted' | 'api_key_deleted' | 'user_deleted'

export interface UpstreamChargeCheck {
  checked_at: string
  quota: string
  quota_per_unit?: string
  display_type?: string
  ratio_checked_at?: string
  amount?: string
  below_display_precision?: boolean
}

export type ChargeCheckReason = 'missing_identifier' | 'account_unavailable' | 'route_changed' |
  'slot_busy' | 'slot_unavailable' | 'read_failed' | 'incomplete' | 'conflict' | 'invalid_quota' | 'no_record'

export const videoBillingFlags = [
  'cost_deviation','loss','free_group_cost','failed_provider_charge','over_budget','invalid_snapshot','configuration_invalid_critical','profile_invalid',
  'baseline_estimated','baseline_suspect','baseline_high','baseline_incompatible','reference_zero','missing_evidence','base_fallback',
  'version_changed','quota_ratio_changed','quota_ratio_unknown','upstream_refunded_success','changed_after_settlement','changed_since_check',
  'review_unverified','stats_cost_unrepresentable','evidence_unreadable'
] as const
export const videoBillingStates = ['pending','unchecked','verified','alert','not_due'] as const
export interface VideoBillingCheckEntry {
  fixed_estimate?: string | null
  estimated_at_quantity: string | null
  maximum_estimate: string | null
  net_cost: string | null
  cost_difference: string | null
  actual_profit: string | null
  estimated_profit: string | null
  stats_cost: string | null
  stats_cost_source: string
  cost_source: string
  net_quality: string
  flags: string[]
  micro?: Record<string,string>
  basis?: string
  reference_seconds: string | null
  checked_at: string | null
  outcome?: string
  reason?: string
  quota?: string
  expected_qpu?: string
  observed_qpu?: string
  unit_factor?: string
  upstream_version?: string
  coverage?: number
  shape?: string
  adjustment_count?: number
  candidate_total?: string
}
export interface VideoBillingCheck {
  state: string
  flags: string[]
  can_review: boolean
  settlement: VideoBillingCheckEntry | null
  review: {
    last_attempt: VideoBillingCheckEntry | null
    last_success: VideoBillingCheckEntry | null
    last_verified_reference: {checked_at:string; reference_seconds:string} | null
  } | null
}
export interface ChargeCheckResult {
  outcome: 'confirmed' | 'no_record' | 'unverified' | 'invalidated'
  reason?: ChargeCheckReason | string
  upstream_charge_check?: UpstreamChargeCheck
  risk: boolean
  billing_check?: VideoBillingCheck
}

export type VideoStorageState = 'pending' | 'stored' | 'failed' | 'deleted'
export const videoStorageErrors = [
  'config_unavailable', 'target_changed', 'disabled', 'route_unavailable', 'slot_busy',
  'media_invalid', 'too_large', 'local_io', 'head_failed', 'upload_failed',
  'object_conflict', 'retry_exhausted', 'cleanup_failed', 'version_unknown',
] as const
export type VideoStorageError = typeof videoStorageErrors[number]

export interface VideoTaskStatusIDHistory {
  first: string
  latest: string
}

export interface VideoTaskStatusIDs {
  id?: VideoTaskStatusIDHistory
  task_id?: VideoTaskStatusIDHistory
}

export interface VideoUpstreamDiagnostic {
  version: 1
  phase: 'submit' | 'status'
  observed_at: string
  http_status: number
  headers: Record<string, string[]>
  headers_truncated: boolean
  redacted: boolean
  body: string
  body_read: 'complete' | 'too_large' | 'read_error'
}

export interface VideoTask {
  has_upstream_diagnostic?: boolean
  upstream_diagnostic?: VideoUpstreamDiagnostic
  upstream_diagnostic_unreadable?: boolean
  task_id: string
  user_id: number
  user_email: string
  user_name: string
  group_name: string
  account_name: string
  account_deleted: boolean
  group_id: number
  account_id: number
  model: string
  upstream_model: string
  seconds: number
  resolution: string
  billing?: VideoRelayBilling
  billing_check?: VideoBillingCheck
  hold_amount: number
  upstream_cost?: number | null
  profit?: number | null
  status: VideoTaskStatus
  progress?: number
  display_stage?: string
  failure_message?: string
  api_key_id?: string
  sent_at?: string | null
  updated_at?: string
  billing_state: VideoTaskBillingState
  failure_reason: VideoTaskFailureReason
  upstream_task_id: string
  upstream_status_ids?: VideoTaskStatusIDs | null
  created_at: string
  settled_at: string | null
  risk: boolean
  upstream_charge_check?: UpstreamChargeCheck
  storage_state: VideoStorageState | null
  storage_due_at: string | null
  storage_size: number | null
  storage_attempts: number
  storage_error: VideoStorageError | null
  storage_versioned: boolean
  retention_expires_at: number | null
  storage_expired: boolean
}

export interface VideoTasksQuery {
  include_upstream_diagnostic?: true
  page: number
  page_size: number
  status?: VideoTaskStatus
  user_id?: string
  task_id?: string
  risk_only?: true
  billing_check?: string
  account_id?: string
  group_id?: string
  api_key_id?: string
  model?: string
  billing_state?: VideoTaskBillingState
  failure_reason?: Exclude<VideoTaskFailureReason, ''>
  start_date?: string
  end_date?: string
  start_time?: string
  end_time?: string
}

async function list(params: VideoTasksQuery, options?: SessionRequestOptions): Promise<PaginatedResponse<VideoTask>> {
  const { data } = await apiClient.get<PaginatedResponse<VideoTask>>('/admin/video-tasks', { ...options, params })
  return data
}

async function checkUpstreamCharge(taskId: string, kind?: 'net_v1'): Promise<ChargeCheckResult> {
  const path = `/admin/video-tasks/${encodeURIComponent(taskId)}/check-upstream-charge`
  const { data } = kind ? await apiClient.post<ChargeCheckResult>(path, undefined, { params: { kind } }) : await apiClient.post<ChargeCheckResult>(path)
  return data
}

export default { list, checkUpstreamCharge }
