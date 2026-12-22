import type { OpsAdminDiagnostic, OpsErrorDetail, OpsErrorLog, OpsErrorRecord, OpsUpstreamErrorEvent } from '@/api/admin/ops'

type Translate = (key: string, params?: Record<string, string | number>) => string
const ns = 'admin.ops.errorExplanation.'
const uploadInterruptedPrefix = 'client closed the connection before the request body was received'
const uploadInterruptedMessage = uploadInterruptedPrefix + ' 上传中断：请求体还没传完，客户端已断开连接。'
const closedBeforeForward = 'Client closed the connection before the request was forwarded 请求已收完，还没转发，客户端就断开了连接。'
const closedAwaitingResponse = 'Client closed the connection while waiting for the response 请求已开始处理，还没拿到结果，客户端就断开了连接。'
const routingMessage = 'Service temporarily unavailable（服务暂时不可用，请稍后重试）'
const genericMessages = new Set([
  'upstream request failed', 'upstream request failed after retries', 'upstream gateway error',
  'upstream service temporarily unavailable', 'service temporarily unavailable',
  'upstream access forbidden, please contact administrator', 'upstream authentication failed, please contact administrator',
  'request could not be completed', 'resource not found', 'all available accounts exhausted',
  'upstream unavailable', 'request failed'
])
const reasons = new Set([
  'excluded', 'runtime_blocked', 'model_not_supported', 'not_schedulable', 'model_rate_limited',
  'capability_mismatch', 'transport_incompatible', 'compact_unsupported', 'ineligible',
  'auto_upstream_cooldown', 'shadow_parent_unhealthy', 'proxy_stream_quarantined',
  'quota_auto_pause', 'quota_auto_pause_5h', 'quota_auto_pause_7d', 'platform_mismatch',
  'channel_restricted', 'channel_upstream_restricted'
])

export function excludedAdminError(row: Partial<OpsErrorDetail>, record?: OpsErrorRecord): boolean {
  const codes = [row.status_code, row.upstream_status_code, record?.client_status_code, record?.upstream_status_code]
  return codes.some(code => code === 499 || code === 524)
    || [row.request_path, row.inbound_endpoint].some(path => /\/(?:alpha\/search|web_search)(?:\/|$)/i.test(path || ''))
    || String(row.type || '').startsWith('cyber_policy')
}

export function isUploadInterrupted(detail: OpsErrorDetail): boolean {
  return detail.status_code === 499 && (detail.message || '').toLowerCase() === uploadInterruptedMessage
}

export function clientClosedStage(detail: OpsErrorDetail): 'closedBeforeForward' | 'closedAwaitingResponse' | undefined {
  if (detail.status_code !== 499 || detail.error_owner !== 'client') return
  if (detail.message === closedBeforeForward) return 'closedBeforeForward'
  if (detail.message === closedAwaitingResponse) return 'closedAwaitingResponse'
}

function meaningful(raw: unknown): string {
  if (typeof raw !== 'string') return ''
  const text = raw.trim()
  return ['', '[]', '{}', 'null'].includes(text) ? '' : text
}

function objectMessage(value: unknown): string {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return ''
  const v = value as Record<string, unknown>
  if (typeof v.error === 'string') return meaningful(v.error)
  if (v.error && typeof v.error === 'object') {
    const error = v.error as Record<string, unknown>
    return meaningful(error.message) || meaningful(error.detail)
  }
  if (v.response && typeof v.response === 'object') {
    const response = v.response as Record<string, unknown>
    const msg = objectMessage(response)
    if (msg) return msg
  }
  return meaningful(v.message) || meaningful(v.detail)
}

// Read only already-sanitized stored text. HTML stays text; never render it or
// create an HTML document (which could fetch resources).
export function adminPayloadMessage(raw: unknown): string {
  const text = meaningful(raw)
  if (!text) return ''
  if (/^\s*<(?:!doctype|html|head|body|title|h[1-6])\b/i.test(text)) {
    const candidate = text.match(/<title[^>]*>([\s\S]*?)<\/title>/i)?.[1]
      || text.match(/<h[1-6][^>]*>([\s\S]*?)<\/h[1-6]>/i)?.[1]
      || text.replace(/<(script|style)[^>]*>[\s\S]*?<\/\1>/gi, '').replace(/<[^>]*>/g, '\n').split(/\r?\n/).find(line => line.trim())
      || ''
    return candidate.replace(/<[^>]*>/g, '').replace(/\s+/g, ' ').trim().slice(0, 200)
  }
  if (text.startsWith('{') || text.startsWith('[')) {
    try { return objectMessage(JSON.parse(text)) } catch { return '' }
  }
  if (/^(?:event:|data:)/m.test(text)) {
    const frames = text.split(/\r?\n/).filter(line => line.startsWith('data:'))
    for (let i = frames.length - 1; i >= 0; i--) {
      try {
        const value = JSON.parse(frames[i].slice(5).trim())
        if (value && (value.error || value.response?.error || value.type === 'error' || value.type === 'response.failed')) {
          const msg = objectMessage(value)
          if (msg) return msg
        }
      } catch { /* preserve raw payload in the existing diagnostic area */ }
    }
    return ''
  }
  return text
}

