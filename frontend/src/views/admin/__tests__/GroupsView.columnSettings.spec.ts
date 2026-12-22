import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import type { AdminGroup } from '@/types'
import GroupsView from '../GroupsView.vue'
import GroupCapacityBadge from '@/components/common/GroupCapacityBadge.vue'

const {
  getCacheHitRate,
  listGroups,
  getAllGroups,
  getModelAllowlistCandidates,
  getUsageSummary,
  getCapacitySummary,
  getLiveCapability,
  listAccounts,
  showError,
  showSuccess,
  isCurrentStep,
  nextStep,
  authState,
} = vi.hoisted(() => ({
  getCacheHitRate: vi.fn(),
  listGroups: vi.fn(),
  getAllGroups: vi.fn(),
  getModelAllowlistCandidates: vi.fn(),
  getUsageSummary: vi.fn(),
  getCapacitySummary: vi.fn(),
  getLiveCapability: vi.fn(),
  listAccounts: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
  isCurrentStep: vi.fn(),
  nextStep: vi.fn(),
  authState: { isSimpleMode: false },
}))

const messages: Record<string, string> = {
  'admin.groups.columnSettings': 'Column Settings',
  'admin.groups.columns.name': 'Name',
  'admin.groups.columns.id': 'ID',
  'admin.groups.columns.platform': 'Platform',
  'admin.groups.columns.billingType': 'Billing Type',
  'admin.groups.columns.rateMultiplier': 'Rate Multiplier',
  'admin.groups.columns.type': 'Type',
  'admin.groups.columns.accounts': 'Accounts',
  'admin.groups.columns.capacity': 'Capacity',
  'admin.groups.columns.usage': 'Usage',
  'admin.groups.columns.status': 'Status',
  'admin.groups.columns.actions': 'Actions',
  'admin.groups.usageToday': 'Today',
  'admin.groups.usageYesterday': 'Yesterday',
  'admin.groups.usageTotal': 'Total',
}

vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: { getCacheHitRate },
    groups: {
      list: listGroups,
      getAll: getAllGroups,
      getModelAllowlistCandidates,
      getUsageSummary,
      getCapacitySummary,
      getLiveCapability,
      create: vi.fn(),
      update: vi.fn(),
      delete: vi.fn(),
      updateSortOrder: vi.fn(),
    },
    accounts: {
      list: listAccounts,
    },
  },
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError,
    showSuccess,
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authState,
}))

