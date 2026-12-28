import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'

import UsageView from '../UsageView.vue'

const { list, exportList, getCacheHitRate, getStats, getSnapshotV2, getById, getModelStats, listErrorRecords, routerPush, routerReplace, routeQuery, aoaToSheet, sheetAddAoa, saveAs, xlsxWrite } = vi.hoisted(() => {
  vi.stubGlobal('localStorage', {
    getItem: vi.fn(() => null),
    setItem: vi.fn(),
    removeItem: vi.fn(),
  })

  return {
    list: vi.fn(),
		exportList: vi.fn(),
    getCacheHitRate: vi.fn().mockResolvedValue({ items: [] }),
    getStats: vi.fn(),
    getSnapshotV2: vi.fn(),
    getById: vi.fn(),
    getModelStats: vi.fn(),
    listErrorRecords: vi.fn(),
    routerPush: vi.fn().mockResolvedValue(undefined),
    routerReplace: vi.fn().mockResolvedValue(undefined),
    routeQuery: {} as Record<string, string>,
		aoaToSheet: vi.fn(() => ({})),
		sheetAddAoa: vi.fn(),
		saveAs: vi.fn(),
		xlsxWrite: vi.fn(() => new Uint8Array([1, 2, 3])),
  }
})

const messages: Record<string, string> = {
  'admin.dashboard.timeRange': 'Time Range',
  'admin.dashboard.day': 'Day',
  'admin.dashboard.hour': 'Hour',
  'admin.usage.failedToLoadUser': 'Failed to load user',
  'admin.usage.user': 'User',
  'admin.usage.username': 'Username',
	'admin.usage.requestId': 'Request ID',
	'admin.usage.upstreamRequestId': 'Upstream ID',
	'usage.requestedModel': 'Requested model',
	'usage.sentUpstreamModel': 'Sent upstream model',
	'usage.upstreamResponseModel': 'Upstream response model',
	'usage.upstreamModelMismatch': 'Upstream model mismatch',
	'common.yes': 'Yes',
	'common.no': 'No',
}

const formatLocalDate = (date: Date): string => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: {
      list,
      getStats,
      getCacheHitRate,
    },
    dashboard: {
      getSnapshotV2,
      getModelStats,
    },
    users: {
      getById,
    },
  },
}))

vi.mock('@/api/admin/usage', () => ({
  adminUsageAPI: {
		list: exportList,
  },
}))

vi.mock('file-saver', () => ({ saveAs }))

vi.mock('xlsx', () => ({
	utils: {
		aoa_to_sheet: aoaToSheet,
		sheet_add_aoa: sheetAddAoa,
		book_new: vi.fn(() => ({})),
		book_append_sheet: vi.fn(),
	},
	write: xlsxWrite,
}))

vi.mock('@/api/admin/ops', () => ({
  opsAPI: { listErrorRecords },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showWarning: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn(),
  }),
}))

vi.mock('@/utils/format', async () => ({
  ...await vi.importActual<typeof import('@/utils/format')>('@/utils/format'),
  formatReasoningEffort: (value: string | null | undefined) => value ?? '-',
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => ({ fetch: vi.fn().mockResolvedValue(undefined), opsMonitoringEnabled: true }) }))

vi.mock('vue-router', () => ({
  useRouter: () => ({ push: routerPush, replace: routerReplace }),
  useRoute: () => ({
    query: routeQuery
  })
}))

const AppLayoutStub = { template: '<div><slot /></div>' }
const UsageFiltersStub = defineComponent({
  setup(_, { expose }) {
    const userKeyword = ref('')
    let userSearchRevision = 0
    const setUserKeyword = (email: string) => {
      userSearchRevision += 1
      userKeyword.value = email
    }
    expose({
      getUserSearchRevision: () => userSearchRevision,
      setUserKeyword,
      simulateUserInput: setUserKeyword,
    })
    return { userKeyword }
  },
  template: '<div><span data-test="user-filter-label">{{ userKeyword }}</span><slot name="after-reset" /></div>',
})
const UsageTableStub = {
  props: ['columns', 'data'],
  emits: ['userClick', 'viewSession'],
  template: '<div data-test="usage-table"><button class="user-click" @click="$emit(\'userClick\', 2)">user</button></div>',
}
const UserTokenRankingStub = {
  emits: ['select-user'],
  template: '<div data-test="ranking"><button class="pick-user" @click="$emit(\'select-user\', 5, \'rank@test.com\')">pick</button></div>',
}
const ModelDistributionChartStub = {
  props: ['metric'],
  emits: ['update:metric'],
  template: `
    <div data-test="model-chart">
      <span class="metric">{{ metric }}</span>
      <button class="switch-metric" @click="$emit('update:metric', 'actual_cost')">switch</button>
    </div>
  `,
}
const GroupDistributionChartStub = {
  props: ['metric'],
  emits: ['update:metric'],
  template: `
    <div data-test="group-chart">
      <span class="metric">{{ metric }}</span>
      <button class="switch-metric" @click="$emit('update:metric', 'actual_cost')">switch</button>
    </div>
  `,
}

const mountRouteFilteredUsageView = () => mount(UsageView, {
  global: { stubs: {
    AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub, RunningRequestsPanel: { name: 'RunningRequestsPanel', props: ['filters'], template: '<div data-test="running-panel">{{ filters }}</div>' },
    UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
    UserBalanceHistoryModal: true, Pagination: true, Select: true,
    DateRangePicker: true, Icon: true, TokenUsageTrend: true,
    ModelDistributionChart: true, GroupDistributionChart: true,
    EndpointDistributionChart: true, UserTokenRanking: true,
  } },
})

