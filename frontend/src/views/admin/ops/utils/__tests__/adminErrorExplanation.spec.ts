import { describe, expect, it } from 'vitest'
import type { OpsErrorDetail, OpsErrorRecord } from '@/api/admin/ops'
import { adminListMessage, adminPayloadMessage, clientClosedStage, excludedAdminError, explainAdminError, explainAdminUpstreamTimeout } from '../adminErrorExplanation'

const t = (key: string) => key
const ns = 'admin.ops.errorExplanation.'
const detail = (value: Partial<OpsErrorDetail>): OpsErrorDetail => ({
  id: 11, phase: 'upstream', type: 'upstream_error', error_owner: 'provider', error_source: 'upstream_http',
  message: 'Upstream request failed', status_code: 502, error_body: '', ...value
} as OpsErrorDetail)
const record = (value: Partial<OpsErrorRecord> = {}): OpsErrorRecord => ({
  id: 11, representative_id: 11, client_status_code: 502, upstream_status_code: 404,
  is_request_error: true, is_upstream_error: true, ...value
} as OpsErrorRecord)

describe('administrator-only error explanations', () => {
  it('recognizes the two recorded client disconnect stages and preserves the recorded latency', () => {
    const before = detail({ status_code: 499, error_owner: 'client', message: 'Client closed the connection before the request was forwarded 请求已收完，还没转发，客户端就断开了连接。' })
    const waiting = detail({ status_code: 499, error_owner: 'client', message: 'Client closed the connection while waiting for the response 请求已开始处理，还没拿到结果，客户端就断开了连接。' })
    const translate = (key: string, params?: Record<string, string | number>) => key + (params ? ':' + params.seconds : '')
    expect(clientClosedStage(before)).toBe('closedBeforeForward')
    expect(explainAdminError(before, undefined, translate)).toMatchObject({
      summary: ns + 'messages.closedBeforeForward', advice: ns + 'advice.closedBeforeForward', diagnostic: []
    })
    expect(explainAdminError({ ...waiting, upstream_latency_ms: 131400 }, undefined, translate)).toMatchObject({
      summary: ns + 'messages.closedAwaitingResponse', advice: ns + 'advice.closedAwaitingResponse',
      diagnostic: [ns + 'closedUpstreamTime:131.4']
    })
    expect(explainAdminError(waiting, undefined, translate).diagnostic).toEqual([ns + 'closedUpstreamTimeUnknown'])
    expect(clientClosedStage({ ...waiting, message: '' })).toBeUndefined()
    expect(clientClosedStage({ ...waiting, error_owner: 'provider' })).toBeUndefined()
    expect(clientClosedStage({ ...waiting, status_code: 502 })).toBeUndefined()
  })
  it('explains the recorded upload interruption and keeps its fixed message', () => {
    const message = 'Client closed the connection before the request body was received 上传中断：请求体还没传完，客户端已断开连接。'
    const d = detail({
      status_code: 499, error_owner: 'client', message,
      error_body: '请求约 4.3 MB，31 秒内只收到 0.7 MB，随后连接断开。'
    })
    const result = explainAdminError(d, undefined, t)
    expect(result.summary).toBe(ns + 'messages.uploadInterrupted — ' + message)
    expect(result.advice).toBe(ns + 'advice.uploadInterrupted')
  })

  it('distinguishes the last upstream model rejection and the recorded final response', () => {
    const d = detail({ upstream_status_code: 404, upstream_error_message: 'Model "m" is not supported by any configured account in this group' })
    const result = explainAdminError(d, record(), t)
    expect(result.summary).toContain('Upstream request failed')
    expect(result.upstream).toContain(ns + 'messages.upstreamModel')
    expect(result.upstream).toContain('Model "m"')
    expect(result.outcome).toContain('502')
    expect(result.advice).toBe(ns + 'advice.upstreamModel')
    expect(explainAdminError(d, undefined, t).outcome).toBe(ns + 'finalUnavailable')
  })

  it('preserves precharge and group deletion details instead of labeling them access forbidden', () => {
    const d = detail({ message: 'Upstream access forbidden, please contact administrator', upstream_error_message: 'Not enough quota to pre-consume: 2 remaining, 3 required' })
    expect(explainAdminError(d, record(), t).upstream).toContain(ns + 'messages.precharge')
    expect(explainAdminError(d, record(), t).upstream).toContain('2 remaining, 3 required')
    expect(explainAdminError({ ...d, upstream_error_message: 'API Key 所属分组已删除' }, record(), t).upstream).toContain(ns + 'messages.upstreamGroupDeleted')
  })

  it('labels a saved WebSocket failure logically and does not blame the user', () => {
    const d = detail({ request_type: 3, status_code: 400, message: 'Input array cannot be empty' })
    const explanation = explainAdminError(d, record({ client_status_code: 400, upstream_status_code: null }), t)
    expect(explanation.summary).toContain(ns + 'messages.wsEmpty')
    expect(explanation.outcome).toContain(ns + 'logicalStatus')
    expect(explanation.outcome).toContain('400')
    expect(explanation.advice).toBe(ns + 'advice.wsEmpty')
  })

  it('does not mistake an intermediate attempt or wire success for complete generation', () => {
    const d = detail({ message: 'Recovered upstream error 502', upstream_status_code: 502, upstream_error_detail: '<html><title>502 Bad Gateway</title><body>test</body></html>' })
    const result = explainAdminError(d, record({ client_status_code: 200, is_request_error: false }), t)
    expect(result.upstream).toContain('502 Bad Gateway')
    expect(result.outcome).toContain(ns + 'noCompletionProof')
    expect(result.outcome).toContain('200')
    expect(explainAdminError({ ...d, upstream_error_detail: '' }, record(), t).upstream).toBe(ns + 'unknown')
    expect(adminPayloadMessage('<html><title><b>Bad Gateway</b></title><script>not executed</script></html>')).toBe('Bad Gateway')
  })

  it('prioritizes the recorded no-replay boundary over a raw safe-to-retry message', () => {
    const d = detail({
      message: 'Upstream stream ended prematurely; safe to retry',
      upstream_errors: JSON.stringify([{ kind: 'stream_failed_after_output', message: 'Upstream stream ended prematurely; safe to retry' }])
    })
    const explanation = explainAdminError(d, record(), t)
    expect(explanation.advice).toBe(ns + 'noReplay')
    expect(explanation.summary).not.toContain('safe to retry')
    expect(explainAdminError({ ...d, upstream_errors: JSON.stringify([{kind: 'stream_failed', message: d.message}]) }, record(), t).advice).toBe(ns + 'replayUnknown')
    expect(explainAdminError({ ...d, upstream_errors: undefined }, record(), t).advice).toBe(ns + 'replayUnknown')
    expect(explanation.upstream).toBe(ns + 'sameMessage')
  })

  it('uses actual known local diagnostic counts, or existing system logs for missing data', () => {
    const d = detail({
      phase: 'routing', error_owner: 'platform', error_source: 'gateway', status_code: 503,
      message: 'Service temporarily unavailable（服务暂时不可用，请稍后重试）',
      admin_diagnostic: { kind: 'routing_selection', pool: 9, filtered: { model_not_supported: 7, runtime_blocked: 2 } }
    })
    const result = explainAdminError(d, record({ client_status_code: 503 }), t)
    expect(result.diagnostic).toContain(ns + 'pool: 9')
    expect(result.diagnostic.join(' ')).toContain(ns + 'filterReasons.runtime_blocked: 2')
    expect(explainAdminError({ ...d, admin_diagnostic: undefined }, record(), t).advice).toContain(ns + 'systemLogs')
    const previous = { ...d, upstream_errors: JSON.stringify([{ message: 'Upstream rate limit exceeded, please retry later' }]) }
    expect(explainAdminError(previous, record(), t).advice).toBe(ns + 'advice.routing')
    expect(explainAdminError({ ...previous, admin_diagnostic: undefined }, record(), t).advice).toContain(ns + 'systemLogs')
    expect(explainAdminError(detail({ message: 'Request could not be completed' }), record(), t).advice).not.toBe(ns + 'systemLogs')
  })

  it('recognizes real generic aliases and does not let them conceal recorded details', () => {
    for (const generic of ['Upstream unavailable', 'Request failed']) {
      const d = detail({ upstream_error_message: generic, upstream_error_detail: JSON.stringify({ error: { message: 'Not enough quota to pre-consume' } }) })
      expect(explainAdminError(d, record(), t).upstream).toContain(ns + 'messages.precharge')
      const unknown = explainAdminError({ ...d, upstream_error_detail: '' }, record(), t)
      expect(unknown.upstream).toContain(ns + 'unknown')
    }
  })

  it('keeps raw rate limit specifics, original bilingual advice and excluded rows', () => {
    const d = detail({ message: 'Recovered upstream error 429: Rate limit exceeded: 100 requests per minute' })
    expect(adminListMessage(d, record(), t)).toContain('100 requests per minute')
    const upload = 'Request body too large, limit is 32MB 请求超过大小上限。'
    expect(explainAdminError(detail({ message: upload, error_owner: 'client' }), record(), t).summary).toBe(upload)
    expect(excludedAdminError(detail({ status_code: 524 }), record())).toBe(true)
    expect(excludedAdminError(detail({ request_path: '/v1/alpha/search' }))).toBe(true)
    expect(excludedAdminError(detail({ type: 'cyber_policy' }))).toBe(true)
    expect(excludedAdminError(detail({ status_code: 502 }), record({ client_status_code: 499 }))).toBe(true)
    expect(explainAdminError(detail({ upstream_errors: 'invalid json' }), record(), t).summary).toContain('Upstream request failed')
  })
})