function generic(text: string): boolean {
  const value = text.toLowerCase().trim().replace(/[.!。]+$/, '')
  return !value || genericMessages.has(value) || /^recovered upstream error(?:\s+\d+)?$/.test(value) || /^error code:\s*\d+$/.test(value) || /^(?:\d{3}\s+)?(?:bad gateway|internal server error|service unavailable|gateway time[- ]?out|forbidden|not found|too many requests)$/.test(value)
}

type Description = { text: string; advice: string }
function described(key: string, raw: string, t: Translate): Description {
  return { text: `${t(ns + 'messages.' + key)}${raw ? ' — ' + raw : ''}`, advice: t(ns + 'advice.' + key) }
}

// Only recognizable explicit messages are interpreted. The source tells us
// whether it is a local recorded rejection or a reported upstream failure.
function describe(raw: string, source: 'local' | 'upstream' | 'unknown', t: Translate): Description {
  if (!raw) return { text: t(ns + 'unknown'), advice: t(ns + 'inspectRecorded') }
  const value = raw.toLowerCase()
  const upstream = source === 'upstream'
  if (/not supported by any configured account|model .{0,160}(?:not available|not supported)|unknown model id|model id is missing, invalid, or unavailable/i.test(raw)) {
    if (source === 'unknown') return { text: raw, advice: t(ns + 'inspectRecorded') }
    return described(upstream ? 'upstreamModel' : 'localModel', raw, t)
  }
  if (upstream && /not enough quota to pre-consume|pre-consume.*(?:quota|remaining)/i.test(raw)) return described('precharge', raw, t)
  if (upstream && /insufficient (?:user |account )?(?:balance|quota)|余额不足|余额已用完|额度已用完|payment required|usage limit has been reached|has reached their codex usage limit/i.test(raw)) return described('upstreamQuota', raw, t)
  if (upstream && /所属分组已删除/.test(raw)) return described('upstreamGroupDeleted', raw, t)
  if (upstream && /access denied.*(?:ip|address)|上游拒绝了本次请求的访问权限|invalid api key|upstream authentication failed|upstream access forbidden/i.test(raw)) return described('upstreamAccess', raw, t)
  if (source !== 'unknown' && /concurrency limit exceeded|并发.*(?:超限|限制)/i.test(raw)) return described(upstream ? 'upstreamConcurrency' : 'localConcurrency', raw, t)
  if (source !== 'unknown' && /too many pending requests|queue full|等待队列已满/i.test(raw)) return described(upstream ? 'upstreamQueue' : 'localQueue', raw, t)
  if (upstream && /无可用渠道|可用账户均在冷却|no available channel|request body buffering capacity is exhausted|currently overloaded|upstream service overloaded|网关连接繁忙|当前号池渠道暂时无可用资源/i.test(raw)) return described('upstreamCapacity', raw, t)
  if (upstream && /rate limit|限流|too many requests/i.test(raw)) return described('upstreamRateLimit', raw, t)
  if (upstream && /cloudflare.*(?:origin|tcp connection)|origin.*cloudflare/i.test(raw)) return described('originResponse', raw, t)
  if (/dial tcp.*i\/o timeout|dial tcp.*timed out/i.test(raw)) return described('dialTimeout', raw, t)
  if (/connection refused/i.test(raw)) return described('connectionRefused', raw, t)
  if (/http\/2 stream failed|http2:|http\/2 internal_error/i.test(raw)) return described('http2Stream', raw, t)
  if (/upstream response stream timed out|stream.*idle timeout/i.test(raw)) return described('streamTimeout', raw, t)
  if (/^upstream stream ended prematurely; safe to retry\.?$/i.test(raw)) return { text: t(ns + 'messages.streamInterrupted'), advice: t(ns + 'replayUnknown') }
  if (/upstream.*(?:stream.*interrupt|stream.*premature|stream.*before completion)|stream usage incomplete: missing terminal event|upstream stream ended prematurely/i.test(raw)) return described('streamInterrupted', raw, t)
  if (/encrypted.{0,100}(?:could not be decrypted|cannot be decrypted|decrypt|decoded|verify)/i.test(raw)) return described('encrypted', raw, t)
  if (/previous_response_id.*(?:not supported|requires|cannot|not available)|cannot resume previous_response_id/i.test(raw)) return described('continuation', raw, t)
  if (value === 'timed out reading request body') return described('uploadTimeout', raw, t)
  if (value.startsWith(uploadInterruptedPrefix)) return described('uploadInterrupted', raw, t)
  if (generic(raw) && upstream && /upstream (?:request failed|service temporarily unavailable|gateway error)|request could not be completed/i.test(raw)) return described('upstreamFailed', raw, t)
  if (/context deadline exceeded/i.test(raw)) return described('recordedTimeout', raw, t)
  // Existing specific business/parameter/bilingual messages remain exactly
  // their recorded message, without substituting a less specific category.
  return { text: raw, advice: generic(raw) ? t(ns + 'inspectRecorded') : '' }
}