describe('admin UsageView route filters', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    Object.keys(routeQuery).forEach((key) => delete routeQuery[key])
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_cache_creation_tokens: 0,
      total_cache_read_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
    getById.mockReset()
  })

  afterEach(() => {
    Object.keys(routeQuery).forEach((key) => delete routeQuery[key])
    vi.useRealTimers()
  })

  it('marks the fast list total as a lower bound and clears it on the last page', async () => {
    list.mockResolvedValueOnce({ items: [], total: 21, pages: 2, total_is_lower_bound: true })
      .mockResolvedValueOnce({ items: [], total: 37, pages: 2 })
    const wrapper = mountRouteFilteredUsageView()
    try {
      await flushPromises()
      const pagination = wrapper.getComponent({ name: 'Pagination' })
      expect(pagination.props('totalIsLowerBound')).toBe(true)
      expect(list).toHaveBeenCalledWith(expect.objectContaining({ exact_total: false }), expect.anything())

      pagination.vm.$emit('update:page', 2)
      await flushPromises()
      expect(pagination.props('total')).toBe(37)
      expect(pagination.props('totalIsLowerBound')).toBe(false)
    } finally { wrapper.unmount() }
  })

  it('opens direct running links without the historical queries or saved default group', async () => {
    routeQuery.tab = 'running'
    routeQuery.platform = 'openai'
    routeQuery.api_key_id = '42'
    routeQuery.q = 'fixture'
    vi.mocked(localStorage.getItem).mockImplementation(key => key === 'account-filter-values' ? '{"default_group":"99"}' : null)
    const wrapper = mountRouteFilteredUsageView()
    try {
      await flushPromises()
      expect(wrapper.find('[data-test="running-panel"]').exists()).toBe(true)
      expect(wrapper.findComponent({ name: 'RunningRequestsPanel' }).props('filters')).toEqual({ platform: 'openai', api_key_id: 42, q: 'fixture' })
      expect(list).not.toHaveBeenCalled()
      expect(getStats).not.toHaveBeenCalled()
      expect(getModelStats).not.toHaveBeenCalled()
      expect(getSnapshotV2).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      vi.mocked(localStorage.getItem).mockImplementation(() => null)
    }
  })

  it('waits for the latest details before statistics and defers hidden overview queries', async () => {
    let finish!: (response: any) => void
    list.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountRouteFilteredUsageView()
    try {
      await flushPromises()
      const vm = wrapper.vm as any
      expect(list).toHaveBeenCalledTimes(1)
      expect(getStats).not.toHaveBeenCalled()
      expect(getModelStats).not.toHaveBeenCalled()
      vm.toggleOverview()
      finish({ items: [], total: 0, pages: 0 })
      await flushPromises()
      expect(getModelStats).toHaveBeenCalledTimes(1)
      expect(getStats).not.toHaveBeenCalled()
      expect(getSnapshotV2).not.toHaveBeenCalled()
      vm.toggleOverview()
      await flushPromises()
      expect(getStats).toHaveBeenCalledTimes(1)
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
      vm.toggleOverview(); await flushPromises()
      vm.toggleOverview(); await flushPromises()
      expect(getStats).toHaveBeenCalledTimes(1)
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    } finally { wrapper.unmount() }
  })

  it('starts only the latest context statistics after replacement paging and uses the latest chart intent', async () => {
    let first!: (response:any)=>void, second!: (response:any)=>void
    list.mockImplementationOnce(()=>new Promise(resolve=>{first=resolve})).mockImplementationOnce(()=>new Promise(resolve=>{second=resolve}))
    const wrapper=mountRouteFilteredUsageView()
    try {
      await flushPromises()
      const vm=wrapper.vm as any
      vm.modelDistributionSource='upstream'
      vm.granularity='day'; vm.changeChartGranularity()
      vm.handlePageChange(2); await flushPromises()
      first({items:[],total:0,pages:1});await flushPromises()
      expect(getModelStats).not.toHaveBeenCalled()
      expect(getStats).not.toHaveBeenCalled()
      second({items:[],total:0,pages:1});await flushPromises()
      expect(getModelStats).toHaveBeenCalledTimes(1)
      expect(getModelStats).toHaveBeenLastCalledWith(expect.objectContaining({model_source:'upstream'}))
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
      expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({granularity:'day'}))
      vm.modelDistributionSource='requested'; await flushPromises()
      vm.modelDistributionSource='upstream'; await flushPromises()
      expect(getModelStats).toHaveBeenCalledTimes(2)
      expect(getStats).toHaveBeenCalledTimes(1)
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
      expect(list).toHaveBeenCalledTimes(2)
    } finally {wrapper.unmount()}
  })

  it('waits for a later detail page before starting deferred overview work and does not force a normal granularity change', async () => {
    localStorage.setItem('admin-usage-overview-expanded','false')
    const wrapper=mountRouteFilteredUsageView()
    try {
      await flushPromises()
      const vm=wrapper.vm as any
      if (vm.overviewVisible) {vm.toggleOverview();await flushPromises()}
      getStats.mockClear();getSnapshotV2.mockClear()
      let finish!: (response:any)=>void
      list.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}))
      vm.handlePageChange(2); await flushPromises()
      vm.toggleOverview(); vm.granularity='day';vm.changeChartGranularity();await flushPromises()
      expect(getSnapshotV2).not.toHaveBeenCalled()
      expect(getStats).not.toHaveBeenCalled()
      finish({items:[],total:0,pages:1});await flushPromises()
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
      vm.refreshData();await flushPromises()
      expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({nocache:1}))
      vm.granularity='hour';vm.changeChartGranularity();await flushPromises()
      expect(getSnapshotV2.mock.lastCall?.[0]).not.toHaveProperty('nocache')
      vm.toggleOverview();await flushPromises()
      vm.refreshData();await flushPromises()
      getSnapshotV2.mockClear()
      vm.granularity='day';vm.changeChartGranularity();await flushPromises()
      expect(getSnapshotV2).not.toHaveBeenCalled()
      vm.toggleOverview();await flushPromises()
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
      expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({nocache:1,granularity:'day'}))
    } finally {wrapper.unmount();localStorage.removeItem('admin-usage-overview-expanded')}
  })

  it('ranks requested models by tokens and accounts by requests without a second performance query', async () => {
    getModelStats.mockResolvedValueOnce({ models: [
      { model: 'alpha', total_tokens: 10, requests: 20 },
      { model: 'zeta', total_tokens: 100, requests: 2 },
      { model: 'beta', total_tokens: 100, requests: 10 },
    ] })
    const result = { window_start: '2026-11-27T00:00:00Z', window_end: '2026-11-27T01:00:00Z', items: [
      { id: 3, name: 'low', requests: 1 },
      { id: 2, name: 'high', requests: 50 },
      { id: 1, name: '', requests: 50, account_exists: false },
      { id: 4, name: 'none', requests: 0 },
    ] }
    getCacheHitRate.mockClear()
    getCacheHitRate.mockImplementation(async (params) => params.dimension === 'account' && !params.account_id ? result : { items: [] })
    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.modelNameOptions.map((m: any) => m.value)).toEqual(['beta','zeta','alpha'])
    expect(vm.accountCandidates.map((a: any) => a.id)).toEqual([1,2,3])
    expect(vm.accountCandidates[0]).toMatchObject({name:'#1',deleted:true})
    expect(getCacheHitRate).toHaveBeenCalledTimes(1)
    vm.filters.account_id = 2
    vm.applyFilters()
    await flushPromises()
    expect(vm.accountCandidates.map((a: any) => a.id)).toEqual([1,2,3])
    expect(getCacheHitRate).toHaveBeenCalledTimes(2)
    vm.filters.group_id = 22
    vm.applyFilters()
    await flushPromises()
    expect(vm.accountCandidates).toEqual([])
    expect(getCacheHitRate).toHaveBeenCalledTimes(3)
    wrapper.unmount()
    getCacheHitRate.mockReset().mockResolvedValue({items:[]})
  })

  it('queries the balance-history user once on the same tab and keeps the selected time', async () => {
    routeQuery.start_time = '2026-11-27T00:00:00Z'
    routeQuery.end_time = '2026-11-27T01:00:00Z'
    getById.mockResolvedValueOnce({id:7,email:'history@example.test'})
    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()
    const vm = wrapper.vm as any
    vm.filters.api_key_id = 99
    await vm.handleUserClick(7)
    expect(vm.showBalanceHistoryModal).toBe(true)
    list.mockClear(); getById.mockClear()
    vm.queryBalanceUser()
    await flushPromises()
    expect(vm.showBalanceHistoryModal).toBe(false)
    expect(vm.activeTab).toBe('usage')
    expect(vm.filters.api_key_id).toBeUndefined()
    expect(list).toHaveBeenCalledTimes(1)
    expect(list.mock.lastCall?.[0]).toMatchObject({user_id:7,start_time:new Date(routeQuery.start_time).toISOString(),end_time:new Date(routeQuery.end_time).toISOString()})
    expect(getById).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('uses the same exact three-hour window for every read path and leaves cleanup disabled', async () => {
    const range = { start_time:'2026-11-26T22:00:00.000Z', end_time:'2026-11-27T01:00:00.000Z' }
    Object.assign(routeQuery, range)
    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()
    await vi.advanceTimersByTimeAsync(150)
    const calls = [list.mock.lastCall?.[0], getStats.mock.lastCall?.[0], getModelStats.mock.lastCall?.[0], getSnapshotV2.mock.lastCall?.[0]]
    for (const call of calls) {
      expect(call).toMatchObject(range)
      expect(call.start_date).toBeUndefined()
      expect(call.end_date).toBeUndefined()
    }
    expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ granularity:'minute' })
    const vm = wrapper.vm as any
    vm.openCleanupDialog()
    expect(vm.cleanupDialogVisible).toBe(false)
    expect(getCacheHitRate.mock.lastCall?.[0]).toMatchObject({...range,include_performance:1})
    wrapper.unmount()
  })

  it('does not fall back to today for a malformed precise route', async () => {
    routeQuery.start_time = 'invalid'
    list.mockClear();getStats.mockClear();getSnapshotV2.mockClear()
    const wrapper=mountRouteFilteredUsageView(); await flushPromises();await vi.advanceTimersByTimeAsync(150)
    expect(wrapper.text()).toContain('admin.usage.recentRange.invalid')
    expect(list).not.toHaveBeenCalled();expect(getStats).not.toHaveBeenCalled();expect(getSnapshotV2).not.toHaveBeenCalled()
    const vm=wrapper.vm as any
    expect(vm.cacheHitRateTotal.loading).toBe(false)
    expect(vm.cacheHitRateAccounts.loading).toBe(false)
    expect(vm.chartsLoading).toBe(false)
    expect(vm.modelStatsLoading).toBe(false)
    expect(vm.endpointStatsLoading).toBe(false)
    vm.changeChartGranularity();await flushPromises()
    expect(vm.chartsLoading).toBe(false)
    expect(getSnapshotV2).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('does not force a group query when changing chart granularity', async () => {
    const wrapper = mountRouteFilteredUsageView(); await flushPromises()
    const select = wrapper.findComponent({name:'Select'})
    expect(select.exists()).toBe(true)
    getSnapshotV2.mockClear()
    select.vm.$emit('change','day',{value:'day'})
    await flushPromises()
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    expect(getSnapshotV2.mock.lastCall?.[0]).not.toHaveProperty('nocache')
    wrapper.unmount()
  })

  it('aligns cache-rate filters, reuses totals and groups and bypasses on refresh', async () => {
    const wrapper = mountRouteFilteredUsageView(); await flushPromises()
    const vm = wrapper.vm as any
    getCacheHitRate.mockClear()
    getStats.mockResolvedValue({ total_requests: 2, total_input_tokens: 20, total_cache_creation_tokens: 0, total_cache_read_tokens: 80 })
    getSnapshotV2.mockResolvedValue({ trend: [], groups: [{ group_id: 3, cache_hit_rate: 80 }] })
    vm.filters = { ...vm.filters, group_id: 3, account_id: 7, model: 'fixture', billing_mode: 'token', request_type: 'stream', native_compaction_v2: true, billing_type: 1, upstream_model_mismatch: true }
    vm.applyFilters(); await flushPromises()
    const scope = { group_id: 3, account_id: 7, model: 'fixture', billing_mode: 'token', native_compaction_v2: true, upstream_model_mismatch: true }
    expect(getCacheHitRate).toHaveBeenCalledTimes(1)
    expect(getCacheHitRate).toHaveBeenCalledWith(expect.objectContaining({ ...scope, dimension: 'account' }))
    expect(getStats).toHaveBeenLastCalledWith(expect.objectContaining(scope))
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ ...scope, match_usage_filters: 1 }))
    expect(vm.cacheHitRateTotal.rate).toBe(80)
    expect(vm.groupStats[0].cache_hit_rate).toBe(80)
    vm.refreshData(); await flushPromises()
    expect(getCacheHitRate).toHaveBeenLastCalledWith(expect.objectContaining({ nocache: 1 }))
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ nocache: 1 }))
    wrapper.unmount()
  })

  it('rejects stale replies, keeps account and chart failures independent, and clears unavailable trend reasons', async () => {
    let resolveOld!: (v: unknown) => void
    let resolveStats!: (v: unknown) => void
    getCacheHitRate.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    getStats.mockImplementationOnce(() => new Promise(resolve => { resolveStats = resolve }))
    const wrapper = mountRouteFilteredUsageView(); await flushPromises()
    const vm = wrapper.vm as any
    getCacheHitRate.mockResolvedValue({ items: [{ id: 7, name: 'Latest', requests: 2, cache_hit_rate: 80 }] })
    getStats.mockResolvedValue({ total_requests: 2, total_input_tokens: 20, total_cache_creation_tokens: 0, total_cache_read_tokens: 80 })
    getSnapshotV2.mockRejectedValueOnce({ message: 'fixture query unavailable' })
    vm.applyFilters(); await flushPromises()
    expect(vm.cacheHitRateTotal.rate).toBe(80)
    expect(vm.chartCacheRateError).toBe('fixture query unavailable')
    expect(wrapper.text()).toContain('Latest')
    resolveOld({ items: [{ id: 9, name: 'Stale', cache_hit_rate: 10 }] })
    resolveStats({ total_requests: 9, total_input_tokens: 90, total_cache_read_tokens: 10, total_cache_creation_tokens: 0 })
    await flushPromises()
    expect(vm.cacheHitRateTotal.rate).toBe(80)
    expect(wrapper.text()).not.toContain('Stale')
    getStats.mockRejectedValueOnce(new Error('total unavailable'))
    getSnapshotV2.mockResolvedValueOnce({ groups: [{group_id:3, cache_hit_rate:80}], trend_unavailable_reason: 'billing_mode_date_scope' })
    vm.applyFilters(); await flushPromises()
    expect(vm.cacheHitRateTotal.window).toBe('')
    expect(vm.groupStats[0].cache_hit_rate).toBe(80)
    expect(vm.groupCacheRateWindow).not.toBe('')
    expect(vm.trendUnavailableReason).toBe('billing_mode_date_scope')
    getSnapshotV2.mockResolvedValueOnce({ groups: [], trend: [] })
    vm.applyFilters(); await flushPromises()
    expect(vm.trendUnavailableReason).toBe('')
    getCacheHitRate.mockReset().mockResolvedValue({ items: [] }); wrapper.unmount()
  })

  it('keeps routed historical dates, then resets every range consumer to the new local today', async () => {
    vi.setSystemTime(new Date(2026, 9, 25, 23, 59))
    routeQuery.start_date = '2026-09-01'; routeQuery.end_date = '2026-09-07'
    const wrapper = mountRouteFilteredUsageView(); vi.advanceTimersByTime(120); await flushPromises()
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ start_date: '2026-09-01', end_date: '2026-09-07' }), expect.anything())
    expect(getSnapshotV2).toHaveBeenLastCalledWith(expect.objectContaining({ start_date: '2026-09-01', end_date: '2026-09-07' }))
    vi.setSystemTime(new Date(2026, 9, 26, 0, 1))
    ;(wrapper.vm as any).resetFilters(); await flushPromises()
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ start_date: '2026-10-26', end_date: '2026-10-26' }), expect.anything())
    for (const fn of [getStats, getModelStats, getSnapshotV2]) expect(fn).toHaveBeenLastCalledWith(expect.objectContaining({ start_date: '2026-10-26', end_date: '2026-10-26' }))
    wrapper.unmount()
  })

  it('shows the routed user while applying user_id to usage requests', async () => {
    routeQuery.user_id = '42'
    getById.mockResolvedValue({ id: 42, email: 'route-user@test.com' })

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(42, true)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 42 }), expect.anything())
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('route-user@test.com')
  })

  it('does not apply a stale routed user label after user_id changes', async () => {
    routeQuery.user_id = '42'
    let resolveLookup!: (user: { id: number; email: string }) => void
    getById.mockReturnValue(new Promise((resolve) => { resolveLookup = resolve }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.vm as any).filters.user_id = 84
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).setUserKeyword('current-user@test.com')

    resolveLookup({ id: 42, email: 'stale-user@test.com' })
    await flushPromises()

    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('current-user@test.com')
  })

  it('does not overwrite newer user input when the routed user lookup succeeds', async () => {
    routeQuery.user_id = '42'
    let resolveLookup!: (user: { id: number; email: string }) => void
    getById.mockReturnValue(new Promise((resolve) => { resolveLookup = resolve }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).simulateUserInput('new-search@test.com')

    resolveLookup({ id: 42, email: 'route-user@test.com' })
    await flushPromises()

    expect((wrapper.vm as any).filters.user_id).toBe(42)
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('new-search@test.com')
  })

  it('does not overwrite newer user input when the routed user lookup fails', async () => {
    routeQuery.user_id = '42'
    let rejectLookup!: (error: Error) => void
    getById.mockReturnValue(new Promise((_, reject) => { rejectLookup = reject }))

    const wrapper = mountRouteFilteredUsageView()
    await wrapper.vm.$nextTick()
    ;(wrapper.findComponent(UsageFiltersStub).vm as any).simulateUserInput('new-search@test.com')

    rejectLookup(new Error('lookup failed'))
    await flushPromises()

    expect((wrapper.vm as any).filters.user_id).toBe(42)
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('new-search@test.com')
  })

  it('shows the routed user ID when its label lookup fails', async () => {
    routeQuery.user_id = '42'
    getById.mockRejectedValue(new Error('lookup failed'))

    const wrapper = mountRouteFilteredUsageView()
    await flushPromises()

    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 42 }), expect.anything())
    expect(wrapper.find('[data-test="user-filter-label"]').text()).toBe('42')
  })
  it('opens only the selected session and keeps ordinary statistics idle', async () => {
    const row = { id: 4, api_key_id: 12, session_id: 'session-fixture', input_tokens: 10, cache_read_tokens: 5, cache_creation_tokens: 0, model: 'gpt-5.1', created_at: '2026-12-21T08:00:00Z' }
    list.mockResolvedValueOnce({ items: [row], total: 1, pages: 1 })
    const wrapper = mount(UsageView, {
      attachTo: document.body,
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: UsageTableStub, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true, ModelDistributionChart: true,
        GroupDistributionChart: true, EndpointDistributionChart: true, UserTokenRanking: true,
      } },
    })
    await flushPromises()
    const statsCount = getStats.mock.calls.length
    let resolveSession!: (value: { items: typeof row[]; total: number; pages: number }) => void
    list.mockImplementationOnce(() => new Promise(resolve => { resolveSession = resolve }))
    const table = wrapper.findComponent(UsageTableStub)
    table.vm.$emit('viewSession', row)
    await wrapper.vm.$nextTick()
    expect(table.props('data')).toEqual([])
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ session_id: 'session-fixture', api_key_id: 12, sort_order: 'asc' }), expect.anything())
    resolveSession({ items: [row], total: 1, pages: 1 })
    await flushPromises()
    expect(table.props('data')).toEqual([row])
    expect(getStats).toHaveBeenCalledTimes(statsCount)
    expect(wrapper.findComponent(UsageFiltersStub).exists()).toBe(true)
    expect(wrapper.findComponent(UsageFiltersStub).isVisible()).toBe(false)
    await wrapper.findAll('button').find(button => button.text() === 'admin.usage.observation.clearSession')!.trigger('click')
    await flushPromises()
    expect(list.mock.calls.at(-1)?.[0].session_id).toBeUndefined()
    expect(wrapper.findComponent(UsageFiltersStub).isVisible()).toBe(true)
    wrapper.unmount()
  })

})

