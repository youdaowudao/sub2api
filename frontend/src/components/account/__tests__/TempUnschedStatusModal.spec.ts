import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import TempUnschedStatusModal from '../TempUnschedStatusModal.vue'
import type { Account } from '@/types'
import zhAccounts from '@/i18n/locales/zh/admin/accounts'
import enAccounts from '@/i18n/locales/en/admin/accounts'
const mocks = vi.hoisted(() => ({ getTempUnschedulableStatus: vi.fn(), recoverState: vi.fn(), showError: vi.fn(), showSuccess: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: mocks } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('@/utils/format', () => ({ formatDateTime: () => 'date' }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, params?: object) => params ? key + JSON.stringify(params) : key }) }))
enableAutoUnmount(afterEach)
beforeEach(() => vi.clearAllMocks())
function deferred() {
  let resolve!: (value: unknown) => void
  let reject!: (value: unknown) => void
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}
const active = (message: string) => ({ active: true, state: { until_unix: Date.now() / 1000 + 3600, error_message: message, rule_index: -1 } })
async function open() {
  const w = mount(TempUnschedStatusModal, { props: { show: false, account: { id: 1, name: 'first' } as Account },
    global: { stubs: { BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } } } })
  await w.setProps({ show: true }); return w
}
describe('temporary unschedulable status requests', () => {
  it('shows global balance protection without the internal marker, preserving the error details and recovery', async () => {
    mocks.getTempUnschedulableStatus.mockResolvedValueOnce({
      active: true,
      state: {
        until_unix: Date.now() / 1000 + 600,
        triggered_at_unix: Date.now() / 1000,
        status_code: 403,
        matched_keyword: 'upstream_balance_exhausted',
        rule_index: -1,
        error_message: 'Insufficient account balance',
      },
    })
    const w = await open()
    await flushPromises()
    expect(w.text()).toContain('admin.accounts.tempUnschedulable.globalUpstreamBalanceProtection')
    expect(w.text()).not.toContain('upstream_balance_exhausted')
    expect(w.text()).toContain('Insufficient account balance')
    expect(w.text()).toContain('403')
    expect(w.text()).toContain('admin.accounts.tempUnschedulable.remainingMinutes')
    expect(w.get('button.btn-primary').attributes('disabled')).toBeUndefined()
    const recovered = { id: 1, name: 'first' }
    mocks.recoverState.mockResolvedValueOnce(recovered)
    await w.get('button.btn-primary').trigger('click')
    await flushPromises()
    expect(mocks.recoverState).toHaveBeenCalledWith(1)
    expect(w.emitted('reset')).toEqual([[recovered]])

    expect(zhAccounts.accounts.tempUnschedulable.globalUpstreamBalanceProtection).toBe('全局余额耗尽保护')
    expect(enAccounts.accounts.tempUnschedulable.globalUpstreamBalanceProtection).toBe('Global upstream balance protection')
  })

  it('keeps the original matched keyword and rule order for custom rules', async () => {
    mocks.getTempUnschedulableStatus.mockResolvedValueOnce({
      ...active('manual error'),
      state: {
        ...active('manual error').state,
        matched_keyword: 'upstream_balance_exhausted',
        rule_index: 0,
      },
    })
    const w = await open()
    await flushPromises()
    expect(w.text()).toContain('upstream_balance_exhausted')
    expect(w.text()).not.toContain('admin.accounts.tempUnschedulable.globalUpstreamBalanceProtection')
  })

  it.each([
    ['openai_403_temp', 'refusal', 1],
    ['openai_403_temp', 'refusal', 2],
    ['openai_403_temp_only', 'refusalTemp', 0],
    ['openai_403_count_unavailable', 'refusalCountMissing', 0],
    ['openai_403_policy_unavailable', 'refusalSettingMissing', 0],
    ['stream_timeout', 'streamPause', 0],
    ['openai_apikey_health_breaker', 'healthPause', 1],
    ['openai_apikey_health_breaker', 'healthPause', 0],
  ] as const)('explains %s using the count at the time (%i)', async (source, key, count) => {
    const record = active('message')
    Object.assign(record.state, { matched_keyword: source, trigger_count: count,
      trigger_threshold: source === 'openai_apikey_health_breaker' ? 1 : 3, trigger_window_minutes: 180 })
    mocks.getTempUnschedulableStatus.mockResolvedValueOnce(record)
    const w = await open()
    await flushPromises()
    expect(w.text()).toContain('tempUnschedulable.' + key)
    expect(w.text()).not.toContain(source)
    expect(w.text()).not.toContain('multipleErrorTrigger')
    const evidence = w.find('[data-testid="temp-unsched-trigger-evidence"]')
    if (count) {
      const expected = key === 'refusal' ? 'refusalProgress' + JSON.stringify({ count, threshold: 3 }) : 'healthCount{"count":1}'
      expect(evidence.text()).toContain(expected)
    } else {
      expect(evidence.exists()).toBe(false)
    }
  })

  it.each([
    ['OpenAI 403 temporary cooldown (2/3): denied', 'oldRefusal'],
    ['upstream transport error (proxy/network): network', 'oldTransport']
  ])('recognizes the old prefix without attributing it to the new setting', async (message, key) => {
    mocks.getTempUnschedulableStatus.mockResolvedValueOnce(active(message))
    const w = await open()
    await flushPromises()
    expect(w.text()).toContain('tempUnschedulable.' + key)
    expect(w.text()).not.toContain('refusalProgress')
  })

  it('does not present failed reads as an inactive account and permits retry on reopen', async () => {
    mocks.getTempUnschedulableStatus.mockRejectedValueOnce(new Error('read error')).mockResolvedValueOnce(active('updated'))
    const w = await open()
    await flushPromises()
    expect(w.text()).toContain('tempUnschedulable.readFailed')
    expect(w.text()).not.toContain('tempUnschedulable.notActive')
    expect(w.get('button.btn-primary').attributes('disabled')).toBeDefined()
    await w.setProps({ show: false })
    await w.setProps({ show: true })
    await flushPromises()
    expect(w.text()).toContain('updated')
    expect(w.text()).not.toContain('tempUnschedulable.readFailed')
  })

  it('does not let a late response replace the next account status', async () => {
    const old = deferred()
    mocks.getTempUnschedulableStatus.mockReturnValueOnce(old.promise).mockResolvedValueOnce(active('current-error'))
    const w = await open(); await w.setProps({ account: { id: 2, name: 'second' } as Account }); await flushPromises()
    old.resolve(active('old-error')); await flushPromises()
    expect(w.text()).toContain('current-error'); expect(w.text()).not.toContain('old-error')
  })
  it('keeps recovery disabled while loading a different account', async () => {
    const current = deferred()
    mocks.getTempUnschedulableStatus.mockResolvedValueOnce(active('old-error')).mockReturnValueOnce(current.promise)
    const w = await open(); await flushPromises()
    await w.setProps({ account: { id: 2 } as Account })
    expect(w.get('button.btn-primary').attributes('disabled')).toBeDefined()
    current.resolve(active('current-error')); await flushPromises()
    expect(w.get('button.btn-primary').attributes('disabled')).toBeUndefined()
  })
  it('ignores old errors without dismissing the current loading state', async () => {
    const old = deferred(); const current = deferred()
    mocks.getTempUnschedulableStatus.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const w = await open(); await w.setProps({ show: false }); await w.setProps({ show: true })
    old.reject(new Error('obsolete')); await flushPromises()
    expect(mocks.showError).not.toHaveBeenCalled(); expect(w.find('.animate-spin').exists()).toBe(true)
    current.resolve({ active: false }); await flushPromises()
    expect(w.text()).toContain('admin.accounts.tempUnschedulable.notActive')
  })
})
