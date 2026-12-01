import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import RunningRequestsPanel from '../RunningRequestsPanel.vue'
import { useAdminLocalSort } from '@/composables/useAdminLocalSort'
import { formatRunningElapsed, readRunningFilter } from '@/api/admin/runningRequests'

const { get, push } = vi.hoisted(() => ({ get: vi.fn(), push: vi.fn().mockResolvedValue(undefined) }))
vi.mock('@/api/client', () => ({ apiClient: { get } }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))
vi.mock('vue-i18n', async (original) => ({ ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))

const sample = (count = 2) => ({
  data: {
    available: true, scope: 'instance', collected_at: '2026-11-30T00:01:00Z',
    total: count, page: 1, page_size: 50, pages: count ? 1 : 0,
    items: count ? [{ execution_id: '42', user_id: 1, user_name: 'fixture', api_key_id: 2, api_key_name: 'Key fixture', group_id: 3,
      group_name: 'group', account_id: 4, account_name: 'account', requested_model: 'test-model', upstream_model: 'actual-model',
      platform: 'openai', started_at: '2026-11-30T00:00:00Z', kind: 'request' }] : [],
    summary: { running_count: count, user_count: count, oldest_started_at: '2026-11-30T00:00:00Z' },
  },
})
const stub = {
  props: ['data', 'columns'],
  template: '<div><div v-for="column in columns" :key="column.key"><slot :name="\'header-\'+column.key" /></div><div v-for="row in data" :key="row.execution_id"><slot name="cell-requested_model" :row="row" /><slot name="cell-actions" :row="row" /></div></div>',
}
const mountPanel = (filters = {}) => mount(RunningRequestsPanel, {
  props: { filters, showOpenUsage: true },
  global: { stubs: { DataTable: stub, Pagination: true } },
})
describe('running requests observation view', () => {
  let hidden = false
  beforeEach(() => {
    vi.useFakeTimers()
    hidden = false
    vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden)
    get.mockReset().mockResolvedValue(sample())
    push.mockClear()
  })
  afterEach(() => {
    vi.restoreAllMocks()
    vi.useRealTimers()
  })
  it('only polls once every 30 seconds by default and stops when paused, hidden or unmounted', async () => {
    const wrapper = mountPanel({ group_id: 3, account_id: 4, platform: 'openai' })
    try {
      await flushPromises()
      expect(get).toHaveBeenCalledTimes(1)
      expect(get).toHaveBeenLastCalledWith('/admin/usage/running', expect.objectContaining({ params: { group_id: 3, account_id: 4, platform: 'openai', page: 1, page_size: 50 } }))
      expect(wrapper.text()).toContain('01:00')
      await vi.advanceTimersByTimeAsync(29_000)
      expect(get).toHaveBeenCalledTimes(1)
      expect(wrapper.text()).toContain('01:29')
      await vi.advanceTimersByTimeAsync(1000)
      expect(get).toHaveBeenCalledTimes(2)
      await wrapper.get('[data-testid="running-refresh-interval"]').setValue('0')
      await vi.advanceTimersByTimeAsync(60_000)
      expect(get).toHaveBeenCalledTimes(2)
      await wrapper.get('[data-testid="running-refresh-interval"]').setValue('5')
      await flushPromises()
      expect(get).toHaveBeenCalledTimes(3)
      hidden = true
      document.dispatchEvent(new Event('visibilitychange'))
      await vi.advanceTimersByTimeAsync(20_000)
      expect(get).toHaveBeenCalledTimes(3)
      hidden = false
      document.dispatchEvent(new Event('visibilitychange'))
      await flushPromises()
      expect(get).toHaveBeenCalledTimes(4)
    } finally { wrapper.unmount() }
    await vi.advanceTimersByTimeAsync(60_000)
    expect(get).toHaveBeenCalledTimes(4)
  })

  it('sorts the already loaded page by elapsed time in both directions without fetching again', async () => {
    const fixture = sample()
    fixture.data.items.push({ ...fixture.data.items[0], execution_id: '43', requested_model: 'short-running', started_at: '2026-11-30T00:00:30Z' })
    get.mockResolvedValue(fixture)
    const wrapper = mountPanel()
    try {
      await flushPromises()
      const button = wrapper.get('button[aria-label="admin.running.elapsed (admin.sort.currentPage)"]')
      await button.trigger('click')
      expect(wrapper.text().indexOf('test-model')).toBeLessThan(wrapper.text().indexOf('short-running'))
      await button.trigger('click')
      expect(wrapper.text().indexOf('short-running')).toBeLessThan(wrapper.text().indexOf('test-model'))
      expect(get).toHaveBeenCalledTimes(1)
    } finally { wrapper.unmount() }
  })

  it('ignores delayed previous scope and forwards the full current filter to usage', async () => {
    let resolveOld!: (value: ReturnType<typeof sample>) => void
    get.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const wrapper = mountPanel({ group_id: 3 })
    try {
      const oldSignal = get.mock.calls[0][1].signal as AbortSignal
      const filter = { account_id: 4, api_key_id: 2, user_id: 1, platform: 'openai', model: 'test-model', q: 'fixture' }
      await wrapper.setProps({ filters: filter })
      await flushPromises()
      expect(oldSignal.aborted).toBe(true)
      expect(get).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).toContain('actual-model')
      resolveOld(sample(0))
      await flushPromises()
      expect(wrapper.text()).toContain('actual-model')
      await wrapper.get('[data-testid="running-open-usage"]').trigger('click')
      expect(push).toHaveBeenCalledWith({ path: '/admin/usage', query: { tab: 'running', account_id: '4', api_key_id: '2', user_id: '1', platform: 'openai', model: 'test-model', q: 'fixture' } })
    } finally { wrapper.unmount() }
  })

  it('distinguishes unavailable from zero and freezes elapsed on refresh failure', async () => {
    const wrapper = mountPanel()
    try {
      await flushPromises()
      await vi.advanceTimersByTimeAsync(3_000)
      expect(wrapper.text()).toContain('01:03')
      get.mockRejectedValueOnce(new Error('fixture unavailable'))
      await vi.advanceTimersByTimeAsync(27_000)
      expect(wrapper.text()).toContain('admin.running.refreshFailed')
      expect(wrapper.text()).toContain('01:00')
      get.mockResolvedValueOnce({ data: { ...sample().data, available: false, summary: null, total: null, items: [], reason: 'preparing' } })
      await vi.advanceTimersByTimeAsync(30_000)
      expect(wrapper.text()).toContain('admin.running.preparing')
      expect(wrapper.text()).not.toContain('admin.running.empty')
    } finally { wrapper.unmount() }
  })
  it('keeps zero distinct from missing and preserves equal-value source order', () => {
    const rows = [{ id: 1, value: null }, { id: 2, value: 0 }, { id: 3, value: 5 }, { id: 4, value: 5 }]
    const sort = useAdminLocalSort()
    sort.select('value')
    expect(sort.rows(rows, row => row.value).map(row => row.id)).toEqual([3, 4, 2, 1])
    sort.select('value')
    expect(sort.rows(rows, row => row.value).map(row => row.id)).toEqual([2, 3, 4, 1])
    expect(rows.map(row => row.id)).toEqual([1, 2, 3, 4])
  })
  it('normalizes only valid URL filters and calculates elapsed from server time', () => {
    expect(readRunningFilter({ group_id: '-1', account_id: '17', platform: ' openai ', q: ' Alice Smith ', model: 'model' })).toEqual({ account_id: 17, platform: 'openai', q: 'Alice Smith', model: 'model' })
    expect(formatRunningElapsed('2026-11-30T00:00:00Z', Date.parse('2026-11-30T01:01:01Z'), true)).toBe('≈ 1:01:01')
    expect(formatRunningElapsed(undefined, 0)).toBe('—')
  })
})