describe('admin UsageView native compaction filter', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('propagates the filter to list/stats/model/snapshot requests and clears it on reset', async () => {
    const wrapper = mountRouteFilteredUsageView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    list.mockClear()
    getStats.mockClear()
    getModelStats.mockClear()
    getSnapshotV2.mockClear()

    ;(wrapper.vm as any).filters.native_compaction_v2 = true
    ;(wrapper.vm as any).applyFilters()
    await flushPromises()

    expect((wrapper.vm as any).breakdownFilters.native_compaction_v2).toBe(true)
    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: true }),
      expect.anything()
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))
    expect(getModelStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: true }))

    list.mockClear()
    getStats.mockClear()
    getModelStats.mockClear()
    getSnapshotV2.mockClear()

    ;(wrapper.vm as any).resetFilters()
    await flushPromises()

    expect((wrapper.vm as any).filters.native_compaction_v2).toBeNull()
    expect((wrapper.vm as any).breakdownFilters).not.toHaveProperty('native_compaction_v2')
    expect(list).toHaveBeenCalledWith(
      expect.objectContaining({ native_compaction_v2: null }),
      expect.anything()
    )
    expect(getStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
    expect(getModelStats).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({ native_compaction_v2: null }))
  })
})

describe('admin UsageView distribution metric toggles', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()
    getModelStats.mockReset()

    list.mockResolvedValue({
      items: [],
      total: 0,
      pages: 0,
    })
    getStats.mockResolvedValue({
      total_requests: 0,
      total_input_tokens: 0,
      total_output_tokens: 0,
      total_cache_tokens: 0,
      total_tokens: 0,
      total_cost: 0,
      total_actual_cost: 0,
      average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({
      trend: [],
      models: [],
      groups: [],
    })
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps previous model stats visible during refresh until new data arrives', async () => {
    // 首次加载返回 A
    getModelStats.mockResolvedValueOnce({ models: [{ model: 'A', total_tokens: 10 }] })

    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: ModelDistributionChartStub, GroupDistributionChart: GroupDistributionChartStub,
        EndpointDistributionChart: true, UserTokenRanking: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'A', total_tokens: 10 }])

    // 刷新:让第二次 getModelStats 处于 pending,断言旧数据 A 仍在(不被清空成 [])
    let resolveSecond: (v: any) => void = () => {}
    getModelStats.mockReturnValueOnce(new Promise((res) => { resolveSecond = res }))
    ;(wrapper.vm as any).refreshData()
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'A', total_tokens: 10 }])

    // 新数据到达后替换为 B
    resolveSecond({ models: [{ model: 'B', total_tokens: 20 }] })
    await flushPromises()
    expect((wrapper.vm as any).requestedModelStats).toEqual([{ model: 'B', total_tokens: 20 }])
  })

  it('keeps model and group metric toggles independent without refetching chart data', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: true,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: ModelDistributionChartStub,
          GroupDistributionChart: GroupDistributionChartStub,
          UserTokenRanking: true,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()

    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    const now = new Date()
    expect(getSnapshotV2).toHaveBeenCalledWith(expect.objectContaining({
      start_date: formatLocalDate(now),
      end_date: formatLocalDate(now),
      granularity: 'hour'
    }))

    const modelChart = wrapper.find('[data-test="model-chart"]')
    const groupChart = wrapper.find('[data-test="group-chart"]')

    expect(modelChart.find('.metric').text()).toBe('tokens')
    expect(groupChart.find('.metric').text()).toBe('tokens')

    await modelChart.find('.switch-metric').trigger('click')
    await flushPromises()

    expect(modelChart.find('.metric').text()).toBe('actual_cost')
    expect(groupChart.find('.metric').text()).toBe('tokens')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)

    await groupChart.find('.switch-metric').trigger('click')
    await flushPromises()

    expect(modelChart.find('.metric').text()).toBe('actual_cost')
    expect(groupChart.find('.metric').text()).toBe('actual_cost')
    expect(getSnapshotV2).toHaveBeenCalledTimes(1)
  })
})

