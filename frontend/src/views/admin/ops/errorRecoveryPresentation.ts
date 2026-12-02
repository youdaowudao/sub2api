import type { OpsErrorRecord, OpsErrorRecordsResponse, OpsErrorRecovery } from '@/api/admin/ops'

export const recoveryTimezone = () => Intl.DateTimeFormat().resolvedOptions().timeZone

// Attach only evidence supplied by this list response, never a later HTTP.
export function recoveryWindowNotice(data: OpsErrorRecordsResponse): string {
  if (data.recovery_error) return 'reason_' + data.recovery_error
  if (!data.recovery_window_start || !data.recovery_as_of) return 'reason_unverified'
  if (Date.parse(data.window_start) >= Date.parse(data.window_end)) return 'outside'
  return ''
}

export function recoveryOutsideWindow(data: OpsErrorRecordsResponse): boolean {
  return !!data.recovery_window_start && !!data.recovery_as_of &&
    (Date.parse(data.window_start) >= Date.parse(data.window_end) ||
      Date.parse(data.window_end) <= Date.parse(data.recovery_window_start) ||
      Date.parse(data.window_start) > Date.parse(data.recovery_as_of))
}

export function attachRecovery(data: OpsErrorRecordsResponse): OpsErrorRecord[] {
  return data.items.map(item => ({
    ...item,
    recovery_as_of: data.recovery_as_of,
    recovery_window_start: data.recovery_window_start,
    recovery: item.recovery_candidate_id
      ? data.recovery?.[item.recovery_candidate_id] ?? { state: 'unverified', reason: data.recovery_error || 'unverified' }
      : undefined
  }))
}

export function attachMemberRecovery(data: OpsErrorRecordsResponse, parent: OpsErrorRecord): OpsErrorRecord[] {
  const start = Date.parse(parent.recovery_window_start || '')
  const asOf = Date.parse(parent.recovery_as_of || '')
  const memberStart = Date.parse(data.recovery_window_start || '')
  const memberAsOf = Date.parse(data.recovery_as_of || '')
  return data.items.map(item => {
    const time = Date.parse(item.recovery_candidate_at || item.created_at || '')
    let recovery: OpsErrorRecovery | undefined
    if (item.recovery_candidate_id && time >= start && time <= asOf) {
      if (!item.recovery_scope_key) {
        recovery = {
          state: asOf - time >= 600_000 ? 'high_risk' : 'observing',
          reason: 'unattributed', latest_error_at: item.recovery_candidate_at,
          threshold_error_at: asOf - time >= 600_000 ? item.recovery_candidate_at : undefined
        }
      } else if (parent.recovery_scope_key === item.recovery_scope_key && parent.recovery) {
        recovery = parent.recovery
      } else {
        recovery = { state: 'unverified', reason: 'unverified' }
      }
    } else if (item.recovery_candidate_id || (parent.recovery && ['request_failed', 'upstream_recovery_record', 'upstream_unverified'].includes(item.record_category || '') && (time < start || time > asOf || !Number.isFinite(time) || !Number.isFinite(memberStart) || !Number.isFinite(memberAsOf) || time < memberStart || time > memberAsOf))) {
      recovery = { state: 'unverified', reason: 'unverified' }
    }
    return { ...item, recovery, recovery_as_of: parent.recovery_as_of, recovery_window_start: parent.recovery_window_start }
  })
}

export function recoveryLabel(recovery: OpsErrorRecovery, t: (key: string, args?: Record<string, string>) => string): string {
  const prefix = 'admin.ops.records.recovery.'
  if (recovery.state === 'recovered') {
    if (recovery.ever_high_risk) return t(prefix + 'previousFault')
    const time = recovery.recovered_at ? new Date(recovery.recovered_at).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit', hour12: false }) : '—'
    return t(prefix + 'seenUsage', { time })
  }
  return t(prefix + recovery.state)
}
