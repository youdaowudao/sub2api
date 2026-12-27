import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DOMWrapper, flushPromises, mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'
import { createMemoryHistory, createRouter, type Router } from 'vue-router'

import AccountsView from '../AccountsView.vue'
import { adminAPI } from '@/api/admin'
import AccountActionMenu from '@/components/admin/account/AccountActionMenu.vue'
import AccountScheduleTimer from '@/components/account/AccountScheduleTimer.vue'
import RunningRequestsDialog from '@/components/admin/usage/RunningRequestsDialog.vue'
import QuotaBadge from '@/components/account/QuotaBadge.vue'
import * as accountApi from '@/api/admin/accounts'

const {
  listAccounts,
  listWithEtag,
  getById,
  getAvailableModels,
  getBatchTodayStats,
  getBatchUsage,
  getUpstreamBillingProbeSettings,
  getAllProxies,
  getAllGroups,
  getVideoQuoteGroups,
  simpleMode,
  refreshCredentials,
  startScheduleTimer,
  setSchedulable,
  showSuccess,
  previewUpstreamGroup,
  updateAccount,
  showError,
  showWarning
} = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listWithEtag: vi.fn(),
  getById: vi.fn(),
  getAvailableModels: vi.fn(),
  getBatchTodayStats: vi.fn(),
  getBatchUsage: vi.fn(),
  getUpstreamBillingProbeSettings: vi.fn(),
  getAllProxies: vi.fn(),
  getAllGroups: vi.fn(),
  getVideoQuoteGroups: vi.fn(),
  simpleMode: { value: false },
  refreshCredentials: vi.fn(),
  startScheduleTimer: vi.fn(),
  setSchedulable: vi.fn(),
  showSuccess: vi.fn(),
  previewUpstreamGroup: vi.fn(),
  updateAccount: vi.fn(),
  showError: vi.fn(),
  showWarning: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: { getCacheHitRate: vi.fn().mockResolvedValue({ items: [] }) },
    accounts: {
      list: listAccounts,
      getById,
      getAvailableModels,
      listWithEtag,
      getBatchTodayStats,
      getBatchUsage,
      getUpstreamBillingProbeSettings,
      delete: vi.fn(),
      batchClearError: vi.fn(),
      batchRefresh: vi.fn(),
      toggleSchedulable: vi.fn(),
      refreshCredentials,
      startScheduleTimer,
      setSchedulable,
      previewUpstreamGroup,
      update: updateAccount
    },
    proxies: { getAllWithCount: getAllProxies },
    groups: { getAllOptions: getAllGroups, getAll: getVideoQuoteGroups }
  }
}))

vi.mock('@/api/admin/accounts', async original => ({ ...await original<typeof import('@/api/admin/accounts')>(), update: updateAccount }))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showError, showWarning, showSuccess, showInfo: vi.fn() })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ token: 'test-token', get isSimpleMode() { return simpleMode.value } })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({
    t: (key: string, params?: { count?: number | string }) =>
      key === 'admin.accounts.runningNow' ? `${key} ${params?.count}` : key,
  }) }
})

const DataTableStub = defineComponent({
  props: { data: { type: Array, default: () => [] }, columns: { type: Array, default: () => [] }, loading: Boolean },
  setup: () => ({ visible: ref(true) }),
  template: `
    <div>
      <div v-if="columns.some(col => col.key === 'capacity')" data-test="capacity-sort-header"><slot name="header-capacity" :column="columns.find(col => col.key === 'capacity')" /></div>
      <button data-test="virtual-window" @click="visible = !visible">toggle visible rows</button>
      <template v-if="!loading && visible"><div v-for="row in data" :key="row.id" :data-account-name="row.name">
        <slot name="cell-schedulable" :row="row" />
        <slot name="cell-name" :row="row" :value="row.name" />
        <slot name="cell-status" :row="row" />
        <slot name="cell-groups" :row="row" />
        <slot name="cell-usage" :row="row" />
        <slot name="cell-capacity" :row="row" />
        <slot name="cell-priority" :row="row" />
        <slot name="cell-actions" :row="row" />
      </div></template>
    </div>
  `
})

const AccountGroupsCellStub = defineComponent({
  props: { groups: { type: Array, default: () => [] } },
  template: '<span data-test="account-groups">{{ groups.map(group => group.name).join(",") }}</span>'
})

const EditAccountModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null }, proxies: Array, groups: Array, apiKeySuffix: String },
  template: '<div data-test="edit-account">{{ show ? account?.name : "" }}</div>'
})

const AccountTestModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null } },
  template: '<div data-test="test-account">{{ show ? account?.name : "" }}</div>'
})

const AccountStatsModalStub = defineComponent({
  props: { show: Boolean, account: { type: Object, default: null } },
  template: '<div data-test="stats-account">{{ show ? account?.name : "" }}</div>'
})

function mountView(stubActionMenu = true, realUsageCell = false, router?: Router, realCapacityCell = false) {
  return mount(AccountsView, {
    attachTo: document.body,
    global: {
      plugins: router ? [router] : [],
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
        DataTable: DataTableStub,
        AccountTableActions: { template: `<div><button data-test="open-create" @click="$emit('create')">create</button><slot name="after" /></div>` },
        AccountTableFilters: { template: '<div><slot name="group-status" /></div>' },
        AccountBulkActionsBar: true,
        Pagination: true,
        ConfirmDialog: true,
        AccountActionMenu: stubActionMenu,
        ImportDataModal: true,
        ReAuthAccountModal: true,
        AccountTestModal: AccountTestModalStub,
        AccountStatsModal: AccountStatsModalStub,
        ScheduledTestsPanel: true,
        SyncFromCrsModal: true,
        TempUnschedStatusModal: true,
        ErrorPassthroughRulesModal: true,
        TLSFingerprintProfilesModal: true,
        CreateAccountModal: true,
        EditAccountModal: EditAccountModalStub,
        BulkEditAccountModal: true,
        PlatformTypeBadge: true,
        AccountCapacityCell: !realCapacityCell,
        RunningRequestsDialog: realCapacityCell,
        AccountStatusIndicator: !realUsageCell,
        AccountTodayStatsCell: true,
        AccountGroupsCell: AccountGroupsCellStub,
        AccountUsageCell: !realUsageCell,
        UpstreamBillingRateCell: true,
        HelpTooltip: true,
        Icon: true,
        Teleport: stubActionMenu
      }
    }
  })
}

const listRow = {
  id: 42,
  name: 'compact row',
  platform: 'openai',
  type: 'oauth',
  status: 'active',
  schedulable: true,
  concurrency: 2,
  priority: 1,
  group_ids: [7],
  extra: {},
  credentials: {}
}

const fullAccount = {
  ...listRow,
  groups: [{ id: 7, name: 'codex', platform: 'openai' }],
  account_groups: [{ account_id: 42, group_id: 7 }],
  credentials: { api_key: 'redacted' },
  extra: { detail_only: true }
}

async function chooseScheduleTimer(wrapper: ReturnType<typeof mountView>, hours: number) {
  await wrapper.getComponent(AccountScheduleTimer).get('button').trigger('click')
  const options = document.querySelectorAll<HTMLElement>('[role="option"]')
  options[[1, 2, 3, 6, 12, 24].indexOf(hours)]!.click()
  await flushPromises()
}

