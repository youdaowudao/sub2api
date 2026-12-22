import { buildApiUrl } from '@/api/client'
import { ADMIN_UI_REQUEST_HEADER } from '@/api/adminUIRequest'

export type TextProbeStatus = 'pending' | 'running' | 'success' | 'failure' | 'unknown' | 'skipped' | 'not_started'
export interface WSProbeCodexLimits {
  primary_used_percent?: number
  primary_reset_after_seconds?: number
  primary_window_minutes?: number
  secondary_used_percent?: number
  secondary_reset_after_seconds?: number
  secondary_window_minutes?: number
  primary_over_secondary_percent?: number
}

export interface WSProbeQuotaWindow {
  limit?: number
  remaining?: number
  reset_at?: string
}

export interface WSProbeRateLimits {
  codex?: WSProbeCodexLimits
  primary_reset_at?: number
  secondary_reset_at?: number
  requests?: WSProbeQuotaWindow
  tokens?: WSProbeQuotaWindow
  retry_after_seconds?: number
  retry_after_ms?: number
  has_credits?: boolean
  unlimited_credits?: boolean
  credit_balance?: number
  metered_limit?: string
}

export interface WSProbeHandshake {
  connected: boolean
  http_status?: number
  elapsed_ms: number
  max_message_bytes?: number
  compression?: string
  subprotocol?: string
  request_id?: string
  rate_limits?: WSProbeRateLimits
}

export interface WSProbeGeneration {
  elapsed_ms: number
  close_code?: number
  close_reason?: string
  reported_model?: string
  usage?: { input_tokens: number; output_tokens: number; cache_read_input_tokens?: number }
  metadata_rate_limits?: WSProbeRateLimits
  codex_rate_limits?: WSProbeRateLimits
}

export interface TextProbeResult {
  status: TextProbeStatus
  actualModel?: string
  elapsed?: number
  error?: string
  text?: string
  notStartedReason?: 'preview_unavailable' | 'upstream'
  wsHandshake?: WSProbeHandshake
  wsGeneration?: WSProbeGeneration
}

// Text-only consumers share one SSE parser. Ordinary tests drain to EOF so
// the existing account recovery performed after the SSE terminal isn't cut off.
export async function probeAccountText(accountId: number, model: string, mode: string | undefined, mappingTarget: string | undefined, signal?: AbortSignal, testConcurrency?: number, previewProtocol?: string, batchPreview = false): Promise<TextProbeResult> {
  const started = performance.now()
  const preview = previewProtocol !== undefined
  const explicitTarget = preview || !!mappingTarget
  const previewModel = mappingTarget ?? model
  const body = preview
    ? { preview_model: previewModel, ...(previewProtocol ? { preview_protocol: previewProtocol } : {}) }
    : { model_id: model, ...(mappingTarget ? { mapping_target: mappingTarget } : { prompt: '' }), ...(mode ? { mode } : {}), ...(testConcurrency ? { test_concurrency: testConcurrency } : {}) }
  const response = await fetch(buildApiUrl('/admin/accounts/' + accountId + (batchPreview ? '/test/model-preview' : '/test')), {
    method: 'POST', signal,
    headers: { Authorization: 'Bearer ' + localStorage.getItem('auth_token'), 'Content-Type': 'application/json', [ADMIN_UI_REQUEST_HEADER]: '1' },
    body: JSON.stringify(body)
  })
  if (!response.ok) {
    const error = await response.json().catch(() => null)
    if (batchPreview && response.status === 404 && !error?.reason && typeof error?.code !== 'string') {
      return { status: 'not_started', notStartedReason: 'preview_unavailable', elapsed: performance.now() - started }
    }
    return { status: 'failure', error: error?.message || 'HTTP ' + response.status, elapsed: performance.now() - started }
  }
  const reader = response.body?.getReader()
  if (!reader) return { status: 'unknown', elapsed: performance.now() - started }
  const decoder = new TextDecoder()
  let buffer = '', actualModel = '', output = '', error = ''
  let terminal: boolean | undefined
  let localPoolUnavailable = false
  let notStarted = false
  let wsHandshake: WSProbeHandshake | undefined
  let wsGeneration: WSProbeGeneration | undefined
  const line = (value: string) => {
    if (!value.startsWith('data:') || terminal !== undefined) return
    try {
      const event = JSON.parse(value.slice(5).trim())
      if (event.type === 'test_start' && typeof event.model === 'string') actualModel = event.model
      if (event.type === 'content' && typeof event.text === 'string') output = (output + event.text).slice(0, 4096)
      if (mode === 'responses_ws' && event.data && typeof event.data === 'object') {
        if (event.type === 'ws_probe_handshake') wsHandshake = event.data
        if (event.type === 'ws_probe_generation') wsGeneration = event.data
      }
      if (event.type === 'error' || (event.type === 'test_complete' && !event.success)) {
        terminal = false; error = typeof event.error === 'string' ? event.error : ''
        localPoolUnavailable = event.code === 'local_test_pool_unavailable'
        notStarted = preview && event.code === 'test_not_started'
      } else if (event.type === 'test_complete' && event.success) terminal = true
    } catch { /* malformed event cannot establish a successful terminal */ }
  }
  try {
    while (true) {
      const { done, value } = await reader.read()
      if (done) { buffer += decoder.decode(); if (buffer.trim()) line(buffer); break }
      buffer += decoder.decode(value, { stream: true })
      const lines = buffer.split('\n')
      buffer = lines.pop() || ''
      for (const text of lines) line(text.trimEnd())
      if (explicitTarget && terminal !== undefined) break
    }
  } catch (cause) {
    return { status: 'unknown', actualModel, error: cause instanceof Error ? cause.message : '', text: output, elapsed: performance.now() - started, wsHandshake, wsGeneration }
  } finally {
    if (explicitTarget) void reader.cancel().catch(() => undefined)
    else try { reader.releaseLock?.() } catch { /* stream ended */ }
  }
  const hasResult = preview ? !!output.trim() && actualModel === previewModel : !!(mappingTarget || output.trim())
  return {
    status: notStarted ? 'not_started' : terminal === false ? localPoolUnavailable ? 'unknown' : 'failure' : terminal && hasResult ? 'success' : 'unknown',
    actualModel, error, text: output, elapsed: performance.now() - started,
    ...(wsHandshake ? { wsHandshake } : {}),
    ...(wsGeneration ? { wsGeneration } : {}),
    ...(batchPreview && notStarted ? { notStartedReason: 'upstream' } : {})
  }
}
