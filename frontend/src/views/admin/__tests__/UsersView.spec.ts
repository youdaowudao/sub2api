import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'

import type { AdminUser } from '@/types'
import UsersView from '../UsersView.vue'

const {
  listUsers,
  toggleStatus,
  deleteUser,
  showError,
  showSuccess,
  getAllGroups,
  getBatchUsersUsage,
  listEnabledDefinitions,
  getBatchUserAttributes,
  listAuditLogs,
  listIPRelatedUsers,
  geoFetch,
  appendRegistrationIPBlacklist
} = vi.hoisted(() => ({
  listUsers: vi.fn(),
  toggleStatus: vi.fn(),
  deleteUser: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
  getAllGroups: vi.fn(),
  getBatchUsersUsage: vi.fn(),
  listEnabledDefinitions: vi.fn(),
  getBatchUserAttributes: vi.fn(),
  listAuditLogs: vi.fn(),
  listIPRelatedUsers: vi.fn(),
  geoFetch: vi.fn(),
  appendRegistrationIPBlacklist: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    users: {
      list: listUsers,
      toggleStatus,
      delete: deleteUser
    },
    groups: {
      getAllOptions: getAllGroups
    },
    dashboard: {
      getBatchUsersUsage
    },
    userAttributes: {
      listEnabledDefinitions,
      getBatchUserAttributes
    },
    audit: { list: listAuditLogs, listIPRelatedUsers },
    settings: { appendRegistrationIPBlacklist }
  }
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError,
    showSuccess
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      locale: { value: 'zh-CN' },
      t: (key: string, params?: { count?: number }) =>
        params?.count === undefined ? key : `${key}:${params.count}`
    })
  }
})

const createAdminUser = (overrides: Partial<AdminUser> = {}): AdminUser => ({
  id: 42,
  username: 'scoped-user',
  email: 'scoped@example.com',
  role: 'user',
  balance: 0,
  concurrency: 1,
  status: 'active',
  allowed_groups: [],
  balance_notify_enabled: false,
  balance_notify_threshold: null,
  balance_notify_extra_emails: [],
  created_at: '2026-04-17T00:00:00Z',
  updated_at: '2026-04-17T00:00:00Z',
  notes: '',
  last_active_at: '2026-04-16T02:00:00Z',
  last_used_at: '2026-04-17T02:00:00Z',
  current_concurrency: 0,
  ...overrides
})

const DataTableStub = {
  props: ['columns', 'data', 'selectedKeys', 'controlledSort', 'sortSummary'],
  emits: ['sort', 'update:selectedKeys'],
  template: `
    <div>
      <div data-test="columns">{{ columns.map(col => col.key).join(',') }}</div>
      <div v-if="controlledSort" data-test="applied-sort">{{ controlledSort.key }}:{{ controlledSort.order }}</div>
      <div data-test="sort-summary">{{ sortSummary }}</div>
      <div data-test="row-order">{{ data.map(row => row.email).join(',') }}</div>
      <div data-test="row-state">{{ data.map(row => [row.id, row.status, row.current_concurrency].join(':')).join(',') }}</div>
      <div data-test="selected-keys">{{ (selectedKeys || []).join(',') }}</div>
      <button data-test="sort-last-used" @click="$emit('sort', 'last_used_at', 'desc')">sort</button>
      <button
        v-for="row in data"
        :key="'select-' + row.id"
        :data-test="'select-' + row.id"
        @click="$emit('update:selectedKeys', Array.from(new Set([...(selectedKeys || []), row.id])))"
      >
        select
      </button>
      <template v-for="col in columns" :key="col.key">
        <slot :name="'header-' + col.key" :column="col" />
      </template>
      <div v-for="row in data" :key="row.id">
        <div :data-test="'email-' + row.id"><slot name="cell-email" :row="row" :value="row.email" /></div>
        <slot name="cell-last_used_at" :value="row.last_used_at" :row="row" />
        <slot name="cell-balance" :value="row.balance" :row="row" />
        <div :data-test="'actions-' + row.id"><slot name="cell-actions" :row="row" /></div>
      </div>
    </div>
  `
}

const PaginationStub = {
  emits: ['update:page'],
  template: '<button data-test="next-page" @click="$emit(\'update:page\', 2)">next</button>'
}

const BulkEditUserModalStub = {
  props: ['show', 'selectedIds'],
  emits: ['close', 'success'],
  template: `
    <div v-if="show" data-test="bulk-modal">
      <span data-test="bulk-modal-ids">{{ selectedIds.join(',') }}</span>
      <button data-test="bulk-success" @click="$emit('success', selectedIds.length)">success</button>
    </div>
  `
}

const mountBulkDeleteView = () => mount(UsersView, {
  global: {
    stubs: {
      AppLayout: { template: '<div><slot /></div>' },
      TablePageLayout: {
        template: '<div><slot name="actions" /><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
      },
      DataTable: DataTableStub,
      RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' },
      Pagination: PaginationStub,
      ConfirmDialog: {
        props: ['show', 'message'],
        emits: ['confirm', 'cancel'],
        template: `<div v-if="show" data-test="delete-dialog">
          <span>{{ message }}</span>
          <button data-test="confirm-delete" @click="$emit('confirm')">confirm</button>
          <button data-test="cancel-delete" @click="$emit('cancel')">cancel</button>
        </div>`
      },
      EmptyState: true,
      GroupBadge: true,
      Select: true,
      UserAttributesConfigModal: true,
      UserConcurrencyCell: true,
      UserCreateModal: true,
      UserInviterModal: {
        props: ['user'],
        template: '<div data-test="inviter-dialog">{{ user.id }}</div>'
      },
      UserEditModal: true,
      BulkEditUserModal: true,
      UserPlatformQuotaModal: true,
      UserApiKeysModal: true,
      UserAllowedGroupsModal: true,
      UserBalanceModal: true,
      UserBalanceHistoryModal: true,
      GroupReplaceModal: true,
      Icon: true,
      Teleport: true
    }
  }
})