describe('admin UsageView request ID column visibility', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.mocked(localStorage.getItem).mockReset().mockReturnValue(null)
    vi.mocked(localStorage.setItem).mockReset()
    list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockReset().mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockReset().mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('keeps request ID hidden by default and allows enabling it from column settings', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })
    await wrapper.vm.$nextTick()

    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'request_id' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const requestIdToggle = wrapper.findAll('button').find((button) => button.text() === 'Request ID')
    expect(requestIdToggle).toBeDefined()
    await requestIdToggle!.trigger('click')

    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'request_id', label: 'Request ID' })]),
    )
    expect(localStorage.setItem).toHaveBeenCalledWith(
      'usage-hidden-columns-version',
      'upstream-request-id-hidden-by-default',
    )
  })

  it('keeps upstream ID hidden by default and allows enabling it from column settings', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })
    await wrapper.vm.$nextTick()

    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'upstream_request_id' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const upstreamToggle = wrapper.findAll('button').find((button) => button.text() === 'Upstream ID')
    expect(upstreamToggle).toBeDefined()
    await upstreamToggle!.trigger('click')

    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'upstream_request_id', label: 'Upstream ID' })]),
    )
  })

  it('shows username column by default and allows hiding it from column settings', async () => {
    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })
    await wrapper.vm.$nextTick()

    const usageTable = wrapper.findComponent(UsageTableStub)
    expect(usageTable.props('columns')).toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'username', label: 'Username' })]),
    )

    await wrapper.get('button[title="admin.users.columnSettings"]').trigger('click')
    const usernameToggle = wrapper.get('[data-testid="usage-column-toggle-username"]')
    await usernameToggle.trigger('click')

    expect(usageTable.props('columns')).not.toEqual(
      expect.arrayContaining([expect.objectContaining({ key: 'username' })]),
    )
  })
})

