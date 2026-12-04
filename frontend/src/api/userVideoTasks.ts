import type { VideoRelayBilling } from '@/types/videoRelay'
import { apiClient } from './client'

export type VideoView = 'active' | 'all'
export type VideoRetentionState = 'legacy' | 'pending' | 'stored' | 'failed' | 'expired'
export type VideoStage = 'local_queued' | 'local_timeout' | 'not_sent_processing' | 'confirming' | 'accepted' | 'generating' | 'completed' | 'refunded'
export interface UserVideoTask {
  id: string
  object: 'video'
  model: string
  status: string
  progress: number
  created_at: number
  completed_at: number | null
  seconds: string
  resolution: string
  error: { code: string; message: string } | null
  api_key_id: string
  api_key_name: string
  api_key_deleted: boolean
  billing_state: 'held' | 'charged' | 'refunded'
  billing?: VideoRelayBilling
  amount: string
  display_stage: VideoStage
  queue_position: number | null
  can_download: boolean
  file_size_bytes?: number
  retention_expires_at: number | null
  retention_state: VideoRetentionState
}
export interface UserVideoPage {
  items: UserVideoTask[]
  has_more: boolean
  next_after: string | null
  server_time: number
}
export interface UserVideoFilters {
  view: VideoView
  limit: number
  after?: string
  api_key_id?: string
  task_id?: string
}

export const userVideoTasksAPI = {
  async list(filters: UserVideoFilters, signal: AbortSignal): Promise<UserVideoPage> {
    const { data } = await apiClient.get<UserVideoPage>('/user/video-tasks', { params: filters, signal })
    return data
  },
  async download(id: string, signal: AbortSignal): Promise<Blob> {
    const response = await apiClient.get<Blob>(`/user/video-tasks/${encodeURIComponent(id)}/content`, {
      responseType: 'blob', timeout: 0, signal
    })
    const mime = String(response.headers['content-type'] || '').split(';')[0].trim().toLowerCase()
    if (response.status !== 200 || mime !== 'video/mp4' || !(response.data instanceof Blob) || response.data.size === 0) {
      throw new Error('Invalid video file')
    }
    return response.data
  }
}