describe('upstream HTTP 524 explanation', () => {
  const d = detail({
    status_code: 524, upstream_status_code: 524, account_id: 361,
    message: 'error code: 524', upstream_error_detail: 'error code: 524',
    upstream_latency_ms: 125013,
    upstream_errors: JSON.stringify([{ account_id: 361, upstream_status_code: 524, detail: 'error code: 524' }])
  })
  const translate = (key: string, params?: Record<string, string | number>) => params ? key + ':' + params.seconds : key
  const r = record({ client_status_code: 499, upstream_status_code: 524 })
  it('shows the latest request-level wait only for a known 499 with matching single event', () => {
    const result = explainAdminUpstreamTimeout(d, r, translate)!
    expect(result.summary).toBe(ns + 'timeout524')
    expect(result.diagnostic).toEqual([ns + 'timeout524Wait:125'])
    expect(result.outcome).toContain('499')
    expect(result.outcome).toContain(ns + 'timeout524Disconnected')
    for (const other of [
      { ...d, upstream_errors: '[]' },
      { ...d, account_id: 999 },
      { ...d, upstream_latency_ms: null },
      { ...d, upstream_errors: JSON.stringify([{ account_id: 361, upstream_status_code: 524 }, { account_id: 361, upstream_status_code: 524 }]) }
    ]) expect(explainAdminUpstreamTimeout(other, r, translate)?.diagnostic).toEqual([])
  })
  it('does not treat recovery, missing status, or an unrelated record as a failed wait', () => {
    const recovered = explainAdminUpstreamTimeout({ ...d, message: 'Recovered upstream error 524: error code: 524' }, { ...r, client_status_code: 200 }, translate)!
    expect(recovered.diagnostic).toEqual([])
    expect(recovered.outcome).toContain('200')
    expect(recovered.outcome).not.toContain(ns + 'timeout524Disconnected')
    expect(recovered.advice).toBe(ns + 'timeout524RecoveredAdvice')
    for (const unknown of [undefined, { ...r, representative_id: 777 }, { ...r, client_status_code: null }]) {
      const result = explainAdminUpstreamTimeout(d, unknown, translate)!
      expect(result.outcome).toBe(ns + 'finalUnavailable')
      expect(result.diagnostic).toEqual([])
    }
    expect(explainAdminUpstreamTimeout({ ...d, upstream_status_code: 499 }, r, translate)).toBeNull()
    expect(explainAdminUpstreamTimeout({ ...d, upstream_error_message: 'Specific provider error' }, r, translate)).toBeNull()
    expect(explainAdminUpstreamTimeout({ ...d, error_source: 'gateway' }, r, translate)).toBeNull()
  })
})