describe('admin AccountsView lite account list', () => {
  beforeEach(() => {
    localStorage.clear()
    listAccounts.mockReset().mockResolvedValue({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })
    listWithEtag.mockReset().mockResolvedValue({ notModified: true, etag: 'compact-etag', data: null })
    getById.mockReset().mockResolvedValue(fullAccount)
    getAvailableModels.mockReset().mockResolvedValue([])
    getBatchTodayStats.mockReset().mockResolvedValue({ stats: {} })
    getBatchUsage.mockReset().mockResolvedValue({ usage: { '42': { five_hour: { utilization: 21 }, seven_day: { utilization: 31 } } }, errors: {} })
    getUpstreamBillingProbeSettings.mockReset().mockResolvedValue({ enabled: true })
    getAllProxies.mockReset().mockResolvedValue([])
    getAllGroups.mockReset().mockResolvedValue([{ id: 7, name: 'codex', platform: 'openai' }])
    getVideoQuoteGroups.mockReset().mockResolvedValue([])
    simpleMode.value = false
    refreshCredentials.mockReset()
    startScheduleTimer.mockReset()
    setSchedulable.mockReset()
    updateAccount.mockReset()
    showSuccess.mockReset()
    showError.mockReset()
    showWarning.mockReset()
  })

  it('shows a New API label only for the recognized API Key upstream', async () => {
    listAccounts.mockResolvedValueOnce({ items: [
      { ...listRow, type: 'apikey', credentials: { base_url: 'https://newapi.example' }, extra: { upstream_newapi_detected: 'https://newapi.example' } },
      { ...listRow, id: 43, name: 'manual-other', type: 'apikey', extra: { upstream_newapi_group: 'test', upstream_newapi_manual: false } },
    ], total: 2, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView()
    try {
      await flushPromises()
      expect(wrapper.findAll('[title="admin.accounts.newAPIUpstream.listHint"]')).toHaveLength(1)
      expect(wrapper.get('[title="admin.accounts.newAPIUpstream.listHint"]').text()).toBe('New API')
      const primary = wrapper.get('[data-testid="account-name-primary"]')
      expect(primary.find('[title="admin.accounts.newAPIUpstream.listHint"]').exists()).toBe(false)
      expect(primary.element.nextElementSibling?.textContent).toContain('New API')
    } finally {
      wrapper.unmount()
    }
  })

  afterEach(() => {
    vi.useRealTimers()
    vi.restoreAllMocks()
  })

  it.each([
    {},
    { rate_limit_reset_at: '2099-01-01T00:00:00Z' },
    { overload_until: '2099-01-01T00:00:00Z' },
    { temp_unschedulable_until: '2099-01-01T00:00:00Z' }
  ])('shows the error and disables scheduling immediately on count query revocation %j', async (previousState) => {
    vi.useFakeTimers()
    listAccounts.mockResolvedValue({ items: [{ ...listRow, ...previousState }], total: 1, page: 1, page_size: 20, pages: 1 })
    const message = 'Token revoked (401)'
    const refresh = vi.spyOn(accountApi, 'refreshOpenAIQuota').mockRejectedValue({
      status: 401, reason: 'OPENAI_QUOTA_UPSTREAM_ERROR', message, metadata: { account_error_id: '42' }
    })
    const wrapper = mountView(true, true)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(wrapper.find('button[title="admin.accounts.schedulableEnabled"]').exists()).toBe(true)
    await wrapper.get('button[title="admin.accounts.openaiQuotaReset.countTooltipLoad"]').trigger('click')
    await flushPromises()

    expect(refresh).toHaveBeenCalledTimes(1)
    expect(refresh).toHaveBeenCalledWith(42)
    expect(wrapper.findComponent({ name: 'AccountUsageCell' }).props('account')).toMatchObject({
      id: 42, status: 'error', schedulable: false, error_message: message
    })
    expect(wrapper.text()).toContain('admin.accounts.needsReauth')
    expect(wrapper.getComponent({ name: 'AccountStatusIndicator' }).text()).toContain('admin.accounts.status.error')
    expect(wrapper.find('button[title="admin.accounts.schedulableDisabled"]').exists()).toBe(true)
    expect(listAccounts).toHaveBeenCalledTimes(1)
    expect(getById).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  function projectedPage() {
    const item = { kind: 'model_transient', state: 'active', model: 'mapped', until: '2026-12-12T14:05:45Z' }
    // The earlier deadline belongs to a truncated item.
    const summary = { whitelist_count: 0, active_count: 11, observe_count: 0, total_count: 11,
      items: Array.from({ length: 10 }, (_, i) => ({ ...item, model: 'm' + i })), next_change_at: '2026-12-12T14:05:10Z' }
    const coverage = [
      { kind: 'whitelist_pause', platform: '*', account_type: 'apikey', requires_proxy: false, mode: 'saved' },
      { kind: 'model_transient', platform: 'openai', account_type: 'apikey', requires_proxy: false, mode: 'active' },
      { kind: 'proxy_stream', platform: 'openai', account_type: 'apikey', requires_proxy: true, mode: 'active' }
    ]
    return {
      items: [42, 43].map(id => ({ ...listRow, id, type: 'apikey', proxy_id: 6 })),
      total: 2, page: 1, page_size: 20, pages: 1,
      avoidance_snapshot: { available: true, scope: 'instance', collected_at: '2026-12-12T14:05:05Z',
        coverage, by_account: { 42: summary, 43: { ...summary, next_change_at: item.until } } }
    }
  }

  it('drops old proxy details on edit while keeping the pending marker and menu available', async () => {
    const page = projectedPage()
    const row = page.items[0]
    listAccounts.mockResolvedValue({ ...page, avoidance_snapshot: { ...page.avoidance_snapshot, by_account: {
      [row.id]: { whitelist_count: 0, active_count: 1, observe_count: 0, total_count: 1, next_change_at: '2026-12-12T14:15:00Z',
        items: [{ kind: 'proxy_stream', state: 'active', proxy_id: 6, until: '2026-12-12T14:15:00Z' }] }
    } } })
    const w = mountView()
    try {
      await flushPromises()
      const vm = w.vm as any
      expect(vm.avoidance.forRow(row).summary.items[0]?.proxy_id).toBe(6)
      const edited = { ...row, proxy_id: 8 }
      vm.patchAccountInList(edited)
      expect(vm.avoidance.forRow(edited)).toMatchObject({ status: 'edited', accessible: true, summary: undefined })
    } finally { w.unmount() }
  })

  it.each(['full','incremental'])('disables the sorted statistics link on same-key %s failure', async mode => {
    localStorage.setItem('account-hidden-columns', '[]')
    listAccounts.mockImplementation(async (_page, _size, params) => ({
      items: [{ ...listRow, window_stats: { upstream_errors: 2 } }], total: 1, pages: 1,
      stats_window: { start_date: params.start_date, end_date: params.end_date,
        window_start: '2026-12-12T00:00:00Z', window_end: '2026-12-12T12:00:00Z', group_id: 0 }
    }))
    const w = mountView()
    try {
      await flushPromises()
      const vm = w.vm as any
      expect(vm.errorWindow?.group_id).toBe(0)
      const failure = new Error('unavailable')
      if (mode === 'full') {
        listAccounts.mockRejectedValueOnce(failure)
        await vm.load()
      } else {
        listWithEtag.mockRejectedValueOnce(failure)
        await vm.refreshAccountsIncrementally()
      }
      expect(vm.metricListError).toBeTruthy()
      expect(vm.errorWindow).toBeUndefined()
      await vm.load()
      expect(vm.errorWindow?.group_id).toBe(0)
    } finally { w.unmount() }
  })

  it('expires even a truncated deadline across 304 and tab sleep without traffic', async () => {
    vi.useFakeTimers()
    const page = projectedPage()
    listAccounts.mockResolvedValue(page)
    const w = mountView()
    try {
      await flushPromises()
      const vm = w.vm as any
      const status = () => page.items.map(row => vm.avoidance.forRow(row).status)
      expect(status()).toEqual(['ready', 'ready'])
      await vi.advanceTimersByTimeAsync(4000)
      await vm.refreshAccountsIncrementally()
      expect(listWithEtag.mock.calls[0][2].include_avoidance).toBe('1')
      expect(vm.avoidanceConfirmed).toBeTruthy()
      await vi.advanceTimersByTimeAsync(1000)
      expect(status()).toEqual(['expired', 'ready'])
      vi.setSystemTime(Date.now() + 1800000)
      document.dispatchEvent(new Event('visibilitychange'))
      expect(status()).toEqual(['expired', 'expired'])
      expect(listAccounts).toHaveBeenCalledTimes(1)
      expect(listWithEtag).toHaveBeenCalledTimes(1)
      listWithEtag.mockResolvedValueOnce({ notModified: false, data: { ...page, avoidance_snapshot: { ...page.avoidance_snapshot, by_account: {} } } })
      await vm.refreshAccountsIncrementally()
      expect(status()).toEqual(['ready', 'ready'])
      expect(vm.avoidance.forRow(page.items[0]).summary).toBeUndefined()
    } finally { w.unmount() }
  })

  it.each(['full', 'full-error', 'incremental', 'incremental-error', '304'])('rejects late %s after one account changes route', async mode => {
    const page = projectedPage()
    listAccounts.mockResolvedValue(page)
    const w = mountView()
    try {
      await flushPromises()
      const vm = w.vm as any
      const a = page.items[0], b = page.items[1]
      const state = (id: number) => vm.avoidance.forRow(vm.accounts.find((r: { id: number }) => r.id === id)).status
      vm.patchAccountInList({ ...a, name: 'renamed', credentials: { model_mapping: {} }, priority: 2, temp_unschedulable_until: null })
      expect(state(a.id)).toBe('ready')
      let resolve!: (v: unknown) => void
      let reject!: (e: Error) => void
      const response = new Promise((res, rej) => { resolve = res; reject = rej })
      const full = mode.startsWith('full')
      ;(full ? listAccounts : listWithEtag).mockReturnValueOnce(response)
      const pending = full ? vm.load() : vm.refreshAccountsIncrementally()
      await flushPromises()
      vm.patchAccountInList({ ...a, proxy_id: 8 })
      expect(state(a.id)).toBe('edited')
      expect(state(b.id)).toBe('ready')
      if (mode.endsWith('error')) reject(new Error('late request'))
      else resolve(full ? page : { notModified: mode === '304', etag: 'old', data: page })
      await pending
      await flushPromises()
      expect(vm.avoidance.forRow({ ...a, proxy_id: 8 }).status).toBe('edited')
      expect(vm.avoidance.forRow(b).status).toBe('ready')
      expect(vm.avoidanceConfirmed).toBeUndefined()
      expect(vm.autoRefreshETag).toBeNull()
      listWithEtag.mockResolvedValueOnce({ notModified: false, etag: 'fresh', data: { ...page, items: [{ ...a, proxy_id: 8 }, b] } })
      await vm.refreshAccountsIncrementally()
      expect(vm.avoidance.forRow({ ...a, proxy_id: 8 }).status).toBe('ready')
      listWithEtag.mockResolvedValueOnce({ notModified: false, data: { ...page, avoidance_snapshot: { available: false, reason: 'not_authorized' } } })
      await vm.refreshAccountsIncrementally()
      expect(vm.avoidance.forRow(b)).toMatchObject({ status: 'denied', accessible: false })
      expect(vm.avoidance.forRow(b).summary).toBeUndefined()
    } finally { w.unmount() }
  })

  it('opens unscoped real request details from the original slot badge without a duplicate count', async () => {
    const running = (count: number) => ({ count, models: count ? [{ model: 'public-model', count }] : [], other_model_count: 0, oldest_started_at: count ? new Date(Date.now() - 5000).toISOString() : null })
    listAccounts.mockResolvedValue({
      items: [
        { ...listRow, name: 'active', type: 'apikey', concurrency: 50, current_concurrency: 1, running_summary: running(2), quota_daily_limit: 10 },
        { ...listRow, id: 43, name: 'idle', concurrency: 50, current_concurrency: 0, running_summary: running(0) },
        { ...listRow, id: 44, name: 'full', concurrency: 50, current_concurrency: 50, running_summary: running(3) },
        { ...listRow, id: 45, name: 'unknown', concurrency: 50, current_concurrency: 1 },
      ],
      total: 4, page: 1, page_size: 20, pages: 1,
      running_available: true, running_collected_at: new Date().toISOString(), group_running_count: null,
    })
    const wrapper = mountView(true, false, undefined, true)
    try {
      await flushPromises()
      const selector = '[data-testid="account-running-count"]'
      const row = (name: string) => wrapper.get(`[data-account-name="${name}"]`)
      const badge = (name: string) => row(name).get<HTMLButtonElement>(selector)
      const dialog = wrapper.getComponent(RunningRequestsDialog)
      for (const name of ['active', 'idle', 'full', 'unknown']) {
        expect(row(name).findAll(selector)).toHaveLength(1)
        expect(row(name).text()).not.toContain('admin.running.current')
      }
      expect(badge('active').text().replace(/\s/g, '')).toBe('1/50')
      expect(badge('active').find('.bg-yellow-100').exists()).toBe(true)
      expect(row('active').text()).toContain('public-model × 2')
      expect(row('active').text()).toContain('admin.running.longest')
      expect(badge('idle').text().replace(/\s/g, '')).toBe('0/50')
      expect(badge('idle').find('.bg-gray-100').exists()).toBe(true)
      expect(badge('full').text().replace(/\s/g, '')).toBe('50/50')
      expect(badge('full').find('.bg-red-100').exists()).toBe(true)
      expect(badge('unknown').element.disabled).toBe(true)
      const quota = row('active').getComponent(QuotaBadge)
      expect(quota.element.closest('button')).toBeNull()
      await quota.trigger('click')
      badge('unknown').element.click()
      expect(dialog.props('show')).toBe(false)
      const before = listAccounts.mock.calls.length
      await badge('active').trigger('click')
      expect(dialog.props('show')).toBe(true)
      expect(dialog.props('filters')).toEqual({ account_id: 42, group_id: undefined })
      dialog.vm.$emit('close')
      await badge('idle').trigger('click')
      expect(dialog.props('show')).toBe(true)
      expect(dialog.props('filters')).toEqual({ account_id: 43, group_id: undefined })
      expect(listAccounts.mock.calls.length).toBe(before)
    } finally { wrapper.unmount() }
  })

  it('keeps the slot badge visible but disables its detail entry when the running sample is unavailable', async () => {
    const wrapper = mountView(true, false, undefined, true)
    try {
      await flushPromises()
      const badge = wrapper.get<HTMLButtonElement>('[data-testid="account-running-count"]')
      expect(badge.text().replace(/\s/g, '')).toBe('0/2')
      expect(badge.element.disabled).toBe(true)
      expect(wrapper.text()).not.toContain('admin.running.current')
    } finally { wrapper.unmount() }
  })

  it('orders the sampled current page by real request count and capacity without another query', async () => {
    const running = (count: number) => ({ count, models: [], other_model_count: 0, oldest_started_at: null })
    listAccounts.mockResolvedValue({
      items: [{ ...listRow, name: 'A', concurrency: 20, running_summary: running(1) }, { ...listRow, id: 43, name: 'B', concurrency: 10, running_summary: running(3) }],
      total: 10, page: 1, page_size: 20, pages: 2,
      running_available: true, running_collected_at: new Date().toISOString(), group_running_count: null,
    })
    const wrapper = mountView()
    try {
      await flushPromises()
      const before = [listAccounts, listWithEtag, getBatchUsage, getBatchTodayStats].map(fn => fn.mock.calls.length)
      const data = () => (wrapper.getComponent(DataTableStub).props('data') as any[]).map(row => row.name)
      const sort = wrapper.get('[data-test="capacity-sort-header"] button')
      const selectMetric = async (label: string) => {
        await sort.trigger('click')
        const option = wrapper.findAll('[role="option"]').find(item => item.text() === label)
        expect(option).toBeDefined()
        await option!.trigger('click')
      }
      await selectMetric('admin.sort.running')
      expect(data()).toEqual(['B', 'A'])
      await selectMetric('admin.sort.capacity')
      expect(data()).toEqual(['A', 'B'])
      expect([listAccounts, listWithEtag, getBatchUsage, getBatchTodayStats].map(fn => fn.mock.calls.length)).toEqual(before)
    } finally { wrapper.unmount() }
  })

  it('keeps the current-group anchor through 304 and hides stale data immediately on scope change', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    vi.setSystemTime(new Date('2026-11-30T00:01:00Z'))
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/accounts', component: { template: '<div />' } }] })
    await router.push('/admin/accounts?group_id=7')
    listAccounts.mockResolvedValue({
      items: [{ ...listRow, current_concurrency: 1, running_summary: { count: 2, models: [{ model: 'scoped-model', count: 2 }], other_model_count: 0, oldest_started_at: '2026-11-30T00:00:00Z' } }],
      total: 1, page: 1, page_size: 20, pages: 1, group_running_count: 3,
      running_available: true, running_collected_at: '2026-11-30T00:01:00Z',
    })
    const wrapper = mountView(true, false, router, true)
    try {
      await flushPromises()
      expect(listAccounts).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ group: '7', include_running: '1' }), expect.anything())
      const selector = '[data-testid="account-running-count"]'
      expect(wrapper.findAll(selector)).toHaveLength(1)
      expect(wrapper.get(selector).text().replace(/\s/g, '')).toBe('2/2')
      await wrapper.get(selector).trigger('click')
      const dialog = wrapper.getComponent(RunningRequestsDialog)
      expect(dialog.props('show')).toBe(true)
      expect(dialog.props('filters')).toEqual({ group_id: 7, account_id: 42 })
      dialog.vm.$emit('close')
      expect(wrapper.get('[data-testid="account-group-running-count"]').text()).toContain('3')
      expect(wrapper.text()).toContain('scoped-model')
      expect(wrapper.text()).toContain('01:00')
      vi.setSystemTime(new Date('2026-11-30T00:01:30Z'))
      await (wrapper.vm as any).refreshAccountsIncrementally()
      await flushPromises()
      expect(wrapper.text()).toContain('01:30')
      vi.setSystemTime(new Date('2026-11-30T00:02:00Z'))
      listWithEtag.mockRejectedValueOnce(new Error('refresh failed'))
      await (wrapper.vm as any).refreshAccountsIncrementally()
      await flushPromises()
      expect(wrapper.text()).toContain('01:30')
      expect(wrapper.text()).toContain('admin.running.refreshFailed')
      ;(wrapper.vm as any).params.group = '8'
      await wrapper.vm.$nextTick()
      expect(wrapper.text()).not.toContain('scoped-model')
      expect(wrapper.get('[data-testid="account-group-running-count"]').attributes('disabled')).toBeDefined()
    } finally { wrapper.unmount() }
  })

  it('loads video quotes only on actual create/edit opening, sharing one pending or successful request', async () => {
    const option = { id: 7, name: 'codex', platform: 'openai' }
    const quote = { id: 7, name: 'codex', platform: 'openai', rate_multiplier: 2,
      video_rate_independent: false, video_rate_multiplier: 1, model_pricing: [], channel: null }
    let finishQuotes!: (value: unknown[]) => void
    getVideoQuoteGroups.mockImplementationOnce(() => new Promise(resolve => { finishQuotes = resolve }))
    const wrapper = mountView()
    await flushPromises()
    expect(getAllGroups).toHaveBeenCalledWith({ withAccountCount: true })
    expect(getVideoQuoteGroups).not.toHaveBeenCalled()

    await wrapper.get('[data-test="open-create"]').trigger('click')
    const create = wrapper.getComponent({ name: 'CreateAccountModal' })
    expect(create.props('show')).toBe(true)
    expect(create.props('groups')).toEqual([option])
    expect(getVideoQuoteGroups).toHaveBeenCalledTimes(1)
    expect(getVideoQuoteGroups).toHaveBeenCalledWith(undefined, true)

    await wrapper.get('[data-testid="account-edit"]').trigger('click')
    await flushPromises()
    const edit = wrapper.getComponent(EditAccountModalStub)
    expect(edit.props('show')).toBe(true)
    expect(edit.props('groups')).toEqual([option])
    expect(getById).toHaveBeenCalledWith(42, true, true)
    expect(getVideoQuoteGroups).toHaveBeenCalledTimes(1)

    finishQuotes([{ ...option, video_pricing_comparison: quote }, { id: 99, video_pricing_comparison: { ...quote, id: 99 } }])
    await flushPromises()
    expect(create.props('groups')).toEqual([{ ...option, video_pricing_comparison: quote }])
    expect(edit.props('groups')).toEqual([{ ...option, video_pricing_comparison: quote }])
    expect(wrapper.getComponent({ name: 'BulkEditAccountModal' }).props('groups')).toEqual([option])
    create.vm.$emit('close')
    edit.vm.$emit('close')
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    expect(getVideoQuoteGroups).toHaveBeenCalledTimes(1)
    await wrapper.get('[data-testid="account-refresh-trigger"]').trigger('click')
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(listAccounts).toHaveBeenCalled()
    expect(listAccounts.mock.calls.every(([, , params]) => !params?.include_video_pricing_comparison)).toBe(true)
    wrapper.unmount()
  })

  it('opens edit before quotes, and retries a failed quote request only on a later dialog opening', async () => {
    getVideoQuoteGroups.mockRejectedValueOnce(new Error('quote unavailable')).mockResolvedValueOnce([])
    const wrapper = mountView()
    await flushPromises()
    expect(getVideoQuoteGroups).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="account-edit"]').trigger('click')
    await flushPromises()
    const edit = wrapper.getComponent(EditAccountModalStub)
    expect(edit.props('show')).toBe(true)
    expect(getVideoQuoteGroups).toHaveBeenCalledTimes(1)
    expect(edit.props('groups')).toEqual([{ id: 7, name: 'codex', platform: 'openai' }])
    await flushPromises()
    expect(getVideoQuoteGroups).toHaveBeenCalledTimes(1)
    edit.vm.$emit('close')
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    expect(getVideoQuoteGroups).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('never loads or projects video quotes in simple mode', async () => {
    simpleMode.value = true
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    await wrapper.get('[data-testid="account-edit"]').trigger('click')
    await flushPromises()
    expect(getVideoQuoteGroups).not.toHaveBeenCalled()
    expect(getById).toHaveBeenCalledWith(42, false, true)
    expect(wrapper.getComponent({ name: 'CreateAccountModal' }).props('groups')).toEqual([{ id: 7, name: 'codex', platform: 'openai' }])
    expect(wrapper.getComponent(EditAccountModalStub).props('groups')).toEqual([{ id: 7, name: 'codex', platform: 'openai' }])
    wrapper.unmount()
  })

  it('uses the saved default group directly and reuses sorted cache metrics', async () => {
    localStorage.setItem('account-filter-values', JSON.stringify({platform:'',status:'',default_group:'7'}))
    const statsWindow = { start_date: '2026-10-25', end_date: '2026-10-26', window_start: '2026-10-25T00:00:00Z', window_end: '2026-10-27T00:00:00Z', group_id: 7 }
    listAccounts.mockResolvedValue({ items: [{ ...listRow, window_stats: { requests: 6, tokens: 100, cost: 1, user_cost: 2, cache_hit_rate: 80 } }], total: 1, pages: 1, stats_window: statsWindow })
    vi.mocked(adminAPI.usage.getCacheHitRate).mockClear()
    const wrapper = mountView()
    await flushPromises()
    expect(listAccounts).toHaveBeenCalledTimes(1)
    expect(listAccounts.mock.calls[0][2]).toMatchObject({group:'7',sort_by:'cache_hit_rate',sort_order:'desc'})
    expect(adminAPI.usage.getCacheHitRate).not.toHaveBeenCalled()
    expect((wrapper.vm as any).windowStatsByAccountId[42]?.cache_hit_rate).toBe(80)
    expect((wrapper.vm as any).acceptedStatsWindow).toEqual(statsWindow)
    wrapper.unmount()
  })

  it('loads proxies with account counts and passes them to create and edit modals', async () => {
    const proxies = [
      { id: 1, name: 'Unused proxy', account_count: 0 },
      { id: 2, name: 'Shared proxy', account_count: 7 }
    ]
    getAllProxies.mockResolvedValue(proxies)
    const wrapper = mountView()
    await flushPromises()

    expect(getAllProxies).toHaveBeenCalledTimes(1)
    expect(wrapper.findComponent({ name: 'CreateAccountModal' }).props('proxies')).toEqual(proxies)
    expect(wrapper.findComponent(EditAccountModalStub).props('proxies')).toEqual(proxies)
    wrapper.unmount()
  })

  it('reloads proxy account counts each time the create dialog opens and keeps them on failure', async () => {
    const initial = [{ id: 2, name: 'Shared proxy', account_count: 7 }]
    const refreshed = [{ id: 2, name: 'Shared proxy', account_count: 8 }]
    getAllProxies.mockResolvedValueOnce(initial).mockResolvedValueOnce(refreshed).mockRejectedValueOnce(new Error('offline'))
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountView()
    await flushPromises()
    const createModal = () => wrapper.findComponent({ name: 'CreateAccountModal' })
    expect(createModal().props('proxies')).toEqual(initial)

    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(2)
    expect(createModal().props('proxies')).toEqual(refreshed)

    createModal().vm.$emit('close')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(2)

    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(3)
    expect(createModal().props('proxies')).toEqual(refreshed)
    wrapper.unmount()
  })

  it('applies an older proxy response when a newer refresh fails, but never lets it overwrite a newer one', async () => {
    type ProxyList = Array<{ id: number; name: string; account_count: number }>
    const deferred = () => {
      let resolve!: (value: ProxyList) => void
      let reject!: (reason: Error) => void
      const promise = new Promise<ProxyList>((res, rej) => { resolve = res; reject = rej })
      return { promise, resolve, reject }
    }
    vi.spyOn(console, 'error').mockImplementation(() => {})
    const createModal = (wrapper: ReturnType<typeof mountView>) => wrapper.findComponent({ name: 'CreateAccountModal' })

    // Mount request is slow; the dialog-open request fails first.
    const mountLoad = deferred()
    const openLoad = deferred()
    getAllProxies.mockReturnValueOnce(mountLoad.promise).mockReturnValueOnce(openLoad.promise)
    let wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    openLoad.reject(new Error('offline'))
    await flushPromises()
    mountLoad.resolve([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    await flushPromises()
    expect(createModal(wrapper).props('proxies')).toEqual([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    wrapper.unmount()

    // Mount request is slow; the dialog-open request succeeds first with newer counts.
    const slowMount = deferred()
    const fastOpen = deferred()
    getAllProxies.mockReset().mockReturnValueOnce(slowMount.promise).mockReturnValueOnce(fastOpen.promise)
    wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    fastOpen.resolve([{ id: 1, name: 'Shared proxy', account_count: 4 }])
    await flushPromises()
    slowMount.resolve([{ id: 1, name: 'Shared proxy', account_count: 3 }])
    await flushPromises()
    expect(createModal(wrapper).props('proxies')).toEqual([{ id: 1, name: 'Shared proxy', account_count: 4 }])
    wrapper.unmount()
  })

  it('refreshes proxy account counts after accounts are created while the dialog stays open', async () => {
    const before = [{ id: 2, name: 'Shared proxy', account_count: 7 }]
    const after = [{ id: 2, name: 'Shared proxy', account_count: 9 }]
    getAllProxies.mockResolvedValueOnce(before).mockResolvedValueOnce(before).mockResolvedValueOnce(after)
    const wrapper = mountView()
    await flushPromises()
    await wrapper.get('[data-test="open-create"]').trigger('click')
    await flushPromises()
    const createModal = wrapper.findComponent({ name: 'CreateAccountModal' })
    expect(createModal.props('proxies')).toEqual(before)

    createModal.vm.$emit('created')
    await flushPromises()
    expect(getAllProxies).toHaveBeenCalledTimes(3)
    expect(createModal.props('proxies')).toEqual(after)
    wrapper.unmount()
  })

  it('syncs the selected row without clearing notes missing from the upstream', async () => {
    const account = { ...listRow, type: 'apikey', notes: 'local notes' }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    previewUpstreamGroup.mockResolvedValueOnce({}).mockResolvedValueOnce({ name: 'New group' })
    updateAccount.mockReset().mockResolvedValue({ ...account, name: 'New group' })
    const wrapper = mountView()
    await flushPromises()
    const sync = wrapper.get('button[aria-label="admin.accounts.upstreamBilling.saveGroup"]')
    await sync.trigger('click')
    await flushPromises()
    expect(updateAccount).not.toHaveBeenCalled()
    await sync.trigger('click')
    await flushPromises()
    expect(previewUpstreamGroup).toHaveBeenLastCalledWith({ account_id: account.id })
    expect(updateAccount).toHaveBeenCalledWith(account.id, { name: 'New group' })
    expect(wrapper.find('[data-account-name="New group"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it.each([
    ['anthropic', 'oauth'], ['anthropic', 'setup-token'], ['gemini', 'oauth']
  ])('updates %s %s usage on auto-refresh without force or unrelated probes', async (platform, type) => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    vi.spyOn(window, 'matchMedia').mockImplementation(() => ({
      matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn()
    }) as unknown as MediaQueryList)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const account = { ...listRow, platform, type }
    listAccounts.mockResolvedValue({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountView(true, true)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(1)
    expect(getBatchUsage).toHaveBeenCalledWith([42], false)

    const next = { ...account, extra: { session_window_utilization: 0.44, passive_usage_7d_utilization: 0.54 }, last_used_at: platform === 'gemini' ? '2026-11-16T10:00:00Z' : null }
    getBatchUsage.mockResolvedValue({ usage: { '42': { five_hour: { utilization: 44 }, seven_day: { utilization: 54 } } }, errors: {} })
    listWithEtag.mockResolvedValue({ notModified: false, etag: 'new', data: { items: [next], total: 1, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    expect(getBatchUsage).toHaveBeenLastCalledWith([42], false)
    const cell = wrapper.findComponent({ name: 'AccountUsageCell' })
    expect(cell.props('account').last_used_at).toBe(next.last_used_at)
    expect(cell.props('batchedUsage').seven_day.utilization).toBe(54)
    cell.props('requestBatchedUsage')(cell.props('account'))
    await vi.advanceTimersByTimeAsync(1)
    expect(getBatchUsage).toHaveBeenCalledTimes(2)

    listWithEtag.mockResolvedValue({ notModified: false, etag: 'unrelated', data: { items: [{ ...next, updated_at: 'new', current_concurrency: 2, extra: { ...next.extra, unrelated: true } }], total: 1, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('refreshes OpenAI OAuth usage on auto-refresh without force and isolates forced batch calls', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    vi.spyOn(window, 'matchMedia').mockImplementation(() => ({
      matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn()
    }) as unknown as MediaQueryList)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))

    const acc1 = {
      ...listRow,
      id: 42,
      platform: 'openai',
      type: 'oauth',
      extra: { codex_usage_updated_at: '2026-12-24T00:00:00Z', codex_5h_used_percent: 10 }
    }
    const acc2 = {
      ...listRow,
      id: 43,
      name: 'second row',
      platform: 'openai',
      type: 'oauth',
      extra: { codex_usage_updated_at: '2026-12-24T00:00:00Z', codex_5h_used_percent: 20 }
    }
    listAccounts.mockResolvedValue({ items: [acc1, acc2], total: 2, page: 1, page_size: 20, pages: 1 })
    getBatchUsage.mockResolvedValue({
      usage: {
        '42': { five_hour: { utilization: 10 }, seven_day: { utilization: 15 } },
        '43': { five_hour: { utilization: 20 }, seven_day: { utilization: 25 } }
      },
      errors: {}
    })

    const wrapper = mountView(true, true)
    await flushPromises()
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(1)
    expect(getBatchUsage).toHaveBeenCalledWith([42, 43], false)

    // Auto-refresh sees codex_usage_updated_at change on acc1 -> must refetch with force=false, not force=true
    const nextAcc1 = {
      ...acc1,
      updated_at: '2026-12-24T00:05:00Z',
      extra: { codex_usage_updated_at: '2026-12-24T00:05:00Z', codex_5h_used_percent: 35 }
    }
    getBatchUsage.mockResolvedValue({
      usage: { '42': { five_hour: { utilization: 35 }, seven_day: { utilization: 40 } } },
      errors: {}
    })
    listWithEtag.mockResolvedValue({ notModified: false, etag: 'v2', data: { items: [nextAcc1, acc2], total: 2, pages: 1 } })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    expect(getBatchUsage).toHaveBeenLastCalledWith([42], false)

    // Mixing a normal and a forced request in the same tick must NOT promote the normal account to force=true
    getBatchUsage.mockClear()
    const cells = wrapper.findAllComponents({ name: 'AccountUsageCell' })
    const queueFn = cells[0].props('requestBatchedUsage') as (account: any, options?: { force?: boolean }) => void
    const changedAcc1 = { ...nextAcc1, last_used_at: '2026-12-24T00:06:00Z' }
    queueFn(changedAcc1)
    queueFn(acc2, { force: true })
    // Queueing acc2 again without force in the same tick keeps it deduplicated in the forced batch
    queueFn(acc2)
    await vi.advanceTimersByTimeAsync(1)
    await flushPromises()

    expect(getBatchUsage).toHaveBeenCalledTimes(2)
    expect(getBatchUsage).toHaveBeenCalledWith([42], false)
    expect(getBatchUsage).toHaveBeenCalledWith([43], true)
    wrapper.unmount()
  })

  it('keeps lite=1 on the initial list request', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(listAccounts).toHaveBeenCalledWith(
      1,
      20,
      expect.objectContaining({ lite: '1' }),
      expect.objectContaining({ signal: expect.any(AbortSignal) })
    )
    wrapper.unmount()
  })

  it('locates the exact routed account using the existing list, with bulk actions disabled', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/accounts', component: { template: '<div />' } }] })
    await router.push('/admin/accounts?account_id=42')
    const wrapper = mountView(true, false, router)
    await flushPromises()
    expect(listAccounts).toHaveBeenCalledWith(1, 20, expect.objectContaining({ account_id: 42, lite: '1', include_avoidance: '1' }), expect.anything())
    expect(wrapper.find('account-bulk-actions-bar-stub').exists()).toBe(false)
    expect(wrapper.find('[data-account-name="compact row"]').exists()).toBe(true)
    expect(getById).not.toHaveBeenCalled()
    await router.replace('/admin/accounts')
    await flushPromises()
    expect(listAccounts.mock.lastCall?.[2].account_id).toBeUndefined()
    expect(wrapper.find('account-bulk-actions-bar-stub').exists()).toBe(false)
    await wrapper.get('[data-testid="account-tools-trigger"]').trigger('click')
    expect(wrapper.find('[data-testid="account-bulk-edit-filtered"]').exists()).toBe(true)
    wrapper.unmount()
  })

  it('loads the saved group and handles location changes before options arrive', async () => {
    localStorage.setItem('account-filter-values',JSON.stringify({platform:'',status:'',default_group:'7'}))
    let finishGroups!: (rows: unknown[])=>void
    getAllGroups.mockImplementationOnce(()=>new Promise(resolve=>{finishGroups=resolve}))
    getAllProxies.mockImplementationOnce(()=>new Promise(()=>{}))
    const router=createRouter({history:createMemoryHistory(),routes:[{path:'/admin/accounts',component:{template:'<div />'}}]})
    await router.push('/admin/accounts')
    const wrapper=mountView(true,false,router)
    try {
      await flushPromises()
      expect(listAccounts).toHaveBeenCalledTimes(1)
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({group:'7',sort_by:'cache_hit_rate'})
      await router.push('/admin/accounts?account_id=42');await flushPromises()
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({account_id:42,group:''})
      await router.replace('/admin/accounts');await flushPromises()
      expect(listAccounts).toHaveBeenCalledTimes(3)
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({group:'7'})
      finishGroups([{id:7,name:'codex',platform:'openai'}]);await flushPromises()
      expect(listAccounts).toHaveBeenCalledTimes(3)
      expect((wrapper.vm as any).groups[0].name).toBe('codex')
    } finally {wrapper.unmount()}
  })

  it('does not apply a late unavailable default warning to a different filter', async () => {
    localStorage.setItem('account-filter-values',JSON.stringify({platform:'',status:'',default_group:'999'}))
    let finishGroups!: (rows: unknown[])=>void
    getAllGroups.mockImplementationOnce(()=>new Promise(resolve=>{finishGroups=resolve}))
    const wrapper=mountView()
    try {
      await flushPromises()
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({group:'999'})
      ;(wrapper.vm as any).params.group = '7'
      await (wrapper.vm as any).reload()
      finishGroups([{id:7,name:'codex',platform:'openai'}]);await flushPromises()
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({group:'7'})
      expect(showWarning).not.toHaveBeenCalled()
    } finally {wrapper.unmount()}
  })

  it('retains the saved group on an options failure and retries only that read',async()=>{
    localStorage.setItem('account-filter-values',JSON.stringify({platform:'',status:'',default_group:'7'}))
    getAllGroups.mockRejectedValueOnce(new Error('fixture options failed')).mockResolvedValueOnce([{id:7,name:'Confirmed',platform:'openai'}])
    const w=mountView()
    try {
      await flushPromises()
      const vm=w.vm as any
      expect(vm.params.group).toBe('7')
      expect(vm.groupOptionsError).toBe(true)
      expect(showWarning).not.toHaveBeenCalled()
      expect(listAccounts).toHaveBeenCalledTimes(1)
      await vm.loadGroups();await flushPromises()
      expect(getAllGroups).toHaveBeenCalledTimes(2)
      expect(listAccounts).toHaveBeenCalledTimes(1)
      expect(vm.params.group).toBe('7')
      expect(vm.groups[0].name).toBe('Confirmed')
    }finally{w.unmount()}
  })

  it('does not preview a restored filter until its own list is accepted', async () => {
    localStorage.setItem('account-filter-values',JSON.stringify({platform:'',status:'',default_group:'7'}))
    let finishList!: (result:any)=>void
    const router=createRouter({history:createMemoryHistory(),routes:[{path:'/admin/accounts',component:{template:'<div />'}}]})
    await router.push('/admin/accounts?account_id=42')
    const w=mountView(true,false,router)
    try {
      await flushPromises()
      listAccounts.mockImplementationOnce(()=>new Promise(resolve=>{finishList=resolve}))
      await router.replace('/admin/accounts');await flushPromises()
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({group:'7'})
      await w.get('[data-testid="account-tools-trigger"]').trigger('click')
      expect(w.find('[data-testid="account-bulk-edit-filtered"]').exists()).toBe(false)
      await (w.vm as any).openBulkEditFiltered()
      expect(listAccounts).toHaveBeenCalledTimes(2)
      finishList({items:[listRow],total:1,page:1,page_size:20,pages:1});await flushPromises()
      expect(w.find('[data-testid="account-bulk-edit-filtered"]').exists()).toBe(true)
      expect(listAccounts).toHaveBeenCalledTimes(2)
    } finally {w.unmount()}
  })

  it.each(['cache_hit_rate','name'])('shows missing only after a successful empty location list (%s)', async sort => {
    localStorage.setItem('account-table-sort-v2',JSON.stringify({key:sort,order:'desc'}))
    const router=createRouter({history:createMemoryHistory(),routes:[{path:'/admin/accounts',component:{template:'<div />'}}]})
    await router.push('/admin/accounts?account_id=42')
    listAccounts.mockRejectedValueOnce(new Error('query unavailable'))
    const w=mountView(true,false,router)
    try {
      await flushPromises()
      expect(w.text()).not.toContain('admin.accounts.locateMissing')
      listAccounts.mockResolvedValue({items:[],total:0,pages:0,page:1,page_size:20})
      await (w.vm as any).load();await flushPromises()
      expect(w.text()).toContain('admin.accounts.locateMissing')
    } finally {w.unmount()}
  })

  it('does not execute an old debounced filter after location changes', async () => {
    vi.useFakeTimers()
    const router=createRouter({history:createMemoryHistory(),routes:[{path:'/admin/accounts',component:{template:'<div />'}}]})
    await router.push('/admin/accounts')
    const w=mountView(true,false,router)
    try {
      await flushPromises()
      const vm=w.vm as any
      vm.params.search='old draft';vm.debouncedReload()
      await router.push('/admin/accounts?account_id=42');await flushPromises()
      await router.replace('/admin/accounts');await flushPromises()
      const calls=listAccounts.mock.calls.length
      await vi.advanceTimersByTimeAsync(500);await flushPromises()
      expect(listAccounts).toHaveBeenCalledTimes(calls)
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({search:'',group:''})
    } finally {w.unmount()}
  })

  it('does not label cleared metric rows as a previous result for an earlier filter', async () => {
    const wrapper=mountView()
    try {
      await flushPromises()
      const vm=wrapper.vm as any
      expect(vm.accounts).toHaveLength(1)
      listAccounts.mockRejectedValue(new Error('metric unavailable'))
      vm.params.group='7'
      await vm.reload();await flushPromises()
      expect(vm.accounts).toHaveLength(0)
      expect(vm.metricListError).toContain('admin.accounts.metricSortFailed ')
      vm.params.group=''
      await vm.reload();await flushPromises()
      expect(vm.accounts).toHaveLength(0)
      expect(vm.metricListError).toContain('admin.accounts.metricSortFailed ')
      expect(vm.metricListError).not.toContain('metricSortFailedPrevious')
    } finally {wrapper.unmount()}
  })

  it('retains the unavailable saved group when leaving a location', async () => {
    localStorage.setItem('account-filter-values', JSON.stringify({platform:'',status:'',default_group:'999'}))
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/accounts', component: { template: '<div />' } }] })
    await router.push('/admin/accounts?account_id=42')
    const wrapper = mountView(true, false, router)
    try {
      await flushPromises()
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({account_id:42,group:''})
      expect(showWarning).not.toHaveBeenCalled()
      await router.replace('/admin/accounts')
      await flushPromises()
      expect(listAccounts.mock.lastCall?.[2]).toMatchObject({group:'999'})
      expect(listAccounts.mock.lastCall?.[2].account_id).toBeUndefined()
      expect(getAllGroups).toHaveBeenCalledTimes(1)
      expect(showWarning).toHaveBeenCalledWith('admin.accounts.defaultGroupUnavailable')
      expect(JSON.parse(localStorage.getItem('account-filter-values')!).default_group).toBe('999')
    } finally {wrapper.unmount()}
  })

  it('discards old rows and an in-flight bulk edit preview when entering account location', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/admin/accounts', component: { template: '<div />' } }] })
    await router.push('/admin/accounts')
    const wrapper = mountView(true, false, router)
    try {
      await flushPromises()
      let finishPreview!: (value: unknown) => void, finishList!: (value: unknown) => void
      listAccounts.mockImplementationOnce(() => new Promise(resolve => { finishPreview = resolve }))
      await wrapper.get('[data-testid="account-tools-trigger"]').trigger('click')
      await wrapper.get('[data-testid="account-bulk-edit-filtered"]').trigger('click')
      listAccounts.mockImplementationOnce(() => new Promise(resolve => { finishList = resolve }))
      await router.push('/admin/accounts?account_id=99'); await flushPromises()
      expect(wrapper.find('[data-account-name="compact row"]').exists()).toBe(false)
      expect(wrapper.find('account-bulk-actions-bar-stub').exists()).toBe(false)
      finishPreview({items:[listRow],total:1,page:1,page_size:100,pages:1});await flushPromises()
      expect(wrapper.getComponent({name:'BulkEditAccountModal'}).props('show')).toBe(false)
      finishList({items:[{...listRow,id:99,name:'target row'}],total:1,page:1,page_size:20,pages:1});await flushPromises()
      expect(wrapper.find('[data-account-name="target row"]').exists()).toBe(true)
      expect(wrapper.find('[data-account-name="compact row"]').exists()).toBe(false)
    } finally {wrapper.unmount()}
  })

  it('keeps timer pending state and saved results when virtual rows unmount', async () => {
    let finish!: (value: unknown) => void
    startScheduleTimer.mockReturnValue(new Promise(resolve => { finish = resolve }))
    const wrapper = mountView()
    const result = { id: 42, schedulable: false, schedule_resume_at: '2026-11-21T06:00:00Z' }
    try {
      await flushPromises()
      await chooseScheduleTimer(wrapper, 6)
      expect(startScheduleTimer).toHaveBeenCalledWith(42, 6)
      await wrapper.get('[data-test="virtual-window"]').trigger('click')
      expect(wrapper.findComponent(AccountScheduleTimer).exists()).toBe(false)
      await wrapper.get('[data-test="virtual-window"]').trigger('click')
      expect(wrapper.getComponent(AccountScheduleTimer).get('button').attributes('disabled')).toBeDefined()
      wrapper.getComponent(AccountScheduleTimer).vm.$emit('start', 12)
      expect(startScheduleTimer).toHaveBeenCalledTimes(1)
      await wrapper.get('[data-test="virtual-window"]').trigger('click')
      finish(result)
      await flushPromises()
      await wrapper.get('[data-test="virtual-window"]').trigger('click')
      expect(wrapper.getComponent(AccountScheduleTimer).props('account')).toMatchObject(result)
      expect(startScheduleTimer).toHaveBeenCalledTimes(1)
    } finally {
      finish(result)
      await flushPromises()
      wrapper.unmount()
    }
  })

  it.each([1, 2, 3, 6, 12, 24])('saves %s hours and applies only the returned backend state', async hours => {
    const result = { id: 42, schedulable: false, schedule_resume_at: '2026-11-21T06:00:00Z' }
    startScheduleTimer.mockResolvedValue(result)
    const wrapper = mountView()
    try {
      await flushPromises()
      await chooseScheduleTimer(wrapper, hours)
      expect(startScheduleTimer).toHaveBeenCalledWith(42, hours)
      expect(wrapper.getComponent(AccountScheduleTimer).props('account')).toMatchObject(result)
      expect(showSuccess).toHaveBeenCalledWith('admin.accounts.scheduleTimer.saved')
    } finally {
      wrapper.unmount()
    }
  })

  it('clears the saved timer immediately when the administrator manually opens the account', async () => {
    const timer = { id: 42, schedulable: false, schedule_resume_at: '2026-11-21T06:00:00Z' }
    listAccounts.mockResolvedValue({ items: [{ ...listRow, ...timer }], total: 1, page: 1, page_size: 20, pages: 1 })
    setSchedulable.mockResolvedValue({ ...listRow, schedulable: true, schedule_resume_at: null })
    const wrapper = mountView()
    try {
      await flushPromises()
      const toggle = wrapper.findAll('button').find(b => b.attributes('title') === 'admin.accounts.schedulableDisabled')
      expect(toggle).toBeDefined()
      await toggle!.trigger('click')
      await flushPromises()
      expect(setSchedulable).toHaveBeenCalledWith(42, true)
      expect(wrapper.getComponent(AccountScheduleTimer).props('account')).toMatchObject({ schedulable: true, schedule_resume_at: null })
    } finally { wrapper.unmount() }
  })

  it('does not restore a cancelled timer from a list request started before manual opening', async () => {
    const paused = { ...listRow, schedulable: false, schedule_resume_at: '2026-11-21T06:00:00Z' }
    const stale = { items: [paused], total: 1, page: 1, page_size: 20, pages: 1 }
    listAccounts.mockResolvedValue(stale)
    setSchedulable.mockResolvedValue({ ...listRow, schedulable: true, schedule_resume_at: null })
    const wrapper = mountView()
    try {
      await flushPromises()
      let finish!: (value: unknown) => void
      listAccounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
      await wrapper.get('[data-testid="account-refresh-trigger"]').trigger('click')
      await wrapper.get('[data-test="manual-refresh"]').trigger('click')
      await wrapper.findAll('button').find(b => b.attributes('title') === 'admin.accounts.schedulableDisabled')!.trigger('click')
      await flushPromises()
      finish(stale)
      await flushPromises()
      expect(wrapper.getComponent(AccountScheduleTimer).props('account')).toMatchObject({ schedulable: true, schedule_resume_at: null })
    } finally { wrapper.unmount() }
  })

  it('does not restore a cancelled timer from an older credentials refresh response', async () => {
    const paused = { ...listRow, schedulable:false, schedule_resume_at:'2026-11-21T06:00:00Z' }
    listAccounts.mockResolvedValue({items:[paused],total:1,page:1,page_size:20,pages:1})
    let finish!: (value: unknown) => void
    refreshCredentials.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    setSchedulable.mockResolvedValue({...listRow,schedulable:true,schedule_resume_at:null})
    const wrapper=mountView()
    try {
      await flushPromises()
      wrapper.getComponent(AccountActionMenu).vm.$emit('refresh-token',paused)
      await wrapper.findAll('button').find(b=>b.attributes('title')==='admin.accounts.schedulableDisabled')!.trigger('click')
      await flushPromises()
      finish({account:paused});await flushPromises()
      expect(wrapper.getComponent(AccountScheduleTimer).props('account')).toMatchObject({schedulable:true,schedule_resume_at:null})
    } finally {wrapper.unmount()}
  })

  it('keeps the cancelled timer cleared when a real inline priority save finishes late', async () => {
    const paused={...listRow,schedulable:false,schedule_resume_at:'2026-11-21T06:00:00Z'}
    listAccounts.mockResolvedValue({items:[paused],total:1,page:1,page_size:20,pages:1})
    let finish!: (value:unknown)=>void
    updateAccount.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}))
    setSchedulable.mockResolvedValue({...listRow,schedulable:true,schedule_resume_at:null})
    const w=mountView()
    try {
      await flushPromises()
      await w.get('[data-testid="account-priority-value"]').trigger('click')
      const input=w.get('[data-testid="account-priority-input"]')
      await input.setValue('3');await input.trigger('keydown',{key:'Enter'})
      expect(updateAccount).toHaveBeenCalledWith(42,{priority:3})
      await w.findAll('button').find(b=>b.attributes('title')==='admin.accounts.schedulableDisabled')!.trigger('click');await flushPromises()
      finish({...paused,priority:3});await flushPromises()
      expect(w.getComponent(AccountScheduleTimer).props('account')).toMatchObject({schedulable:true,schedule_resume_at:null,priority:3})
    } finally {w.unmount()}
  })

  it('does not reinsert a timer-paused row into the active filter from an older list', async () => {
    localStorage.setItem('account-filter-values',JSON.stringify({platform:'',status:'active'}))
    const stale={items:[listRow],total:1,page:1,page_size:20,pages:1}
    const wrapper=mountView()
    try {
      await flushPromises()
      let finish!: (value:unknown)=>void
      listAccounts.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}))
      await wrapper.get('[data-testid="account-refresh-trigger"]').trigger('click')
      await wrapper.get('[data-test="manual-refresh"]').trigger('click')
      startScheduleTimer.mockResolvedValue({id:42,schedulable:false,schedule_resume_at:'2026-11-21T06:00:00Z'})
      await chooseScheduleTimer(wrapper,1)
      expect(wrapper.find('[data-account-name="compact row"]').exists()).toBe(false)
      finish(stale);await flushPromises()
      expect(wrapper.find('[data-account-name="compact row"]').exists()).toBe(false)
    } finally {wrapper.unmount()}
  })

  it.each([
    new Error('network timeout'),
    { status: 0, message: 'Network error' },
    { status: 500, message: 'Internal error' }
  ])('refreshes unknown timer results without claiming a save or retrying: %j', async failure => {
    startScheduleTimer.mockRejectedValue(failure)
    const wrapper = mountView()
    try {
      await flushPromises()
      await chooseScheduleTimer(wrapper, 12)
      expect(showError).toHaveBeenCalledWith('admin.accounts.scheduleTimer.unknown')
      expect(showSuccess).not.toHaveBeenCalled()
      expect(startScheduleTimer).toHaveBeenCalledTimes(1)
      expect(listAccounts).toHaveBeenCalledTimes(2)
      expect(wrapper.getComponent(AccountScheduleTimer).props('account').schedulable).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })

  it.each([
    { status: 409, message: '账号已设置自动开启时间，请刷新后查看' },
    { status: 503, reason: 'ACCOUNT_SCHEDULE_TIMER_NOT_SAVED', message: '数据库操作失败；本次没有更改调度或计时，请稍后重试' }
  ])('shows a confirmed failure reason and refreshes without changing the switch: %j', async failure => {
    startScheduleTimer.mockRejectedValue(failure)
    const wrapper = mountView()
    try {
      await flushPromises()
      await chooseScheduleTimer(wrapper, 24)
      expect(showError).toHaveBeenCalledWith(failure.message)
      expect(showSuccess).not.toHaveBeenCalled()
      expect(startScheduleTimer).toHaveBeenCalledTimes(1)
      expect(listAccounts).toHaveBeenCalledTimes(2)
      expect(wrapper.getComponent(AccountScheduleTimer).props('account').schedulable).toBe(true)
    } finally {
      wrapper.unmount()
    }
  })

  it('keeps existing rows mounted and busy while a manual list refresh is pending', async () => {
    const wrapper = mountView()
    await flushPromises()
    const row = wrapper.get('[data-account-name="compact row"]').element
    let finish: (value: unknown) => void = () => {}
    listAccounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await wrapper.get('[data-testid="account-refresh-trigger"]').trigger('click')
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    expect(wrapper.getComponent(DataTableStub).props('loading')).toBe(false)
    expect(wrapper.get('[data-account-name="compact row"]').element).toBe(row)
    expect(wrapper.find('[aria-busy="true"]').attributes()).toHaveProperty('inert')
    finish({ items: [{ ...listRow, name: 'updated row' }], total: 1, page: 1, page_size: 20, pages: 1 })
    await flushPromises()
    expect(wrapper.get('[data-account-name="updated row"]').element).toBe(row)
    expect(wrapper.find('[aria-busy="true"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('still shows initial loading when no rows are available', async () => {
    let finish: (value: unknown) => void = () => {}
    listAccounts.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountView()
    await flushPromises()
    expect(wrapper.getComponent(DataTableStub).props('loading')).toBe(true)
    finish({ items: [listRow], total: 1, page: 1, page_size: 20, pages: 1 })
    await flushPromises()
    wrapper.unmount()
  })

  it('maps group_ids through the group catalog for the table cell', async () => {
    const wrapper = mountView()
    await flushPromises()

    expect(wrapper.get('[data-test="account-groups"]').text()).toBe('codex')
    wrapper.unmount()
  })

  it('keeps the action menu open during internal scrolling but closes it on table scrolling', async () => {
    const wrapper = mountView(false)
    await flushPromises()

    const trigger = wrapper.get('[data-account-name="compact row"]').findAll('button').find(button => button.text() === 'common.more')!
    await trigger.trigger('click')
    const menu = new DOMWrapper(document.body.querySelector('.action-menu-content')!)
    menu.element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(true)

    menu.get('button').element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(true)

    wrapper.getComponent(DataTableStub).element.dispatchEvent(new Event('scroll'))
    await flushPromises()
    expect(wrapper.findComponent(AccountActionMenu).props('show')).toBe(false)
    wrapper.unmount()
  })

  it('keeps lite=1 on automatic ETag refreshes', async () => {
    vi.useFakeTimers()
    vi.spyOn(document, 'hidden', 'get').mockReturnValue(false)
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    const wrapper = mountView()
    await flushPromises()

    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()

    expect(listWithEtag).toHaveBeenCalledWith(
      1,
      20,
      expect.objectContaining({ lite: '1' }),
      expect.objectContaining({ etag: null })
    )
    expect(listWithEtag.mock.calls.every(([, , params]) => !params?.include_video_pricing_comparison)).toBe(true)
    wrapper.unmount()
  })

  it('shows the scheduled-test indicator from the list projection and opens the original plan panel', async () => {
    listAccounts.mockResolvedValue({ items: [{ ...listRow, scheduled_test_enabled: true, saved_whitelist_testable_count: 3 }], total: 1, pages: 1, page: 1, page_size: 20 })
    const wrapper = mountView()
    await flushPromises()
    const indicator = wrapper.get('[data-testid="scheduled-test-indicator"]')
    expect(indicator.attributes('title')).toBe('admin.scheduledTests.enabledIndicator')
    // Account-detail/save responses deliberately omit the scheduled-plan
    // projection; they must not clear a known list indicator.
    wrapper.getComponent(EditAccountModalStub).vm.$emit('updated', { ...fullAccount, saved_whitelist_testable_count: 3 })
    await flushPromises()
    expect(wrapper.find('[data-testid="scheduled-test-indicator"]').exists()).toBe(true)
    await wrapper.get('[data-testid="scheduled-test-indicator"]').trigger('click')
    await flushPromises()
    const panel = wrapper.findComponent({ name: 'ScheduledTestsPanel' })
    expect(panel.props('show')).toBe(true)
    expect(panel.props('whitelistCount')).toBe(3)
    expect(getAvailableModels).toHaveBeenCalledTimes(1)
    expect(getById).not.toHaveBeenCalled()
    panel.vm.$emit('schedule-changed', listRow.id, false)
    await flushPromises()
    expect(wrapper.find('[data-testid="scheduled-test-indicator"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('keeps the saved API key suffix isolated to the current editor', async () => {
    getById.mockResolvedValueOnce({ ...fullAccount, api_key_suffix: 'a8F2' })
    const wrapper = mountView()
    try {
      await flushPromises()
      await wrapper.get('[data-testid="account-edit"]').trigger('click')
      await flushPromises()
      const edit = wrapper.getComponent(EditAccountModalStub)
      expect(getById).toHaveBeenCalledWith(42, true, true)
      expect(edit.props('apiKeySuffix')).toBe('a8F2')
      expect(edit.props('account')).not.toHaveProperty('api_key_suffix')
      edit.vm.$emit('updated', { ...edit.props('account'), name: 'usage updated' })
      await flushPromises()
      expect(edit.props('apiKeySuffix')).toBe('a8F2')
      expect((wrapper.getComponent(DataTableStub).props('data') as object[])[0]).not.toHaveProperty('api_key_suffix')
      edit.vm.$emit('close')
      await flushPromises()
      expect(edit.props('apiKeySuffix')).toBeUndefined()
      getById.mockResolvedValueOnce({ ...fullAccount, api_key_suffix: 'zX91' })
      await wrapper.get('[data-testid="account-edit"]').trigger('click')
      await flushPromises()
      expect(edit.props('apiKeySuffix')).toBe('zX91')
      edit.vm.$emit('close')
      await flushPromises()
      getById.mockResolvedValueOnce(fullAccount)
      await wrapper.get('[data-testid="account-edit"]').trigger('click')
      await flushPromises()
      expect(edit.props('apiKeySuffix')).toBeUndefined()
    } finally {
      wrapper.unmount()
    }
  })

  it('loads the full account by id before opening edit, test, and stats actions', async () => {
    const wrapper = mountView()
    await flushPromises()

    const editButton = wrapper.findAll('button').find(button => button.text().includes('common.edit'))
    expect(editButton).toBeTruthy()
    await editButton!.trigger('click')
    await flushPromises()
    expect(getById).toHaveBeenCalledWith(42, true, true)
    expect(wrapper.get('[data-test="edit-account"]').text()).toBe('compact row')

    const menu = wrapper.findComponent(AccountActionMenu)
    await wrapper.get('[data-testid=account-test]').trigger('click')
    await flushPromises()
    expect(getById).toHaveBeenCalledTimes(2)
    expect(getById).toHaveBeenNthCalledWith(2, 42)
    expect(wrapper.get('[data-test="test-account"]').text()).toBe('compact row')

    menu.vm.$emit('stats', listRow)
    await flushPromises()
    expect(getById).toHaveBeenCalledTimes(3)
    expect(getById).toHaveBeenNthCalledWith(3, 42)
    expect(wrapper.get('[data-test="stats-account"]').text()).toBe('compact row')
    wrapper.unmount()
  })

  it('shows the warning and patches the account after a partial Antigravity refresh', async () => {
    refreshCredentials.mockResolvedValue({
      account: { ...fullAccount, name: 'refreshed account' },
      message: 'Token refreshed, but project_id is temporarily unavailable',
      warning: 'missing_project_id_temporary'
    })
    const wrapper = mountView(false)
    await flushPromises()

    wrapper.findComponent(AccountActionMenu).vm.$emit('refresh-token', listRow)
    await flushPromises()

    expect(refreshCredentials).toHaveBeenCalledWith(42)
    expect(wrapper.get('[data-account-name]').attributes('data-account-name')).toBe('refreshed account')
    expect(showWarning).toHaveBeenCalledWith('Token refreshed, but project_id is temporarily unavailable')
    wrapper.unmount()
  })

  it('shows an error and keeps the modal closed when detail loading fails', async () => {
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})
    getById.mockRejectedValueOnce(new Error('detail failed'))
    const wrapper = mountView()
    await flushPromises()

    const editButton = wrapper.findAll('button').find(button => button.text().includes('common.edit'))
    await editButton!.trigger('click')
    await flushPromises()

    expect(showError).toHaveBeenCalledWith('detail failed')
    expect(wrapper.get('[data-test="edit-account"]').text()).toBe('')
    consoleError.mockRestore()
    wrapper.unmount()
  })
})
