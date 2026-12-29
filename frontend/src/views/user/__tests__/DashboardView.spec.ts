import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { ref } from 'vue'
import DashboardView from '../DashboardView.vue'
import Charts from '@/components/user/dashboard/DashboardTrendCard.vue'
import Recent from '@/components/user/dashboard/UserDashboardRecentUsage.vue'
import QuickStart from '@/components/user/dashboard/UserDashboardQuickStart.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
const { trend, models, recent, stats, refreshUser } = vi.hoisted(() => ({ trend: vi.fn(), models: vi.fn(), recent: vi.fn(), stats: vi.fn(), refreshUser: vi.fn() }))
const { checkin, platform, summary } = vi.hoisted(() => ({
  checkin: vi.fn().mockResolvedValue({ enabled: false }),
  platform: vi.fn().mockResolvedValue({ platform_quotas: [] }),
  summary: vi.fn(),
}))
const testUser: { id: number; created_at: string; enterprise_id?: number; enterprise_role?: string; balance?: number } = { id: 7, created_at: '2026-10-25T00:00:00Z' }
const testSession = (id: number) => `test.${btoa(JSON.stringify({ user_id: id, sid: `session-${id}` })).replace(/=+$/, '')}.test`
vi.mock('@/api/usage', () => ({ usageAPI: { getDashboardStats: stats, getDashboardTrend: trend, getDashboardModels: models, getByDateRange: recent } }))
vi.mock('@/api/checkin', () => ({ checkinAPI: { get: checkin } }))
vi.mock('@/features/enterprise/api', () => ({ enterprise: { summary } }))
vi.mock('@/api/user', () => ({ getMyPlatformQuotas: platform }))
const { dashboardSettings } = vi.hoisted(() => ({ dashboardSettings: { partner_customer: false } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ cachedPublicSettings: dashboardSettings, contactInfo: '' }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: testUser, isSimpleMode: false, isAuthenticated: true, isLoggingOut: false, logoutVersion: 0, refreshUser }) }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n: () => ({ t: (k: string) => k, locale: ref('en') }) }))
enableAutoUnmount(afterEach)
beforeEach(() => {
  dashboardSettings.partner_customer = false
  vi.useFakeTimers(); vi.setSystemTime(new Date(2026, 9, 25, 12))
  vi.clearAllMocks()
  Object.assign(testUser, { enterprise_id: undefined, enterprise_role: undefined, balance: undefined })
  localStorage.setItem('auth_token', testSession(testUser.id))
  refreshUser.mockReset().mockResolvedValue(testUser)
  stats.mockResolvedValue({}); trend.mockResolvedValue({ trend: [] }); models.mockResolvedValue({ models: [] }); recent.mockResolvedValue({ items: [] })
})
afterEach(() => { vi.useRealTimers(); localStorage.removeItem('auth_token') })
const log = (id: number) => ({ id, model: `model-${id}`, created_at: '2026-10-25', actual_cost: 0, total_cost: 0, input_tokens: 1, output_tokens: 1 })
async function view() {
  const w = mount(DashboardView, { global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, UserDashboardStats: true, UserDashboardQuickActions: true, UserDashboardQuickStart: true, Doughnut: true, TokenUsageTrend: true, Icon: true, RouterLink: { template: '<a><slot /></a>' } } } })
  await flushPromises(); return w
}
async function range(w: ReturnType<typeof mount>, start: string, end: string) {
  const picker = w.getComponent(DateRangePicker)
  await picker.get('.date-picker-trigger').trigger('click')
  const inputs = picker.findAll('input[type="date"]')
  await inputs[0]!.setValue(start); await inputs[1]!.setValue(end)
  await picker.get('.date-picker-apply').trigger('click')
}
function deferred<T>() { let resolve!: (v: T) => void; let reject!: (e: Error) => void; const promise = new Promise<T>((a, b) => { resolve = a; reject = b }); return { promise, resolve, reject } }
describe('enterprise personal dashboard', () => {
  it('discards an employee summary that arrives after leaving the page and switching users', async () => {
    const pending = deferred<{ name: string; self: { role: string; daily_limit: number; daily_used: number; held: number } }>()
    Object.assign(testUser, { enterprise_id: 12, enterprise_role: 'member' })
    summary.mockReturnValueOnce(pending.promise)
    const page = await view()
    expect(summary).toHaveBeenCalledOnce()
    page.unmount()
    const other = { id: 8, enterprise_id: 20, enterprise_name: 'Second company', enterprise_daily: { daily_limit: 50, daily_used: 4, held: 0 } }
    Object.assign(testUser, other)
    try {
      pending.resolve({ name: 'First company', self: { role: 'member', daily_limit: 15, daily_used: 3, held: 1 } })
      await flushPromises()
      expect(testUser).toMatchObject(other)
    } finally {
      Object.assign(testUser, { id: 7, enterprise_name: undefined, enterprise_daily: undefined })
    }
  })

  it('shows the amount still reserved and subtracts it from both member limits', async () => {
    Object.assign(testUser, { enterprise_id: 12, enterprise_role: 'member', balance: 0 })
    summary.mockResolvedValueOnce({ name: 'Example', self: { role: 'member', total_limit: 200, daily_limit: 100, total_used: 20, daily_used: 0, held: 30, effective: 4, monthly_reset: true } })
    const w = await view()
    const text = w.get('.hero').text()
    expect(text).toContain('enterprise.monthlyQuotaLimit')
    expect(text).toContain('enterprise.held ¥30.00')
    expect(text).toContain('enterprise.remaining ¥70.00')
    expect(text).toContain('enterprise.remaining ¥150.00')
    expect(text).toContain('enterprise.used ¥0.00')
  })

  it('distinguishes a positive sub-cent remainder from an exhausted limit', async () => {
    Object.assign(testUser, { enterprise_id: 12, enterprise_role: 'member', balance: 0 })
    summary.mockResolvedValueOnce({ name: 'Example', self: { role: 'member', total_limit: null, daily_limit: 1, daily_used: 0.999, effective: 4, monthly_reset: false } })
    const w = await view()
    expect(w.get('.hero').text()).toContain('enterprise.totalLimit')
    expect(w.get('.hero').text()).not.toContain('enterprise.monthlyQuotaLimit')
    expect(w.get('.hero').text()).toContain('enterprise.remaining ¥0.001')
    expect(w.get('.hero').text()).toContain('enterprise.remaining enterprise.unlimited')
  })

  it.each(['owner', 'admin', 'member'])('shows only the signed-in %s usage with the correct spending card', async role => {
    Object.assign(testUser, { enterprise_id: 12, enterprise_role: role, enterprise_name: 'Example', enterprise_short_name: 'EX', balance: role === 'owner' ? 850 : 0 })
    summary.mockResolvedValue({ name: 'Example', short_name: 'EX', balance: 850, self: { role, total_limit: 200, daily_limit: 15, total_used: 30, daily_used: 15.2, effective: 4 } })
    stats.mockResolvedValueOnce({ today_actual_cost: 2.35, today_requests: 9, total_requests: 17 })
    models.mockResolvedValueOnce({ models: [{ model: 'own-model', total_tokens: 300, requests: 9, cost: 3, actual_cost: 2.35 }] })
    recent.mockResolvedValueOnce({ items: [log(7)] })
    const w = await view()

    for (const fetch of [stats, trend, models, recent, platform]) expect(fetch).toHaveBeenCalledOnce()
    expect(checkin).toHaveBeenCalledTimes(role === 'owner' ? 1 : 0)
    expect(w.get('.ov').text()).toContain('¥2.35')
    expect(w.get('.ov').text()).toContain('17')
    expect(w.getComponent(Recent).text()).toContain('model-7')
    expect(w.get('.mcard').text()).toContain('own-model')
    expect(w.get('.ana').text()).toContain('enterprise.selfUsage')
    expect(w.get('.hero').text().includes('enterprise.manage')).toBe(role !== 'member')
    expect(w.get('.hero').text()).not.toContain('profile.accountBalance')
    expect(w.get('.hero .enterprise-name').text()).toBe('EX')
    if (role === 'owner') {
      expect(summary).not.toHaveBeenCalled()
      expect(w.get('.hero').text()).toContain('enterprise.balance')
      expect(w.get('.hero').text()).toContain('850.00')
    } else {
      expect(summary).toHaveBeenCalledOnce()
      expect(w.get('.hero').text()).toContain('enterprise.quota')
      expect(w.get('.hero').text()).toContain('enterprise.monthlyQuotaLimit')
      expect(w.get('.hero').text()).toContain('¥200.00')
      expect(w.get('.hero').text()).toContain('enterprise.dailyLimit')
      expect(w.get('.hero').text()).toContain('¥15.00')
      expect(w.get('.hero').text()).toContain('¥170.00')
      expect(w.get('.hero').text()).toContain('¥15.20')
      expect(w.get('.hero').text()).toContain('¥0.00')
      expect(w.get('.hero').text()).not.toContain('850.00')
      expect(w.getComponent(QuickStart).props('employee')).toBe(true)
    }
    await range(w, '2026-10-01', '2026-10-25')
    await flushPromises()
    expect(recent).toHaveBeenLastCalledWith('2026-10-01', '2026-10-25')
    expect(summary).toHaveBeenCalledTimes(role === 'owner' ? 0 : 1)
  })
})

