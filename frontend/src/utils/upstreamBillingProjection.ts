import type { Account, UpstreamBillingProbeSnapshot } from '@/types'

type Extra = Account['extra']

export interface BillingProjectionCapture {
  extra: Extra
  signature: string
  registered: boolean
}
export interface BillingEditAction {
  capture: BillingProjectionCapture
  identity?: 'group' | 'probe'
  enabled?: boolean
}

export const hasNewAPIGroup = (extra: Extra) => typeof extra?.upstream_newapi_group === 'string'

export function newAPIUpstreamSource(account: Pick<Account, 'type' | 'extra' | 'credentials'>, ignoreManual = false): 'manual' | 'group' | 'header' | null {
  if (account.type !== 'apikey') return null
  if (!ignoreManual && typeof account.extra?.upstream_newapi_manual === 'boolean') {
    return account.extra.upstream_newapi_manual ? 'manual' : null
  }
  if (hasNewAPIGroup(account.extra)) return 'group'
  const detected = account.extra?.upstream_newapi_detected
  return typeof detected === 'string' && detected !== '' && detected === account.credentials?.base_url ? 'header' : null
}

function projection(extra: Extra) {
  const registered = hasNewAPIGroup(extra)
  return {
    group: registered ? extra?.upstream_newapi_group : null,
    snapshot: extra?.upstream_billing_probe ?? null,
    rateSync: registered ? false : extra?.upstream_billing_rate_sync_enabled,
    groupSync: registered ? false : extra?.upstream_billing_group_sync_enabled
  }
}

export function captureBillingProjection(extra: Extra): BillingProjectionCapture {
  return { extra, signature: JSON.stringify(projection(extra)), registered: hasNewAPIGroup(extra) }
}

export function captureBillingRows(rows: Account[]) {
  return new Map(rows.map(row => [row.id, captureBillingProjection(row.extra)]))
}

export function billingResponseExtra(extra: Extra, snapshot: UpstreamBillingProbeSnapshot | null | undefined, group: string | null | undefined): Extra {
  const result = { ...extra }
  if (group !== undefined) {
    if (group === null) delete result.upstream_newapi_group
    else result.upstream_newapi_group = group
  }
  if (snapshot) result.upstream_billing_probe = snapshot
  else delete result.upstream_billing_probe
  if (hasNewAPIGroup(result)) {
    result.upstream_billing_rate_sync_enabled = false
    result.upstream_billing_group_sync_enabled = false
  }
  return result
}

function withProjection<T extends Account>(row: T, source: Extra): T {
  const extra = { ...row.extra }
  for (const key of ['upstream_newapi_group', 'upstream_billing_probe', 'upstream_billing_rate_sync_enabled', 'upstream_billing_group_sync_enabled'] as const) {
    // These are the four fields of the projection; unrelated row fields stay intact.
    if (key === 'upstream_newapi_group') {
      if (hasNewAPIGroup(source)) extra[key] = source?.[key]
      else delete extra[key]
    } else if (key === 'upstream_billing_probe') {
      if (source?.[key]) extra[key] = source[key]
      else delete extra[key]
    } else if (hasNewAPIGroup(source)) extra[key] = false
    else if (source?.[key] !== undefined) extra[key] = source[key]
    else delete extra[key]
  }
  return { ...row, extra }
}

function attemptTime(extra: Extra): string | undefined {
  const s = extra?.upstream_billing_probe
  return s?.status === 'pending' ? s.next_probe_at : s?.last_attempt_at
}

function earlier(a?: string, b?: string) {
  if (!a || !b) return false
  const left = Date.parse(a), right = Date.parse(b)
  if (!Number.isFinite(left) || !Number.isFinite(right)) return false
  if (left !== right) return left < right
  // Preserve sub-millisecond order for equal Date.parse values.
  const fraction = (v: string) => (v.match(/\.(\d+)(?:Z|[+-]\d\d:\d\d)$/)?.[1] ?? '').padEnd(9, '0')
  return fraction(a) < fraction(b)
}

// A single authoritative projection merge for full, compact and manual reads.
export function mergeBillingProjection<T extends Account>(current: Account | undefined, response: T, capture?: BillingProjectionCapture, authoritative = true) {
  if (!current) return { row: response, changed: false, discarded: false }
  const before = captureBillingProjection(current.extra)
  const after = captureBillingProjection(response.extra)
  const guarded = before.registered || after.registered || capture?.registered
  if (!guarded) return { row: response, changed: false, discarded: false }
  const different = before.signature !== after.signature
  const changedSinceRequest = !capture || capture.extra !== before.extra || capture.signature !== before.signature
  const sameGroup = current.extra?.upstream_newapi_group === response.extra?.upstream_newapi_group
  const older = sameGroup && earlier(attemptTime(response.extra), attemptTime(current.extra))
  const discarded = different && (!authoritative || changedSinceRequest || older)
  if (discarded) return { row: withProjection(response, current.extra), changed: false, discarded: authoritative }
  return { row: withProjection(response, response.extra), changed: different, discarded: false }
}

// Explicit successful edit actions own invalidation, but not newer observations.
export function mergeBillingEdit<T extends Account>(current: Account, response: T, action?: BillingEditAction) {
  if (!action || (!action.identity && action.enabled === undefined)) return mergeBillingProjection(current, response, undefined, false)
  if (!hasNewAPIGroup(current.extra) && !hasNewAPIGroup(response.extra) && !action.capture.registered) {
    return mergeBillingProjection(current, response)
  }
  // Explicit edits own clearing the projection observed at submit. An
  // authoritative observation accepted afterwards is not overwritten by a
  // delayed edit response (including a later A→B→A transition).
  let next = response.extra
  if (action.identity === 'group') {
    next = billingResponseExtra(response.extra, response.extra?.upstream_billing_probe?.status === 'pending' ? response.extra.upstream_billing_probe : null, null)
  } else if (action.identity === 'probe' || action.enabled === false) {
    const pending = action.enabled !== false &&
      response.extra?.upstream_newapi_group === current.extra?.upstream_newapi_group &&
      response.extra?.upstream_billing_probe?.status === 'pending' ? response.extra.upstream_billing_probe : null
    next = billingResponseExtra(current.extra, pending, undefined)
  }
  return mergeBillingProjection(current, withProjection(response, next), action.capture)
}
