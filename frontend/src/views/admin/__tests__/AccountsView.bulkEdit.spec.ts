import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import AccountsView from '../AccountsView.vue'
import { captureBillingProjection } from '@/utils/upstreamBillingProjection'

const {
  listAccounts,
  listWithEtag,
  getUpstreamBillingRatesWithEtag,
  getBatchTodayStats,
  getUpstreamBillingProbeSettings,
  getAllProxies,
  getAllGroups,
  probeUpstreamBilling,
  probeUpstreamBillingBatch,
  showError,
  showSuccess
} = vi.hoisted(() => ({
  listAccounts: vi.fn(),
  listWithEtag: vi.fn(),
  getUpstreamBillingRatesWithEtag: vi.fn(),
  getBatchTodayStats: vi.fn(),
  getUpstreamBillingProbeSettings: vi.fn(),
  getAllProxies: vi.fn(),
  getAllGroups: vi.fn(),
  probeUpstreamBilling: vi.fn(),
  probeUpstreamBillingBatch: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn()
}))

// Exercise the existing registered compact callback without activating its
// dormant production timer or changing admin page request frequency.
const billingTestTimers = vi.hoisted(() => ({ compact: undefined as (() => void) | undefined }))
vi.mock('@vueuse/core', async () => {
  const actual = await vi.importActual<typeof import('@vueuse/core')>('@vueuse/core')
  return {
    ...actual,
    useIntervalFn: (callback: () => void, interval: any, options: any) => {
      if (interval === 5 * 60_000) billingTestTimers.compact = callback
      return actual.useIntervalFn(callback, interval, options)
    }
  }
})

vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: { getCacheHitRate: vi.fn().mockResolvedValue({ items: [] }) },
    accounts: {
      list: listAccounts,
      listWithEtag,
      getUpstreamBillingRatesWithEtag,
      getBatchTodayStats,
      getUpstreamBillingProbeSettings,
      delete: vi.fn(),
      batchClearError: vi.fn(),
      batchRefresh: vi.fn(),
      probeUpstreamBilling,
      probeUpstreamBillingBatch,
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
    showError,
    showSuccess,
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

const DataTableStub = {
  props: ['columns', 'data'],
  template: `
    <div data-test="data-table">
      <span v-for="column in columns" :key="column.key" data-test="column-key">{{ column.key }}</span>
      <div v-for="row in data" :key="row.id">
        <div data-test="select-row"><slot name="cell-select" :row="row" /></div>
        <slot name="cell-created_at" :value="row.created_at" :row="row" />
        <div data-test="account-rate"><slot name="cell-rate_multiplier" :row="row" /></div>
      </div>
    </div>
  `
}

const ProbeDataTableStub = {
  props: ['data'],
  template: `
    <div>
      <div v-for="row in data" :key="row.id">
        <div data-test="account-rate"><slot name="cell-rate_multiplier" :row="row" /></div>
        <slot name="cell-upstream_billing_rate" :row="row" />
      </div>
    </div>
  `
}

const AccountBulkActionsBarStub = {
  props: ['selectedIds'],
  emits: ['probe-upstream-billing'],
  template: `
    <div>
      <button data-test="probe-upstream-billing" @click="$emit('probe-upstream-billing')">probe</button>
    </div>
  `
}

const PaginationStub = {
  emits: ['update:page'],
  template: '<button data-test="next-page" @click="$emit(\'update:page\', 2)">next</button>'
}

const BulkEditAccountModalStub = {
  props: ['show', 'target'],
  template: '<div data-test="bulk-edit-modal" :data-show="String(show)" :data-target-mode="target?.mode ?? \'\'"></div>'
}

const BillingDataTableStub = {
  props: ['data'],
  template: '<div><div v-for="row in data" :key="row.id"><div data-test="select-row"><slot name="cell-select" :row="row" /></div><slot name="cell-upstream_billing_rate" :row="row" /></div></div>'
}
const BillingEditStub = { name: 'EditAccountModal', emits: ['updated'], template: '<div />' }
const billingSnapshot = (group: string, time = '2026-12-02T06:00:00Z') => ({
  status: 'ok', data: { object: 'newapi.public_group_billing', schema_version: 1, billing_scope: 'newapi_public_group', group_name: group, group_rate_multiplier: 0.5, observed_at: time },
  received_at: time, fresh_until: '2026-12-03T06:00:00Z', last_attempt_at: time, next_probe_at: '2026-12-02T18:00:00Z'
})
const billingAccount = (group: string, snapshot: any = billingSnapshot(group)) => ({
  id: 7, name: 'upstream', platform: 'openai', type: 'apikey', status: 'active', schedulable: true, rate_multiplier: 0.25,
  created_at: '2026-12-02T00:00:00Z', updated_at: '2026-12-02T00:00:00Z',
  extra: { upstream_newapi_group: group, upstream_billing_probe_enabled: true, upstream_billing_probe: snapshot }
})
const billingPage = (row: any) => ({ items: [row], total: 1, page: 1, page_size: 20, pages: 1 })
const compactResult = (row: any, etag: string) => ({
  notModified: false, etag, data: billingPage({ account_id: row.id, upstream_newapi_group: row.extra.upstream_newapi_group, snapshot: row.extra.upstream_billing_probe })
})
const mountBillingView = () => mount(AccountsView, { global: { stubs: {
  Teleport: true, AppLayout: { template: '<div><slot /></div>' }, TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
  DataTable: BillingDataTableStub, AccountBulkActionsBar: AccountBulkActionsBarStub, AccountTableActions: { template: '<div><slot name="after" /></div>' },
  AccountTableFilters: true, AccountActionMenu: true, Pagination: true, ConfirmDialog: true, ImportDataModal: true, ReAuthAccountModal: true,
  AccountTestModal: true, AccountStatsModal: true, ScheduledTestsPanel: true, SyncFromCrsModal: true, TempUnschedStatusModal: true, ErrorPassthroughRulesModal: true,
  TLSFingerprintProfilesModal: true, CreateAccountModal: true, EditAccountModal: BillingEditStub, BulkEditAccountModal: true, PlatformTypeBadge: true, AccountCapacityCell: true,
  AccountStatusIndicator: true, AccountTodayStatsCell: true, AccountGroupsCell: true, AccountUsageCell: true, Icon: true
} } })
const displayedBilling = (wrapper: ReturnType<typeof mountBillingView>) => (wrapper.getComponent(BillingDataTableStub).props('data') as any[])[0]

describe('admin AccountsView bulk edit scope', () => {
  beforeEach(() => {
    localStorage.clear()

    listAccounts.mockReset()
    listWithEtag.mockReset()
    getUpstreamBillingRatesWithEtag.mockReset()
    getBatchTodayStats.mockReset()
    getUpstreamBillingProbeSettings.mockReset()
    getAllProxies.mockReset()
    getAllGroups.mockReset()
    probeUpstreamBilling.mockReset()
    probeUpstreamBillingBatch.mockReset()
    showError.mockReset()
    showSuccess.mockReset()

    listAccounts.mockResolvedValue({
      items: [],
      total: 0,
      page: 1,
      page_size: 20,
      pages: 0
    })
    listWithEtag.mockResolvedValue({
      notModified: true,
      etag: null,
      data: null
    })
    getUpstreamBillingRatesWithEtag.mockResolvedValue({
      notModified: true,
      etag: null,
      data: null
    })
    getBatchTodayStats.mockResolvedValue({ stats: {} })
    getUpstreamBillingProbeSettings.mockResolvedValue({ enabled: true, interval_minutes: 30 })
    getAllProxies.mockResolvedValue([])
    getAllGroups.mockResolvedValue([])
    probeUpstreamBilling.mockResolvedValue({})
    probeUpstreamBillingBatch.mockResolvedValue([])
  })

  afterEach(() => vi.useRealTimers())

  it('clears an explicitly unconfirmed group after a single or batch manual result without an extra compact request', async () => {
    listAccounts.mockResolvedValue(billingPage(billingAccount('fixed')))
    const wrapper = mountBillingView()
    await flushPromises()
    probeUpstreamBilling.mockResolvedValue({ account_id: 7, upstream_newapi_group: '', error: 'unconfirmed' })
    await wrapper.get('[data-testid="upstream-billing-probe"]').trigger('click')
    await flushPromises()
    expect(displayedBilling(wrapper).extra.upstream_newapi_group).toBe('')
    expect(displayedBilling(wrapper).extra.upstream_billing_probe).toBeUndefined()
    expect(showError).toHaveBeenCalledWith('unconfirmed')
    expect(getUpstreamBillingRatesWithEtag).not.toHaveBeenCalled()
    // Reload a known group, then exercise the real bulk-selection action.
    await wrapper.get('[data-testid="account-refresh-trigger"]').trigger('click')
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    await flushPromises()
    probeUpstreamBillingBatch.mockResolvedValue([{ account_id: 7, upstream_newapi_group: '', error: 'unconfirmed' }])
    await wrapper.get('[data-test="select-row"] input').trigger('change')
    await wrapper.get('[data-test="probe-upstream-billing"]').trigger('click')
    await flushPromises()
    expect(displayedBilling(wrapper).extra.upstream_newapi_group).toBe('')
    expect(displayedBilling(wrapper).extra.upstream_billing_probe).toBeUndefined()
    expect(showError.mock.calls.at(-1)?.[0]).toContain('newAPIUnconfirmedAction')
    expect(getUpstreamBillingRatesWithEtag).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('does not let a stale full reload override a later manual result', async () => {
    listAccounts.mockResolvedValueOnce(billingPage(billingAccount('old')))
    let finishFull!: (data: any) => void
    listAccounts.mockImplementationOnce(() => new Promise(resolve => { finishFull = resolve }))
    let finishProbe!: (data: any) => void
    probeUpstreamBilling.mockImplementationOnce(() => new Promise(resolve => { finishProbe = resolve }))
    const wrapper = mountBillingView()
    await flushPromises()
    await wrapper.get('[data-testid="upstream-billing-probe"]').trigger('click')
    await wrapper.get('[data-testid="account-refresh-trigger"]').trigger('click')
    await wrapper.get('[data-test="manual-refresh"]').trigger('click')
    finishProbe({ account_id: 7, upstream_newapi_group: 'new', snapshot: billingSnapshot('new') })
    await flushPromises()
    finishFull(billingPage({ ...billingAccount('old'), name: 'other fields updated' }))
    await flushPromises()
    expect(displayedBilling(wrapper).extra.upstream_newapi_group).toBe('new')
    expect(displayedBilling(wrapper).name).toBe('other fields updated')
    expect(displayedBilling(wrapper).rate_multiplier).toBe(0.25)
    wrapper.unmount()
  })

  it('does not accept stale compact data or revive its ETag after a newer incremental full read', async () => {
    vi.useFakeTimers()
    localStorage.setItem('account-auto-refresh', JSON.stringify({ enabled: true, interval_seconds: 5 }))
    listAccounts.mockResolvedValue(billingPage(billingAccount('a')))
    const wrapper = mountBillingView()
    await flushPromises()
    getUpstreamBillingRatesWithEtag.mockResolvedValueOnce(compactResult(billingAccount('a'), 'tag-a'))
    billingTestTimers.compact?.()
    await flushPromises()
    let finishCompact!: (data: any) => void
    getUpstreamBillingRatesWithEtag.mockImplementationOnce(() => new Promise(resolve => { finishCompact = resolve }))
    billingTestTimers.compact?.()
    expect(getUpstreamBillingRatesWithEtag.mock.calls.at(-1)?.[3]?.etag).toBe('tag-a')
    listWithEtag.mockResolvedValueOnce({ notModified: false, etag: 'full-b', data: billingPage(billingAccount('b')) })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(displayedBilling(wrapper).extra.upstream_newapi_group).toBe('b')
    finishCompact(compactResult(billingAccount('a'), 'stale-tag'))
    await flushPromises()
    expect(displayedBilling(wrapper).extra.upstream_newapi_group).toBe('b')
    getUpstreamBillingRatesWithEtag.mockResolvedValueOnce(compactResult(billingAccount('b'), 'tag-b'))
    billingTestTimers.compact?.()
    expect(getUpstreamBillingRatesWithEtag.mock.calls.at(-1)?.[3]?.etag).toBeNull()
    await flushPromises()
    getUpstreamBillingRatesWithEtag.mockImplementationOnce(() => new Promise(resolve => { finishCompact = resolve }))
    billingTestTimers.compact?.()
    expect(getUpstreamBillingRatesWithEtag.mock.calls.at(-1)?.[3]?.etag).toBe('tag-b')
    listWithEtag.mockResolvedValueOnce({ notModified: false, etag: 'full-c', data: billingPage(billingAccount('c')) })
    await vi.advanceTimersByTimeAsync(6000)
    await flushPromises()
    expect(displayedBilling(wrapper).extra.upstream_newapi_group).toBe('c')
    finishCompact({ notModified: true, etag: 'tag-b', data: null })
    await flushPromises()
    billingTestTimers.compact?.()
    expect(getUpstreamBillingRatesWithEtag.mock.calls.at(-1)?.[3]?.etag).toBeNull()
    wrapper.unmount()
  })

  it('applies an explicit edit disable and preserves the registered group and cost', async () => {
    listAccounts.mockResolvedValue(billingPage(billingAccount('fixed')))
    const wrapper = mountBillingView()
    await flushPromises()
    const row = displayedBilling(wrapper)
    wrapper.getComponent(BillingEditStub).vm.$emit('updated', {
      ...row, rate_multiplier: 0.8, extra: { upstream_newapi_group: 'fixed', upstream_billing_probe_enabled: false }
    }, { enabled: false, capture: captureBillingProjection(row.extra) })
    await flushPromises()
    expect(displayedBilling(wrapper).rate_multiplier).toBe(0.8)
    expect(displayedBilling(wrapper).extra.upstream_newapi_group).toBe('fixed')
    expect(displayedBilling(wrapper).extra.upstream_billing_probe).toBeUndefined()
    wrapper.unmount()
  })

  it('opens filtered-results bulk edit from the top menu without showing a selection bar', async () => {
    listAccounts.mockResolvedValue({ items: [], total: 13, page: 1, page_size: 20, pages: 1 })
    const wrapper = mount(AccountsView, {
      global: {
        stubs: {
          Teleport: true,
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: true,
          ConfirmDialog: true,
          AccountTableActions: { template: '<div><slot name="beforeCreate" /><slot name="after" /></div>' },
          AccountTableFilters: { template: '<div></div>' },
          AccountBulkActionsBar: AccountBulkActionsBarStub,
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
          BulkEditAccountModal: BulkEditAccountModalStub,
          PlatformTypeBadge: true,
          AccountCapacityCell: true,
          AccountStatusIndicator: true,
          AccountTodayStatsCell: true,
          AccountGroupsCell: true,
          AccountUsageCell: true,
          Icon: true
        }
      }
    })

    await flushPromises()
    expect(wrapper.findComponent(AccountBulkActionsBarStub).exists()).toBe(false)
    await wrapper.get('[data-testid="account-tools-trigger"]').trigger('click')
    await wrapper.get('[data-testid="account-bulk-edit-filtered"]').trigger('click')
    await flushPromises()

    expect(wrapper.get('[data-test="bulk-edit-modal"]').attributes('data-show')).toBe('true')
    expect(wrapper.get('[data-test="bulk-edit-modal"]').attributes('data-target-mode')).toBe('filtered')
  })

  it('renders the created_at column by default', async () => {
    listAccounts.mockResolvedValue({
      items: [
        {
          id: 1,
          name: 'test-account',
          platform: 'anthropic',
          type: 'oauth',
          status: 'active',
          schedulable: true,
          created_at: '2026-03-07T10:00:00Z',
          updated_at: '2026-03-07T10:00:00Z'
        }
      ],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1
    })

    const wrapper = mount(AccountsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: true,
          ConfirmDialog: true,
          AccountTableActions: { template: '<div><slot name="beforeCreate" /><slot name="after" /></div>' },
          AccountTableFilters: { template: '<div></div>' },
          AccountBulkActionsBar: AccountBulkActionsBarStub,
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
          BulkEditAccountModal: BulkEditAccountModalStub,
          PlatformTypeBadge: true,
          AccountCapacityCell: true,
          AccountStatusIndicator: true,
          AccountTodayStatsCell: true,
          AccountGroupsCell: true,
          AccountUsageCell: true,
          Icon: true
        }
      }
    })

    await flushPromises()

    const columnKeys = wrapper.findAll('[data-test="column-key"]').map(node => node.text())
    expect(columnKeys).toContain('created_at')
    const columns = wrapper.getComponent(DataTableStub).props('columns') as Array<{ key: string; label: string; sortable: boolean }>
    expect(columns.find(column => column.key === 'created_at')).toMatchObject({
      label: 'admin.accounts.columns.createdAt',
      sortable: true
    })
  })

  it('passes the loaded global probe state to every upstream billing cell', async () => {
    listAccounts.mockResolvedValue({
      items: [
        {
          id: 1,
          name: 'upstream',
          platform: 'openai',
          type: 'apikey',
          status: 'active',
          schedulable: true,
          created_at: '2026-07-13T00:00:00Z',
          updated_at: '2026-07-13T00:00:00Z'
        }
      ],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1
    })
    getUpstreamBillingProbeSettings.mockResolvedValue({ enabled: false, interval_minutes: 30 })

    const wrapper = mount(AccountsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: { template: '<div><slot name="table" /></div>' },
          DataTable: {
            props: ['data'],
            template: '<div><div v-for="row in data" :key="row.id"><slot name="cell-upstream_billing_rate" :row="row" /></div></div>'
          },
          UpstreamBillingRateCell: {
            props: ['globalProbeEnabled'],
            template: '<span data-test="upstream-billing-cell" :data-global-enabled="String(globalProbeEnabled)"></span>'
          },
          Pagination: true,
          ConfirmDialog: true,
          AccountTableActions: true,
          AccountTableFilters: true,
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
          AccountTodayStatsCell: true,
          AccountGroupsCell: true,
          AccountUsageCell: true,
          Icon: true
        }
      }
    })

    await flushPromises()

    expect(getUpstreamBillingProbeSettings).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="upstream-billing-cell"]').attributes('data-global-enabled')).toBe('false')
  })

  it('submits selected account IDs from every page for backend eligibility checks', async () => {
    const account = (id: number) => ({
      id,
      name: `account-${id}`,
      platform: 'openai',
      type: 'apikey',
      status: 'active',
      schedulable: true,
      created_at: '2026-07-13T00:00:00Z',
      updated_at: '2026-07-13T00:00:00Z'
    })
    listAccounts
      .mockResolvedValueOnce({ items: [account(7)], total: 2, page: 1, page_size: 1, pages: 2 })
      .mockResolvedValueOnce({ items: [account(11)], total: 2, page: 2, page_size: 1, pages: 2 })

    const wrapper = mount(AccountsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: { template: '<div><slot name="table" /><slot name="pagination" /></div>' },
          DataTable: DataTableStub,
          Pagination: PaginationStub,
          ConfirmDialog: true,
          AccountTableActions: true,
          AccountTableFilters: true,
          AccountBulkActionsBar: AccountBulkActionsBarStub,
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
          BulkEditAccountModal: BulkEditAccountModalStub,
          PlatformTypeBadge: true,
          AccountCapacityCell: true,
          AccountStatusIndicator: true,
          AccountTodayStatsCell: true,
          AccountGroupsCell: true,
          AccountUsageCell: true,
          Icon: true
        }
      }
    })

    await flushPromises()
    await wrapper.get('[data-test="select-row"] input').trigger('change')
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="select-row"] input').trigger('change')
    await wrapper.get('[data-test="probe-upstream-billing"]').trigger('click')
    await flushPromises()

    expect(probeUpstreamBillingBatch).toHaveBeenCalledWith([7, 11])
  })

  it('updates the current page locally after a batch probe', async () => {
    const account = (id: number, rateMultiplier: number) => ({
      id,
      name: `account-${id}`,
      platform: 'openai',
      type: 'apikey',
      status: 'active',
      schedulable: true,
      rate_multiplier: rateMultiplier,
      created_at: '2026-07-13T00:00:00Z',
      updated_at: '2026-07-13T00:00:00Z'
    })
    listAccounts
      .mockResolvedValueOnce({ items: [account(7, 0.25)], total: 2, page: 1, page_size: 1, pages: 2 })
      .mockResolvedValueOnce({ items: [account(11, 0.25)], total: 2, page: 2, page_size: 1, pages: 2 })
      .mockResolvedValueOnce({ items: [account(11, 0.065)], total: 2, page: 2, page_size: 1, pages: 2 })
    probeUpstreamBillingBatch.mockResolvedValue([
      {
        account_id: 11,
        snapshot: {
          status: 'ok',
          data: { effective_rate_multiplier: 0.065 },
          synced_rate_multiplier: 0.065,
          last_attempt_at: '2026-07-13T00:00:00Z',
          next_probe_at: '2026-07-13T00:30:00Z'
        }
      }
    ])

    const wrapper = mount(AccountsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: { template: '<div><slot name="table" /><slot name="pagination" /></div>' },
          DataTable: DataTableStub,
          AccountBulkActionsBar: AccountBulkActionsBarStub,
          AccountTableActions: true,
          AccountTableFilters: true,
          AccountActionMenu: true,
          Pagination: PaginationStub,
          ConfirmDialog: true,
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
          BulkEditAccountModal: BulkEditAccountModalStub,
          PlatformTypeBadge: true,
          AccountCapacityCell: true,
          AccountStatusIndicator: true,
          AccountTodayStatsCell: true,
          AccountGroupsCell: true,
          AccountUsageCell: true,
          Icon: true
        }
      }
    })

    await flushPromises()
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="select-row"] input').trigger('change')
    await wrapper.get('[data-test="probe-upstream-billing"]').trigger('click')
    await flushPromises()

    expect(probeUpstreamBillingBatch).toHaveBeenCalledWith([11])
    expect(listAccounts).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-test="account-rate"]').text()).toBe('0.065x')
  })

  it('does not report a successful batch probe as failed when reconciliation is skipped', async () => {
    const account = {
      id: 7,
      name: 'account-7',
      platform: 'openai',
      type: 'apikey',
      status: 'active',
      schedulable: true,
      rate_multiplier: 0.25,
      created_at: '2026-07-13T00:00:00Z',
      updated_at: '2026-07-13T00:00:00Z'
    }
    listAccounts
      .mockResolvedValueOnce({ items: [account], total: 1, page: 1, page_size: 20, pages: 1 })
    probeUpstreamBillingBatch.mockResolvedValue([
      {
        account_id: 7,
        snapshot: {
          status: 'ok',
          data: { effective_rate_multiplier: 0.065 },
          last_attempt_at: '2026-07-13T00:00:00Z',
          next_probe_at: '2026-07-13T00:30:00Z'
        }
      }
    ])
    const consoleError = vi.spyOn(console, 'error').mockImplementation(() => {})

    const wrapper = mount(AccountsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: { template: '<div><slot name="table" /></div>' },
          DataTable: DataTableStub,
          AccountBulkActionsBar: AccountBulkActionsBarStub,
          AccountTableActions: true,
          AccountTableFilters: true,
          AccountActionMenu: true,
          Pagination: true,
          ConfirmDialog: true,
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
          BulkEditAccountModal: BulkEditAccountModalStub,
          PlatformTypeBadge: true,
          AccountCapacityCell: true,
          AccountStatusIndicator: true,
          AccountTodayStatsCell: true,
          AccountGroupsCell: true,
          AccountUsageCell: true,
          Icon: true
        }
      }
    })

    await flushPromises()
    await wrapper.get('[data-test="select-row"] input').trigger('change')
    await wrapper.get('[data-test="probe-upstream-billing"]').trigger('click')
    await flushPromises()

    expect(showError).not.toHaveBeenCalled()
    expect(showSuccess).toHaveBeenCalledWith('admin.accounts.upstreamBilling.batchCompleted')
    consoleError.mockRestore()
  })

  it('updates the account row after a successful single-account probe', async () => {
    const account = (rateMultiplier: number) => ({
      id: 7,
      name: 'account-7',
      platform: 'openai',
      type: 'apikey',
      status: 'active',
      schedulable: true,
      rate_multiplier: rateMultiplier,
      extra: { upstream_billing_probe_enabled: true },
      created_at: '2026-07-13T00:00:00Z',
      updated_at: '2026-07-13T00:00:00Z'
    })
    listAccounts
      .mockResolvedValueOnce({ items: [account(0.25)], total: 1, page: 1, page_size: 20, pages: 1 })
      .mockResolvedValueOnce({ items: [account(0.065)], total: 1, page: 1, page_size: 20, pages: 1 })
    probeUpstreamBilling.mockResolvedValue({
      account_id: 7,
      snapshot: {
        status: 'ok',
        data: { effective_rate_multiplier: 0.065 },
        synced_rate_multiplier: 0.065,
        last_attempt_at: '2026-07-13T00:00:00Z',
        next_probe_at: '2026-07-13T00:30:00Z'
      }
    })

    const wrapper = mount(AccountsView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: { template: '<div><slot name="table" /></div>' },
          DataTable: ProbeDataTableStub,
          AccountBulkActionsBar: true,
          AccountTableActions: true,
          AccountTableFilters: true,
          AccountActionMenu: true,
          Pagination: true,
          ConfirmDialog: true,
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
          AccountTodayStatsCell: true,
          AccountGroupsCell: true,
          AccountUsageCell: true,
          Icon: true
        }
      }
    })

    await flushPromises()
    await wrapper.get('[data-testid="upstream-billing-probe"]').trigger('click')
    await flushPromises()

    expect(probeUpstreamBilling).toHaveBeenCalledWith(7)
    expect(listAccounts).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="account-rate"]').text()).toBe('0.065x')
  })
})

vi.mock('@/composables/useCacheHitRateDefaultRange', () => ({ useCacheHitRateDefaultRange: () => ({ dates: { value: { start: '2026-10-26', end: '2026-10-26' } } }) }))
