import { describe, expect, it } from 'vitest'
import type { Account, UpstreamBillingProbeSnapshot } from '@/types'
import { billingResponseExtra, captureBillingProjection, mergeBillingEdit, mergeBillingProjection, newAPIUpstreamSource } from '../upstreamBillingProjection'

const snapshot = (group: string, time = '2026-12-02T06:00:00Z'): UpstreamBillingProbeSnapshot => ({
  status: 'ok',
  data: { object: 'newapi.public_group_billing', schema_version: 1, billing_scope: 'newapi_public_group', group_name: group, group_rate_multiplier: 0.5, observed_at: time },
  received_at: time,
  fresh_until: '2026-12-03T06:00:00Z',
  last_attempt_at: time,
  next_probe_at: '2026-12-02T18:00:00Z'
})
const row = (group: string | null, value?: UpstreamBillingProbeSnapshot): Account => ({
  id: 1, name: 'local', extra: billingResponseExtra({}, value, group)
} as Account)

describe('New API billing projection', () => {
  it('registers and clears group identity atomically even when both snapshots are null', () => {
    const initial = row(null), capture = captureBillingProjection(initial.extra)
    const update = mergeBillingProjection(initial, row('fixed'), capture)
    expect(update.changed).toBe(true)
    expect(update.row.extra?.upstream_newapi_group).toBe('fixed')
    const pending = mergeBillingProjection(update.row, row(''), captureBillingProjection(update.row.extra))
    expect(pending.changed).toBe(true)
    expect(pending.row.extra?.upstream_newapi_group).toBe('')
    expect(pending.row.extra?.upstream_billing_rate_sync_enabled).toBe(false)
  })

  it('discards stale compact or full results after an A→B→A transition but retains ordinary response fields', () => {
    const a = row('a', snapshot('a')), capture = captureBillingProjection(a.extra)
    const b = mergeBillingProjection(a, row('b'), capture).row
    const newA = mergeBillingProjection(b, row('a', snapshot('a', '2026-12-02T18:00:00Z')), captureBillingProjection(b.extra)).row
    const result = mergeBillingProjection(newA, { ...a, name: 'updated' }, capture)
    expect(result.discarded).toBe(true)
    expect(result.row.name).toBe('updated')
    expect(result.row.extra?.upstream_billing_probe?.last_attempt_at).toBe('2026-12-02T18:00:00Z')
  })

  it('rejects results earlier than a pending eligibility time', () => {
    const pending = row('a', { status: 'pending', next_probe_at: '2026-12-02T08:00:00Z' })
    expect(mergeBillingProjection(pending, row('a', snapshot('a')), captureBillingProjection(pending.extra)).discarded).toBe(true)
  })

  it('does not clear a newer observation with a delayed explicit identity or disable edit', () => {
    const old = row('a', snapshot('a')), capture = captureBillingProjection(old.extra)
    const current = mergeBillingProjection(old, row('b', snapshot('b')), capture).row
    for (const action of [{ identity: 'group' as const }, { identity: 'probe' as const }, { enabled: false }]) {
      const result = mergeBillingEdit(current, row(null), { capture, ...action })
      expect(result.discarded).toBe(true)
      expect(result.row.extra?.upstream_newapi_group).toBe('b')
      expect(result.row.extra?.upstream_billing_probe?.data).toMatchObject({ group_name: 'b' })
    }
  })

  it('retains current observations for unrelated account patches and clears on explicit disable', () => {
    const current = row('renamed', snapshot('renamed')), capture = captureBillingProjection(current.extra)
    expect(mergeBillingEdit(current, row('old', snapshot('old'))).row.extra?.upstream_newapi_group).toBe('renamed')
    const disabled = mergeBillingEdit(current, row('old', snapshot('old')), { capture, enabled: false })
    expect(disabled.row.extra?.upstream_newapi_group).toBe('renamed')
    expect(disabled.row.extra?.upstream_billing_probe).toBeUndefined()
  })
})

it('uses manual selection, group registration, and only the current detected address', () => {
  const base = { ...row(null), type: 'apikey' as const, credentials: { base_url: 'https://upstream.example' } }
  expect(newAPIUpstreamSource(base)).toBeNull()
  const detected = { ...base, extra: { upstream_newapi_detected: 'https://upstream.example' } }
  expect(newAPIUpstreamSource(detected)).toBe('header')
  expect(newAPIUpstreamSource({ ...detected, credentials: { base_url: 'https://changed.example' } })).toBeNull()
  const group = { ...detected, extra: { ...detected.extra, upstream_newapi_group: '' } }
  expect(newAPIUpstreamSource(group)).toBe('group')
  expect(newAPIUpstreamSource({ ...group, extra: { ...group.extra, upstream_newapi_manual: false } })).toBeNull()
  expect(newAPIUpstreamSource({ ...group, extra: { ...group.extra, upstream_newapi_manual: true } })).toBe('manual')
  expect(newAPIUpstreamSource({ ...group, type: 'oauth' })).toBeNull()
})