function isRoutingGeneric(row: Partial<OpsErrorLog>, text: string): boolean {
  return row.phase === 'routing' && (text === routingMessage || /^no available (?:compatible |openai |gemini )?accounts(?:\b|:)/i.test(text))
}

function isGenericForward(text: string): boolean {
  return text.toLowerCase().trim() === 'upstream request failed'
}

export function adminListMessage(row: OpsErrorLog, record: OpsErrorRecord | undefined, t: Translate): string {
  const raw = adminPayloadMessage(row.message)
  if (!raw) return t(ns + 'unknown')
  const recovered = raw.match(/^Recovered upstream error(?:\s+\d+)?(?::\s*(.*))?$/i)
  const text = recovered ? (recovered[1] || '') : raw
  const source = row.error_owner === 'provider' ? 'upstream' : row.error_owner === 'platform' || row.error_owner === 'client' ? 'local' : 'unknown'
  const result = isRoutingGeneric(row, text) ? described('routing', text, t) : describe(text, source, t)
  const prefix = recovered || (record && !record.is_request_error && record.is_upstream_error) ? t(ns + 'upstreamAttempt') + ' · ' : ''
  const needsDetail = !text || generic(text) || isRoutingGeneric(row, text)
  const value = prefix + result.text + (needsDetail ? ' · ' + t(ns + 'openDetail') : '')
  // Preserve the existing list length/tooltip, not the complete detail payload.
  return value.length > 200 ? value.slice(0, 200) + '…' : value
}

function chargedFailureExplanation(event: OpsUpstreamErrorEvent | undefined): string | undefined {
  if (!event?.detail) return
  try {
    const payload = JSON.parse(event.detail)
    const raw = payload?.response?.error?.code || payload?.error?.code
    const code = typeof raw === 'string' ? raw.trim().toLowerCase() : ''
    if (code === 'context_length_exceeded' || (!code && payload?.code === 'context_length_exceeded')) return 'contextLength'
    if (event.kind !== 'stream_failed_after_output') return
    if (code === 'rate_limit_exceeded') return 'chargedRateLimit'
    if (code === 'upstream_error') return 'chargedUnclear'
    if (['invalid_compaction_state', 'invalid_encrypted_content', 'codex_response_context_unavailable'].includes(code)) return 'chargedConversation'
  } catch { /* The original explanation handles missing or truncated payloads. */ }
}

function safeEvents(raw?: string): OpsUpstreamErrorEvent[] {
  if (!raw) return []
  try {
    const events: unknown = JSON.parse(raw)
    return Array.isArray(events) ? events.filter(e => e && typeof e === 'object' && !Array.isArray(e)) : []
  } catch { return [] }
}

function bestPayload(...parts: unknown[]): string {
  const candidates = parts.map(adminPayloadMessage).filter(Boolean)
  return candidates.find(candidate => !generic(candidate)) || candidates[0] || ''
}