vi.mock('@/stores/onboarding', () => ({
  useOnboardingStore: () => ({
    isCurrentStep,
    nextStep,
  }),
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

const statsWindow = {
  start_date: '2026-12-09', end_date: '2026-12-09',
  window_start: '2026-12-09T03:00:00Z', window_end: '2026-12-09T03:30:00Z', group_id: 0
}

const createGroup = (overrides: Partial<AdminGroup> = {}): AdminGroup => ({
  id: 1,
  name: 'Core Anthropic',
  description: null,
  platform: 'anthropic',
  rate_multiplier: 1,
  rpm_limit: 0,
  is_exclusive: false,
  status: 'active',
  subscription_type: 'standard',
  daily_limit_usd: null,
  weekly_limit_usd: null,
  monthly_limit_usd: null,
  allow_image_generation: false,
  image_rate_independent: false,
  image_rate_multiplier: 1,
  image_price_1k: null,
  image_price_2k: null,
  image_price_4k: null,
  image_price_8k: null,
  claude_code_only: false,
  fallback_group_id: null,
  fallback_group_id_on_invalid_request: null,
  allow_messages_dispatch: false,
  default_mapped_model: '',
  messages_dispatch_model_config: undefined,
  require_oauth_only: false,
  require_privacy_set: false,
  created_at: '2026-07-01T00:00:00Z',
  updated_at: '2026-07-01T00:00:00Z',
  model_routing: null,
  model_routing_enabled: false,
  mcp_xml_inject: true,
  supported_model_scopes: [],
  account_count: 3,
  active_account_count: 2,
  rate_limited_account_count: 1,
  model_allowlist: undefined,
  sort_order: 10,
  ...overrides,
})

const AppLayoutStub = {
  template: '<div><slot /></div>',
}

const TablePageLayoutStub = {
  template: `
    <div>
      <slot name="filters" />
      <slot name="table" />
      <slot name="pagination" />
    </div>
  `,
}

const DataTableStub = {
  props: ['columns', 'data'],
  emits: ['sort'],
  template: `
    <div>
      <div data-test="columns">{{ columns.map((col) => col.key).join(',') }}</div>
      <div data-test="rows">{{ data.map((row) => row.name).join(',') }}</div>
      <div v-for="column in columns" :key="column.key"><slot :name="'header-'+column.key" :column="column" /></div>
      <div v-if="data.length" data-test="usage-cell">
        <slot name="cell-usage" :row="data[0]" />
        <slot v-if="columns.some(c => c.key === 'cache_hit_rate')" name="cell-cache_hit_rate" :row="data[0]" />
      </div>
    </div>
  `,
}

const SelectStub = {
  props: ['modelValue', 'options', 'placeholder'],
  emits: ['update:modelValue', 'change'],
  template: `
    <select
      :value="modelValue"
      @change="$emit('update:modelValue', $event.target.value); $emit('change', options.find(option => String(option.value) === $event.target.value)?.value)"
    >
      <option v-for="option in options" :key="String(option.value)" :value="option.value">
        {{ option.label }}
      </option>
    </select>
  `,
}

const BaseDialogStub = {
  props: ['show'],
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
}

const IconStub = {
  props: ['name'],
  template: '<span data-test="icon">{{ name }}</span>',
}

const mountView = async () => {
  const wrapper = mount(GroupsView, {
    global: {
      stubs: {
        AppLayout: AppLayoutStub,
        TablePageLayout: TablePageLayoutStub,
        DataTable: DataTableStub,
        Pagination: true,
        BaseDialog: BaseDialogStub,
        ConfirmDialog: true,
        EmptyState: true,
        Select: SelectStub,
        PlatformIcon: true,
        Icon: IconStub,
        GroupCapacityBadge: true,
        GroupRateMultipliersModal: true,
        GroupRPMOverridesModal: true,
        VueDraggable: { template: '<div><slot /></div>' },
      },
    },
  })
  await flushPromises()
  return wrapper
}

const columnKeys = (wrapper: ReturnType<typeof mount>) =>
  wrapper.get('[data-test="columns"]').text().split(',').filter(Boolean)

const openColumnSettings = async (wrapper: ReturnType<typeof mount>) => {
  await wrapper.get('button[title="Column Settings"]').trigger('click')
}

const clickColumnToggle = async (wrapper: ReturnType<typeof mount>, label: string) => {
  const button = wrapper
    .findAll('button')
    .find((item) => item.text().includes(label))
  expect(button, `column toggle ${label}`).toBeTruthy()
  await button!.trigger('click')
  await flushPromises()
}

describe('admin GroupsView column settings', () => {
  beforeEach(() => {
    localStorage.clear()

    getCacheHitRate.mockReset().mockResolvedValue({ groups: [], stats_window: statsWindow })
    listGroups.mockReset()
    getAllGroups.mockReset()
    getModelAllowlistCandidates.mockReset()
    getUsageSummary.mockReset()
    getCapacitySummary.mockReset()
    getLiveCapability.mockReset()
    listAccounts.mockReset()
    showError.mockReset()
    showSuccess.mockReset()
    isCurrentStep.mockReset()
    nextStep.mockReset()
    authState.isSimpleMode = false

    listGroups.mockResolvedValue({
      items: [createGroup()],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1,
    })
    getAllGroups.mockResolvedValue([])
    getModelAllowlistCandidates.mockResolvedValue([])
    getUsageSummary.mockResolvedValue([])
    getCapacitySummary.mockResolvedValue([])
    getLiveCapability.mockResolvedValue({ supported: false })
    listAccounts.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20, pages: 0 })
    isCurrentStep.mockReturnValue(false)
  })

  it('sorts current page usage and real capacity without another request', async () => {
    listGroups.mockResolvedValue({ items: [createGroup({ id: 1, name: 'A' }), createGroup({ id: 2, name: 'B' })], total: 12, page: 1, page_size: 2, pages: 6 })
    getUsageSummary.mockResolvedValue([{ group_id: 1, today_cost: 2, yesterday_cost: 9, total_cost: 20 }, { group_id: 2, today_cost: 10, yesterday_cost: 1, total_cost: 11 }])
    getCapacitySummary.mockResolvedValue([{ group_id: 1, concurrency_used: 2, concurrency_max: 20 }, { group_id: 2, concurrency_used: 3, concurrency_max: 10 }])
    getCacheHitRate.mockResolvedValueOnce({ groups: [{ group_id: 1, requests: 7, total_tokens: 12345678, actual_cost: 2, cache_hit_rate: 80 }, { group_id: 2, cache_hit_rate: 50 }], stats_window: statsWindow })
    const wrapper = await mountView()
    try {
      const before = [listGroups, getUsageSummary, getCapacitySummary, getCacheHitRate].map(call => call.mock.calls.length)
      expect(wrapper.get('[data-test="rows"]').text()).toBe('A,B')
      expect(wrapper.get('[data-test="usage-cell"]').text()).toContain('12.35M')
      expect(wrapper.get('[data-test="usage-cell"]').text()).not.toContain('12,345,678')
      await wrapper.get('select[aria-label="Usage"]').setValue('today_cost')
      expect(wrapper.get('[data-test="rows"]').text()).toBe('B,A')
      await wrapper.get('select[aria-label="Usage"]').setValue('yesterday_cost')
      expect(wrapper.get('[data-test="rows"]').text()).toBe('A,B')
      await wrapper.get('select[aria-label="Capacity"]').setValue('concurrencyUsed')
      expect(wrapper.get('[data-test="rows"]').text()).toBe('B,A')
      await wrapper.get('button[aria-label="admin.usageTableStats.column (admin.sort.currentPage)"]').trigger('click')
      expect(wrapper.get('[data-test="rows"]').text()).toBe('A,B')
      expect(wrapper.text()).toContain('admin.sort.currentPage')
      expect([listGroups, getUsageSummary, getCapacitySummary, getCacheHitRate].map(call => call.mock.calls.length)).toEqual(before)
    } finally { wrapper.unmount() }
  })

  it('changes the stats window without reloading list, fees or capacity and reuses that window when paging', async () => {
    getCacheHitRate.mockResolvedValue({ groups: [{ group_id: 1, requests: 12, total_tokens: 321, actual_cost: 4, cache_hit_rate: 80 }], stats_window: statsWindow })
    const wrapper = await mountView()
    try {
      const vm = wrapper.vm as any
      expect(wrapper.get('[data-test="usage-cell"]').text()).toContain('<0.01M')
      expect(getCacheHitRate).toHaveBeenCalledTimes(1)
      const base = [listGroups, getUsageSummary, getCapacitySummary].map(fn => fn.mock.calls.length)
      getCacheHitRate.mockRejectedValueOnce(new Error('temporary read error'))
      await wrapper.get('[data-testid="group-stats-time"]').setValue('60')
      await flushPromises()
      expect([listGroups, getUsageSummary, getCapacitySummary].map(fn => fn.mock.calls.length)).toEqual(base)
      const failedRange = getCacheHitRate.mock.lastCall![0]
      expect(Date.parse(failedRange.end_time) - Date.parse(failedRange.start_time)).toBe(60 * 60_000)
      expect(wrapper.get('[role="alert"]').text()).toContain('temporary read error')
      await wrapper.get('[data-testid="retry-group-stats"]').trigger('click')
      await flushPromises()
      expect(getCacheHitRate).toHaveBeenLastCalledWith(failedRange)
      expect(wrapper.get('[data-test="usage-cell"]').text()).toContain('<0.01M')
      vm.handlePageChange(2)
      await flushPromises()
      expect(getCacheHitRate).toHaveBeenCalledTimes(3)
    } finally { wrapper.unmount() }
  })

  it('keeps a failed window retryable after passing through an empty page', async () => {
    getCacheHitRate.mockRejectedValueOnce(new Error('temporary read error'))
    const wrapper = await mountView()
    try {
      const vm = wrapper.vm as any
      expect(wrapper.find('[data-testid="retry-group-stats"]').exists()).toBe(true)
      listGroups.mockResolvedValueOnce({ items: [], total: 0, page: 1, page_size: 20, pages: 0 })
      vm.handleGroupFilterChange()
      await flushPromises()
      expect(wrapper.find('[data-testid="retry-group-stats"]').exists()).toBe(false)
      expect(getCacheHitRate).toHaveBeenCalledTimes(1)
      vm.handleGroupFilterChange()
      await flushPromises()
      await wrapper.get('[data-testid="retry-group-stats"]').trigger('click')
      await flushPromises()
      expect(getCacheHitRate).toHaveBeenCalledTimes(2)
      expect(wrapper.find('[data-testid="retry-group-stats"]').exists()).toBe(false)
    } finally { wrapper.unmount() }
  })

  it('reloads the same window after each group override is saved', async () => {
    const wrapper = await mountView()
    try {
      const range = getCacheHitRate.mock.lastCall![0]
      for (const name of ['GroupRateMultipliersModal', 'GroupRPMOverridesModal']) {
        wrapper.getComponent({ name }).vm.$emit('success')
        await flushPromises()
      }
      expect(getCacheHitRate).toHaveBeenCalledTimes(3)
      expect(getCacheHitRate).toHaveBeenLastCalledWith(range)
    } finally { wrapper.unmount() }
  })

  it('restores scoped numerator / existing capacity with yellow, zero and unavailable states', async () => {
    const wrapper = mount(GroupCapacityBadge, { props: { concurrencyUsed: 3, concurrencyMax: 20, sessionsUsed: 0, sessionsMax: 0, rpmUsed: 0, rpmMax: 0 } })
    try {
      const badge = () => wrapper.get('[data-testid="group-running-count"]')
      expect(badge().text().replace(/\s/g, '')).toBe('3/20')
      expect(badge().find('.bg-yellow-100').exists()).toBe(true)
      await badge().trigger('click')
      expect(wrapper.emitted('running')).toHaveLength(1)
      await wrapper.setProps({ concurrencyUsed: 0 })
      expect(badge().text().replace(/\s/g, '')).toBe('0/20')
      expect(badge().find('.bg-yellow-100').exists()).toBe(false)
      await wrapper.setProps({ concurrencyUsed: null })
      expect(badge().text().replace(/\s/g, '')).toBe('—/20')
      expect(badge().attributes('disabled')).toBeDefined()
    } finally { wrapper.unmount() }
  })

  it('initially requests public groups with display order before pagination', async () => {
    await mountView()
    expect(listGroups).toHaveBeenCalledWith(1, expect.any(Number), expect.objectContaining({
      is_exclusive: false, sort_by: 'display_order', sort_order: 'asc',
    }), expect.anything())
  })

  it('only fetches create model candidates while the create form is open', async () => {
    let resolveOld!: (models:string[])=>void
    getModelAllowlistCandidates.mockImplementationOnce(()=>new Promise(resolve=>{resolveOld=resolve})).mockResolvedValueOnce(['new-model'])
    const wrapper=await mountView()
    try {
      const vm=wrapper.vm as any
      expect(getModelAllowlistCandidates).not.toHaveBeenCalled()
      expect(getLiveCapability).toHaveBeenCalledTimes(1)
      vm.openCreateModal();await flushPromises()
      expect(getModelAllowlistCandidates).toHaveBeenCalledTimes(1)
      expect(getModelAllowlistCandidates).toHaveBeenLastCalledWith(0,'anthropic')
      vm.createForm.platform='openai';await flushPromises()
      expect(getModelAllowlistCandidates).toHaveBeenCalledTimes(2)
      expect(getModelAllowlistCandidates).toHaveBeenLastCalledWith(0,'openai')
      vm.closeCreateModal();await flushPromises()
      resolveOld(['stale-model']);await flushPromises()
      expect(getModelAllowlistCandidates).toHaveBeenCalledTimes(2)
      expect(vm.createModelAllowlistState.items).toEqual([])
    } finally {wrapper.unmount()}
  })

  it('does not call advanced group APIs or expose the exclusive filter in simple mode', async () => {
    authState.isSimpleMode = true
    const wrapper = await mountView()

    expect(getLiveCapability).not.toHaveBeenCalled()
    expect(getModelAllowlistCandidates).not.toHaveBeenCalled()
    expect(getUsageSummary).not.toHaveBeenCalled()
    expect(getCapacitySummary).not.toHaveBeenCalled()
    expect(listGroups).toHaveBeenCalledWith(
      expect.any(Number),
      expect.any(Number),
      expect.objectContaining({ is_exclusive: undefined }),
      expect.anything(),
    )
    expect(wrapper.find('select').text()).not.toContain('admin.groups.allGroups')
  })

  afterEach(() => {
    localStorage.clear()
  })

  it('hides the id column by default while keeping other group columns visible', async () => {
    const wrapper = await mountView()

    expect(columnKeys(wrapper)).toEqual([
      'name',
      'platform',
      'billing_type',
      'rate_multiplier',
      'is_exclusive',
      'account_count',
      'capacity',
      'usage',
      'cache_hit_rate',
      'status',
      'actions',
    ])
    expect(localStorage.getItem('group-hidden-columns')).toBe(JSON.stringify(['id']))
    expect(localStorage.getItem('group-column-settings-version')).toBe('2')
  })

  it('applies saved hidden columns on mount and ignores unknown keys', async () => {
    localStorage.setItem(
      'group-hidden-columns',
      JSON.stringify(['usage', 'capacity', 'removed_column', 'name', 'actions']),
    )
    localStorage.setItem('group-column-settings-version', '2')

    const wrapper = await mountView()

    expect(columnKeys(wrapper)).toEqual([
      'name',
      'id',
      'platform',
      'billing_type',
      'rate_multiplier',
      'is_exclusive',
      'account_count',
      'cache_hit_rate',
      'status',
      'actions',
    ])
  })

  it('auto-hides id for existing saved column prefs after version bump', async () => {
    localStorage.setItem('group-hidden-columns', JSON.stringify(['usage']))
    // No version key → treated as version 1, migrate to 2 and hide id.

    const wrapper = await mountView()

    expect(columnKeys(wrapper)).toEqual([
      'name',
      'platform',
      'billing_type',
      'rate_multiplier',
      'is_exclusive',
      'account_count',
      'capacity',
      'cache_hit_rate',
      'status',
      'actions',
    ])
    expect(JSON.parse(localStorage.getItem('group-hidden-columns')!)).toEqual(
      expect.arrayContaining(['usage', 'id']),
    )
    expect(localStorage.getItem('group-column-settings-version')).toBe('2')
  })

  it('toggles a column and persists hidden column keys', async () => {
    const wrapper = await mountView()

    await openColumnSettings(wrapper)
    await clickColumnToggle(wrapper, 'Usage')

    expect(columnKeys(wrapper)).toEqual([
      'name',
      'platform',
      'billing_type',
      'rate_multiplier',
      'is_exclusive',
      'account_count',
      'capacity',
      'cache_hit_rate',
      'status',
      'actions',
    ])
    expect(JSON.parse(localStorage.getItem('group-hidden-columns')!)).toEqual(
      expect.arrayContaining(['id', 'usage']),
    )
  })

  it('can show the id column from column settings', async () => {
    const wrapper = await mountView()

    await openColumnSettings(wrapper)
    await clickColumnToggle(wrapper, 'ID')

    expect(columnKeys(wrapper)).toEqual([
      'name',
      'id',
      'platform',
      'billing_type',
      'rate_multiplier',
      'is_exclusive',
      'account_count',
      'capacity',
      'usage',
      'cache_hit_rate',
      'status',
      'actions',
    ])
    expect(localStorage.getItem('group-hidden-columns')).toBe(JSON.stringify([]))
  })

  it('skips usage and capacity fetches until consuming columns are shown', async () => {
    localStorage.setItem(
      'group-hidden-columns',
      JSON.stringify(['billing_type', 'usage', 'capacity']),
    )

    const wrapper = await mountView()

    expect(getUsageSummary).not.toHaveBeenCalled()
    expect(getCapacitySummary).not.toHaveBeenCalled()

    await openColumnSettings(wrapper)
    await clickColumnToggle(wrapper, 'Usage')
    expect(getUsageSummary).toHaveBeenCalledTimes(1)
    expect(getUsageSummary).toHaveBeenCalledWith()
    expect(getCapacitySummary).not.toHaveBeenCalled()

    await clickColumnToggle(wrapper, 'Capacity')
    expect(getUsageSummary).toHaveBeenCalledTimes(1)
    expect(getCapacitySummary).toHaveBeenCalledTimes(1)
  })

  it('renders yesterday usage between today and total', async () => {
    getUsageSummary.mockResolvedValue([
      { group_id: 1, today_cost: 1.25, yesterday_cost: 2.5, total_cost: 9.75 },
    ])

    const wrapper = await mountView()
    const text = wrapper.get('[data-test="usage-cell"]').text()

    expect(text).toContain('Today$1.25')
    expect(text).toContain('Yesterday$2.50')
    expect(text).toContain('Total$9.75')
    expect(text.indexOf('Today')).toBeLessThan(text.indexOf('Yesterday'))
    expect(text.indexOf('Yesterday')).toBeLessThan(text.indexOf('Total'))
  })
})

it.each([false, true])('keeps the complete cache-rate column order in simple mode %s', async (simple) => {
  authState.isSimpleMode = simple
  const wrapper = await mountView(); await flushPromises()
  const keys = (wrapper.vm as any).allColumns.map((c: { key: string }) => c.key)
  expect(keys).toEqual(simple ? ['name','id','platform','account_count','cache_hit_rate','status','actions'] : ['name','id','platform','billing_type','rate_multiplier','is_exclusive','account_count','capacity','usage','cache_hit_rate','status','actions'])
  expect(new Set(keys).size).toBe(keys.length)
  expect((wrapper.vm as any).hiddenColumns.has('cache_hit_rate')).toBe(false)
  wrapper.unmount(); authState.isSimpleMode = false
})
