import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import AccountsView from '../AccountsView.vue'
import CacheHitRateCell from '@/components/admin/usage/CacheHitRateCell.vue'

const {
  getCacheHitRate,
  listAccounts,
  listWithEtag,
  getBatchTodayStats,
  getUpstreamBillingRatesWithEtag,
  getAllProxies,
  getAllGroups
} = vi.hoisted(() => ({
  getCacheHitRate: vi.fn(),
  listAccounts: vi.fn(),
  listWithEtag: vi.fn(),
  getBatchTodayStats: vi.fn(),
  getUpstreamBillingRatesWithEtag: vi.fn(),
  getAllProxies: vi.fn(),
  getAllGroups: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: { getCacheHitRate },
    accounts: {
      list: listAccounts,
      listWithEtag,
      getBatchTodayStats,
      getUpstreamBillingRatesWithEtag,
      getUpstreamBillingProbeSettings: vi.fn().mockResolvedValue({ enabled: true, interval_minutes: 30 }),
      delete: vi.fn(),
      batchClearError: vi.fn(),
      batchRefresh: vi.fn(),
      toggleSchedulable: vi.fn()
    },
    proxies: {
      getAllWithCount: getAllProxies
    },
    groups: {
      getAllOptions: getAllGroups
    }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn()
  })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    token: 'test-token'
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key
    })
  }
})

const today = () => new Date().toLocaleDateString('sv-SE')
const stats = (rate = 90, groupID = 0) => ({
  stats: { 7: { requests: 3, tokens: 42, cost: 2, user_cost: 1, cache_hit_rate: rate } },
  stats_window: { start_date: today(), end_date: today(), window_start: '2026-12-09T03:00:00Z', window_end: '2026-12-09T03:30:00Z', group_id: groupID }
})
const page = {
  items: [{ id: 7, name: 'Fixture', platform: 'anthropic', type: 'apikey', status: 'active', credentials: {}, extra: {}, groups: [] }],
  total: 1, page: 1, page_size: 20, pages: 1
}

// Render the per-column header slots so we can assert the usage-window header hint.
const DataTableStub = {
  props: ['columns', 'data'],
  template: `
    <div data-test="data-table">
      <template v-for="column in columns" :key="column.key">
        <div v-if="column.key === 'usage'" data-test="usage-header">
          <slot :name="'header-' + column.key" :column="column" />
        </div>
        <div v-if="column.key === 'upstream_billing_rate'" data-test="upstream-billing-header">
          <slot :name="'header-' + column.key" :column="column" />
        </div>
      </template>
      <div v-for="row in data" :key="row.id" data-test="account-rate">
        <slot name="cell-rate_multiplier" :row="row" />
        <slot v-if="columns.some(c => c.key === 'cache_hit_rate')" name="cell-cache_hit_rate" :row="row" />
        <slot v-if="columns.some(c => c.key === 'today_stats')" name="cell-today_stats" :row="row" />
      </div>
    </div>
  `
}

// Expose the content passed to HelpTooltip without dealing with its <Teleport>.
const HelpTooltipStub = {
  props: ['content', 'widthClass'],
  template: '<span data-test="usage-windows-hint">{{ content }}</span>'
}

function mountView() {
  return mount(AccountsView, {
    global: {
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: {
          template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
        },
        DataTable: DataTableStub,
        HelpTooltip: HelpTooltipStub,
        Pagination: true,
        ConfirmDialog: true,
        AccountTableActions: { template: '<div><slot name="beforeCreate" /><slot name="after" /></div>' },
        AccountTableFilters: {
          props: ['groups'],
          template: '<div data-test="account-filters" :data-group-count="groups.length"></div>'
        },
        AccountBulkActionsBar: true,
        AccountActionMenu: true,
        ImportDataModal: true,
        ReAuthAccountModal: true,
        AccountTestModal: true,
        AccountStatsModal: true,
        ScheduledTestsPanel: true,
        SyncFromCrsModal: true,
        TempUnschedStatusModal: true,
        ErrorPassthroughRulesModal: true,
        TLSFingerprintProfilesModal: true,
        CreateAccountModal: true,
        EditAccountModal: true,
        BulkEditAccountModal: true,
        PlatformTypeBadge: true,
        AccountCapacityCell: true,
        AccountStatusIndicator: true,
        AccountTodayStatsCell: false,
        AccountGroupsCell: true,
        AccountUsageCell: true,
        Icon: true
      }
    }
  })
}