function diagnosticLines(d: OpsAdminDiagnostic | undefined, t: Translate): string[] {
  if (!d || typeof d !== 'object') return []
  if (d.kind === 'routing_selection' && Number.isSafeInteger(d.pool) && (d.pool ?? -1) >= 0) {
    const out = [t(ns + 'diagnostic.routing_selection'), t(ns + 'pool') + ': ' + d.pool]
    const filtered = Object.entries(d.filtered || {}).filter(([key, n]) => reasons.has(key) && Number.isSafeInteger(n) && n >= 0)
    if (filtered.length) {
      out.push(t(ns + 'filterCounts') + ': ' + filtered.map(([key, n]) => `${t(ns + 'filterReasons.' + key)}: ${n}`).join(' · '))
    }
    if (d.partial) out.push(t(ns + 'partial'))
    return out
  }
  if (['stream_missing_terminal', 'stream_eof', 'stream_reset'].includes(d.kind)) return [t(ns + 'diagnostic.' + d.kind)]
  return []
}

export type AdminErrorExplanation = {
  summary: string
  upstream: string
  upstreamLabel: string
  outcome: string
  advice: string
  diagnostic: string[]
}

export function explainAdminError(detail: OpsErrorDetail, record: OpsErrorRecord | undefined, t: Translate): AdminErrorExplanation {
  const meta = record && (record.representative_id || record.id) === detail.id ? record : undefined
  const events = safeEvents(detail.upstream_errors)
  const last = events[events.length - 1]
  const recovered = /^Recovered (?:upstream error|account authentication failure)/i.test(detail.message || '') ||
    (meta && !meta.is_request_error && meta.is_upstream_error)
  const source = detail.error_owner === 'provider' ? 'upstream' : detail.error_owner === 'client' || detail.error_owner === 'platform' ? 'local' : 'unknown'
  const finalText = bestPayload(detail.message, detail.error_body)
  const diag = diagnosticLines(detail.admin_diagnostic, t)
  const closedStage = clientClosedStage(detail)
  if (closedStage === 'closedAwaitingResponse') {
    const ms = detail.upstream_latency_ms
    diag.push(typeof ms === 'number' && Number.isFinite(ms) && ms >= 0
      ? t(ns + 'closedUpstreamTime', { seconds: (ms / 1000).toFixed(1) })
      : t(ns + 'closedUpstreamTimeUnknown'))
  }
  const wsEmpty = detail.request_type === 3 && /input array cannot be empty/i.test(finalText)
  let main = closedStage ? described(closedStage, '', t) : wsEmpty ? described('wsEmpty', finalText, t) : isRoutingGeneric(detail, finalText) ? described('routing', finalText, t) : describe(finalText, source, t)
  if (recovered) main = { text: t(ns + 'upstreamAttempt'), advice: '' }
  let upstreamRaw = last ? bestPayload(last.message, last.detail, last.upstream_response_body) : bestPayload(detail.upstream_error_message, detail.upstream_error_detail)
  let upstreamLabel = last ? t(ns + 'lastAttempt') : t(ns + 'upstreamRecorded')
  // The top-level summary may differ from the final event (e.g. parsed SSE
  // errors). Keep its recorded source explicit, never attribute it to an event.
  if (last && (!upstreamRaw || generic(upstreamRaw))) {
    const recorded = bestPayload(detail.upstream_error_message, detail.upstream_error_detail)
    if (recorded && (!upstreamRaw || !generic(recorded))) {
      upstreamRaw = recorded
      upstreamLabel = t(ns + 'upstreamRecorded')
    }
  }
  if (!upstreamRaw && recovered) {
    upstreamRaw = meaningful(detail.message).match(/^Recovered (?:upstream error|account authentication failure)(?:\s+\d+)?:\s*(.*)$/i)?.[1] || ''
    upstreamLabel = t(ns + 'upstreamRecorded')
  }
  if (!recovered && !diag.length && (generic(finalText) || isRoutingGeneric(detail, finalText)) && generic(upstreamRaw)) {
    if (main.text !== t(ns + 'unknown')) main.text += ' · ' + t(ns + 'unknown')
  }
  const hasUpstream = !!last || !!upstreamRaw || detail.upstream_status_code != null
  const chargedFailure = chargedFailureExplanation(last)
  const upstream = hasUpstream ? (chargedFailure ? described(chargedFailure, upstreamRaw, t) : describe(upstreamRaw, 'upstream', t)) : undefined
  if (upstream && upstreamRaw && generic(upstreamRaw) && !upstream.text.includes(t(ns + 'unknown'))) upstream.text += ' · ' + t(ns + 'unknown')
  const noReplay = events.some(event => event.kind === 'stream_failed_after_output' || event.reason === 'upstream_http2_stream_error_after_output')
  let outcome = meta?.client_status_code != null
    ? t(wsEmpty ? ns + 'logicalStatus' : ns + 'recordedStatus') + ': ' + meta.client_status_code
    : wsEmpty ? t(ns + 'logicalStatus') + ': ' + detail.status_code : t(ns + 'finalUnavailable')
  if (recovered) outcome = t(ns + 'upstreamAttempt') + ' · ' + outcome + ' · ' + t(ns + 'noCompletionProof')
  const routingFailure = isRoutingGeneric(detail, finalText)
  let advice = main.advice
  if (chargedFailure) {
    main = described(chargedFailure, upstreamRaw, t)
    advice = main.advice
  } else if (noReplay) {
    advice = t(ns + 'noReplay')
  } else if (routingFailure) {
    // A previous upstream attempt is not the final selection failure.
    advice = t(ns + 'advice.routing')
    if (!diag.length && finalText === routingMessage) advice += ' ' + t(ns + 'systemLogs')
  } else if (!closedStage && diag.length && detail.admin_diagnostic?.kind !== 'routing_selection') {
    advice = t(ns + 'advice.streamInterrupted')
  } else if (main.advice === t(ns + 'replayUnknown') || upstream?.advice === t(ns + 'replayUnknown')) {
    advice = t(ns + 'replayUnknown')
  } else if (upstream && !generic(upstreamRaw) && (generic(finalText) || recovered || !main.advice)) {
    advice = upstream.advice || main.advice
  } else if (detail.phase === 'upstream' && isGenericForward(finalText) && !last && generic(upstreamRaw)) {
    advice = t(ns + 'systemLogs')
  }
  if (!advice) advice = t(ns + 'inspectRecorded')
  return { summary: main.text, upstream: upstream?.text === main.text ? t(ns + 'sameMessage') : upstream?.text || '', upstreamLabel, outcome, advice, diagnostic: diag }
}


