<template>
  <AppLayout>
    <div class="space-y-6">
      <div v-if="loading" class="flex items-center justify-center py-12">
        <LoadingSpinner />
      </div>

      <template v-else-if="stats">
        <div class="grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-6" data-testid="dashboard-overview">
          <div class="card p-4">
            <div class="flex items-center gap-3">
              <div class="rounded-lg bg-green-100 p-2 dark:bg-green-900/30">
                <Icon name="chart" size="md" class="text-green-600 dark:text-green-400" :stroke-width="2" />
              </div>
              <div class="min-w-0">
                <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.todayRequestsCard') }}</p>
                <p class="text-xl font-bold text-gray-900 dark:text-white">{{ formatNumber(stats.today_requests) }}</p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('common.total') }}: {{ formatNumber(stats.total_requests) }}</p>
              </div>
            </div>
          </div>

          <div class="card p-4">
            <div class="flex items-center gap-3">
              <div class="rounded-lg bg-amber-100 p-2 dark:bg-amber-900/30">
                <Icon name="cube" size="md" class="text-amber-600 dark:text-amber-400" :stroke-width="2" />
              </div>
              <div class="min-w-0">
                <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.todayTokens') }}</p>
                <p class="text-xl font-bold text-gray-900 dark:text-white">{{ formatTokens(stats.today_tokens) }}</p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('common.total') }}: {{ formatTokens(stats.total_tokens) }}</p>
              </div>
            </div>
          </div>

          <div class="card p-4">
            <div class="flex items-center gap-3">
              <div class="rounded-lg bg-indigo-100 p-2 dark:bg-indigo-900/30">
                <Icon name="database" size="md" class="text-indigo-600 dark:text-indigo-400" :stroke-width="2" />
              </div>
              <div class="min-w-0">
                <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.todayConsumption') }}</p>
                <p class="text-xl font-bold text-green-600 dark:text-green-400" :title="t('admin.dashboard.actual')">${{ formatCost(stats.today_actual_cost) }}</p>
                <p class="text-xs">
                  <span class="text-orange-500 dark:text-orange-400" :title="t('admin.dashboard.accountCost')">${{ formatCost(stats.today_account_cost) }}</span>
                  <span class="text-gray-400 dark:text-gray-500"> / </span>
                  <span class="text-gray-400 dark:text-gray-500" :title="t('admin.dashboard.standard')">${{ formatCost(stats.today_cost) }}</span>
                </p>
                <p class="text-xs text-gray-500 dark:text-gray-400">
                  {{ t('common.total') }}:
                  <span class="text-green-600 dark:text-green-400" :title="totalCostTitle">${{ formatCost(stats.total_actual_cost) }}</span>
                </p>
              </div>
            </div>
          </div>

          <div class="card p-4">
            <div class="flex items-center gap-3">
              <div class="rounded-lg bg-emerald-100 p-2 dark:bg-emerald-900/30">
                <Icon name="userPlus" size="md" class="text-emerald-600 dark:text-emerald-400" :stroke-width="2" />
              </div>
              <div class="min-w-0">
                <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.users') }}</p>
                <p class="text-xl font-bold text-emerald-600 dark:text-emerald-400">+{{ formatNumber(stats.today_new_users) }}</p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.activeUsers') }}: {{ formatNumber(stats.active_users) }}</p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('common.total') }}: {{ formatNumber(stats.total_users) }}</p>
              </div>
            </div>
          </div>

          <div class="card p-4">
            <div class="flex items-center gap-3">
              <div class="rounded-lg bg-violet-100 p-2 dark:bg-violet-900/30">
                <Icon name="bolt" size="md" class="text-violet-600 dark:text-violet-400" :stroke-width="2" />
              </div>
              <div class="min-w-0">
                <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.performance') }}</p>
                <div class="flex items-baseline gap-2">
                  <p class="text-xl font-bold text-gray-900 dark:text-white">{{ formatTokens(stats.rpm) }}</p>
                  <span class="text-xs text-gray-500 dark:text-gray-400">RPM</span>
                </div>
                <div class="flex items-baseline gap-2">
                  <p class="text-sm font-semibold text-violet-600 dark:text-violet-400">{{ formatTokens(stats.tpm) }}</p>
                  <span class="text-xs text-gray-500 dark:text-gray-400">TPM</span>
                </div>
                <p class="text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.dashboard.todayAvgResponse') }}: <span data-testid="today-average-response">{{ stats.today_average_duration_ms == null ? '—' : formatDuration(stats.today_average_duration_ms) }}</span>
                </p>
              </div>
            </div>
          </div>
          <div class="card min-w-0 p-4" data-testid="connection-usage">
            <div class="flex items-start gap-3">
              <div class="shrink-0 rounded-lg bg-cyan-100 p-2 dark:bg-cyan-900/30">
                <Icon name="globe" size="md" class="text-cyan-600 dark:text-cyan-400" :stroke-width="2" />
              </div>
              <div class="min-w-0 break-words">
                <p class="text-xs font-medium text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.connectionUsageTitle') }}</p>
                <p class="text-sm font-semibold text-gray-900 dark:text-white">
                  WS <span data-testid="connection-ws-users">{{ connectionUsage ? t('admin.dashboard.connectionUsageUsers', { count: formatNumber(connectionUsage.ws_users) }) : '—' }}</span>
                </p>
                <p class="text-sm font-semibold text-gray-900 dark:text-white">
                  HTTP <span data-testid="connection-http-users">{{ connectionUsage ? t('admin.dashboard.connectionUsageUsers', { count: formatNumber(connectionUsage.http_users) }) : '—' }}</span>
                </p>
                <p class="text-xs text-gray-500 dark:text-gray-400" data-testid="connection-usage-time">
                  {{ connectionUsage ? t('admin.dashboard.connectionUsageAsOf', { time: formatDateTime(connectionUsage.window_end) }) : t('admin.dashboard.connectionUsageMissing') }}
                </p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.connectionUsageScope') }}</p>
              </div>
            </div>
          </div>
        </div>

        <AdminDashboardPricingAnomalies :data="pricingAnomalies" />

        <div class="card p-4">
          <div class="flex flex-wrap items-center gap-4">
            <button v-for="minutes in recentMinutes" :key="minutes" type="button" :class="['btn', recentMode === minutes ? 'btn-primary' : 'btn-secondary']" :aria-pressed="recentMode === minutes" @click="selectRecent(minutes)">
              {{ minutes === 60 ? t('admin.dashboard.lastHour') : t('admin.usage.recentRange.' + minutes) }}
            </button>
            <button type="button" :class="['btn', recentMode === null && isToday ? 'btn-primary' : 'btn-secondary']" @click="selectToday">{{ t('dates.today') }}</button>
            <span v-if="preciseWindow && recentMode !== null" class="text-xs text-gray-500">{{ displayAdminWindow(preciseWindow.start_time, preciseWindow.end_time) }}</span>
            <div class="flex items-center gap-2">
              <span class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.dashboard.timeRange') }}:</span>
              <DateRangePicker v-model:start-date="startDate" v-model:end-date="endDate" @change="onDateRangeChange" />
            </div>
            <div v-if="recentMode === null" class="flex items-center gap-2">
              <span class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.dashboard.granularity') }}:</span>
              <div class="w-28">
                <Select v-model="granularity" :options="granularityOptions" @change="loadChartData" />
              </div>
            </div>
            <button type="button" class="btn btn-secondary" :disabled="chartsLoading" @click="loadDashboardStats">{{ t('common.refresh') }}</button>
          </div>
        </div>

        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <TokenUsageTrend :trend-data="trendData" :loading="chartsLoading" :show-cache-hit-rate="false" />
          <ModelDistributionChart admin-layout-key="dashboard-model"
            :key="rangeKey"
            :model-stats="modelStats"
            :enable-ranking-view="false"
            :loading="chartsLoading"
            :start-date="recentMode === null ? startDate : undefined"
            :end-date="recentMode === null ? endDate : undefined"
            :filters="modelFilters"
          />
        </div>

        <div class="grid grid-cols-1 gap-6 lg:grid-cols-3">
          <AdminDashboardUserRanking
            class="min-w-0 lg:col-span-2"
            :items="rankingItems"
            :total-actual-cost="rankingTotalActualCost"
            :total-requests="rankingTotalRequests"
            :total-tokens="rankingTotalTokens"
            :total-users="rankingTotalUsers"
            :compare="compare"
            :show-compare="showRankingComparison"
            :current-window="rankingWindowLabel"
            :previous-window="yesterdayWindowLabel"
            :different-duration="rankingDifferentDuration"
            :loading="rankingLoading"
            :error="rankingError"
            @row-click="goToUserUsage"
          />
          <AdminDashboardGroupCacheRate :groups="groupStats" :loading="chartsLoading" :range-label="groupCacheRateWindow" :date-mode="recentMode === null" />
        </div>
        <AccountPerformancePanel admin-layout-key="dashboard-account-performance" :range="performanceRange" :refresh-token="performanceRefresh" />
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'
import { adminAPI } from '@/api/admin'
import type { PricingAnomalyDays } from '@/api/admin/dashboard'
import type { DashboardStats, GroupStat, ModelStat, TrendDataPoint, UserSpendingRankingItem } from '@/types'
import { formatDateTime } from '@/utils/format'
import { getGranularityForDateRange, getTodayRangeDates } from '@/utils/dateRange'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import Select from '@/components/common/Select.vue'
import ModelDistributionChart from '@/components/charts/ModelDistributionChart.vue'
import TokenUsageTrend from '@/components/charts/TokenUsageTrend.vue'
import AdminDashboardUserRanking from '@/components/admin/dashboard/AdminDashboardUserRanking.vue'
import AccountPerformancePanel from '@/components/admin/usage/AccountPerformancePanel.vue'
import { recentMinutes, makeRecentRange, makeTodayRankingWindows, displayAdminWindow, type RecentMinutes } from '@/utils/adminRecentRange'
import AdminDashboardGroupCacheRate from '@/components/admin/dashboard/AdminDashboardGroupCacheRate.vue'
import AdminDashboardPricingAnomalies from '@/components/admin/dashboard/AdminDashboardPricingAnomalies.vue'

