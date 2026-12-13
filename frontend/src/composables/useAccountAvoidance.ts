import { onScopeDispose, shallowRef } from 'vue'
import type { AccountListItem } from '@/types'
import type { AvoidanceItem, AvoidanceSnapshot, AvoidanceSummary } from '@/api/admin/accounts'

export interface AvoidanceRow {
  status: 'ready' | 'unread' | 'denied' | 'edited' | 'expired'
  accessible: boolean
  memory: boolean
  proxy: boolean
  summary?: AvoidanceSummary
}

const unread: AvoidanceRow = { status: 'unread', accessible: false, memory: false, proxy: false }
const denied: AvoidanceRow = { ...unread, status: 'denied' }

function sortedValues(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(sortedValues)
  if (!value || typeof value !== 'object') return value
  return Object.entries(value).sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0)
    .map(([key, v]) => [key, sortedValues(v)])
}

function qualification(a: AccountListItem) {
  const extra = a.extra ?? {}
  const pass = a.platform === 'openai' && (typeof extra.openai_passthrough === 'boolean'
    ? extra.openai_passthrough : extra.openai_oauth_passthrough === true)
  const tests = extra.scheduled_whitelist_test as { paused?: object } | undefined
  return JSON.stringify([
    sortedValues(a.credentials?.model_mapping ?? {}),
    a.platform === 'gemini' && sortedValues(a.credentials?.gemini_model_fallbacks ?? {}),
    pass, pass && extra.openai_passthrough_model_filter === true, Object.keys(tests?.paused ?? {}).sort()
  ])
}

const identity = (a: AccountListItem) => [a.platform, a.type, a.proxy_id || 0].join('/')
const timestamp = (s?: string) => Date.parse(s ?? '')
const validItem = (item: AvoidanceItem, row: AccountListItem) => {
  switch (item.kind) {
    case 'whitelist_pause': return item.state === 'paused' && !!item.model
    case 'proxy_stream': return item.state === 'active' && item.proxy_id === row.proxy_id && !!row.proxy_id && Number.isFinite(timestamp(item.until))
    case 'model_transient': return !!item.model && (item.state === 'active'
      ? Number.isFinite(timestamp(item.until))
      : ['observe', 'single'].includes(item.state) && Number.isFinite(timestamp(item.observe_until)))
    default: return false
  }
}

function project(row: AccountListItem, sample: AvoidanceSnapshot): AvoidanceRow {
  const rules = sample.coverage?.filter(r => (r.platform === '*' || r.platform === row.platform) &&
    r.account_type === row.type && (!r.requires_proxy || !!row.proxy_id))
  if (!rules?.some(r => r.kind === 'whitelist_pause' && r.mode === 'saved')) return unread
  const memory = rules.some(r => r.kind === 'model_transient' && r.mode === 'active')
  const proxy = rules.some(r => r.kind === 'proxy_stream' && r.mode === 'active')
  const missing = memory && (!sample.available || rules.some(r => r.mode === 'unknown'))
  const summary = sample.by_account?.[row.id]
  if (summary && (!Array.isArray(summary.items) || summary.items.some(i => !validItem(i, row)) ||
    ((summary.active_count || summary.observe_count) && !Number.isFinite(timestamp(summary.next_change_at))))) return unread
  return { status: missing ? 'unread' : 'ready', accessible: true, memory, proxy, summary }
}