/** Explain the recorded upstream timeout, not an inferred underlying cause. */
export function explainAdminUpstreamTimeout(
  detail: OpsErrorDetail,
  record: OpsErrorRecord | undefined,
  t: (key: string, params?: Record<string, string | number>) => string
): AdminErrorExplanation | null {
  if (detail.error_owner !== 'provider' || detail.error_source !== 'upstream_http' ||
      detail.upstream_status_code !== 524) return null

  const events = safeEvents(detail.upstream_errors)
  const messages = [
    detail.message, detail.error_body, detail.upstream_error_message, detail.upstream_error_detail,
    ...events.flatMap(event => [event.message, event.detail, event.upstream_response_body])
  ].map(adminPayloadMessage).filter(Boolean)
  // Do not replace a more informative upstream message with a status explanation.
  if (messages.some(message => !generic(message) &&
      !/^(?:524|recovered upstream error 524:\s*error code:\s*524)$/i.test(message))) return null

  const meta = record && (record.representative_id || record.id) === detail.id ? record : undefined
  const finalStatus = meta?.client_status_code
  const diagnostic: string[] = []
  if (finalStatus === 499 && events.length === 1 && detail.account_id != null &&
      events[0].account_id === detail.account_id && events[0].upstream_status_code === 524 &&
      typeof detail.upstream_latency_ms === 'number' && Number.isFinite(detail.upstream_latency_ms) &&
      detail.upstream_latency_ms > 0) {
    diagnostic.push(t(ns + 'timeout524Wait', { seconds: Math.round(detail.upstream_latency_ms / 1000) }))
  }
  let outcome = finalStatus == null ? t(ns + 'finalUnavailable') : t(ns + 'recordedStatus') + ': ' + finalStatus
  if (finalStatus === 499) outcome += ' · ' + t(ns + 'timeout524Disconnected')
  else if (finalStatus != null && finalStatus >= 200 && finalStatus < 300) {
    outcome += ' · ' + t(ns + 'noCompletionProof')
  }
  return {
    summary: t(ns + 'timeout524'),
    upstream: '',
    upstreamLabel: '',
    outcome,
    advice: finalStatus != null && finalStatus >= 200 && finalStatus < 300
      ? t(ns + 'timeout524RecoveredAdvice') : t(ns + 'timeout524Advice'),
    diagnostic
  }
}