describe('admin UsageView handleUserClick', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getById.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('opens user via include_deleted when clicking a usage row user', async () => {
    getById.mockResolvedValue({ id: 2, email: 'd@test.com', deleted_at: '2026-05-28T00:00:00Z' })

    const wrapper = mount(UsageView, {
      global: {
        stubs: {
          AppLayout: AppLayoutStub,
          UsageStatsCards: true,
          UsageFilters: UsageFiltersStub,
          UsageTable: UsageTableStub,
          UsageExportProgress: true,
          UsageCleanupDialog: true,
          UserBalanceHistoryModal: true,
          AuditLogModal: true,
          Pagination: true,
          Select: true,
          DateRangePicker: true,
          Icon: true,
          TokenUsageTrend: true,
          ModelDistributionChart: true,
          GroupDistributionChart: true,
          EndpointDistributionChart: true,
          UserTokenRanking: true,
        },
      },
    })

    vi.advanceTimersByTime(120)
    await flushPromises()

    await wrapper.find('[data-test="usage-table"] .user-click').trigger('click')
    await flushPromises()

    expect(getById).toHaveBeenCalledWith(2, true)
  })
})

describe('admin UsageView errors tab filter forwarding', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()
    listErrorRecords.mockReset()
    routerPush.mockClear()
    routerReplace.mockClear()
    vi.mocked(localStorage.getItem).mockReturnValue(null)
    Object.keys(routeQuery).forEach(key => delete routeQuery[key])

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
    listErrorRecords.mockResolvedValue({ items: [], total: 0, pages: 0 })
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.mocked(localStorage.getItem).mockReturnValue(null)
    Object.keys(routeQuery).forEach(key => delete routeQuery[key])
  })

  const mountErrorView = () => mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, AuditLogModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: true, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })

  it('shows the filtered error requests inline without navigating to Ops', async () => {
    Object.assign(routeQuery, { start_date: '2026-08-01', end_date: '2026-09-15', user_id: '42', api_key_id: '43', error_phase: 'upstream', error_category: 'quota', status_code: '0' })
    const wrapper = mountErrorView()
    vi.advanceTimersByTime(120)
    await flushPromises()

    // 模拟用户在过滤器里选择了模型/账户/分组
    const vm = wrapper.vm as any
    vm.filters.model = 'gpt-5.3-codex'
    vm.filters.account_id = 7
    vm.filters.group_id = 3
    await flushPromises()

    expect(listErrorRecords).not.toHaveBeenCalled()
    listErrorRecords.mockResolvedValueOnce({
      items: [{ id: 81, message: 'inline witness', recovery_candidate_id: 81 }], total: 1,
      recovery: { 81: { state: 'high_risk' } }, recovery_as_of: '2026-09-15T08:00:00Z',
      recovery_window_start: '2026-09-14T00:00:00Z'
    })
    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    await tabs[1].trigger('click')
    await flushPromises()

    expect(routerPush).not.toHaveBeenCalled()
    expect(routerReplace).not.toHaveBeenCalled()
    expect(listErrorRecords).toHaveBeenCalledWith(expect.objectContaining({
      scope: 'request', view: 'all', display: 'grouped', finance: 'include',
      model: 'gpt-5.3-codex', account_id: 7, group_id: 3,
      user_id: 42, api_key_id: 43, phase: 'upstream', category: 'quota', status_codes: '0',
      start_time: new Date('2026-08-01T00:00:00').toISOString(),
      end_time: new Date('2026-09-16T00:00:00').toISOString(),
    }), expect.objectContaining({ signal: expect.any(AbortSignal) }))
    expect(wrapper.findComponent({ name: 'OpsErrorLogTable' }).props('rows')).toEqual([
      expect.objectContaining({ id: 81, message: 'inline witness' }),
    ])
    const table = wrapper.findComponent({ name: 'OpsErrorLogTable' })
    expect(table.props('recordMeta')[81].recovery.state).toBe('high_risk')
    expect(wrapper.text()).toContain('admin.ops.records.recovery.observation')
    expect(listErrorRecords).toHaveBeenCalledTimes(1)
    table.vm.$emit('openErrorDetail', 81)
    await flushPromises()
    const detail = wrapper.findComponent({ name: 'OpsErrorDetailModal' })
    expect(detail.props()).toMatchObject({ show: true, errorId: 81, errorType: 'request', record: { recovery: { state: 'high_risk' } } })
    expect(listErrorRecords).toHaveBeenCalledTimes(1)
    detail.vm.$emit('update:show', false)
    await flushPromises()
    expect(detail.props('show')).toBe(false)
    expect(table.props('rows')).toHaveLength(1)
    wrapper.unmount()
  })

  it.each([
    [{ code: 'OPS_DISABLED' }, 'admin.ops.records.disabled'],
    [{ reason: 'OPS_ERROR_RECORDS_QUERY_TIMEOUT' }, 'usage.errors.queryTimeout'],
    [{}, 'usage.errors.retryLoad'],
  ])('shows a safe failure and can retry the same list', async (error, message) => {
    listErrorRecords.mockRejectedValueOnce({ ...error, message: 'internal diagnostic witness' })
    const wrapper = mountErrorView()
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    await flushPromises()
    const alert = wrapper.get('[role="alert"]')
    expect(alert.text()).toContain(message)
    expect(wrapper.text()).not.toContain('internal diagnostic witness')
    expect(wrapper.findComponent({ name: 'OpsErrorLogTable' }).exists()).toBe(false)
    await alert.get('button').trigger('click')
    await flushPromises()
    expect(listErrorRecords).toHaveBeenCalledTimes(2)
    expect(wrapper.findComponent({ name: 'OpsErrorLogTable' }).props('rows')).toEqual([])
    wrapper.unmount()
  })

  it('ends at independent next midnight when local midnight is skipped', async () => {
    vi.stubEnv('TZ', 'America/Santiago')
    Object.assign(routeQuery, { start_date: '2026-09-06', end_date: '2026-09-06' })
    const wrapper = mountErrorView()
    try {
      await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
      await flushPromises()
      expect(listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({
        start_time: '2026-09-06T04:00:00.000Z',
        end_time: '2026-09-07T03:00:00.000Z',
      }), expect.anything())
    } finally {
      wrapper.unmount()
      vi.unstubAllEnvs()
    }
  })

  it('rejects a normalized calendar date without requesting errors', async () => {
    Object.assign(routeQuery, { start_date: '2026-02-30', end_date: '2026-03-15' })
    const wrapper = mountErrorView()
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('admin.ops.records.invalid')
    expect(listErrorRecords).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('preserves the error paging and sorting contract and recovers corrupt column preferences', async () => {
    vi.mocked(localStorage.getItem).mockImplementation(key => key === 'usage-error-hidden-columns' ? '{"bad":true}' : null)
    const existingConfig = window.__APP_CONFIG__
    window.__APP_CONFIG__ = { ...existingConfig, table_page_size_options: [10, 50, 1000] } as typeof existingConfig
    const wrapper = mountErrorView()
    window.__APP_CONFIG__ = existingConfig
    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    await tabs[1].trigger('click')
    await flushPromises()
    const table = wrapper.findComponent({ name: 'OpsErrorLogTable' })
    expect(table.props('pageSizeOptions')).toEqual([10, 20, 50])
    expect(table.props('visibleColumnKeys')).not.toContain('user_agent')
    table.vm.$emit('update:pageSize', 50)
    table.vm.$emit('update:page', 2)
    await flushPromises()
    expect(listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2, page_size: 50 }), expect.anything())
    table.vm.$emit('sort', 'model', 'asc')
    await flushPromises()
    expect(table.props()).toMatchObject({ page: 1, sortBy: 'model', sortOrder: 'asc' })
    expect(listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, sort_by: 'model', sort_order: 'asc' }), expect.anything())
    table.vm.$emit('update:page', 2)
    wrapper.findComponent(UsageFiltersStub).vm.$emit('change')
    await flushPromises()
    expect(listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, sort_by: 'model' }), expect.anything())
    await wrapper.get('[data-testid="usage-column-settings"]').trigger('click')
    await wrapper.get('[data-testid="usage-column-toggle-model"]').trigger('click')
    await flushPromises()
    expect(table.props('visibleColumnKeys')).not.toContain('model')
    expect(listErrorRecords).toHaveBeenLastCalledWith(
      expect.objectContaining({ page: 1, sort_by: 'created_at', sort_order: 'desc' }), expect.anything()
    )
    wrapper.unmount()
  })

  it('keeps the newest rows and totals when the older response arrives last', async () => {
    let resolveFirst!: (value: unknown) => void
    listErrorRecords.mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }))
    const wrapper = mountErrorView()
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    listErrorRecords.mockResolvedValueOnce({ items: [{ id: 22, message: 'latest' }], total: 22, total_records: 24 })
    const vm = wrapper.vm as any
    vm.filters.user_id = 2
    wrapper.findComponent(UsageFiltersStub).vm.$emit('change')
    await flushPromises()
    expect(listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ user_id: 2 }), expect.anything())
    resolveFirst({ items: [{ id: 11 }], total: 11 })
    await flushPromises()
    expect(vm.errorRows).toEqual([expect.objectContaining({ id: 22 })])
    expect(vm.errorTotal).toBe(22)
    expect(vm.errorTotalRecords).toBe(24)
    wrapper.unmount()
  })

  it('ignores a late failure while the next error page is loading and after unmount', async () => {
    let rejectFirst!: (err: Error) => void
    let rejectNext!: (err: Error) => void
    listErrorRecords.mockImplementationOnce(() => new Promise((_, reject) => { rejectFirst = reject }))
    listErrorRecords.mockImplementationOnce(() => new Promise((_, reject) => { rejectNext = reject }))
    const wrapper = mountErrorView()
    await wrapper.findAll('[data-testid="usage-detail-tab"]')[1].trigger('click')
    const vm = wrapper.vm as any
    wrapper.findComponent({ name: 'OpsErrorLogTable' }).vm.$emit('update:page', 2)
    await flushPromises()
    expect(listErrorRecords).toHaveBeenCalledTimes(2)
    rejectFirst(new Error('first page'))
    await flushPromises()
    expect(vm.errorListError).toBe('')
    expect(vm.errorLoading).toBe(true)
    const signal = listErrorRecords.mock.calls[1][1].signal
    wrapper.unmount()
    expect(signal.aborted).toBe(true)
    rejectNext(new Error('detached view'))
    await flushPromises()
    expect(vm.errorListError).toBe('')
  })

  it('discards hidden error rows and totals when the usage filters change', async () => {
    listErrorRecords.mockResolvedValueOnce({ items: [{ id: 11, message: 'old row' }], total: 11 })
    const wrapper = mountErrorView()
    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    await tabs[1].trigger('click')
    await flushPromises()
    const vm = wrapper.vm as any
    expect(vm.errorTotal).toBe(11)
    await tabs[0].trigger('click')
    vm.filters.user_id = 2
    wrapper.findComponent(UsageFiltersStub).vm.$emit('change')
    await flushPromises()
    expect(vm.errorRows).toEqual([])
    expect(vm.errorTotal).toBe(0)
    expect(vm.errorTotalRecords).toBe(0)
    expect(listErrorRecords).toHaveBeenCalledTimes(1)
    await tabs[1].trigger('click')
    await flushPromises()
    expect(listErrorRecords).toHaveBeenCalledTimes(2)
    expect(listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ user_id: 2 }), expect.anything())
    expect(vm.errorLoading).toBe(false)
    wrapper.unmount()
  })

  it('retains historical error columns and ignores a late request after a tab switch', async () => {
    vi.mocked(localStorage.getItem).mockImplementation(key => key === 'usage-error-hidden-columns' ? '["model","user"]' : null)
    let resolveFirst!: (value: unknown) => void
    listErrorRecords.mockImplementationOnce(() => new Promise(resolve => { resolveFirst = resolve }))
    const wrapper = mountErrorView()
    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    await tabs[1].trigger('click')
    const firstSignal = listErrorRecords.mock.calls[0][1].signal
    const table = () => wrapper.findComponent({ name: 'OpsErrorLogTable' })
    expect(table().props('visibleColumnKeys')).not.toContain('model')
    expect(table().props('visibleColumnKeys')).not.toContain('user')
    expect(table().props('visibleColumnKeys')).toContain('message')
    await tabs[0].trigger('click')
    expect(firstSignal.aborted).toBe(true)
    await tabs[1].trigger('click')
    await flushPromises()
    resolveFirst({ items: [{ id: 91 }], total: 1 })
    await flushPromises()
    expect(table().props('rows')).toEqual([])
    wrapper.unmount()
    vi.mocked(localStorage.getItem).mockReturnValue(null)
  })
})