export function useAccountAvoidance(clearETag: () => void) {
  const sample = shallowRef<AvoidanceSnapshot>()
  const confirmed = shallowRef<number>()
  const rows = shallowRef(new Map<number, AvoidanceRow>())
  const signatures = new Map<number, string>()
  let revision = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let wall = 0
  let mono = 0

  function reset() {
    revision++
    clearTimeout(timer)
    confirmed.value = undefined
    sample.value = undefined
    rows.value = new Map()
    signatures.clear()
    clearETag()
  }

  function checkTime() {
    clearTimeout(timer)
    if (!sample.value?.collected_at) return
    const elapsed = performance.now() - mono
    const wallElapsed = Date.now() - wall
    const uncertain = elapsed < 0 || wallElapsed < 0
    const now = timestamp(sample.value.collected_at) + Math.max(elapsed, wallElapsed)
    let wait = Infinity
    let next: Map<number, AvoidanceRow> | undefined
    for (const [id, row] of rows.value) {
      if (row.status !== 'ready' || !row.summary?.next_change_at) continue
      const remaining = timestamp(row.summary.next_change_at) - now
      if (remaining > 0 && !uncertain) wait = Math.min(wait, remaining)
      else {
        next ??= new Map(rows.value)
        next.set(id, { ...row, status: 'expired' })
      }
    }
    if (next) rows.value = next
    if (Number.isFinite(wait)) timer = setTimeout(checkTime, Math.min(Math.ceil(wait), 2147483647))
  }

  function accept(version: number, data: AvoidanceSnapshot | undefined, accounts: AccountListItem[]) {
    if (data?.reason === 'not_authorized') {
      reset()
      sample.value = data
      return true
    }
    if (version !== revision) return false
    if (data?.scope !== 'instance' || !Number.isFinite(timestamp(data.collected_at)) ||
        !data.coverage?.length || !data.by_account) {
      reset()
      return false
    }
    const next = new Map<number, AvoidanceRow>()
    signatures.clear()
    for (const a of accounts) {
      if (a.type !== 'apikey') continue
      signatures.set(a.id, identity(a))
      const value = project(a, data)
      const old = rows.value.get(a.id)
      if (old?.summary && value.summary && JSON.stringify(old.summary) === JSON.stringify(value.summary)) {
        value.summary = old.summary
      }
      next.set(a.id, old && old.status === value.status && old.accessible === value.accessible &&
        old.memory === value.memory && old.proxy === value.proxy && old.summary === value.summary ? old : value)
    }
    rows.value = next
    sample.value = data
    confirmed.value = undefined
    mono = performance.now()
    wall = Date.now()
    checkTime()
    return true
  }

  function confirm(version: number) {
    if (version !== revision) return
    checkTime()
    if (!sample.value || [...rows.value.values()].some(row => row.status === 'edited' || row.status === 'expired')) {
      clearETag()
      return
    }
    confirmed.value = Date.now()
  }

  function invalidate(before: AccountListItem, after: AccountListItem) {
    if (before.type !== 'apikey' && after.type !== 'apikey') return
    if (identity(before) === identity(after) && qualification(before) === qualification(after)) return
    revision++
    clearETag()
    if (!sample.value || sample.value.reason === 'not_authorized') return
    // The previous proxy's data cannot qualify a new route. Retain only coverage.
    const row = project(after, { ...sample.value, by_account: {} })
    signatures.set(after.id, identity(after))
    rows.value = new Map(rows.value).set(after.id, { ...row, status: 'edited', summary: undefined })
    checkTime()
  }

  function forRow(a: AccountListItem): AvoidanceRow | undefined {
    if (a.type !== 'apikey') return
    if (sample.value?.reason === 'not_authorized') return denied
    const view = rows.value.get(a.id)
    if (view?.status === 'edited') return view
    if (signatures.get(a.id) !== identity(a)) return unread
    return view ?? unread
  }

  document.addEventListener('visibilitychange', checkTime)
  onScopeDispose(() => {
    document.removeEventListener('visibilitychange', checkTime)
    clearTimeout(timer)
  })
  return { sample, confirmed, forRow, reset, accept, confirm, checkTime, invalidate,
    capture: () => revision, fail: (version: number) => { if (version === revision) reset() } }
}

export function accountHistoryRoute(id: number, start: string, end: string, group = 0) {
  const query: Record<string, string> = {
    tr: 'custom', start_time: start, end_time: end, errors_focus: '1', errors_finance: 'include',
    errors_display: 'raw', errors_account_id: String(id), errors_scope: 'all', errors_owner: 'provider', errors_view: 'errors'
  }
  if (group > 0) query.group_id = String(group)
  return { path: '/admin/ops', query }
}
