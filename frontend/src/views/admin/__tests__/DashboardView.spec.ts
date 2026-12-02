import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

import type { DashboardStats, UserSpendingRankingItem } from '@/types'
import { buildAdminDashboardTokenBuckets, dashboardMediaTokens } from '@/components/admin/dashboard/adminDashboardTokenBuckets'
import DashboardView from '../DashboardView.vue'

const { getWSIngressRuntime, getSnapshotV2, getUserUsageTrend, getUserSpendingRanking, refreshBatchImageAccess, showError, push } = vi.hoisted(() => ({
  getWSIngressRuntime: vi.fn(),
  getSnapshotV2: vi.fn(),
  getUserUsageTrend: vi.fn(),
  getUserSpendingRanking: vi.fn(),
  refreshBatchImageAccess: vi.fn(),
  showError: vi.fn(),
  push: vi.fn()
}))

vi.mock('vue-chartjs', () => ({
  Line: { name: 'Line', props: ['data', 'options'], template: '<div class="line-chart" />' }
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    dashboard: {
      getWSIngressRuntime,
      getSnapshotV2,
      getUserUsageTrend,
      getUserSpendingRanking
    }
  }
}))

vi.mock('@/composables/useBatchImageAccess', () => ({
  useBatchImageAccess: () => ({ canUseBatchImage: false, refreshBatchImageAccess })
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError
  })
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, string>) => key === 'admin.dashboard.connectionUsageUsers' ? params?.count : key === 'admin.dashboard.connectionUsageAsOf' ? params?.time : key.endsWith('pricingAnomalies.dayCount') ? `${params?.day} ${params?.count}` : key.endsWith('pricingAnomalies.dayTitle') ? `${params?.day} ${params?.date} ${params?.count}` : key
    })
  }
})

const createDashboardStats = (): DashboardStats => ({
  total_users: 0,
  today_new_users: 0,
  active_users: 0,
  hourly_active_users: 0,
  stats_updated_at: '',
  stats_stale: false,
  total_api_keys: 0,
  active_api_keys: 0,
  total_accounts: 0,
  normal_accounts: 0,
  error_accounts: 0,
  ratelimit_accounts: 0,
  overload_accounts: 0,
  total_requests: 0,
  total_input_tokens: 0,
  total_output_tokens: 0,
  total_cache_creation_tokens: 0,
  total_cache_read_tokens: 0,
  total_tokens: 0,
  total_cost: 0,
  total_actual_cost: 0,
  total_account_cost: 0,
  today_requests: 0,
  today_input_tokens: 0,
  today_output_tokens: 0,
  today_cache_creation_tokens: 0,
  today_cache_read_tokens: 0,
  today_tokens: 0,
  today_cost: 0,
  today_actual_cost: 0,
  today_account_cost: 0,
  average_duration_ms: 0,
  uptime: 0,
  rpm: 0,
  tpm: 0
})

const windowStart = '2026-11-27T00:37:00.000Z'
const windowEnd = '2026-11-27T01:37:00.000Z'
const trendPoint = {
  date: windowStart,
  requests: 1,
  input_tokens: 10,
  output_tokens: 20,
  cache_creation_tokens: 0,
  cache_read_tokens: 0,
  total_tokens: 30,
  cost: 0.1,
  actual_cost: 0.08
}

const mountDashboard = () => mount(DashboardView, {
  global: { stubs: {
    AppLayout: { template: '<div><slot /></div>' },
    LoadingSpinner: true,
    Icon: true,
    DateRangePicker: true,
    Select: true,
    ModelDistributionChart: true,
    AdminDashboardTokenBars: true,
    Line: true
  } }
})

const pricingAnomalyFixture = (todayCount = 3, yesterdayCount = 9) => ({
  as_of: '2026-11-27T10:37:25+09:00',
  timezone: 'Asia/Tokyo',
  today: {
    date: '2026-11-27',
    items: todayCount === 0 ? [] : [{
      pricing_model: 'today-missing', group_id: 1, group_name: 'group-one',
      count: todayCount, last_seen: '2026-11-27T10:20:00+09:00'
    }]
  },
  yesterday: {
    date: '2026-11-26',
    items: yesterdayCount === 0 ? [] : [{
      pricing_model: 'yesterday-missing', group_id: null, group_name: '',
      count: yesterdayCount, last_seen: '2026-11-26T23:59:59+09:00'
    }]
  }
})