const { t } = useI18n()
const router = useRouter()
const appStore = useAppStore()
const stats = ref<DashboardStats | null>(null)
const pricingAnomalies = ref<PricingAnomalyDays | null>(null)
const connectionUsage = computed(() => {
  const usage = stats.value?.connection_usage
  if (!usage || !Number.isSafeInteger(usage.ws_users) || usage.ws_users < 0 ||
    !Number.isSafeInteger(usage.http_users) || usage.http_users < 0 ||
    typeof usage.window_end !== 'string' || !Number.isFinite(Date.parse(usage.window_end))) return null
  return usage
})
const loading = ref(false)
const chartsLoading = ref(false)
const rankingLoading = ref(false)
const rankingError = ref(false)
const trendData = ref<TrendDataPoint[]>([])
const modelStats = ref<ModelStat[]>([])
const groupStats = ref<GroupStat[]>([])
const groupCacheRateWindow = ref('')
const rankingItems = ref<UserSpendingRankingItem[]>([])
const rankingTotalActualCost = ref(0)
const rankingTotalRequests = ref(0)
const rankingTotalTokens = ref(0)
const rankingTotalUsers = ref(0)
const compare = ref<{ items: UserSpendingRankingItem[]; totalUsers: number; totalRequests: number; totalTokens: number; totalActualCost: number; window?: string } | null>(null)
const showRankingComparison = ref(true)
const rankingWindowLabel = ref('')
const yesterdayWindowLabel = ref('')
const rankingDifferentDuration = ref(false)
let chartLoadSeq = 0
let pricingAnomalyLoadSeq = 0
let rankingLoadSeq = 0
let compareLoadSeq = 0

