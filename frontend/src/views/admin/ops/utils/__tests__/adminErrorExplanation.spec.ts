import { describe, expect, it } from 'vitest'
import type { OpsErrorDetail, OpsErrorRecord } from '@/api/admin/ops'
import { adminListMessage, adminPayloadMessage, excludedAdminError, explainAdminError } from '../adminErrorExplanation'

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