it.each([
  ['rate_limit_exceeded', 'chargedRateLimit', 'stream_failed_after_output'],
  ['invalid_compaction_state', 'chargedConversation', 'stream_failed_after_output'],
  ['invalid_encrypted_content', 'chargedConversation', 'stream_failed_after_output'],
  ['codex_response_context_unavailable', 'chargedConversation', 'stream_failed_after_output'],
  ['upstream_error', 'chargedUnclear', 'stream_failed_after_output'],
  ['context_length_exceeded', 'contextLength', 'http_error'],
])('explains explicit upstream failure code %s', (code, key, kind) => {
  const message = 'upstream original message'
  const d = detail({ upstream_errors: JSON.stringify([{ kind, detail: JSON.stringify({ response: { error: { code, message } } }) }]) })
  const result = explainAdminError(d, record(), t)
  expect(result.summary).toContain(ns + 'messages.' + key)
  expect(result.summary).toContain(message)
  expect(result.advice).toBe(ns + 'advice.' + key)
})

it('keeps the previous explanation for unrelated codes, pre-output failures and truncated payloads', () => {
  for (const payload of [
    JSON.stringify({ response: { error: { type: 'upstream_error', code: 'server_error' } } }),
    JSON.stringify({ response: { error: { type: 'upstream_error' } } }),
    '{"response":',
  ]) {
    const d = detail({ upstream_errors: JSON.stringify([{ kind: 'stream_failed_after_output', detail: payload }]) })
    expect(explainAdminError(d, record(), t).advice).toBe(ns + 'noReplay')
  }
  const preOutput = detail({ upstream_errors: JSON.stringify([{ kind: 'failover', detail: JSON.stringify({ error: { code: 'rate_limit_exceeded' } }) }]) })
  expect(explainAdminError(preOutput, record(), t).advice).not.toBe(ns + 'advice.chargedRateLimit')
})