const recentMode = ref<RecentMinutes | null>(60)
const performanceRefresh = ref(0)
const granularity = ref<'day' | 'hour'>('hour')
const defaultRange = getTodayRangeDates()
const startDate = ref(defaultRange.start)
const endDate = ref(defaultRange.end)
type PreciseRange = { start_time: string; end_time: string }
type DateRange = { start_date: string; end_date: string }
type DashboardRange = PreciseRange | DateRange
const preciseWindow = ref<PreciseRange | null>(null)
const granularityOptions = computed(() => [
  { value: 'day', label: t('admin.dashboard.day') },
  { value: 'hour', label: t('admin.dashboard.hour') }
])
const modelFilters = computed(() => recentMode.value !== null ? (preciseWindow.value ?? {}) : {})
const loadedTodayDate = ref(defaultRange.start)
const isToday = computed(() => startDate.value === loadedTodayDate.value && endDate.value === loadedTodayDate.value)
const performanceRange = computed(() => recentMode.value !== null ? preciseWindow.value : isToday.value ? { start_date: startDate.value, end_date: endDate.value } : null)
const rangeKey = computed(() => recentMode.value !== null
  ? `lastHour:${preciseWindow.value?.start_time}:${preciseWindow.value?.end_time}`
  : `dates:${startDate.value}:${endDate.value}`)