const getToggleStatusButton = (wrapper: ReturnType<typeof mountBulkDeleteView>, id: number) => {
  const button = wrapper
    .get(`[data-test="actions-${id}"]`)
    .findAll('button')
    .find((candidate) => /admin\.users\.(disable|enable)$/.test(candidate.text()))
  if (!button) throw new Error(`toggle status button not found for user ${id}`)
  return button
}

describe('admin UsersView', () => {
  beforeEach(() => {
    vi.useRealTimers()
    localStorage.clear()

    listUsers.mockReset()
    toggleStatus.mockReset()
    deleteUser.mockReset()
    showError.mockReset()
    showSuccess.mockReset()
    getAllGroups.mockReset()
    getBatchUsersUsage.mockReset()
    listEnabledDefinitions.mockReset()
    getBatchUserAttributes.mockReset()
    listAuditLogs.mockReset()
    listIPRelatedUsers.mockReset()
    geoFetch.mockReset()
    appendRegistrationIPBlacklist.mockReset()
    listIPRelatedUsers.mockResolvedValue({ items: [], total: 0, page: 1, page_size: 20, pages: 1 })
    geoFetch.mockImplementation(async (input: string) => {
      const url = new URL(input)
      const ips = url.searchParams.get('ip')?.split(',')
      const record = (ip: string) => ({ ip, country_code: 'CN', region: 'Henan', city: 'Zhengzhou', organization: 'Fixture ISP' })
      const ip = decodeURIComponent(url.pathname.split('/').pop() || '').replace(/\.json$/, '')
      return { ok: true, json: async () => ips ? ips.map(record) : record(ip) }
    })
    vi.stubGlobal('fetch', geoFetch)

    listUsers.mockResolvedValue({
      items: [createAdminUser()],
      total: 1,
      page: 1,
      page_size: 20,
      pages: 1
    })
    getAllGroups.mockResolvedValue([])
    getBatchUsersUsage.mockResolvedValue({ stats: {} })
    listEnabledDefinitions.mockResolvedValue([])
    getBatchUserAttributes.mockResolvedValue({ values: {} })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
    vi.useRealTimers()
  })

  it('links a company search and its members to the same company payments', async () => {
    const owner = createAdminUser({ enterprise_id: 42, enterprise_role: 'owner', enterprise_name: '星河科技' })
    const member = createAdminUser({ id: 55, enterprise_id: 42, enterprise_role: 'member', enterprise_name: '星河科技' })
    listUsers.mockResolvedValue({ items: [owner, member, createAdminUser({ id: 56 })], total: 3, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    const url = '/admin/tickets?tab=finance&company_id=42'
    expect(wrapper.get('[data-test="email-55"] a').attributes('href')).toBe(url)
    expect(wrapper.get('[data-test="email-42"] a').attributes('href')).toBe(url)
    expect(wrapper.find('[data-test="email-56"] a').exists()).toBe(false)
    listUsers.mockResolvedValueOnce({ items: [owner], total: 1, page: 1, page_size: 20, pages: 1 })
    await wrapper.findAll('button').find(btn => btn.text() === 'enterprise.companiesView')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="actions-42"] a').attributes('href')).toBe(url)
    await wrapper.findAll('button').find(btn => btn.text() === 'enterprise.members')!.trigger('click')
    await flushPromises()
    expect(wrapper.get('a[href="' + url + '"]').text()).toContain('enterprise.companyPayments')
    wrapper.unmount()
  })

  it('searches by company and opens the selected owner’s recharge dialog', async () => {
    const owner = createAdminUser({ enterprise_id: 42, enterprise_role: 'owner', enterprise_name: '示例公司' })
    listUsers.mockResolvedValue({ items: [owner], total: 1, page: 1, page_size: 20, pages: 1 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    vi.useFakeTimers()
    await wrapper.get('input[placeholder="admin.users.searchUsersOrCompany"]').setValue('示例公司')
    await vi.advanceTimersByTimeAsync(300)
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({
      search: '示例公司', search_company: true,
    }), expect.anything())
    await wrapper.get('button[title="admin.users.deposit"]').trigger('click')
    const dialog = wrapper.getComponent({ name: 'UserBalanceModal' })
    expect(dialog.props('user')).toEqual(owner)
    expect(dialog.props('operation')).toBe('add')
    expect(dialog.props('show')).toBe(true)
    wrapper.unmount()
  })

  it('opens inviter management only for the ordinary user selected in More', async () => {
    listUsers.mockResolvedValueOnce({
      items: [
        createAdminUser(), createAdminUser({ id: 43, role: 'admin' }),
        createAdminUser({ id: 44, enterprise_id: 44, enterprise_role: 'owner' }),
        createAdminUser({ id: 45, enterprise_id: 44, enterprise_role: 'admin' }),
        createAdminUser({ id: 46, enterprise_id: 44, enterprise_role: 'member' }),
      ],
      total: 5, page: 1, page_size: 20, pages: 1
    })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(wrapper.find('[data-test="inviter-dialog"]').exists()).toBe(false)
    for (const id of [43, 44, 45, 46]) {
      await wrapper.get(`[data-test="actions-${id}"] .action-menu-trigger`).trigger('click')
      expect(wrapper.find('[data-test="manage-user-inviter"]').exists()).toBe(false)
    }
    await wrapper.get('[data-test="actions-42"] .action-menu-trigger').trigger('click')
    await wrapper.get('[data-test="manage-user-inviter"]').trigger('click')
    expect(wrapper.get('[data-test="inviter-dialog"]').text()).toBe('42')
    wrapper.unmount()
  })

  const registrationLog = (ip: string, overrides: Record<string, unknown> = {}) => ({
    id: 1,
    action: 'auth.register',
    method: 'POST',
    path: '/api/v1/auth/register',
    client_ip: ip,
    status_code: 200,
    created_at: '2026-04-17T00:00:01Z',
    ...overrides
  })

  async function openRegistrationIPDialog(wrapper: ReturnType<typeof mountBulkDeleteView>) {
    await wrapper.get('[data-test="actions-42"] .action-menu-trigger').trigger('click')
    expect(listAuditLogs).not.toHaveBeenCalled()
    expect(wrapper.find('[data-test="add-registration-ip"]').exists()).toBe(false)
    expect(listIPRelatedUsers).not.toHaveBeenCalled()
    expect(geoFetch).not.toHaveBeenCalled()
    await wrapper.get('[data-test="actions-42"] [data-test="investigate-registration-ip"]').trigger('click')
    await flushPromises()
  }

  it('only reads registration audit on explicit investigation click and only adds on confirmation', async () => {
    listAuditLogs.mockResolvedValue({ items: [registrationLog('192.0.2.10')], pages: 1 })
    appendRegistrationIPBlacklist.mockResolvedValue({ ip: '192.0.2.10', added: true })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(listAuditLogs).not.toHaveBeenCalled()
    expect(appendRegistrationIPBlacklist).not.toHaveBeenCalled()
    await openRegistrationIPDialog(wrapper)
    expect(listAuditLogs).toHaveBeenCalledTimes(1)
    expect(listAuditLogs).toHaveBeenCalledWith(expect.objectContaining({
      registration_email: 'scoped@example.com', start_time: '2026-04-17T00:00:00Z', success: 'true'
    }))
    expect(wrapper.get('[data-test="registration-ip-candidates"]').text()).toContain('192.0.2.10')
    expect(appendRegistrationIPBlacklist).not.toHaveBeenCalled()
    await wrapper.get('[data-test="registration-ip-confirm"]').trigger('click')
    await flushPromises()
    expect(appendRegistrationIPBlacklist).toHaveBeenCalledTimes(1)
    expect(appendRegistrationIPBlacklist).toHaveBeenCalledWith('192.0.2.10')
    expect(showSuccess).toHaveBeenCalledWith('admin.settings.registration.ipBlacklist.addSuccess')
    expect(wrapper.find('[data-test="registration-ip-confirm"]').exists()).toBe(false)
    expect(listUsers).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  const relatedPage = (items: Array<Record<string, unknown>>, total = items.length, page = 1) => ({
    items, total, page, page_size: 20, pages: Math.max(1, Math.ceil(total / 20))
  })

  it('automatically shows geo and related registrations, but only reads usage on demand', async () => {
    const ip = '198.51.100.41'
    listAuditLogs.mockResolvedValue({ items: [registrationLog(ip)], pages: 1 })
    listIPRelatedUsers.mockImplementation(async ({ kind, window, page }) => kind === 'registered'
      ? relatedPage([{ user_id: 42, email: 'scoped@example.com', created_at: '2026-04-17T00:00:00Z', status: 'active' }, { user_id: 77, email: 'related@example.com', created_at: '2026-04-17T00:00:00Z', status: 'disabled' }], 21, page)
      : relatedPage([{ user_id: 99, email: window === '7d' ? 'week@example.com' : 'today@example.com', last_used_at: '2026-04-17T00:00:00Z', usage_count: 135 }], 21, page))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(listIPRelatedUsers).not.toHaveBeenCalled()
    await openRegistrationIPDialog(wrapper)
    expect(wrapper.get('[data-test="registration-ip-user"]').text()).toContain('42')
    const geo = wrapper.get('[data-test="registration-ip-geo"]')
    expect(geo.text()).toContain('CN')
    expect(geo.text()).toContain('Henan')
    expect(geo.text()).toContain('Fixture ISP')
    expect(geoFetch).toHaveBeenCalledTimes(1)
    expect(new URL(geoFetch.mock.calls[0][0]).searchParams.get('ip')).toBe(ip)
    expect(listIPRelatedUsers).toHaveBeenCalledTimes(1)
    expect(listIPRelatedUsers).toHaveBeenCalledWith({ ip, kind: 'registered', page: 1, page_size: 20 }, expect.objectContaining({ signal: expect.any(AbortSignal) }))
    const registration = wrapper.get('[data-test="ip-related-registered"]')
    expect(registration.text()).toContain('related@example.com')
    expect(registration.text()).toContain('currentUser')
    expect(registration.text()).toContain('21')
    expect(registration.text()).toContain('common.disabled')
    await registration.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(listIPRelatedUsers).toHaveBeenLastCalledWith({ ip, kind: 'registered', page: 2, page_size: 20 }, expect.anything())
    const usage = wrapper.get('[data-test="ip-related-used"]')
    expect(usage.text()).toContain('usageIdle')
    await usage.get('[data-test="ip-usage-query"]').trigger('click')
    await flushPromises()
    expect(listIPRelatedUsers).toHaveBeenLastCalledWith({ ip, kind: 'used', window: '24h', page: 1, page_size: 20 }, expect.anything())
    expect(usage.text()).toContain('today@example.com')
    expect(usage.text()).toContain('135')
    await usage.get('[data-test="ip-usage-window"]').setValue('7d')
    expect(listIPRelatedUsers).toHaveBeenCalledTimes(3)
    expect(usage.text()).not.toContain('today@example.com')
    await usage.get('[data-test="ip-usage-query"]').trigger('click')
    await flushPromises()
    expect(usage.text()).toContain('week@example.com')
    expect(listIPRelatedUsers).toHaveBeenLastCalledWith({ ip, kind: 'used', window: '7d', page: 1, page_size: 20 }, expect.anything())
    await usage.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(listIPRelatedUsers).toHaveBeenLastCalledWith({ ip, kind: 'used', window: '7d', page: 2, page_size: 20 }, expect.anything())
    expect(appendRegistrationIPBlacklist).not.toHaveBeenCalled()
    await wrapper.get('[data-test="registration-ip-cancel"]').trigger('click')
    await flushPromises()
    // Fresh lookup uses the existing browser cache, not a new external request.
    await wrapper.get('[data-test="actions-42"] [data-test="investigate-registration-ip"]').trigger('click')
    await flushPromises()
    expect(geoFetch).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="registration-ip-geo"]').text()).toContain('Fixture ISP')
    expect(wrapper.get('[data-test="ip-related-used"]').text()).toContain('usageIdle')
    wrapper.unmount()
  })

  it.each([0, 1])('keeps the true total (%s) on an out-of-range page and returns only on click', async (total) => {
    const ip = `198.51.100.${81 + total}`
    listAuditLogs.mockResolvedValue({ items: [registrationLog(ip)], pages: 1 })
    listIPRelatedUsers.mockResolvedValueOnce(relatedPage([{ user_id: 42, email: 'scoped@example.com' }], 21))
      .mockResolvedValueOnce(relatedPage([], total, 2))
      .mockResolvedValueOnce(relatedPage(total ? [{ user_id: 42, email: 'scoped@example.com' }] : [], total, 1))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    const registration = wrapper.get('[data-test="ip-related-registered"]')
    await registration.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(registration.get('[data-test="ip-related-total"]').text()).toContain(`:${total}`)
    expect(registration.text()).toContain('emptyPage')
    expect(registration.text()).not.toContain('registeredEmpty')
    expect(listIPRelatedUsers).toHaveBeenCalledTimes(2)
    await registration.get('[data-test="ip-related-first-page"]').trigger('click')
    await flushPromises()
    expect(listIPRelatedUsers).toHaveBeenCalledTimes(3)
    expect(listIPRelatedUsers).toHaveBeenLastCalledWith({ ip, kind: 'registered', page: 1, page_size: 20 }, expect.anything())
    expect(registration.find('[data-test="ip-related-first-page"]').exists()).toBe(false)
    if (!total) expect(registration.text()).toContain('registeredEmpty')
    wrapper.unmount()
  })

  it('batches only valid candidates, skips private IPs, and ignores stale selected-IP results', async () => {
    const first = '198.51.100.51', second = '2001:db8::52', privateIP = '10.8.7.6'
    listAuditLogs.mockResolvedValue({ items: [registrationLog(first), registrationLog(second), registrationLog(first), registrationLog(privateIP), registrationLog('not-an-ip')], pages: 1 })
    let finishOld!: (value: ReturnType<typeof relatedPage>) => void
    listIPRelatedUsers.mockImplementationOnce(() => new Promise(resolve => { finishOld = resolve }))
      .mockResolvedValueOnce(relatedPage([{ user_id: 53, email: 'new-ip@example.com', status: 'active' }]))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    expect(listIPRelatedUsers).not.toHaveBeenCalled()
    const candidates = wrapper.get('[data-test="registration-ip-candidates"]')
    expect(candidates.findAll('input')).toHaveLength(4)
    expect(candidates.get('input[value="not-an-ip"]').attributes('disabled')).toBeDefined()
    expect(candidates.text()).toContain('usage.ipGeo.private')
    expect(geoFetch).toHaveBeenCalledTimes(1)
    expect(new URL(geoFetch.mock.calls[0][0]).searchParams.get('ip')?.split(',')).toEqual([first, second])
    await candidates.get(`input[value="${first}"]`).setValue(true)
    const oldSignal = listIPRelatedUsers.mock.calls[0][1].signal as AbortSignal
    await candidates.get(`input[value="${second}"]`).setValue(true)
    await flushPromises()
    expect(oldSignal.aborted).toBe(true)
    expect(wrapper.get('[data-test="ip-related-registered"]').text()).toContain('new-ip@example.com')
    finishOld(relatedPage([{ user_id: 52, email: 'stale@example.com' }]))
    await flushPromises()
    expect(wrapper.text()).not.toContain('stale@example.com')
    expect(wrapper.get('[data-test="ip-related-used"]').text()).toContain('usageIdle')
    wrapper.unmount()
  })

  it('keeps a failed related lookup separate from registration and usage failures; retries without blocking append', async () => {
    const ip = '198.51.100.61'
    listAuditLogs.mockResolvedValue({ items: [registrationLog(ip)], pages: 1 })
    geoFetch.mockRejectedValueOnce(new Error('geo unavailable'))
    listIPRelatedUsers.mockRejectedValueOnce(new Error('related unavailable')).mockResolvedValueOnce(relatedPage([], 0))
      .mockRejectedValueOnce(new Error('usage unavailable')).mockResolvedValueOnce(relatedPage([], 0))
    appendRegistrationIPBlacklist.mockResolvedValue({ ip, added: true })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    const reg = wrapper.get('[data-test="ip-related-registered"]')
    expect(reg.text()).toContain('related unavailable')
    expect(reg.find('[data-test="ip-related-total"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="registration-ip-geo"]').text()).toContain('usage.ipGeo.failed')
    await wrapper.get('[data-test="registration-ip-geo"] button').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="registration-ip-geo"]').text()).toContain('Fixture ISP')
    await reg.get('[data-test="ip-related-retry"]').trigger('click')
    await flushPromises()
    expect(reg.text()).toContain('registeredEmpty')
    const usage = wrapper.get('[data-test="ip-related-used"]')
    await usage.get('[data-test="ip-usage-query"]').trigger('click')
    await flushPromises()
    expect(usage.text()).toContain('usage unavailable')
    expect(usage.find('[data-test="ip-related-total"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="registration-ip-confirm"]').attributes('disabled')).toBeUndefined()
    await usage.get('[data-test="ip-related-retry"]').trigger('click')
    await flushPromises()
    expect(usage.text()).toContain('usedEmpty')
    await wrapper.get('[data-test="registration-ip-confirm"]').trigger('click')
    await flushPromises()
    expect(appendRegistrationIPBlacklist).toHaveBeenCalledWith(ip)
    wrapper.unmount()
  })

  it('discards a late usage result on range change and aborts the new query on close', async () => {
    const ip = '198.51.100.71'
    listAuditLogs.mockResolvedValue({ items: [registrationLog(ip)], pages: 1 })
    let finishOld!: (value: ReturnType<typeof relatedPage>) => void
    let finishNew!: (value: ReturnType<typeof relatedPage>) => void
    listIPRelatedUsers.mockResolvedValueOnce(relatedPage([], 0))
      .mockImplementationOnce(() => new Promise(resolve => { finishOld = resolve }))
      .mockImplementationOnce(() => new Promise(resolve => { finishNew = resolve }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    const usage = wrapper.get('[data-test="ip-related-used"]')
    await usage.get('[data-test="ip-usage-query"]').trigger('click')
    const oldSignal = listIPRelatedUsers.mock.calls[1][1].signal as AbortSignal
    await usage.get('[data-test="ip-usage-window"]').setValue('7d')
    expect(oldSignal.aborted).toBe(true)
    expect(listIPRelatedUsers).toHaveBeenCalledTimes(2)
    finishOld(relatedPage([{ user_id: 11, email: 'stale-usage@example.com' }]))
    await flushPromises()
    expect(usage.text()).not.toContain('stale-usage@example.com')
    await usage.get('[data-test="ip-usage-query"]').trigger('click')
    const newSignal = listIPRelatedUsers.mock.calls[2][1].signal as AbortSignal
    await wrapper.get('[data-test="registration-ip-cancel"]').trigger('click')
    expect(newSignal.aborted).toBe(true)
    finishNew(relatedPage([{ user_id: 12, email: 'closed-usage@example.com' }]))
    await flushPromises()
    expect(wrapper.find('[data-test="ip-related-used"]').exists()).toBe(false)
    expect(appendRegistrationIPBlacklist).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('does not query related users or geo for invalid-only registration records', async () => {
    listAuditLogs.mockResolvedValue({ items: [registrationLog('300.0.0.1'), registrationLog('192.0.2.1:80')], pages: 1 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    expect(wrapper.get('[data-test="registration-ip-candidates"]').text()).toContain('invalidCandidate')
    expect(wrapper.find('[data-test="registration-ip-empty"]').exists()).toBe(false)
    expect(listIPRelatedUsers).not.toHaveBeenCalled()
    expect(geoFetch).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="registration-ip-confirm"]').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('filters unrelated and unsuccessful audit records, and requires a choice when multiple IPs match', async () => {
    listAuditLogs.mockResolvedValueOnce({ items: [
      registrationLog('192.0.2.10'),
      registrationLog('192.0.2.30', { status_code: 400 }),
      registrationLog('192.0.2.40', { actor_user_id: 77 }),
      registrationLog('192.0.2.50', { created_at: '2026-04-16T23:59:59Z' }),
      registrationLog('192.0.2.60', { action: 'auth.login', path: '/api/v1/auth/login' })
    ], pages: 2 }).mockResolvedValueOnce({ items: [
      registrationLog('192.0.2.10', { id: 2 }), registrationLog('2001:db8::1', { id: 3 })
    ], pages: 2 })
    appendRegistrationIPBlacklist.mockResolvedValue({ added: false, ip: '2001:db8::1' })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    const candidates = wrapper.get('[data-test="registration-ip-candidates"]')
    expect(candidates.findAll('input[type="radio"]')).toHaveLength(2)
    expect(candidates.text()).not.toContain('192.0.2.30')
    expect(candidates.text()).not.toContain('192.0.2.40')
    expect(candidates.text()).not.toContain('192.0.2.50')
    expect(candidates.text()).not.toContain('192.0.2.60')
    expect(wrapper.get('[data-test="registration-ip-confirm"]').attributes('disabled')).toBeDefined()
    await candidates.get('input[value="2001:db8::1"]').setValue(true)
    await wrapper.get('[data-test="registration-ip-confirm"]').trigger('click')
    await flushPromises()
    expect(appendRegistrationIPBlacklist).toHaveBeenCalledTimes(1)
    expect(appendRegistrationIPBlacklist).toHaveBeenCalledWith('2001:db8::1')
    expect(showSuccess).toHaveBeenCalledWith('admin.settings.registration.ipBlacklist.alreadyAdded')
    wrapper.unmount()
  })

  it('never adds an IP when records are missing or the administrator cancels', async () => {
    listAuditLogs.mockResolvedValue({ items: [], pages: 1 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    expect(wrapper.get('[data-test="registration-ip-empty"]').exists()).toBe(true)
    expect(wrapper.get('[data-test="registration-ip-confirm"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-test="registration-ip-cancel"]').trigger('click')
    expect(appendRegistrationIPBlacklist).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('allows retrying a failed lookup but never writes on cancel with an IP selected', async () => {
    listAuditLogs.mockRejectedValueOnce(new Error('lookup failed'))
      .mockResolvedValueOnce({ items: [registrationLog('192.0.2.10')], pages: 1 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    expect(wrapper.get('[data-test="registration-ip-error"]').text()).toContain('lookup failed')
    expect(wrapper.get('[data-test="registration-ip-confirm"]').attributes('disabled')).toBeDefined()
    const retry = wrapper.findAll('button').find(button => button.text() === 'common.tryAgain')
    expect(retry).toBeDefined()
    await retry!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="registration-ip-candidates"]').text()).toContain('192.0.2.10')
    expect(wrapper.get('[data-test="registration-ip-confirm"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('[data-test="registration-ip-cancel"]').trigger('click')
    expect(appendRegistrationIPBlacklist).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('retains the selected IP on save failure and prevents double submission', async () => {
    listAuditLogs.mockResolvedValue({ items: [registrationLog('192.0.2.10')], pages: 1 })
    let rejectSave!: (error: Error) => void
    appendRegistrationIPBlacklist.mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectSave = reject }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await openRegistrationIPDialog(wrapper)
    await wrapper.get('[data-test="registration-ip-confirm"]').trigger('click')
    await wrapper.get('[data-test="registration-ip-confirm"]').trigger('click')
    expect(appendRegistrationIPBlacklist).toHaveBeenCalledTimes(1)
    rejectSave(new Error('save failed'))
    await flushPromises()
    expect(wrapper.get('[data-test="registration-ip-error"]').text()).toContain('save failed')
    expect(wrapper.get('[data-test="registration-ip-candidates"]').text()).toContain('192.0.2.10')
    expect(wrapper.get('[data-test="registration-ip-confirm"]').attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })

  it('cancels bulk deletion without deleting or clearing selected users', async () => {
    const wrapper = mountBulkDeleteView()
    await flushPromises()

    expect(wrapper.find('[data-test="bulk-delete-users"]').exists()).toBe(false)
    await wrapper.get('[data-test="select-42"]').trigger('click')
    await wrapper.get('[data-test="bulk-delete-users"]').trigger('click')
    expect(wrapper.get('[data-test="delete-dialog"]').text()).toContain('admin.users.bulkDelete.confirm:1')
    expect(deleteUser).not.toHaveBeenCalled()

    await wrapper.get('[data-test="cancel-delete"]').trigger('click')
    expect(wrapper.find('[data-test="delete-dialog"]').exists()).toBe(false)
    expect(deleteUser).not.toHaveBeenCalled()
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('42')
    wrapper.unmount()
  })

  it.each([
    { failedIds: [], remaining: '', deleted: 2 },
    { failedIds: [43], remaining: '43', deleted: 1 },
    { failedIds: [42, 43], remaining: '42,43', deleted: 0 }
  ])('deletes across pages and retains failures: $remaining', async ({ failedIds, remaining, deleted }) => {
    listUsers.mockImplementation(async (page: number) => ({
      items: [createAdminUser({ id: page === 2 ? 43 : 42 })],
      total: 2, page, page_size: 20, pages: 2
    }))
    deleteUser.mockImplementation(async (id: number) => {
      if (failedIds.includes(id)) throw new Error('Cannot delete user')
    })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await wrapper.get('[data-test="select-42"]').trigger('click')
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="select-43"]').trigger('click')
    await wrapper.get('[data-test="bulk-delete-users"]').trigger('click')
    expect(deleteUser).not.toHaveBeenCalled()

    await wrapper.get('[data-test="confirm-delete"]').trigger('click')
    await flushPromises()

    expect(deleteUser.mock.calls).toEqual([[42], [43]])
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe(remaining)
    expect(wrapper.find('[data-test="delete-dialog"]').exists()).toBe(false)
    if (deleted) {
      expect(showSuccess).toHaveBeenCalledWith(`admin.users.bulkDelete.success:${deleted}`)
      expect(listUsers.mock.lastCall?.[0]).toBe(1)
    } else {
      expect(showSuccess).not.toHaveBeenCalled()
    }
    if (failedIds.length) expect(showError).toHaveBeenCalledWith(`admin.users.bulkDelete.failed:${failedIds.length}`)
    else expect(showError).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('deletes the confirmed selection while preserving users selected during deletion', async () => {
    listUsers.mockResolvedValue({
      items: [createAdminUser({ id: 42 }), createAdminUser({ id: 43 })],
      total: 2, page: 1, page_size: 20, pages: 1
    })
    let finishDelete!: () => void
    deleteUser.mockImplementation(() => new Promise<void>(resolve => { finishDelete = resolve }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    await wrapper.get('[data-test="select-42"]').trigger('click')
    await wrapper.get('[data-test="bulk-delete-users"]').trigger('click')
    await wrapper.get('[data-test="confirm-delete"]').trigger('click')
    expect(wrapper.get('[data-test="bulk-delete-users"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-test="select-43"]').trigger('click')
    finishDelete()
    await flushPromises()

    expect(deleteUser.mock.calls).toEqual([[42]])
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('43')
    wrapper.unmount()
  })

  it('updates only the toggled row in place without reloading the list', async () => {
    listUsers.mockResolvedValue({
      items: [createAdminUser({ id: 42, current_concurrency: 3 }), createAdminUser({ id: 43 })],
      total: 2, page: 1, page_size: 20, pages: 1
    })
    toggleStatus.mockResolvedValue(
      createAdminUser({ id: 42, status: 'disabled', current_concurrency: undefined })
    )
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(wrapper.get('[data-test="row-state"]').text()).toBe('42:active:3,43:active:0')

    await getToggleStatusButton(wrapper, 42).trigger('click')
    await flushPromises()

    expect(toggleStatus.mock.calls).toEqual([[42, 'disabled']])
    expect(listUsers).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="row-state"]').text()).toBe('42:disabled:3,43:active:0')
    expect(getToggleStatusButton(wrapper, 42).text()).toBe('admin.users.enable')
    expect(showSuccess).toHaveBeenCalledWith('admin.users.userDisabled')
    wrapper.unmount()
  })

  it('keeps the row untouched when toggling status fails', async () => {
    toggleStatus.mockRejectedValue(new Error('boom'))
    const errorSpy = vi.spyOn(console, 'error').mockImplementation(() => {})
    const wrapper = mountBulkDeleteView()
    await flushPromises()

    await getToggleStatusButton(wrapper, 42).trigger('click')
    await flushPromises()

    expect(listUsers).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-test="row-state"]').text()).toBe('42:active:0')
    expect(showError).toHaveBeenCalledWith('admin.users.failedToToggle')
    expect(showSuccess).not.toHaveBeenCalled()
    errorSpy.mockRestore()
    wrapper.unmount()
  })

  it('reloads the list when a list request is in flight as the toggle resolves', async () => {
    let finishToggle!: (user: AdminUser) => void
    toggleStatus.mockImplementation(() => new Promise<AdminUser>(resolve => { finishToggle = resolve }))
    const wrapper = mountBulkDeleteView()
    await flushPromises()

    await getToggleStatusButton(wrapper, 42).trigger('click')
    listUsers.mockImplementationOnce(() => new Promise(() => {}))
    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenCalledTimes(2)

    listUsers.mockResolvedValue({
      items: [createAdminUser({ status: 'disabled' })],
      total: 1, page: 1, page_size: 20, pages: 1
    })
    finishToggle(createAdminUser({ status: 'disabled' }))
    await flushPromises()

    expect(listUsers).toHaveBeenCalledTimes(3)
    expect(wrapper.get('[data-test="row-state"]').text()).toBe('42:disabled:0')
    wrapper.unmount()
  })

  it('shows active, used, and created activity columns in order and requests last_used_at sort', async () => {
    const wrapper = mount(UsersView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: true,
          ConfirmDialog: true,
          EmptyState: true,
          GroupBadge: true,
          Select: true,
          UserAttributesConfigModal: true,
          UserConcurrencyCell: true,
          UserCreateModal: true,
          UserEditModal: true,
          BulkEditUserModal: BulkEditUserModalStub,
          UserPlatformQuotaModal: true,
          UserApiKeysModal: true,
          UserAllowedGroupsModal: true,
          UserBalanceModal: true,
          UserBalanceHistoryModal: true,
          GroupReplaceModal: true,
          Icon: true,
          Teleport: true
        }
      }
    })

    await flushPromises()

    const columns = wrapper.get('[data-test="columns"]').text()
    const visibleColumns = columns.split(',')
    expect(visibleColumns.slice(-4, -1)).toEqual(['last_active_at', 'last_used_at', 'created_at'])
    expect(visibleColumns).not.toContain('last_login_at')

    listUsers.mockRejectedValueOnce(new Error('temporary sort failure'))
    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="applied-sort"]').text()).toBe('created_at:desc')
    expect(wrapper.get('[data-test="sort-summary"]').text()).toContain('admin.sort.loadFailed')
    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="applied-sort"]').text()).toBe('last_used_at:desc')
    expect(wrapper.get('[data-test="sort-summary"]').text()).not.toContain('admin.sort.loadFailed')

    expect(listUsers).toHaveBeenLastCalledWith(
      1,
      20,
      expect.objectContaining({
        sort_by: 'last_used_at',
        sort_order: 'desc'
      }),
      expect.any(Object)
    )
  })

  it('requests global usage sorting and clears it when switching to last_used_at', async () => {
    vi.useFakeTimers()
    localStorage.setItem('user-column-settings-version', '3')
    localStorage.setItem(
      'user-hidden-columns',
      JSON.stringify([
        'notes',
        'groups',
        'subscriptions',
        'concurrency',
        'usage_anthropic',
        'usage_openai',
        'usage_gemini',
        'usage_antigravity',
        'balance_platform_quota'
      ])
    )

    listUsers.mockResolvedValue({
      items: [
        createAdminUser({ id: 1, email: 'last-used-first@example.com' }),
        createAdminUser({ id: 2, email: 'usage-first@example.com' })
      ],
      total: 2,
      page: 1,
      page_size: 20,
      pages: 1
    })
    getBatchUsersUsage.mockResolvedValue({
      stats: {
        1: { user_id: 1, today_actual_cost: 1, total_actual_cost: 1, by_platform: [] },
        2: { user_id: 2, today_actual_cost: 9, total_actual_cost: 9, by_platform: [] }
      }
    })

    const wrapper = mount(UsersView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: true,
          ConfirmDialog: true,
          EmptyState: true,
          GroupBadge: true,
          Select: true,
          UserAttributesConfigModal: true,
          UserConcurrencyCell: true,
          UserCreateModal: true,
          UserEditModal: true,
          BulkEditUserModal: BulkEditUserModalStub,
          UserPlatformQuotaModal: true,
          UserApiKeysModal: true,
          UserAllowedGroupsModal: true,
          UserBalanceModal: true,
          UserBalanceHistoryModal: true,
          GroupReplaceModal: true,
          Icon: true,
          Teleport: true
        }
      }
    })

    await flushPromises()
    await vi.advanceTimersByTimeAsync(50)
    await flushPromises()

    expect(wrapper.get('[data-test="row-order"]').text()).toBe('last-used-first@example.com,usage-first@example.com')

    await wrapper.get('[data-test="usage-sort-trigger-usage"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="usage-sort-usage-today"]').trigger('click')
    await flushPromises()

    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'usage_today', sort_order: 'desc' }), expect.any(Object))
    // Keep server order even when the asynchronously loaded page costs disagree.
    await vi.advanceTimersByTimeAsync(50)
    await flushPromises()
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('last-used-first@example.com,usage-first@example.com')
    expect(localStorage.getItem('admin-users-usage-sort')).toContain('"key":"usage"')

    await wrapper.get('[data-test="sort-last-used"]').trigger('click')
    await flushPromises()

    expect(localStorage.getItem('admin-users-usage-sort')).toBeNull()
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('last-used-first@example.com,usage-first@example.com')
    expect(listUsers).toHaveBeenLastCalledWith(
      1,
      20,
      expect.objectContaining({
        sort_by: 'last_used_at',
        sort_order: 'desc'
      }),
      expect.any(Object)
    )
  })

  it('retains restored platform usage sorting across pages and resets the page on sort changes', async () => {
    localStorage.setItem('user-column-settings-version', '3')
    localStorage.setItem('user-hidden-columns', JSON.stringify(['balance_platform_quota', 'usage_anthropic', 'usage_openai', 'usage_gemini', 'usage_antigravity']))
    localStorage.setItem('admin-users-usage-sort', JSON.stringify({ key: 'usage_openai', metric: 'total', order: 'asc' }))
    listUsers.mockResolvedValue({ items: [createAdminUser()], total: 45, page: 1, page_size: 20, pages: 3 })
    const wrapper = mountBulkDeleteView()
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'usage_openai_total', sort_order: 'asc' }), expect.any(Object))
    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(2, 20, expect.objectContaining({ sort_by: 'usage_openai_total', sort_order: 'asc' }), expect.any(Object))
    await wrapper.get('[data-test="usage-sort-trigger-usage"]').trigger('click')
    await wrapper.get('[data-test="usage-sort-usage-today"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'usage_today', sort_order: 'desc' }), expect.any(Object))
    await wrapper.get('[data-test="usage-sort-trigger-usage"]').trigger('click')
    await wrapper.get('[data-test="usage-sort-usage-today"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'usage_today', sort_order: 'asc' }), expect.any(Object))
    await wrapper.get('[data-test="usage-sort-trigger-usage"]').trigger('click')
    await wrapper.get('[data-test="usage-sort-usage-today"]').trigger('click')
    await flushPromises()
    expect(listUsers).toHaveBeenLastCalledWith(1, 20, expect.objectContaining({ sort_by: 'created_at', sort_order: 'desc' }), expect.any(Object))
    expect(localStorage.getItem('admin-users-usage-sort')).toBeNull()
    wrapper.unmount()
  })

  it('keeps selected user IDs across pages and clears them after a successful bulk update', async () => {
    let refreshed = false
    listUsers.mockImplementation(async (page: number) => {
      const user = page === 2
        ? createAdminUser({
            id: 43,
            email: refreshed ? 'refreshed-page-two@example.com' : 'page-two@example.com'
          })
        : createAdminUser({ id: 42, email: 'page-one@example.com' })
      return {
        items: [user],
        total: 2,
        page,
        page_size: 20,
        pages: 2
      }
    })

    const wrapper = mount(UsersView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          TablePageLayout: {
            template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>'
          },
          DataTable: DataTableStub,
          Pagination: PaginationStub,
          ConfirmDialog: true,
          EmptyState: true,
          GroupBadge: true,
          Select: true,
          UserAttributesConfigModal: true,
          UserConcurrencyCell: true,
          UserCreateModal: true,
          UserEditModal: true,
          BulkEditUserModal: BulkEditUserModalStub,
          UserPlatformQuotaModal: true,
          UserApiKeysModal: true,
          UserAllowedGroupsModal: true,
          UserBalanceModal: true,
          UserBalanceHistoryModal: true,
          GroupReplaceModal: true,
          Icon: true,
          Teleport: true
        }
      }
    })

    await flushPromises()

    expect(wrapper.find('[data-test="bulk-edit-limits"]').exists()).toBe(false)
    await wrapper.get('[data-test="select-42"]').trigger('click')
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('42')
    expect(wrapper.find('[data-test="bulk-edit-limits"]').exists()).toBe(true)

    await wrapper.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('42')

    await wrapper.get('[data-test="select-43"]').trigger('click')
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('42,43')

    await wrapper.get('[data-test="bulk-edit-limits"]').trigger('click')
    expect(wrapper.get('[data-test="bulk-modal-ids"]').text()).toBe('42,43')

    const callsBeforeSuccess = listUsers.mock.calls.length
    refreshed = true
    await wrapper.get('[data-test="bulk-success"]').trigger('click')
    await flushPromises()

    expect(listUsers.mock.calls.length).toBeGreaterThan(callsBeforeSuccess)
    expect(wrapper.get('[data-test="row-order"]').text()).toBe('refreshed-page-two@example.com')
    expect(wrapper.find('[data-test="bulk-edit-limits"]').exists()).toBe(false)
    expect(wrapper.get('[data-test="selected-keys"]').text()).toBe('')
  })
})
