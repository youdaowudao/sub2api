import { apiClient } from '../client'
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

export interface ChargeCheckResult {
  outcome: 'confirmed' | 'no_record' | 'unverified' | 'invalidated'
  reason?: ChargeCheckReason
  upstream_charge_check?: UpstreamChargeCheck
  risk: boolean
}

export interface VideoTask {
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
  hold_amount: number
  upstream_cost?: number | null
  profit?: number | null
  status: VideoTaskStatus
  billing_state: VideoTaskBillingState
  failure_reason: VideoTaskFailureReason
  upstream_task_id: string
  created_at: string
  settled_at: string | null
  risk: boolean
  upstream_charge_check?: UpstreamChargeCheck
}

export interface VideoTasksQuery {
  page: number
  page_size: number
  status?: VideoTaskStatus
  user_id?: string
  task_id?: string
  risk_only?: true
}

async function list(params: VideoTasksQuery): Promise<PaginatedResponse<VideoTask>> {
  const { data } = await apiClient.get<PaginatedResponse<VideoTask>>('/admin/video-tasks', { params })
  return data
}

async function checkUpstreamCharge(taskId: string): Promise<ChargeCheckResult> {
  const { data } = await apiClient.post<ChargeCheckResult>(`/admin/video-tasks/${encodeURIComponent(taskId)}/check-upstream-charge`)
  return data
}

export default { list, checkUpstreamCharge }