const formatTokens = (value: number | undefined): string => {
  if (value == null) return '0'
  if (value >= 1_000_000_000) return `${(value / 1_000_000_000).toFixed(2)}B`
  if (value >= 1_000_000) return `${(value / 1_000_000).toFixed(2)}M`
  if (value >= 1_000) return `${(value / 1_000).toFixed(2)}K`
  return value.toLocaleString()
}
const toFiniteNumber = (value: unknown): number => {
  const numberValue = Number(value)
  return Number.isFinite(numberValue) ? numberValue : 0
}
const formatNumber = (value: number | null | undefined): string => toFiniteNumber(value).toLocaleString()
const formatCost = (value: number | null | undefined): string => {
  const safeValue = toFiniteNumber(value)
  if (safeValue >= 1000) return (safeValue / 1000).toFixed(2) + 'K'
  if (safeValue >= 1) return safeValue.toFixed(2)
  if (safeValue >= 0.01) return safeValue.toFixed(3)
  return safeValue.toFixed(4)
}
const formatDuration = (ms: number): string => ms >= 1000 ? `${(ms / 1000).toFixed(2)}s` : `${Math.round(ms)}ms`
const totalCostTitle = computed(() => [
  `${t('admin.dashboard.actual')}: $${formatCost(stats.value?.total_actual_cost)}`,
  `${t('admin.dashboard.accountCost')}: $${formatCost(stats.value?.total_account_cost)}`,
  `${t('admin.dashboard.standard')}: $${formatCost(stats.value?.total_cost)}`
].join(' / '))

const goToUserUsage = (item: UserSpendingRankingItem) => {
  const precise = recentMode.value !== null ? preciseWindow.value : null
  void router.push({
    path: '/admin/usage',
    query: {
      user_id: String(item.user_id),
      ...(precise ?? { start_date: startDate.value, end_date: endDate.value })
    }
  })
}

const localMinuteLabel = (date: string): string => {
  const local = new Date(date)
  return `${String(local.getHours()).padStart(2, '0')}:${String(local.getMinutes()).padStart(2, '0')}`
}

const loadDashboardSnapshot = async (range: DashboardRange, includeStats: boolean) => {
  const currentSeq = ++chartLoadSeq
  if (includeStats) pricingAnomalyLoadSeq = currentSeq
  if (includeStats && !stats.value) loading.value = true
  chartsLoading.value = true
  groupCacheRateWindow.value = ''
  try {
    const precise = 'start_time' in range
    const response = await adminAPI.dashboard.getSnapshotV2({
      ...range,
      match_usage_filters: 1,
      granularity: precise ? 'minute' : granularity.value,
      include_stats: includeStats,
      ...(includeStats ? { include_pricing_anomalies: true } : {}),
      include_trend: true,
      include_model_stats: true,
      include_group_stats: true,
      include_users_trend: false
    })
    // Chart-only requests supersede chart data, not the last complete anomaly refresh.
    if (includeStats && currentSeq === pricingAnomalyLoadSeq) {
      pricingAnomalies.value = response.pricing_anomalies ?? null
    }
    if (currentSeq !== chartLoadSeq) return
    if (includeStats && response.stats) stats.value = response.stats
    trendData.value = precise
      ? (response.trend || []).map(point => ({ ...point, date: localMinuteLabel(point.date) }))
      : response.trend || []
    modelStats.value = response.models || []
    groupStats.value = response.groups || []
    groupCacheRateWindow.value = 'start_time' in range ? displayAdminWindow(range.start_time, range.end_time) : [response.start_date || range.start_date, response.end_date || range.end_date].join(' – ')
  } catch (error) {
    if (includeStats && currentSeq === pricingAnomalyLoadSeq) pricingAnomalies.value = null
    if (currentSeq !== chartLoadSeq) return
    trendData.value = []
    modelStats.value = []
    groupStats.value = []
    groupCacheRateWindow.value = ''
    appStore.showError(t('admin.dashboard.failedToLoad'))
    console.error('Error loading dashboard snapshot:', error)
  } finally {
    if (currentSeq === chartLoadSeq) {
      loading.value = false
      chartsLoading.value = false
    }
  }
}