describe('admin UsageView ranking tab', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    list.mockReset()
    getStats.mockReset()
    getSnapshotV2.mockReset()
    getModelStats.mockReset()

    list.mockResolvedValue({ items: [], total: 0, pages: 0 })
    getStats.mockResolvedValue({
      total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
      total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
    })
    getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [] })
    getModelStats.mockResolvedValue({ models: [] })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('mounts ranking lazily and drill-down sets user filter then jumps back to usage tab', async () => {
    const wrapper = mount(UsageView, {
      global: { stubs: {
        AppLayout: AppLayoutStub, UsageStatsCards: true, UsageFilters: UsageFiltersStub,
        UsageTable: true, UsageExportProgress: true, UsageCleanupDialog: true,
        UserBalanceHistoryModal: true, Pagination: true, Select: true,
        DateRangePicker: true, Icon: true, TokenUsageTrend: true,
        ModelDistributionChart: true, GroupDistributionChart: true, EndpointDistributionChart: true,
        UserTokenRanking: UserTokenRankingStub, OpsErrorLogTable: true, OpsErrorDetailModal: true,
      } },
    })
    vi.advanceTimersByTime(120)
    await flushPromises()

    // 懒挂载:切到排行 tab 前不渲染
    expect(wrapper.find('[data-test="ranking"]').exists()).toBe(false)

    const tabs = wrapper.findAll('[data-testid="usage-detail-tab"]')
    expect(tabs).toHaveLength(4)
    await tabs[2].trigger('click')
    await flushPromises()
    expect(wrapper.find('[data-test="ranking"]').exists()).toBe(true)

    // 下钻:设置 user_id、切回用量明细 tab 并按新筛选重新拉取列表
    list.mockClear()
    await wrapper.find('[data-test="ranking"] .pick-user').trigger('click')
    await flushPromises()

    expect((wrapper.vm as any).activeTab).toBe('usage')
    expect((wrapper.vm as any).filters.user_id).toBe(5)
    expect(list).toHaveBeenCalledWith(expect.objectContaining({ user_id: 5 }), expect.anything())
  })
})

