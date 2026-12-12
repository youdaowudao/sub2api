import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import type { AccountListItem } from '@/types'
import type { AvoidanceRow } from '@/composables/useAccountAvoidance'
import AccountAvoidancePopover from '../AccountAvoidancePopover.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (k: string, v: object) => k + JSON.stringify(v)?.replaceAll('"', '') }) }))

describe('account avoidance popover', () => {
  it('previews, pins, refreshes in place and falls back to the same account menu', async () => {
    vi.useFakeTimers()
    const account = { id: 1, name: 'Fixture', type: 'apikey', proxy_id: 7, proxy: { id: 8, name: 'old' } } as AccountListItem
    const anchor = document.createElement('button')
    const more = document.createElement('button')
    more.dataset.accountMore = '1'
    document.body.append(anchor, more)
    const state: AvoidanceRow = {
      status: 'ready', accessible: true, memory: true, proxy: true,
      summary: { whitelist_count: 1, active_count: 2, observe_count: 1, total_count: 7, items: [
        { kind: 'whitelist_pause', model: 'paused', state: 'paused' },
        { kind: 'model_transient', model: 'active', state: 'active', last_failure_at: '2026-12-12T14:05:00Z', until: '2026-12-12T14:05:45Z', failure_count: 3 },
        { kind: 'proxy_stream', proxy_id: 7, state: 'active', until: '2026-12-12T14:15:00Z' },
        { kind: 'model_transient', model: 'observed', state: 'observe', observe_until: '2026-12-12T14:35:00Z' },
        { kind: 'model_transient', model: 'once', state: 'single' }
      ] }
    }
    const w = mount(AccountAvoidancePopover, { props: { account, state, collectedAt: '2026-12-12T14:05:25Z' } })
    const content = () => document.getElementById('account-avoidance')!.textContent!
    try {
      w.vm.open(1, anchor, false)
      await vi.advanceTimersByTimeAsync(199)
      expect(w.emitted('select')).toBeUndefined()
      await vi.advanceTimersByTimeAsync(1)
      expect(w.emitted('select')).toEqual([[1]])
      expect(content()).toContain('seconds{count:20}')
      expect(content()).toContain('#7')
      expect(content()).not.toContain('avoidance.lastBreak')
      expect(content()).toContain('avoidance.modelOrigin')
      expect(content()).toContain('avoidance.proxyOrigin')
      expect(document.querySelectorAll('[data-testid="avoidance-rules-note"]')).toHaveLength(1)
      expect(w.emitted('navigate')).toBeUndefined()
      for (const text of ['truncated', 'memory', 'limits', 'observation', 'single', 'records', 'whitelist']) expect(content()).toContain('avoidance.' + text)
      w.vm.open(1, anchor, true)
      await nextTick()
      w.vm.leave()
      await vi.advanceTimersByTimeAsync(300)
      await w.setProps({ state: { ...state, status: 'expired' } })
      expect(content()).toContain('avoidance.expired')
      expect(content()).not.toContain('avoidance.active')
      anchor.remove()
      await w.setProps({ state: { ...state, summary: undefined } })
      expect(content()).toContain('avoidance.empty')
      expect(content()).not.toContain('avoidance.rulesLocation')
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
      expect(document.activeElement).toBe(more)
      expect(w.emitted('select')?.at(-1)).toEqual([])
      w.vm.open(1, more, true)
      await nextTick()
      document.body.dispatchEvent(new Event('pointerdown', { bubbles: true }))
      expect(w.emitted('select')?.at(-1)).toEqual([])
    } finally {
      w.unmount()
      anchor.remove()
      more.remove()
      vi.useRealTimers()
    }
  })
})