describe('account statistics window', () => {
  beforeEach(() => {
    localStorage.clear()
    vi.clearAllMocks()
    getCacheHitRate.mockReset()
    listAccounts.mockReset()
    listWithEtag.mockReset()
    localStorage.setItem('account-table-sort-v2', JSON.stringify({ key: 'name', order: 'asc' }))
    localStorage.setItem('account-hidden-columns', JSON.stringify(['proxy', 'notes', 'scheduler_score', 'rate_multiplier']))
    listAccounts.mockResolvedValue(page)
    listWithEtag.mockResolvedValue({ notModified: true, etag: null, data: null })
    getBatchTodayStats.mockResolvedValue({ stats: {} })
    getAllProxies.mockResolvedValue([])
    getAllGroups.mockResolvedValue([])
    getCacheHitRate.mockResolvedValue(stats())
  })

  it('batches visible page counts, fees and cache rates once and skips an empty set of consumers', async () => {
    const wrapper = mountView()
    await flushPromises()
    const vm = wrapper.vm as any
    expect(listAccounts.mock.calls[0]?.[2]).toMatchObject({ sort_by: 'name', sort_order: 'asc' })
    expect(getCacheHitRate).toHaveBeenCalledTimes(1)
    expect(getCacheHitRate).toHaveBeenCalledWith({
      dimension: 'account', include_window_stats: 1, account_ids: '7', start_date: today(), end_date: today(), include_upstream_errors: 1
    })
    expect(getBatchTodayStats).not.toHaveBeenCalled()
    expect(wrapper.findComponent(CacheHitRateCell).props('item')).toMatchObject(stats().stats[7])
    expect(wrapper.get('[data-test="account-rate"]').text()).toContain('<0.01M')
    expect(wrapper.get('[data-test="account-rate"]').text()).not.toContain('tokens:42')
    vm.toggleColumn('cache_hit_rate')
    vm.toggleColumn('today_stats')
    vm.toggleColumn('usage')
    getCacheHitRate.mockClear()
    await vm.reload()
    expect(getCacheHitRate).not.toHaveBeenCalled()
    vm.toggleColumn('cache_hit_rate')
    await flushPromises()
    expect(getCacheHitRate).toHaveBeenCalledTimes(1)
    expect(wrapper.findComponent(CacheHitRateCell).props('showRequests')).toBe(true)
    wrapper.unmount()
  })

  it('skips the batch when the only visible column shows an OAuth provider limit', async () => {
    localStorage.setItem('account-hidden-columns', JSON.stringify(['today_stats', 'cache_hit_rate', 'scheduler_score']))
    listAccounts.mockResolvedValue({ ...page, items: [{ ...page.items[0], type: 'oauth', platform: 'openai' }] })
    const wrapper = mountView()
    await flushPromises()
    expect(getCacheHitRate).not.toHaveBeenCalled()
    ;(wrapper.vm as any).toggleColumn('today_stats')
    await flushPromises()
    expect(getCacheHitRate).toHaveBeenCalledTimes(1)
    expect(getCacheHitRate.mock.lastCall![0]).toMatchObject({ include_upstream_errors: 1 })
    wrapper.unmount()
  })

  it('switches the loaded page to a fixed recent range without another list request and discards a late response', async () => {
    let resolve!: (value: unknown) => void
    getCacheHitRate.mockImplementationOnce(() => new Promise(r => { resolve = r }))
    const wrapper = mountView()
    await flushPromises()
    const vm = wrapper.vm as any
    await wrapper.get('[data-testid="account-stats-time"] button').trigger('click')
    const option = [...document.querySelectorAll<HTMLElement>('[role="option"]')].find(item => item.textContent?.includes('admin.usageTableStats.last30Minutes'))
    expect(option).toBeDefined()
    option!.click()
    await flushPromises()
    const request = getCacheHitRate.mock.lastCall![0]
    expect(Date.parse(request.end_time) - Date.parse(request.start_time)).toBe(30 * 60_000)
    expect(request).not.toHaveProperty('start_date')
    expect(listAccounts).toHaveBeenCalledTimes(1)
    resolve(stats(20))
    await flushPromises()
    expect(wrapper.findComponent(CacheHitRateCell).props('item')?.cache_hit_rate).toBe(90)
    await vm.reload()
    expect(getCacheHitRate).toHaveBeenLastCalledWith(expect.objectContaining({ start_time: request.start_time, end_time: request.end_time }))
    wrapper.unmount()
  })

  it('queries the selected group and shows the returned window', async () => {
    const wrapper = mountView()
    await flushPromises()
    const vm = wrapper.vm as any
    vm.params.group = '7'
    getCacheHitRate.mockResolvedValue(stats(20, 7))
    await vm.reload()
    expect(getCacheHitRate).toHaveBeenLastCalledWith(expect.objectContaining({ group_id: 7, account_ids: '7' }))
    expect(vm.acceptedStatsWindow).toEqual(stats(20, 7).stats_window)
    expect(wrapper.findComponent(CacheHitRateCell).props('item')?.cache_hit_rate).toBe(20)
    wrapper.unmount()
  })

  it('uses one sorted list and preserves a failed strong read through ordinary 200, 304 and failure', async () => {
    localStorage.setItem('account-table-sort-v2', JSON.stringify({ key: 'cache_hit_rate', order: 'desc' }))
    const sorted = { ...page, items: [{ ...page.items[0], window_stats: stats().stats[7] }], stats_window: stats().stats_window }
    listAccounts.mockResolvedValue(sorted)
    const wrapper = mountView()
    await flushPromises()
    const vm = wrapper.vm as any
    expect(listAccounts.mock.calls[0]?.[2]).toMatchObject({ include_window_stats: 1, sort_by: 'cache_hit_rate' })
    expect(getCacheHitRate).not.toHaveBeenCalled()
    listAccounts.mockRejectedValueOnce(new Error('fresh read failed'))
    await vm.handleManualRefresh()
    expect(listAccounts.mock.lastCall![2]).toMatchObject({ nocache: 1 })
    const originalError = vm.metricListError
    expect(originalError).toContain('fresh read failed')
    listWithEtag.mockResolvedValueOnce({ notModified: false, data: sorted })
    await vm.refreshAccountsIncrementally()
    expect(vm.metricListError).toBe(originalError)
    await vm.refreshAccountsIncrementally()
    expect(vm.metricListError).toBe(originalError)
    listWithEtag.mockRejectedValueOnce(new Error('ordinary read failed'))
    await vm.refreshAccountsIncrementally()
    expect(vm.metricListError).toBe(originalError)
    const manualQuotaToken = vm.usageManualRefreshToken
    listAccounts.mockResolvedValueOnce({ ...sorted, items: [], total: 0, pages: 0 })
    await wrapper.get('[data-testid="retry-account-stats"]').trigger('click')
    await flushPromises()
    expect(listAccounts.mock.lastCall![2]).toMatchObject({ nocache: 1 })
    expect(vm.metricListError).toBe('')
    expect(vm.acceptedStatsWindow).toEqual(sorted.stats_window)
    expect(vm.usageManualRefreshToken).toBe(manualQuotaToken)
    expect(getCacheHitRate).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps existing statistics across midnight when only the billing rate request runs', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      vi.setSystemTime(new Date(2026, 11, 9, 23, 59))
      localStorage.setItem('account-table-sort-v2', JSON.stringify({ key: 'cache_hit_rate', order: 'desc' }))
      const actualWindow = { ...stats().stats_window, window_start: new Date(2026, 11, 9).toISOString(), window_end: new Date(2026, 11, 10).toISOString() }
      listAccounts.mockResolvedValue({ ...page, items: [{ ...page.items[0], window_stats: stats().stats[7] }], stats_window: actualWindow })
      getUpstreamBillingRatesWithEtag.mockResolvedValueOnce({ notModified: true, data: null })
      const wrapper = mountView()
      await flushPromises()
      vi.setSystemTime(new Date(2026, 11, 10, 0, 1))
      const vm = wrapper.vm as any
      await vm.refreshUpstreamBillingRates(true)
      expect(getUpstreamBillingRatesWithEtag).toHaveBeenCalledTimes(1)
      expect(listAccounts).toHaveBeenCalledTimes(1)
      expect(vm.acceptedStatsWindow).toEqual(actualWindow)
      expect(wrapper.findComponent(CacheHitRateCell).props('item')?.cache_hit_rate).toBe(90)
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it('keeps the accepted statistics after a billing-rate reorder of the same accounts', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      vi.setSystemTime(new Date(2026, 11, 9, 23, 59))
      localStorage.setItem('account-table-sort-v2', JSON.stringify({ key: 'rate_multiplier', order: 'asc' }))
      localStorage.setItem('account-hidden-columns', JSON.stringify(['scheduler_score']))
      const second = { ...page.items[0], id: 8, name: 'Second' }
      const original = { ...page, items: [page.items[0], second], total: 2 }
      listAccounts.mockResolvedValueOnce(original).mockResolvedValueOnce({ ...original, items: [second, page.items[0]] })
      const originalStats = stats()
      getCacheHitRate.mockResolvedValueOnce(originalStats)
      getUpstreamBillingRatesWithEtag.mockResolvedValueOnce({ notModified: false, data: { items: [{ account_id: 8 }, { account_id: 7 }], total: 2 } })

      const wrapper = mountView()
      await flushPromises()
      vi.setSystemTime(new Date(2026, 11, 10, 0, 1))
      const vm = wrapper.vm as any
      await vm.refreshUpstreamBillingRates(true)
      expect(listAccounts).toHaveBeenCalledTimes(2)
      expect(getCacheHitRate).toHaveBeenCalledTimes(1)
      expect(vm.accounts.map((row: { id: number }) => row.id)).toEqual([8, 7])
      expect(vm.acceptedStatsWindow).toEqual(originalStats.stats_window)
      expect(vm.windowStatsByAccountId[7].requests).toBe(3)
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })

  it.each([7, 9])('validates pending statistics by account membership after billing reorders the page to 8 and %i', async (lastID) => {
    localStorage.setItem('account-table-sort-v2', JSON.stringify({ key: 'rate_multiplier', order: 'asc' }))
    localStorage.setItem('account-hidden-columns', JSON.stringify(['scheduler_score']))
    const second = { ...page.items[0], id: 8, name: 'Second' }
    const original = { ...page, items: [page.items[0], second], total: 2 }
    listAccounts.mockResolvedValueOnce(original).mockResolvedValueOnce({ ...original, items: [second, { ...page.items[0], id: lastID }] })
    getUpstreamBillingRatesWithEtag.mockResolvedValueOnce({ notModified: false, data: { items: [{ account_id: 8 }, { account_id: lastID }], total: 2 } })
    let resolve!: (value: unknown) => void
    getCacheHitRate.mockImplementationOnce(() => new Promise(r => { resolve = r }))

    const wrapper = mountView()
    await flushPromises()
    const vm = wrapper.vm as any
    expect(getCacheHitRate.mock.lastCall![0].account_ids).toBe('7,8')
    await vm.refreshUpstreamBillingRates(true)
    expect(vm.accounts.map((row: { id: number }) => row.id)).toEqual([8, lastID])
    const result = stats()
    resolve({ ...result, stats: { ...result.stats, 8: { ...result.stats[7], requests: 4, cache_hit_rate: 25 } } })
    await flushPromises()

    expect(listAccounts).toHaveBeenCalledTimes(2)
    expect(getCacheHitRate).toHaveBeenCalledTimes(1)
    const rates = wrapper.findAllComponents(CacheHitRateCell).map(cell => cell.props('item')?.cache_hit_rate)
    expect(rates).toEqual(lastID === 7 ? [25, 90] : [undefined, undefined])
    expect(vm.acceptedStatsWindow).toEqual(lastID === 7 ? result.stats_window : undefined)
    wrapper.unmount()
  })

  it('does not apply the previous calendar day when a request crosses midnight', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      const oldDate = new Date(2026, 11, 9, 23, 59)
      vi.setSystemTime(oldDate)
      let resolve!: (value: unknown) => void
      getCacheHitRate.mockImplementationOnce(() => new Promise(r => { resolve = r }))
      const wrapper = mountView()
      await flushPromises()
      expect(getCacheHitRate.mock.lastCall![0].start_date).toBe('2026-12-09')
      vi.setSystemTime(new Date(2026, 11, 10, 0, 1))
      resolve(stats())
      await flushPromises()
      expect(wrapper.get('[role="alert"]').text()).toContain('admin.usageTableStats.dateChanged')
      expect(wrapper.findComponent(CacheHitRateCell).props('item')).toBeUndefined()
      await wrapper.get('[data-testid="retry-account-stats"]').trigger('click')
      await flushPromises()
      expect(getCacheHitRate.mock.lastCall![0].start_date).toBe('2026-12-10')
      wrapper.unmount()
    } finally {
      vi.useRealTimers()
    }
  })
})