describe('admin UsageView Excel export', () => {
	beforeEach(() => {
		vi.useFakeTimers()
		list.mockReset().mockResolvedValue({ items: [], total: 0, pages: 0 })
		exportList.mockReset().mockResolvedValue({
			items: [{
				id: 1,
				created_at: '2026-08-04T00:00:00Z',
				user: { id: 7, email: 'alice@test.com', username: 'Alice' },
				model: 'gpt-5.6-sol',
				upstream_model: 'gpt-5.5',
				upstream_response_model: 'gpt-5.4',
				upstream_model_mismatch: true,
				request_type: 'sync',
				input_tokens: 1,
				output_tokens: 1,
				cache_read_tokens: 0,
				cache_creation_tokens: 0,
				duration_ms: 10,
			}],
			total: 1,
			pages: 1,
		})
		getStats.mockReset().mockResolvedValue({
			total_requests: 0, total_input_tokens: 0, total_output_tokens: 0,
			total_cache_tokens: 0, total_tokens: 0, total_cost: 0, total_actual_cost: 0, average_duration_ms: 0,
		})
		getSnapshotV2.mockReset().mockResolvedValue({ trend: [], models: [], groups: [] })
		getModelStats.mockReset().mockResolvedValue({ models: [] })
		aoaToSheet.mockClear()
		sheetAddAoa.mockClear()
		saveAs.mockClear()
		xlsxWrite.mockClear()
	})

	afterEach(() => {
		vi.useRealTimers()
	})

	it('exports requested, sent, response, and mismatch as separate admin columns', async () => {
		const wrapper = mountRouteFilteredUsageView()
		vi.advanceTimersByTime(120)
		await flushPromises()
		;(wrapper.vm as any).filters.native_compaction_v2 = true

		await (wrapper.vm as any).exportToExcel()
		await flushPromises()

		expect(exportList).toHaveBeenCalledWith(
			expect.objectContaining({ native_compaction_v2: true }),
			expect.anything()
		)

		const headers = aoaToSheet.mock.calls[0][0][0]
		expect(headers.slice(1, 3)).toEqual(['User', 'Username'])
		expect(headers.slice(5, 9)).toEqual([
			'Requested model',
			'Sent upstream model',
			'Upstream response model',
			'Upstream model mismatch',
		])
		const row = sheetAddAoa.mock.calls[0][1][0]
		expect(row.slice(1, 3)).toEqual(['alice@test.com', 'Alice'])
		expect(row.slice(5, 9)).toEqual(['gpt-5.6-sol', 'gpt-5.5', 'gpt-5.4', 'Yes'])
		expect(saveAs).toHaveBeenCalledTimes(1)
	})

	it('exports numeric cost components for image and text-only requests', async () => {
		exportList.mockResolvedValueOnce({
			items: [
				{ input_cost: 0.001, image_input_cost: 0.020, image_output_cost: 0.120, total_cost: 0.141 },
				{ output_cost: 0.003, cache_read_cost: 0.002, cache_creation_cost: 0.004, total_cost: 0.009 },
			],
			total: 2,
		})
		const wrapper = mountRouteFilteredUsageView()
		await (wrapper.vm as any).exportToExcel()

		const headers = aoaToSheet.mock.calls[0][0][0]
		const rows = sheetAddAoa.mock.calls[0][1]
		const costColumns = [
			'admin.usage.inputCost', 'admin.usage.outputCost', 'usage.imageInputCost',
			'usage.imageOutputCost', 'admin.usage.cacheReadCost', 'admin.usage.cacheCreationCost',
		].map(header => headers.indexOf(header))
		expect(rows.map(row => costColumns.map(column => row[column]))).toEqual([
			[0.001, 0, 0.020, 0.120, 0, 0],
			[0, 0.003, 0, 0, 0.002, 0.004],
		])
	})

	it('writes compressed xlsx output with buffer mode to avoid binary-string array conversion', async () => {
		const wrapper = mountRouteFilteredUsageView()
		await (wrapper.vm as any).exportToExcel()
		await flushPromises()

		expect(xlsxWrite).toHaveBeenCalledWith(expect.anything(), {
			bookType: 'xlsx',
			type: 'buffer',
			compression: true,
		})
		expect(saveAs).toHaveBeenCalledTimes(1)
		const [blob, filename] = saveAs.mock.calls[0]
		expect(blob).toBeInstanceOf(Blob)
		expect((blob as Blob).type).toBe(
			'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
		)
		expect(filename).toMatch(/^usage_.*_to_.*\.xlsx$/)
	})

	it('produces a readable ZIP-compressed xlsx payload with SheetJS buffer output', async () => {
		const actualXLSX = await vi.importActual<typeof import('xlsx')>('xlsx')
		const ws = actualXLSX.utils.aoa_to_sheet([
			['Time', 'Model'],
			['2026-12-24T00:00:00Z', 'gpt-5.6-sol'],
		])
		const wb = actualXLSX.utils.book_new()
		actualXLSX.utils.book_append_sheet(wb, ws, 'Usage')

		const output = actualXLSX.write(wb, {
			bookType: 'xlsx',
			type: 'buffer',
			compression: true,
		})

		expect(ArrayBuffer.isView(output)).toBe(true)
		expect(Array.from(output.slice(0, 4))).toEqual([0x50, 0x4b, 0x03, 0x04])
		expect(Array.from(output.slice(8, 10))).toEqual([0x08, 0x00])
		const parsed = actualXLSX.read(output, { type: 'array' })
		expect(actualXLSX.utils.sheet_to_json(parsed.Sheets.Usage, { header: 1 })).toEqual([
			['Time', 'Model'],
			['2026-12-24T00:00:00Z', 'gpt-5.6-sol'],
		])
	})
})