const validTotal = (value: unknown): number => typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : Number.NaN
const loadUserSpendingRanking = async (range: DashboardRange | null) => {
  const currentSeq = ++rankingLoadSeq
  rankingLoading.value = true
  rankingError.value = false
  rankingItems.value = []
  rankingTotalActualCost.value = 0
  rankingTotalRequests.value = 0
  rankingTotalTokens.value = 0
  rankingTotalUsers.value = 0
  if (!range) { rankingLoading.value = false; return }
  try {
    const response = await adminAPI.dashboard.getUserSpendingRanking({ ...range, limit: 12 })
    if (currentSeq !== rankingLoadSeq) return
    rankingItems.value = response.ranking || []
    rankingTotalActualCost.value = validTotal(response.total_actual_cost)
    rankingTotalRequests.value = validTotal(response.total_requests)
    rankingTotalTokens.value = validTotal(response.total_tokens)
    rankingTotalUsers.value = validTotal(response.total_users)
  } catch (error) {
    if (currentSeq !== rankingLoadSeq) return
    console.error('Error loading user spending ranking:', error)
    rankingError.value = true
  } finally {
    if (currentSeq === rankingLoadSeq) rankingLoading.value = false
  }
}

const loadYesterdayRanking = async (range: PreciseRange | null) => {
  const currentSeq = ++compareLoadSeq
  compare.value = null
  if (!range) return
  try {
    const response = await adminAPI.dashboard.getUserSpendingRanking({ ...range, limit: 50 })
    if (currentSeq !== compareLoadSeq) return
    compare.value = {
      items: response.ranking || [],
      totalUsers: validTotal(response.total_users),
      totalRequests: validTotal(response.total_requests),
      totalTokens: validTotal(response.total_tokens),
      totalActualCost: validTotal(response.total_actual_cost),
      window: displayAdminWindow(range.start_time, range.end_time)
    }
  } catch (error) {
    if (currentSeq !== compareLoadSeq) return
    console.error('Error loading yesterday ranking:', error)
  }
}

const durationMinutes = (range: PreciseRange) => (Date.parse(range.end_time) - Date.parse(range.start_time)) / 60000
const load = async (includeStats: boolean) => {
  const now = new Date()
  loadedTodayDate.value = getTodayRangeDates(now).start
  let range: DashboardRange
  let rankingRange: DashboardRange | null
  let currentWindow: PreciseRange | null = null
  let previousWindow: PreciseRange | null = null
  if (recentMode.value !== null) {
    preciseWindow.value = makeRecentRange(recentMode.value, now.getTime())
    range = rankingRange = currentWindow = preciseWindow.value
    const yesterday = (value: string) => new Date(Date.parse(value) - 24 * 60 * 60 * 1000).toISOString()
    previousWindow = { start_time: yesterday(currentWindow.start_time), end_time: yesterday(currentWindow.end_time) }
  } else {
    range = rankingRange = { start_date: startDate.value, end_date: endDate.value }
    if (isToday.value) {
      const windows = makeTodayRankingWindows(now)
      currentWindow = windows.current
      rankingRange = durationMinutes(currentWindow) > 0 ? currentWindow : null
      previousWindow = windows.previous
    }
  }
  showRankingComparison.value = recentMode.value !== null || isToday.value
  rankingDifferentDuration.value = !!(currentWindow && previousWindow && durationMinutes(currentWindow) !== durationMinutes(previousWindow))
  const label = (window: PreciseRange | null) => window
    ? displayAdminWindow(window.start_time, window.end_time) + (rankingDifferentDuration.value
      ? ` (${t('admin.dashboard.windowMinutes', { minutes: durationMinutes(window) })})` : '')
    : ''
  rankingWindowLabel.value = label(currentWindow)
  yesterdayWindowLabel.value = label(previousWindow)
  await Promise.all([loadDashboardSnapshot(range, includeStats), loadUserSpendingRanking(rankingRange), loadYesterdayRanking(previousWindow)])
}
const loadDashboardStats = () => { performanceRefresh.value++; return load(true) }
const loadChartData = () => load(false)
const selectRecent = (minutes: RecentMinutes) => {
  recentMode.value = minutes
  return loadChartData()
}
const onDateRangeChange = (range: { startDate: string; endDate: string; preset: string | null }) => {
  startDate.value = range.startDate
  endDate.value = range.endDate
  recentMode.value = null
  granularity.value = getGranularityForDateRange(startDate.value, endDate.value)
  return loadChartData()
}

const selectToday = () => { const today = getTodayRangeDates(); return onDateRangeChange({ startDate: today.start, endDate: today.end, preset: 'today' }) }
onMounted(loadDashboardStats)
</script>