const rankingItem = (id: number, username: string): UserSpendingRankingItem => ({
  user_id: id, username, email: '', requests: 4, tokens: 50, actual_cost: 2
})
const rankingResponse = (...items: UserSpendingRankingItem[]) => ({
  ranking: items, total_actual_cost: items.length * 2, total_requests: items.length * 4,
  total_tokens: items.length * 50, total_users: items.length, start_date: '', end_date: ''
})
const deferred = () => {
  let resolve!: (value: any) => void
  let reject!: (error: Error) => void
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

async function applyRange(wrapper: ReturnType<typeof mountDashboard>, start: string, end: string) {
  wrapper.findComponent({ name: 'DateRangePicker' }).vm.$emit('change', { startDate: start, endDate: end, preset: null })
  await flushPromises()
}
const button = (wrapper: ReturnType<typeof mountDashboard>, key: string) => wrapper.findAll('button').find(b => b.text() === key)!
const ranking = (wrapper: ReturnType<typeof mountDashboard>) => wrapper.findComponent({ name: 'AdminDashboardUserRanking' })

describe('admin DashboardView', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.useFakeTimers({ toFake: ['Date', 'setTimeout', 'clearTimeout', 'setInterval', 'clearInterval'] })
    vi.setSystemTime(new Date('2026-11-27T01:37:25Z'))
    getWSIngressRuntime.mockReset()
    getSnapshotV2.mockReset()
    getUserUsageTrend.mockReset()
    getUserSpendingRanking.mockReset()
    refreshBatchImageAccess.mockReset()
    showError.mockReset()
    push.mockReset()
    getSnapshotV2.mockResolvedValue({ stats: createDashboardStats(), trend: [trendPoint], models: [], groups: [] })
    getUserUsageTrend.mockResolvedValue({ trend: [] })
    getUserSpendingRanking.mockResolvedValue({
      ranking: [], total_actual_cost: 0, total_requests: 0, total_tokens: 0, total_users: 0,
      start_date: '', end_date: ''
    })
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('V1 removes the old cards, quick actions and user trend requests', async () => {
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      expect.soft(wrapper.text()).not.toContain('admin.dashboard.apiKeys')
      expect.soft(wrapper.text()).not.toContain('admin.dashboard.accounts')
      expect.soft(wrapper.text()).not.toContain('admin.dashboard.quickActions')
      expect.soft(wrapper.text()).not.toContain('admin.dashboard.recentUsage')
      expect.soft(getUserUsageTrend).not.toHaveBeenCalled()
      expect(refreshBatchImageAccess).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
    }
  })

  it('V2 defaults to the last sixty complete minutes', async () => {
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
      const [params] = getSnapshotV2.mock.calls[0]
      expect(params).toStrictEqual({
        start_time: windowStart,
        end_time: windowEnd,
        match_usage_filters: 1,
        granularity: 'minute',
        include_stats: true,
        include_pricing_anomalies: true,
        include_trend: true,
        include_trend_breakdown: true,
        include_model_stats: true,
        include_group_stats: true,
        include_users_trend: false
      })
      expect(params).not.toHaveProperty('start_date')
      expect(params).not.toHaveProperty('end_date')
      expect(wrapper.getComponent({ name: 'AdminDashboardTokenBars' }).props('granularity')).toBe('minute')
    } finally {
      wrapper.unmount()
    }
  })

  it('V3 loads matching ranking windows and preserves the actual minute timestamps for the chart', async () => {
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      expect.soft(getUserSpendingRanking).toHaveBeenCalledTimes(2)
      expect.soft(getUserSpendingRanking).toHaveBeenCalledWith(expect.objectContaining({
        start_time: windowStart, end_time: windowEnd, limit: 12
      }))
      expect.soft(getUserSpendingRanking).toHaveBeenCalledWith(expect.objectContaining({
        start_time: '2026-11-26T00:37:00.000Z', end_time: '2026-11-26T01:37:00.000Z', limit: 50
      }))
      expect(wrapper.findComponent({ name: 'AdminDashboardTokenBars' }).props('trendData')).toEqual([trendPoint])
    } finally {
      wrapper.unmount()
    }
  })

  it('uses the selected dates for overview totals and restores the original range after viewing a day', async () => {
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      getSnapshotV2.mockResolvedValueOnce({
        trend: [{ ...trendPoint, date: '2026-11-23', total_tokens: 9_238_503_956, actual_cost: 12, account_cost: 4 }]
      })
      await button(wrapper, 'dates.last7Days').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="range-tokens"]').text()).toBe('9.24B')
      expect(wrapper.get('[data-testid="range-consumption"]').text()).toBe('¥12.00')
      expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ start_date: '2026-11-21', end_date: '2026-11-27', granularity: 'day' })
      wrapper.getComponent({ name: 'AdminDashboardTokenBars' }).vm.$emit('view-day', '2026-11-23')
      await flushPromises()
      expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ start_date: '2026-11-23', end_date: '2026-11-23', granularity: 'hour' })
      await button(wrapper, 'admin.dashboard.returnToRange').trigger('click')
      await flushPromises()
      expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ start_date: '2026-11-21', end_date: '2026-11-27', granularity: 'day' })
      await button(wrapper, 'admin.dashboard.lastHour').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="range-tokens"]').text()).not.toBe('9.24B')
    } finally { wrapper.unmount() }
  })

  it('preserves column height with unrecorded media and fills a missing period with zero', () => {
    const buckets = buildAdminDashboardTokenBuckets([
      { ...trendPoint, date: '2026-11-25', total_tokens: 50, image_requests: 1, image_tokens: 10, video_requests: null, video_tokens: null }
    ], { start_date: '2026-11-25', end_date: '2026-11-27' }, 'day', new Date('2026-11-28T00:00:00'))
    expect(buckets.map(bucket => bucket.total)).toEqual([50, 0, 0])
    expect(dashboardMediaTokens(buckets[0], 'other')).toBe(40)
    expect(dashboardMediaTokens(buckets[0], 'image')).toBe(10)
    expect(dashboardMediaTokens(buckets[0], 'video')).toBeNull()
  })

  it('keeps a returned hour at the snapshot clock boundary while leaving empty future positions blank', () => {
    const buckets = buildAdminDashboardTokenBuckets(
      [{ ...trendPoint, date: '2026-11-27 20:00', total_tokens: 100 }],
      { start_date: '2026-11-27', end_date: '2026-11-27' },
      'hour',
      new Date('2026-11-27T20:00:00')
    )
    expect(buckets[20]).toMatchObject({ total: 100, incomplete: true, future: false })
    expect(buckets[21]).toMatchObject({ total: null, future: true })
  })

  it('V5 does not issue requests automatically after five minutes', async () => {
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const counts = [getSnapshotV2, getUserUsageTrend, getUserSpendingRanking].map(fn => fn.mock.calls.length)
      await vi.advanceTimersByTimeAsync(5 * 60 * 1000)
      await flushPromises()
      expect([getSnapshotV2, getUserUsageTrend, getUserSpendingRanking].map(fn => fn.mock.calls.length)).toEqual(counts)
    } finally {
      wrapper.unmount()
    }
  })

  it('V4 applies today and seven-day ranges, reloads on granularity change, then restores last hour', async () => {
    getUserSpendingRanking.mockResolvedValue(rankingResponse(rankingItem(1, 'alice')))
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      expect(button(wrapper, 'admin.dashboard.lastHour').attributes('aria-pressed')).toBe('true')
      expect(ranking(wrapper).props('showCompare')).toBe(true)
      expect(wrapper.text()).toContain('admin.dashboard.vsYesterday')
      expect(wrapper.findComponent({ name: 'Select' }).exists()).toBe(false)

      for (const [start, end, grain] of [
        ['2026-11-25', '2026-11-25', 'hour'], ['2026-11-21', '2026-11-27', 'day']
      ]) {
        const calls = getUserSpendingRanking.mock.calls.length
        await applyRange(wrapper, start, end)
        expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ start_date: start, end_date: end, granularity: grain, include_stats: false })
        expect(getSnapshotV2.mock.lastCall?.[0]).not.toHaveProperty('start_time')
        expect(getUserSpendingRanking.mock.calls.slice(calls)).toEqual([[{ start_date: start, end_date: end, limit: 12 }]])
        expect(ranking(wrapper).props('showCompare')).toBe(false)
        expect(wrapper.text()).not.toContain('admin.dashboard.vsYesterday')
        expect(wrapper.findComponent({ name: 'Select' }).exists()).toBe(true)
        expect(button(wrapper, 'admin.dashboard.lastHour').attributes('aria-pressed')).toBe('false')
      }
      const calls = getSnapshotV2.mock.calls.length
      const select = wrapper.findComponent({ name: 'Select' })
      select.vm.$emit('update:modelValue', 'hour')
      select.vm.$emit('change', 'hour')
      await flushPromises()
      expect(getSnapshotV2).toHaveBeenCalledTimes(calls + 1)
      expect(getSnapshotV2.mock.lastCall?.[0].granularity).toBe('hour')
      await button(wrapper, 'admin.dashboard.lastHour').trigger('click')
      await flushPromises()
      expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ start_time: windowStart, end_time: windowEnd, granularity: 'minute', include_stats: false })
      expect(getSnapshotV2.mock.lastCall?.[0]).not.toHaveProperty('start_date')
      expect(ranking(wrapper).props('showCompare')).toBe(true)
      expect(wrapper.findComponent({ name: 'Select' }).exists()).toBe(false)
    } finally { wrapper.unmount() }
  })

  it('keeps exactly two ranking reads for each recent preset and compares site totals', async () => {
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const current = { ...rankingResponse(rankingItem(1, 'alice')), total_users: 10, total_requests: 100, total_tokens: 500, total_actual_cost: 20 }
      const previous = { ...rankingResponse(rankingItem(1, 'alice')), total_users: 5, total_requests: 80, total_tokens: 1000, total_actual_cost: 10 }
      for (const [key, minutes] of [['admin.usage.recentRange.30',30], ['admin.dashboard.lastHour',60], ['admin.usage.recentRange.180',180]] as const) {
        const before = getUserSpendingRanking.mock.calls.length
        getUserSpendingRanking.mockResolvedValueOnce(current).mockResolvedValueOnce(previous)
        await button(wrapper, key).trigger('click'); await flushPromises()
        const calls = getUserSpendingRanking.mock.calls.slice(before)
        expect(calls).toHaveLength(2)
        expect(Date.parse(calls[0]![0].end_time) - Date.parse(calls[0]![0].start_time)).toBe(minutes*60000)
        expect(Date.parse(calls[0]![0].start_time) - Date.parse(calls[1]![0].start_time)).toBe(86400000)
        expect(wrapper.get('[data-testid="site-total-users"]').text()).toContain('100.0%')
        expect(wrapper.get('[data-testid="site-total-requests"]').text()).toContain('25.0%')
      }
    } finally { wrapper.unmount() }
  })
  it('compares today and yesterday at the same local clock and uses full site totals', async () => {
    const now = new Date(2026, 10, 27, 15, 30, 25)
    vi.setSystemTime(now)
    const current = { ...rankingResponse(rankingItem(1, 'alice')), total_users: 128, total_requests: 12580, total_tokens: 8000000, total_actual_cost: 36 }
    const previous = { ...rankingResponse(rankingItem(1, 'alice')), total_users: 100, total_requests: 10000, total_tokens: 10000000, total_actual_cost: 30 }
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const count = getUserSpendingRanking.mock.calls.length
      getUserSpendingRanking.mockResolvedValueOnce(current).mockResolvedValueOnce(previous)
      await button(wrapper, 'dates.today').trigger('click'); await flushPromises()
      expect(getUserSpendingRanking.mock.calls.slice(count)).toEqual([
        [{ start_time: new Date(2026, 10, 27).toISOString(), end_time: new Date(2026, 10, 27, 15, 30).toISOString(), limit: 12 }],
        [{ start_time: new Date(2026, 10, 26).toISOString(), end_time: new Date(2026, 10, 26, 15, 30).toISOString(), limit: 50 }],
      ])
      expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ start_date: '2026-11-27', end_date: '2026-11-27', granularity: 'hour' })
      expect(getSnapshotV2.mock.lastCall?.[0]).not.toHaveProperty('start_time')
      expect(ranking(wrapper).props('showCompare')).toBe(true)
      expect(wrapper.get('[data-testid="site-total-requests"]').text()).toContain('25.8%')
      expect(wrapper.get('[data-testid="site-total-tokens"]').text()).toContain('20.0%')
      expect(wrapper.get('[data-testid="site-total-cost"]').text()).toContain('20.0%')
      expect(wrapper.get('[data-testid="site-total-users"]').text()).toContain('28.0%')
      await ranking(wrapper).get('tbody tr').trigger('click')
      expect(push).toHaveBeenLastCalledWith({ path: '/admin/usage', query: { user_id: '1', start_date: '2026-11-27', end_date: '2026-11-27' } })
      getUserSpendingRanking.mockResolvedValueOnce({ ...current, total_requests: undefined }).mockResolvedValueOnce(previous)
      await applyRange(wrapper, '2026-11-27', '2026-11-27')
      expect(wrapper.get('[data-testid="site-total-requests"]').text()).toContain('—')
      expect(wrapper.get('[data-testid="site-total-requests"]').text()).not.toContain('100%')
      vi.setSystemTime(new Date(2026, 10, 28, 0, 0, 25))
      await button(wrapper, 'common.refresh').trigger('click'); await flushPromises()
      expect(ranking(wrapper).props('showCompare')).toBe(false)
      expect(button(wrapper, 'dates.today').classes()).not.toContain('btn-primary')
      const beforeMidnight = getUserSpendingRanking.mock.calls.length
      await button(wrapper, 'dates.today').trigger('click'); await flushPromises()
      expect(getUserSpendingRanking).toHaveBeenCalledTimes(beforeMidnight)
      expect(ranking(wrapper).props('showCompare')).toBe(true)
      expect(wrapper.get('[data-testid="site-total-users"]').text()).toContain('0')
    } finally { wrapper.unmount() }
  })

  it('V6 renders six fixed overview cards and distinguishes today average from historical average', async () => {
    const stats: DashboardStats = {
      ...createDashboardStats(), today_requests: 12, total_requests: 123,
      today_tokens: 1500, total_tokens: 23000, today_actual_cost: 3,
      today_account_cost: 2, today_cost: 4, total_actual_cost: 51,
      total_account_cost: 42, total_cost: 63, today_new_users: 3, active_users: 7,
      total_users: 23, rpm: 8, tpm: 6000, average_duration_ms: 9999
    }
    getSnapshotV2.mockResolvedValue({ stats, trend: [], models: [], groups: [] })
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const cards = wrapper.get('[data-testid="dashboard-overview"]').findAll('.card')
      expect(cards).toHaveLength(6)
      const paragraphs = (card: number) => cards[card].findAll('p').map(p => p.text())
      expect(paragraphs(0)).toEqual(['admin.dashboard.todayRequestsCard', '12', 'common.total: 123'])
      expect(paragraphs(1)).toEqual(['admin.dashboard.todayTokens', '1.50K', 'common.total: 23.00K'])
      expect(paragraphs(2)).toEqual(['admin.dashboard.todayConsumption', '¥3.00', '$2.00 / $4.00', 'common.total: ¥51.00'])
      expect(cards[2].findAll('[title]').at(-1)?.attributes('title')).toBe('admin.dashboard.actual: ¥51.00 / admin.dashboard.accountCost: $42.00 / admin.dashboard.standard: $63.00')
      expect(paragraphs(3)).toEqual(['admin.dashboard.users', '+3', 'admin.dashboard.activeUsers: 7', 'common.total: 23'])
      expect(paragraphs(4)).toEqual(['admin.dashboard.performance', '8', '6.00K', 'admin.dashboard.todayAvgResponse: —'])
      expect(cards[4].findAll('span').map(span => span.text())).toContain('RPM')
      expect(cards[4].findAll('span').map(span => span.text())).toContain('TPM')
      expect(wrapper.get('[data-testid="today-average-response"]').text()).toBe('—')
      getSnapshotV2.mockResolvedValue({ stats: { ...stats, today_average_duration_ms: null } })
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="today-average-response"]').text()).toBe('—')
      getSnapshotV2.mockResolvedValue({ stats: { ...stats, today_average_duration_ms: 1250 } })
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-testid="today-average-response"]').text()).toBe('1.25s')
      expect(cards[4].text()).not.toContain('10.00s')
      getSnapshotV2.mockResolvedValue({ trend: [], models: [], groups: [], stats: createDashboardStats() })
      await applyRange(wrapper, '2026-11-21', '2026-11-27')
      expect(wrapper.get('[data-testid="today-average-response"]').text()).toBe('1.25s')
    } finally { wrapper.unmount() }
  })

  it('reads WS runtime only after real hover, reuses recent values, and never polls', async () => {
    getWSIngressRuntime.mockResolvedValue({
      sampled_at: '2026-11-27T01:37:25Z', enabled: true, config_state: 'ready',
      budget_total_bytes: 3 * 1024 ** 3, budget_used_bytes: 0,
      ws_budget_limit_bytes: 1.5 * 1024 ** 3, ws_budget_used_bytes: 0,
      open_connections: 0, waiting_first_message: 0, ws_budget_denied_total: 0
    })
    const wrapper = mountDashboard()
    const trigger = () => wrapper.get('[data-testid="ws-runtime-trigger"]')
    const panel = () => document.querySelector('[data-testid="ws-runtime-panel"]')
    try {
      await flushPromises()
      expect(getWSIngressRuntime).not.toHaveBeenCalled()
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(getWSIngressRuntime).not.toHaveBeenCalled()
      await trigger().trigger('focus')
      expect(getWSIngressRuntime).not.toHaveBeenCalled()
      await trigger().trigger('pointerenter', { pointerType: 'mouse' })
      await vi.advanceTimersByTimeAsync(100)
      await trigger().trigger('pointerleave', { pointerType: 'mouse' })
      await vi.advanceTimersByTimeAsync(200)
      expect(getWSIngressRuntime).not.toHaveBeenCalled()
      expect(panel()).toBeNull()
      await trigger().trigger('pointerenter', { pointerType: 'mouse' })
      await vi.advanceTimersByTimeAsync(150)
      await flushPromises()
      expect(getWSIngressRuntime).toHaveBeenCalledTimes(1)
      expect(panel()?.textContent).toContain('admin.dashboard.wsRuntime.connections')
      expect(panel()?.textContent).toContain('0')
      await trigger().trigger('pointerleave', { pointerType: 'mouse' })
      await vi.advanceTimersByTimeAsync(100)
      expect(panel()).toBeNull()
      await trigger().trigger('pointerenter', { pointerType: 'mouse' })
      await vi.advanceTimersByTimeAsync(150)
      expect(getWSIngressRuntime).toHaveBeenCalledTimes(1)
      await vi.advanceTimersByTimeAsync(12_000)
      expect(getWSIngressRuntime).toHaveBeenCalledTimes(1)
      await trigger().trigger('pointerleave', { pointerType: 'mouse' })
      await vi.advanceTimersByTimeAsync(100)
      await trigger().trigger('pointerenter', { pointerType: 'mouse' })
      await vi.advanceTimersByTimeAsync(150)
      await flushPromises()
      expect(getWSIngressRuntime).toHaveBeenCalledTimes(2)
    } finally { wrapper.unmount() }
  })

  it('deduplicates WS status in flight and permits deliberate retry after failure', async () => {
    let reject!: (reason: unknown) => void
    getWSIngressRuntime.mockImplementationOnce(() => new Promise((_resolve, rejectRequest) => { reject = rejectRequest }))
    getWSIngressRuntime.mockRejectedValueOnce({ status: 404 })
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const trigger = wrapper.get('[data-testid="ws-runtime-trigger"]')
      // Keyboard activation is a native button click with detail 0.
      await trigger.trigger('click')
      await flushPromises()
      expect(getWSIngressRuntime).toHaveBeenCalledTimes(1)
      await trigger.trigger('click')
      await trigger.trigger('click')
      expect(getWSIngressRuntime).toHaveBeenCalledTimes(1)
      reject({ status: 403 })
      await flushPromises()
      expect(document.querySelector('[data-testid="ws-runtime-panel"]')?.textContent).toContain('admin.dashboard.wsRuntime.forbidden')
      await trigger.trigger('click')
      await trigger.trigger('pointerenter', { pointerType: 'touch' })
      await vi.advanceTimersByTimeAsync(150)
      expect(getWSIngressRuntime).toHaveBeenCalledTimes(1)
      await trigger.trigger('click')
      await flushPromises()
      expect(getWSIngressRuntime).toHaveBeenCalledTimes(2)
      expect(document.querySelector('[data-testid="ws-runtime-panel"]')?.textContent).toContain('admin.dashboard.wsRuntime.unavailable')
    } finally { wrapper.unmount() }
  })

  it('cancels a pending WS runtime read on unmount and ignores a late response', async () => {
    let resolve!: (value: unknown) => void
    getWSIngressRuntime.mockImplementationOnce(() => new Promise(done => { resolve = done }))
    const wrapper = mountDashboard()
    await flushPromises()
    await wrapper.get('[data-testid="ws-runtime-trigger"]').trigger('click')
    await flushPromises()
    const signal: AbortSignal = getWSIngressRuntime.mock.calls[0][0].signal
    expect(signal.aborted).toBe(false)
    wrapper.unmount()
    expect(signal.aborted).toBe(true)
    resolve({ sampled_at: windowEnd, enabled: true })
    await flushPromises()
    expect(document.querySelector('[data-testid="ws-runtime-panel"]')).toBeNull()
    expect(getWSIngressRuntime).toHaveBeenCalledTimes(1)
  })

  it('keeps the same administrator response across token and profile refresh, not a changed identity', async () => {
    localStorage.setItem('auth_token', 'synthetic-a')
    localStorage.setItem('auth_user', JSON.stringify({ id: 1, role: 'admin', balance: 1 }))
    const runtime = { sampled_at: windowEnd, enabled: true, config_state: 'ready',
      budget_total_bytes: 1024, budget_used_bytes: 0, ws_budget_limit_bytes: 512, ws_budget_used_bytes: 0,
      open_connections: 0, waiting_first_message: 0, ws_budget_denied_total: 0 }
    let resolve!: (v: unknown) => void
    getWSIngressRuntime.mockImplementation(() => new Promise(done => { resolve = done }))
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const trigger = wrapper.get('[data-testid="ws-runtime-trigger"]')
      await trigger.trigger('click')
      await flushPromises()
      const guard = getWSIngressRuntime.mock.calls[0][0].sessionGuard
      localStorage.setItem('auth_token', 'synthetic-b')
      localStorage.setItem('auth_user', JSON.stringify({ id: 1, role: 'admin', balance: 2 }))
      expect(guard('synthetic-b')).toBe(true)
      resolve(runtime)
      await flushPromises()
      expect(document.querySelector('[data-testid="ws-runtime-panel"]')?.textContent).toContain('admin.dashboard.wsRuntime.connections')
      await trigger.trigger('click')
      await vi.advanceTimersByTimeAsync(10001)
      await trigger.trigger('click')
      await flushPromises()
      const nextGuard = getWSIngressRuntime.mock.calls[1][0].sessionGuard
      localStorage.setItem('auth_user', JSON.stringify({ id: 2, role: 'admin' }))
      expect(nextGuard('synthetic-b')).toBe(false)
      resolve(runtime)
      await flushPromises()
      expect(document.querySelector('[data-testid="ws-runtime-panel"]')?.textContent).not.toContain('admin.dashboard.wsRuntime.connections')
    } finally {
      wrapper.unmount()
      localStorage.removeItem('auth_token')
      localStorage.removeItem('auth_user')
    }
  })

  it('connection usage keeps its sampling time on range changes and failures; refresh replaces it', async () => {
    const old = { ws_users: 12, http_users: 45, window_end: '2026-11-27T01:35:30Z' }
    const latest = { ws_users: 0, http_users: 2, window_end: '2026-11-27T01:36:45Z' }
    getSnapshotV2.mockResolvedValue({ stats: { ...createDashboardStats(), connection_usage: old }, generated_at: windowEnd })
    const wrapper = mountDashboard()
    const ws = () => wrapper.get('[data-testid="connection-ws-users"]').text()
    const http = () => wrapper.get('[data-testid="connection-http-users"]').text()
    const time = () => wrapper.get('[data-testid="connection-usage-time"]').text()
    try {
      await flushPromises()
      expect(ws()).toBe('12')
      expect(http()).toBe('45')
      expect(time()).toContain('35:30')
      const originalTime = time()
      expect(wrapper.get('[data-testid="connection-usage"]').text()).toContain('admin.dashboard.connectionUsageScope')
      getSnapshotV2.mockResolvedValue({ stats: { ...createDashboardStats(), connection_usage: latest } })
      await button(wrapper, 'admin.usage.recentRange.30').trigger('click')
      await flushPromises()
      expect(getSnapshotV2.mock.calls.at(-1)?.[0].include_stats).toBe(false)
      expect(ws()).toBe('12')
      expect(time()).toBe(originalTime)
      await button(wrapper, 'dates.today').trigger('click')
      await flushPromises()
      expect(ws()).toBe('12')
      await applyRange(wrapper,'2026-11-21','2026-11-27')
      expect(ws()).toBe('12')
      getSnapshotV2.mockRejectedValueOnce(new Error('snapshot failure'))
      await button(wrapper,'common.refresh').trigger('click')
      await flushPromises()
      expect(showError).toHaveBeenCalled()
      expect(ws()).toBe('12')
      expect(time()).toBe(originalTime)
      await button(wrapper,'common.refresh').trigger('click')
      await flushPromises()
      expect(getSnapshotV2.mock.calls.at(-1)?.[0].include_stats).toBe(true)
      expect(ws()).toBe('0')
      expect(http()).toBe('2')
      expect(time()).toContain('36:45')
      const obsolete = deferred()
      getSnapshotV2.mockReturnValueOnce(obsolete.promise)
      await button(wrapper,'common.refresh').trigger('click')
      await button(wrapper,'admin.usage.recentRange.180').trigger('click')
      await flushPromises()
      obsolete.resolve({ stats: { ...createDashboardStats(), connection_usage: old } })
      await flushPromises()
      expect(ws()).toBe('0')
      expect(time()).toContain('36:45')
    } finally { wrapper.unmount() }
  })

  it('connection usage displays unavailable rather than zero for old or invalid responses', async () => {
    const valid = { ws_users: 0, http_users: 0, window_end: '2026-11-27T01:35:30Z' }
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      expect(wrapper.get('[data-testid="connection-ws-users"]').text()).toBe('—')
      expect(wrapper.get('[data-testid="connection-usage-time"]').text()).toBe('admin.dashboard.connectionUsageMissing')
      for (const usage of [valid, null, undefined, { ...valid, ws_users: -1 }, { ...valid, http_users: 0.5 }, { ...valid, window_end: 'invalid' }]) {
        getSnapshotV2.mockResolvedValue({ stats: { ...createDashboardStats(), connection_usage: usage } })
        await button(wrapper,'common.refresh').trigger('click')
        await flushPromises()
        const expected = usage === valid ? '0' : '—'
        expect(wrapper.get('[data-testid="connection-ws-users"]').text()).toBe(expected)
        expect(wrapper.get('[data-testid="connection-http-users"]').text()).toBe(expected)
        if (usage !== valid) expect(wrapper.get('[data-testid="connection-usage-time"]').text()).toBe('admin.dashboard.connectionUsageMissing')
      }
    } finally { wrapper.unmount() }
  })

  it('V10 clears failed chart data and hides loading or failed ranking rows; refresh follows only snapshot', async () => {
    const initial = rankingItem(1, 'old-user')
    const group = { group_id: 1, group_name: 'old-group', requests: 3, total_tokens: 10, cost: 1, actual_cost: 1, cache_hit_rate: 50 }
    const model = { model: 'old-model', requests: 3, total_tokens: 10, cost: 1, actual_cost: 1 }
    getSnapshotV2.mockResolvedValueOnce({ stats: createDashboardStats(), trend: [trendPoint], models: [model], groups: [group] })
    getUserSpendingRanking.mockResolvedValue(rankingResponse(initial))
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('old-user')
      expect(wrapper.text()).toContain('old-group')
      const snapshot = deferred()
      const nextRank = deferred()
      getSnapshotV2.mockReturnValueOnce(snapshot.promise)
      getUserSpendingRanking.mockReturnValueOnce(nextRank.promise)
      await applyRange(wrapper, '2026-11-21', '2026-11-27')
      expect(button(wrapper, 'common.refresh').attributes('disabled')).toBeDefined()
      expect(ranking(wrapper).props('loading')).toBe(true)
      expect(wrapper.text()).not.toContain('old-user')
      snapshot.reject(new Error('test snapshot failure'))
      await flushPromises()
      expect(showError).toHaveBeenCalledWith('admin.dashboard.failedToLoad')
      expect(wrapper.findComponent({ name: 'AdminDashboardTokenBars' }).props('trendData')).toEqual([])
      expect(wrapper.get('[data-testid="range-tokens"]').text()).toBe('—')
      expect(wrapper.findComponent({ name: 'ModelDistributionChart' }).props('modelStats')).toEqual([])
      expect(wrapper.findComponent({ name: 'AdminDashboardGroupCacheRate' }).props('groups')).toEqual([])
      expect(wrapper.text()).not.toContain('old-group')
      expect(button(wrapper, 'common.refresh').attributes('disabled')).toBeUndefined()
      expect(ranking(wrapper).props('loading')).toBe(true)
      nextRank.reject(new Error('test ranking failure'))
      await flushPromises()
      expect(ranking(wrapper).props('error')).toBe(true)
      expect(wrapper.text()).toContain('admin.dashboard.failedToLoad')
      expect(wrapper.text()).not.toContain('old-user')
    } finally { wrapper.unmount() }
  })

  it('V10 discards late current and yesterday responses when switching ranges', async () => {
    const staleRank = deferred()
    const staleYesterday = deferred()
    const current = rankingItem(2, 'current-user')
    getUserSpendingRanking.mockReturnValueOnce(staleRank.promise).mockReturnValueOnce(staleYesterday.promise)
    getUserSpendingRanking.mockResolvedValue(rankingResponse(current))
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      await applyRange(wrapper, '2026-11-21', '2026-11-27')
      expect(ranking(wrapper).props('items')).toEqual([current])
      expect(ranking(wrapper).props('compare')).toBeNull()
      staleRank.resolve(rankingResponse(rankingItem(1, 'stale-rank')))
      staleYesterday.resolve(rankingResponse(rankingItem(1, 'stale-yesterday')))
      await flushPromises()
      expect(ranking(wrapper).props('items')).toEqual([current])
      expect(ranking(wrapper).props('compare')).toBeNull()
      expect(wrapper.text()).not.toContain('stale-rank')
      expect(wrapper.text()).not.toContain('stale-yesterday')
    } finally { wrapper.unmount() }
  })

  it('V10 clears a successful yesterday comparison on refresh and rejects stale yesterday results', async () => {
    const item = rankingItem(1, 'same-user')
    const initialYesterday = { ...item, actual_cost: 1 }
    getUserSpendingRanking.mockResolvedValueOnce(rankingResponse(item)).mockResolvedValueOnce(rankingResponse(initialYesterday))
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const comparisonCell = () => ranking(wrapper).get('tbody tr').findAll('td').at(-1)!.text()
      expect(ranking(wrapper).props('compare')).toEqual({ items: [initialYesterday], totalUsers: 1, totalRequests: 4, totalTokens: 50, totalActualCost: 2, window: expect.any(String) })
      expect(comparisonCell()).toBe('↑ 100.0%')
      expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ start_time: windowStart, end_time: windowEnd })

      const failedYesterday = deferred()
      getUserSpendingRanking.mockResolvedValueOnce(rankingResponse(item)).mockReturnValueOnce(failedYesterday.promise)
      await vi.advanceTimersByTimeAsync(2 * 60 * 1000)
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(getSnapshotV2).toHaveBeenCalledTimes(2)
      expect(getSnapshotV2.mock.lastCall?.[0]).toStrictEqual({
        start_time: '2026-11-27T00:39:00.000Z', end_time: '2026-11-27T01:39:00.000Z',
        match_usage_filters: 1, granularity: 'minute', include_stats: true, include_pricing_anomalies: true, include_trend: true,
        include_trend_breakdown: true,
        include_model_stats: true, include_group_stats: true, include_users_trend: false
      })
      expect(getUserSpendingRanking.mock.calls.slice(2)).toEqual([
        [{ start_time: '2026-11-27T00:39:00.000Z', end_time: '2026-11-27T01:39:00.000Z', limit: 12 }],
        [{ start_time: '2026-11-26T00:39:00.000Z', end_time: '2026-11-26T01:39:00.000Z', limit: 50 }]
      ])
      // The current row has loaded, but yesterday is still pending. Do not show its previous-period value.
      expect(ranking(wrapper).props('loading')).toBe(false)
      expect(ranking(wrapper).text()).toContain('same-user')
      expect(ranking(wrapper).props('compare')).toBeNull()
      expect(comparisonCell()).toBe('—')
      failedYesterday.reject(new Error('test yesterday ranking failure'))
      await flushPromises()
      expect(ranking(wrapper).props('compare')).toBeNull()
      expect(comparisonCell()).toBe('—')

      const staleYesterday = deferred()
      getUserSpendingRanking.mockResolvedValueOnce(rankingResponse(item)).mockReturnValueOnce(staleYesterday.promise)
      await vi.advanceTimersByTimeAsync(60 * 1000)
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(comparisonCell()).toBe('—')
      const currentYesterday = { ...item, actual_cost: 4 }
      getUserSpendingRanking.mockResolvedValueOnce(rankingResponse(item)).mockResolvedValueOnce(rankingResponse(currentYesterday))
      await vi.advanceTimersByTimeAsync(60 * 1000)
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({ start_time: '2026-11-27T00:41:00.000Z', end_time: '2026-11-27T01:41:00.000Z' })
      expect(ranking(wrapper).props('compare')).toEqual({ items: [currentYesterday], totalUsers: 1, totalRequests: 4, totalTokens: 50, totalActualCost: 2, window: expect.any(String) })
      expect(comparisonCell()).toBe('↓ 50.0%')
      staleYesterday.resolve(rankingResponse(initialYesterday))
      await flushPromises()
      expect(ranking(wrapper).props('compare')).toEqual({ items: [currentYesterday], totalUsers: 1, totalRequests: 4, totalTokens: 50, totalActualCost: 2, window: expect.any(String) })
      expect(comparisonCell()).toBe('↓ 50.0%')
    } finally { wrapper.unmount() }
  })

  it('V10 does not render overview or charts when the first snapshot fails', async () => {
    getSnapshotV2.mockRejectedValueOnce(new Error('test first load failure'))
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      expect(showError).toHaveBeenCalledWith('admin.dashboard.failedToLoad')
      expect(wrapper.find('[data-testid="dashboard-overview"]').exists()).toBe(false)
      expect(wrapper.findComponent({ name: 'AdminDashboardTokenBars' }).exists()).toBe(false)
    } finally { wrapper.unmount() }
  })

  it('shows independent day summaries in a collapsed pricing anomaly card without extra requests', async () => {
    getSnapshotV2.mockResolvedValue({ stats: createDashboardStats(), pricing_anomalies: pricingAnomalyFixture() })
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const card = wrapper.get('[data-testid="pricing-anomalies"]')
      const toggle = card.get('[data-testid="pricing-anomaly-toggle"]')
      const overview = wrapper.get('[data-testid="dashboard-overview"]')
      expect(overview.element.nextElementSibling?.textContent).toContain('admin.dashboard.lastHour')
      expect(card.element.previousElementSibling).toBe(wrapper.getComponent({ name: 'AdminDashboardGroupCacheRate' }).element)
      expect(toggle.attributes('aria-expanded')).toBe('false')
      expect(card.find('[data-testid="pricing-anomaly-details"]').exists()).toBe(false)
      expect(card.get('[data-testid="pricing-anomaly-today-count"]').text()).toContain('3')
      expect(card.get('[data-testid="pricing-anomaly-yesterday-count"]').text()).toContain('9')
      expect(card.text()).not.toContain('admin.dashboard.pricingAnomalies.scopeShort')
      expect(card.classes()).toContain('bg-amber-50/60')
      await toggle.trigger('click')
      expect(toggle.attributes('aria-expanded')).toBe('true')
      const today = card.get('[data-testid="pricing-anomaly-today"]')
      const yesterday = card.get('[data-testid="pricing-anomaly-yesterday"]')
      expect(today.findComponent({ name: 'AdminColumnTable' }).props('layoutKey')).toBe('dashboard-pricing-anomalies:today')
      expect(yesterday.findComponent({ name: 'AdminColumnTable' }).props('layoutKey')).toBe('dashboard-pricing-anomalies:yesterday')
      await today.get('th[data-col-key="pricing-model"] [data-test="col-reorder"]').trigger('keydown', { key: 'ArrowRight' })
      expect(today.findAll('thead th[data-col-key]').map(th => th.attributes('data-col-key'))).toEqual(['group', 'pricing-model', 'calls', 'last-seen'])
      expect(yesterday.findAll('thead th[data-col-key]').map(th => th.attributes('data-col-key'))).toEqual(['pricing-model', 'group', 'calls', 'last-seen'])
      expect(today.text()).toContain('2026-11-27')
      expect(today.text()).toContain('today-missing')
      expect(today.text()).toContain('10:20:00')
      expect(today.text()).not.toContain('yesterday-missing')
      expect(yesterday.text()).toContain('2026-11-26')
      expect(yesterday.text()).toContain('yesterday-missing')
      expect(yesterday.text()).toContain('23:59:59')
      expect(yesterday.text()).not.toContain('today-missing')
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
      await toggle.trigger('click')
      expect(card.find('[data-testid="pricing-anomaly-details"]').exists()).toBe(false)
      expect(getSnapshotV2).toHaveBeenCalledTimes(1)
    } finally { wrapper.unmount() }
  })

  it('keeps zero and unavailable anomaly states distinct and preserves expansion on refresh', async () => {
    getSnapshotV2.mockResolvedValue({ stats: createDashboardStats(), pricing_anomalies: pricingAnomalyFixture(0, 0) })
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const card = wrapper.get('[data-testid="pricing-anomalies"]')
      const toggle = card.get('[data-testid="pricing-anomaly-toggle"]')
      expect(card.get('[data-testid="pricing-anomaly-today-count"]').text()).toContain('0')
      expect(card.get('[data-testid="pricing-anomaly-yesterday-count"]').text()).toContain('0')
      await toggle.trigger('click')
      expect(card.findAll('[data-testid="pricing-anomaly-empty"]')).toHaveLength(2)
      getSnapshotV2.mockResolvedValue({ stats: createDashboardStats() })
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(toggle.attributes('aria-expanded')).toBe('true')
      expect(card.find('[data-testid="pricing-anomaly-unavailable"]').exists()).toBe(true)
      expect(card.find('[data-testid="pricing-anomaly-today-count"]').exists()).toBe(false)
      expect(card.find('[data-testid="pricing-anomaly-yesterday-count"]').exists()).toBe(false)
      getSnapshotV2.mockResolvedValue({ stats: createDashboardStats(), pricing_anomalies: pricingAnomalyFixture(5, 0) })
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(card.get('[data-testid="pricing-anomaly-today-count"]').text()).toContain('5')
      expect(card.get('[data-testid="pricing-anomaly-yesterday"]').find('[data-testid="pricing-anomaly-empty"]').exists()).toBe(true)
      expect(toggle.attributes('aria-expanded')).toBe('true')
    } finally { wrapper.unmount() }
  })

  it('accepts the latest complete anomaly refresh even if a chart-only request supersedes it', async () => {
    getSnapshotV2.mockResolvedValue({ stats: createDashboardStats(), pricing_anomalies: pricingAnomalyFixture() })
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const currentCount = () => wrapper.get('[data-testid="pricing-anomaly-today-count"]').text()
      const delayed = deferred()
      getSnapshotV2.mockReturnValueOnce(delayed.promise)
      await button(wrapper, 'common.refresh').trigger('click')
      await button(wrapper, 'admin.usage.recentRange.30').trigger('click')
      await flushPromises()
      expect(getSnapshotV2.mock.lastCall?.[0]).not.toHaveProperty('include_pricing_anomalies')
      expect(currentCount()).toContain('3')
      delayed.resolve({ stats: createDashboardStats(), pricing_anomalies: pricingAnomalyFixture(7, 10) })
      await flushPromises()
      expect(currentCount()).toContain('7')

      const obsolete = deferred()
      getSnapshotV2.mockReturnValueOnce(obsolete.promise)
      await button(wrapper, 'common.refresh').trigger('click')
      // Changing the chart range enables the refresh control via the original chart sequence.
      await button(wrapper, 'admin.usage.recentRange.180').trigger('click')
      await flushPromises()
      getSnapshotV2.mockResolvedValue({ stats: createDashboardStats(), pricing_anomalies: pricingAnomalyFixture(8, 11) })
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(currentCount()).toContain('8')
      obsolete.resolve({ stats: createDashboardStats(), pricing_anomalies: pricingAnomalyFixture(1, 1) })
      await flushPromises()
      expect(currentCount()).toContain('8')
    } finally { wrapper.unmount() }
  })

  it('V11 passes precise model filters and preserves the cross-midnight window when drilling down', async () => {
    vi.setSystemTime(new Date(2026, 10, 27, 0, 20, 25))
    const item = rankingItem(9, 'midnight')
    getUserSpendingRanking.mockResolvedValue(rankingResponse(item))
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const model = wrapper.findComponent({ name: 'ModelDistributionChart' })
      const oldInstance = model.vm.$.uid
      const end = new Date(2026, 10, 27, 0, 20).toISOString()
      const start = new Date(2026, 10, 26, 23, 20).toISOString()
      expect(model.props('filters')).toEqual({ start_time: start, end_time: end })
      expect(model.props('enableRankingView')).toBe(false)
      ranking(wrapper).vm.$emit('row-click', item)
      expect(push).toHaveBeenLastCalledWith({ path: '/admin/usage', query: { user_id: '9', start_time: start, end_time: end } })
      await applyRange(wrapper, '2026-11-21', '2026-11-27')
      expect(wrapper.findComponent({ name: 'ModelDistributionChart' }).vm.$.uid).not.toBe(oldInstance)
      expect(wrapper.findComponent({ name: 'ModelDistributionChart' }).props('filters')).toEqual({})
      ranking(wrapper).vm.$emit('row-click', item)
      expect(push).toHaveBeenLastCalledWith({ path: '/admin/usage', query: { user_id: '9', start_date: '2026-11-21', end_date: '2026-11-27' } })
    } finally { wrapper.unmount() }
  })

  it('V11 remounts the model chart for both same-mode range changes', async () => {
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      const model = () => wrapper.getComponent({ name: 'ModelDistributionChart' })
      const initialHourUid = model().vm.$.uid
      expect(model().props('filters')).toEqual({ start_time: windowStart, end_time: windowEnd })
      await vi.advanceTimersByTimeAsync(60 * 1000)
      await button(wrapper, 'common.refresh').trigger('click')
      await flushPromises()
      expect(model().props('filters')).toEqual({ start_time: '2026-11-27T00:38:00.000Z', end_time: '2026-11-27T01:38:00.000Z' })
      expect.soft(model().vm.$.uid).not.toBe(initialHourUid)

      await applyRange(wrapper, '2026-11-21', '2026-11-27')
      const initialDateUid = model().vm.$.uid
      expect(model().props('startDate')).toBe('2026-11-21')
      expect(model().props('endDate')).toBe('2026-11-27')
      expect(model().props('filters')).toEqual({})
      await applyRange(wrapper, '2026-11-20', '2026-11-26')
      expect(model().props('startDate')).toBe('2026-11-20')
      expect(model().props('endDate')).toBe('2026-11-26')
      expect(model().props('filters')).toEqual({})
      expect.soft(model().vm.$.uid).not.toBe(initialDateUid)
    } finally { wrapper.unmount() }
  })

  it('V11 excludes the next date when the precise window ends at local midnight', async () => {
    vi.setSystemTime(new Date(2026, 10, 27, 0, 0, 25))
    const item = rankingItem(9, 'exact-midnight')
    getUserSpendingRanking.mockResolvedValue(rankingResponse(item))
    const wrapper = mountDashboard()
    try {
      await flushPromises()
      expect(getSnapshotV2.mock.lastCall?.[0]).toMatchObject({
        start_time: new Date(2026, 10, 26, 23, 0).toISOString(),
        end_time: new Date(2026, 10, 27, 0, 0).toISOString()
      })
      await ranking(wrapper).get('tbody tr').trigger('click')
      expect(push).toHaveBeenCalledTimes(1)
      expect(push).toHaveBeenLastCalledWith({ path: '/admin/usage', query: { user_id: '9', start_time: new Date(2026, 10, 26, 23, 0).toISOString(), end_time: new Date(2026, 10, 27, 0, 0).toISOString() } })
    } finally { wrapper.unmount() }
  })
})