describe('user dashboard applied range', () => {
  it('shows the site quick start with scoped totals and leaves check-in and charts off', async () => {
    dashboardSettings.partner_customer = true
    stats.mockResolvedValueOnce({ total_requests: 13, total_api_keys: 4 })
    const w = await view()
    expect(w.findComponent(QuickStart).exists()).toBe(true)
    expect(w.findComponent(Charts).exists()).toBe(false)
    expect(stats).toHaveBeenCalledTimes(1)
    expect(stats.mock.calls[0][0].sessionGuard(testSession(7))).toBe(true)
    expect(stats.mock.calls[0][0].sessionGuard(testSession(8))).toBe(false)
    expect(w.getComponent(QuickStart).props('totalRequests')).toBe(13)
    expect(w.getComponent(QuickStart).props('totalApiKeys')).toBe(4)
    for (const request of [trend, models, recent]) expect(request).not.toHaveBeenCalled()
    const { checkinAPI } = await import('@/api/checkin')
    expect(checkinAPI.get).not.toHaveBeenCalled()
  })

  it('binds usage totals to the account that requested them', async () => {
    stats.mockResolvedValueOnce({ total_requests: 3 })
    const w = await view()
    expect(w.getComponent(QuickStart).props('statsAccountId')).toBe(7)
    expect(w.getComponent(QuickStart).props('totalRequests')).toBe(3)
    expect(stats.mock.calls[0][0].sessionGuard(testSession(7))).toBe(true)
    expect(stats.mock.calls[0][0].sessionGuard(testSession(8))).toBe(false)
  })

  it('drops the old statistics load when another account signs in during profile refresh', async () => {
    const profile = deferred<typeof testUser>()
    refreshUser.mockReturnValueOnce(profile.promise)
    const w = await view()
    localStorage.setItem('auth_token', testSession(8))
    profile.resolve(testUser)
    await flushPromises()
    expect(stats).not.toHaveBeenCalled()
    expect(w.findComponent(QuickStart).exists()).toBe(false)
  })

  it('does not publish usage totals that arrive after another account signs in', async () => {
    const result = deferred<{ total_requests: number }>()
    stats.mockReturnValueOnce(result.promise)
    const w = await view()
    expect(stats).toHaveBeenCalledTimes(1)
    localStorage.setItem('auth_token', testSession(8))
    result.resolve({ total_requests: 3 })
    await flushPromises()
    expect(w.findComponent(QuickStart).exists()).toBe(false)
  })
  it('requests today with hourly charts and changes recent usage and granularity together', async () => {
    const w = await view()
    expect(trend).toHaveBeenLastCalledWith({ start_date: '2026-10-25', end_date: '2026-10-25', granularity: 'hour' })
    expect(recent).toHaveBeenLastCalledWith('2026-10-25', '2026-10-25')
    expect(w.getComponent(Recent).text()).toContain('2026-10-25')
    await range(w, '2026-10-01', '2026-10-25'); await flushPromises()
    expect(trend).toHaveBeenLastCalledWith(expect.objectContaining({ start_date: '2026-10-01', granularity: 'day' }))
    expect(recent).toHaveBeenLastCalledWith('2026-10-01', '2026-10-25')
    expect(w.getComponent(Recent).text()).toContain('2026-10-01 — 2026-10-25')
    const count = recent.mock.calls.length
    await w.get('[data-testid=dashboard-grain-hour]').trigger('click'); await flushPromises()
    expect(trend).toHaveBeenLastCalledWith(expect.objectContaining({ granularity: 'hour' }))
    expect(recent).toHaveBeenCalledTimes(count)
    await range(w, '2026-10-24', '2026-10-25'); await flushPromises()
    expect(w.getComponent(Charts).props('granularity')).toBe('hour')
  })
  it('ignores late data and late errors without stopping a newer loading state', async () => {
    const w = await view()
    const a = deferred<{ items: ReturnType<typeof log>[] }>(), b = deferred<{ items: ReturnType<typeof log>[] }>()
    const ta = deferred<{ trend: never[] }>(), tb = deferred<{ trend: never[] }>()
    recent.mockReturnValueOnce(a.promise).mockReturnValueOnce(b.promise)
    trend.mockReturnValueOnce(ta.promise).mockReturnValueOnce(tb.promise)
    await range(w, '2026-10-01', '2026-10-01')
    await range(w, '2026-10-02', '2026-10-02')
    a.resolve({ items: [log(1)] }); ta.reject(new Error('late')); await flushPromises()
    expect(w.getComponent(Recent).props('loading')).toBe(true)
    expect(w.getComponent(Charts).props('loading')).toBe(true)
    expect(w.text()).not.toContain('model-1'); expect(w.text()).not.toContain('dashboard.chartsLoadFailed')
    b.resolve({ items: [log(2)] }); tb.resolve({ trend: [] }); await flushPromises()
    expect(w.text()).toContain('model-2'); expect(w.text()).not.toContain('model-1')
    expect(w.getComponent(Recent).props('loading')).toBe(false)
    expect(w.getComponent(Charts).props('loading')).toBe(false)
  })
  it('does not overwrite newer charts or recent records when an earlier successful response arrives last', async () => {
    const w = await view()
    const a = deferred<{ items: ReturnType<typeof log>[] }>(), b = deferred<{ items: ReturnType<typeof log>[] }>()
    const ta = deferred<{ trend: { date: string }[] }>(), tb = deferred<{ trend: { date: string }[] }>()
    recent.mockReturnValueOnce(a.promise).mockReturnValueOnce(b.promise)
    trend.mockReturnValueOnce(ta.promise).mockReturnValueOnce(tb.promise)
    await range(w, '2026-10-01', '2026-10-01'); await range(w, '2026-10-02', '2026-10-02')
    b.resolve({ items: [log(2)] }); tb.resolve({ trend: [{ date: '2026-10-02' }] }); await flushPromises()
    a.resolve({ items: [log(1)] }); ta.resolve({ trend: [{ date: '2026-10-01' }] }); await flushPromises()
    expect(w.getComponent(Charts).props('trend')).toEqual([{ date: '2026-10-02' }])
    expect(w.text()).toContain('model-2'); expect(w.text()).not.toContain('model-1')
  })

  it('clears previous dates and distinguishes failures from empty data; refresh retains the applied dates', async () => {
    recent.mockResolvedValueOnce({ items: [log(1)] })
    const w = await view(); expect(w.text()).toContain('model-1')
    recent.mockRejectedValueOnce(new Error('offline')); trend.mockRejectedValueOnce(new Error('offline'))
    await range(w, '2026-10-03', '2026-10-03'); await flushPromises()
    expect(w.text()).toContain('dashboard.recentLoadFailed'); expect(w.text()).toContain('dashboard.chartsLoadFailed')
    expect(w.text()).not.toContain('model-1'); expect(w.text()).not.toContain('dashboard.noUsageRecords')
    await w.get('[data-testid=dashboard-refresh]').trigger('click'); await flushPromises()
    expect(recent).toHaveBeenLastCalledWith('2026-10-03', '2026-10-03')
    expect(w.text()).not.toContain('dashboard.recentLoadFailed')
    expect(w.text()).toContain('dashboard.noUsageRecords')
  })
})
