<template>
  <AppLayout>
    <div class="dashboard-layout space-y-6">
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
                <p class="flex flex-wrap items-center text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t(isDateScope ? 'admin.dashboard.rangeRequests' : 'admin.dashboard.todayRequestsCard') }}
                  <LoadingSpinner v-if="chartsLoading" size="sm" class="ml-1.5" />
                  <span v-else-if="isDateScope" :class="rangeTag">{{ selectedRangeLabel }}</span>
                </p>
                <p class="text-xl font-bold text-gray-900 dark:text-white" :class="{ 'opacity-50': chartsLoading }" data-testid="range-requests">{{ displayedUsage ? formatNumber(displayedUsage.requests) : '—' }}</p>
                <p v-if="chartsFailed" class="text-xs text-red-500">{{ rangeLoadError }}</p>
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
                <p class="flex flex-wrap items-center text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t(isDateScope ? 'admin.dashboard.totalTokens' : 'admin.dashboard.todayTokens') }}
                  <LoadingSpinner v-if="chartsLoading" size="sm" class="ml-1.5" />
                  <span v-else-if="isDateScope" :class="rangeTag">{{ selectedRangeLabel }}</span>
                </p>
                <p class="text-xl font-bold text-gray-900 dark:text-white" :class="{ 'opacity-50': chartsLoading }" data-testid="range-tokens">{{ displayedUsage ? formatDashboardTokens(displayedUsage.tokens) : '—' }}</p>
                <p v-if="chartsFailed" class="text-xs text-red-500">{{ rangeLoadError }}</p>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('common.total') }}: {{ formatDashboardTokens(stats.total_tokens ?? 0) }}</p>
              </div>
            </div>
          </div>

          <div class="card p-4">
            <div class="flex items-center gap-3">
              <div class="rounded-lg bg-indigo-100 p-2 dark:bg-indigo-900/30">
                <Icon name="database" size="md" class="text-indigo-600 dark:text-indigo-400" :stroke-width="2" />
              </div>
              <div class="min-w-0">
                <p class="flex flex-wrap items-center text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t(isDateScope ? 'admin.dashboard.rangeConsumption' : 'admin.dashboard.todayConsumption') }}
                  <LoadingSpinner v-if="chartsLoading" size="sm" class="ml-1.5" />
                  <span v-else-if="isDateScope" :class="rangeTag">{{ selectedRangeLabel }}</span>
                </p>
                <p class="text-xl font-bold text-green-600 dark:text-green-400" :class="{ 'opacity-50': chartsLoading }" :title="t('admin.dashboard.actual')" data-testid="range-consumption">{{ displayedUsage ? '¥' + formatCost(displayedUsage.actual) : '—' }}</p>
                <p v-if="chartsFailed" class="text-xs text-red-500">{{ rangeLoadError }}</p>
                <p class="text-xs">
                  <span class="text-orange-500 dark:text-orange-400" :title="t('admin.dashboard.accountCost')">{{ displayedUsage?.account == null ? '—' : '$' + formatCost(displayedUsage.account) }}</span>
                  <span class="text-gray-400 dark:text-gray-500"> / </span>
                  <span class="text-gray-400 dark:text-gray-500" :title="t('admin.dashboard.standard')">{{ displayedUsage ? '$' + formatCost(displayedUsage.standard) : '—' }}</span>
                </p>
                <p class="text-xs text-gray-500 dark:text-gray-400">
                  {{ t('common.total') }}:
                  <span class="text-green-600 dark:text-green-400" :title="totalCostTitle">¥{{ formatCost(stats.total_actual_cost) }}</span>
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
                  <p class="text-xl font-bold text-gray-900 dark:text-white">{{ formatDashboardTokens(stats.rpm ?? 0) }}</p>
                  <span class="text-xs text-gray-500 dark:text-gray-400">RPM</span>
                </div>
                <div class="flex items-baseline gap-2">
                  <p class="text-sm font-semibold text-violet-600 dark:text-violet-400">{{ formatDashboardTokens(stats.tpm ?? 0) }}</p>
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
                  <WSIngressStatusTooltip>
                    WS <span data-testid="connection-ws-users">{{ connectionUsage ? t('admin.dashboard.connectionUsageUsers', { count: formatNumber(connectionUsage.ws_users) }) : '—' }}</span>
                  </WSIngressStatusTooltip>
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

        <div class="card p-4">
          <div class="flex flex-wrap items-center gap-4">
            <button v-for="minutes in recentMinutes" :key="minutes" type="button" :class="['btn', recentMode === minutes ? 'btn-primary' : 'btn-secondary']" :aria-pressed="recentMode === minutes" @click="selectRecent(minutes)">
              {{ minutes === 60 ? t('admin.dashboard.lastHour') : t('admin.usage.recentRange.' + minutes) }}
            </button>
            <button v-for="preset in datePresets" :key="preset" type="button" :class="['btn', activePreset === preset ? 'btn-primary' : 'btn-secondary']" :aria-pressed="activePreset === preset" @click="selectDatePreset(preset)">
              {{ t(dashboardDatePresetLabels[preset]) }}
            </button>
            <div class="flex items-center gap-2">
              <span class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.dashboard.timeRange') }}:</span>
              <DateRangePicker v-model:start-date="startDate" v-model:end-date="endDate" @change="onDateRangeChange" />
            </div>
            <div v-if="recentMode === null" class="flex items-center gap-2">
              <span class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.dashboard.granularity') }}:</span>
              <div :class="hourAllowed ? 'w-28' : 'w-40'">
                <Select v-model="granularity" :options="granularityOptions" @change="loadChartData" />
              </div>
            </div>
            <button type="button" class="btn btn-secondary" :disabled="chartsLoading" @click="loadDashboardStats">{{ t('common.refresh') }}</button>
            <button v-if="returnPoint" type="button" class="btn btn-secondary" @click="returnToDateRange">
              {{ t('admin.dashboard.returnToRange', { range: returnPoint.label }) }}
            </button>
            <span v-if="preciseWindow && recentMode !== null" class="text-xs text-gray-500">{{ displayAdminWindow(preciseWindow.start_time, preciseWindow.end_time) }}</span>
          </div>
        </div>

        <div class="dashboard-primary">
          <AdminDashboardTokenBars
            :trend-data="trendData"
            :range="shownTrendRange"
            :granularity="shownGranularity"
            :as-of="trendAsOf"
            :loading="chartsLoading"
            :failed="chartsFailed"
            @view-day="viewDay"
          />
          <AdminDashboardGroupCacheRate class="dashboard-cache" :groups="groupStats" :loading="chartsLoading" :range-label="groupCacheRateWindow" :date-mode="recentMode === null" />
        </div>

        <div class="dashboard-secondary">
          <AdminDashboardUserRanking
            class="min-w-0"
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
          <div class="flex min-w-0 flex-col gap-6">
            <ModelDistributionChart admin-layout-key="dashboard-model"
              :key="rangeKey"
              class="dashboard-model min-w-0"
              :model-stats="modelStats"
              :enable-ranking-view="false"
              :loading="chartsLoading"
              :start-date="recentMode === null ? startDate : undefined"
              :end-date="recentMode === null ? endDate : undefined"
              :filters="modelFilters"
            />
            <AdminDashboardPricingAnomalies :data="pricingAnomalies" />
          </div>
        </div>
        <AccountPerformancePanel admin-layout-key="dashboard-account-performance" :range="performanceRange" :refresh-token="performanceRefresh" />
      </template>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import WSIngressStatusTooltip from '@/components/admin/dashboard/WSIngressStatusTooltip.vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAppStore } from '@/stores/app'
import { adminAPI } from '@/api/admin'
import type { PricingAnomalyDays } from '@/api/admin/dashboard'
import type { AdminTrendPoint, DashboardStats, GroupStat, ModelStat, UserSpendingRankingItem } from '@/types'
import { formatDateTime } from '@/utils/format'
import { dashboardDatePresetLabels, getDashboardDatePreset, getGranularityForDateRange, getTodayRangeDates } from '@/utils/dateRange'
import type { DashboardDatePreset } from '@/utils/dateRange'
import AppLayout from '@/components/layout/AppLayout.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import Icon from '@/components/icons/Icon.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import Select from '@/components/common/Select.vue'
import ModelDistributionChart from '@/components/charts/ModelDistributionChart.vue'
import AdminDashboardTokenBars from '@/components/admin/dashboard/AdminDashboardTokenBars.vue'
import { formatDashboardTokens } from '@/components/admin/dashboard/adminDashboardTokenBuckets'
import type { AdminDashboardGranularity } from '@/components/admin/dashboard/adminDashboardTokenBuckets'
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
const chartsFailed = ref(false)
const rankingLoading = ref(false)
const rankingError = ref(false)
const trendData = ref<AdminTrendPoint[]>([])
const shownTrendRange = ref<DashboardRange>(makeRecentRange(60))
const shownGranularity = ref<AdminDashboardGranularity>('minute')
const trendAsOf = ref(new Date().toISOString())
const displayedUsage = ref<RangeUsage | null>(null)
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
type DateSelection = { startDate: string; endDate: string; preset: string | null }
type RangeUsage = { requests: number; tokens: number; actual: number; standard: number; account: number | null }
const datePresets = Object.keys(dashboardDatePresetLabels) as DashboardDatePreset[]
const pickerPreset = ref<string | null>(null)
const returnPoint = ref<(DateSelection & { granularity: 'day' | 'hour'; label: string }) | null>(null)
const preciseWindow = ref<PreciseRange | null>(null)
const hourAllowed = computed(() => (Date.parse(endDate.value) - Date.parse(startDate.value)) / 86_400_000 < 7)
const granularityOptions = computed(() => [
  { value: 'day', label: t('admin.dashboard.day') },
  { value: 'hour', label: t(hourAllowed.value ? 'admin.dashboard.hour' : 'admin.dashboard.hourGranularityLimit'), disabled: !hourAllowed.value }
])
const modelFilters = computed(() => recentMode.value !== null ? (preciseWindow.value ?? {}) : {})
const loadedTodayDate = ref(defaultRange.start)
const isToday = computed(() => startDate.value === loadedTodayDate.value && endDate.value === loadedTodayDate.value)
const isDateScope = computed(() => recentMode.value === null && !isToday.value)
const activePreset = computed(() => recentMode.value !== null ? undefined : datePresets.find(preset => {
  const dates = getDashboardDatePreset(preset, new Date(loadedTodayDate.value + 'T00:00:00'))
  return dates.start === startDate.value && dates.end === endDate.value
}))
const otherPresetLabels: Record<string, string> = {
  '14days': 'dates.last14Days',
  '30days': 'dates.last30Days',
  thisMonth: 'dates.thisMonth',
  lastMonth: 'dates.lastMonth'
}
const selectedRangeLabel = computed(() => {
  if (!isDateScope.value) return t('dates.today')
  const preset = activePreset.value ? dashboardDatePresetLabels[activePreset.value] : otherPresetLabels[pickerPreset.value ?? '']
  if (preset) return t(preset)
  const start = startDate.value.slice(5)
  const end = endDate.value.slice(5)
  return start === end ? start : t('admin.dashboard.tokenBars.dateRange', { start, end })
})
const rangeTag = 'ml-1.5 rounded bg-gray-100 px-1.5 py-0.5 text-[11px] font-medium text-gray-500 dark:bg-dark-700 dark:text-gray-400'
const rangeLoadError = computed(() => t('admin.dashboard.rangeLoadFailed', { range: selectedRangeLabel.value }))
const performanceRange = computed(() => recentMode.value !== null ? preciseWindow.value : isToday.value ? { start_date: startDate.value, end_date: endDate.value } : null)
const rangeKey = computed(() => recentMode.value !== null
  ? `lastHour:${preciseWindow.value?.start_time}:${preciseWindow.value?.end_time}`
  : `dates:${startDate.value}:${endDate.value}`)

const toFiniteNumber = (value: unknown): number => {
  const numberValue = Number(value)
  return Number.isFinite(numberValue) ? numberValue : 0
}
const formatNumber = (value: number | null | undefined): string => toFiniteNumber(value).toLocaleString()
const formatCost = (value: number | null | undefined): string => {
  const safeValue = toFiniteNumber(value)
  if (safeValue === 0) return '0.00'
  if (safeValue >= 1000) return (safeValue / 1000).toFixed(2) + 'K'
  if (safeValue >= 1) return safeValue.toFixed(2)
  if (safeValue >= 0.01) return safeValue.toFixed(3)
  return safeValue.toFixed(4)
}
const formatDuration = (ms: number): string => ms >= 1000 ? `${(ms / 1000).toFixed(2)}s` : `${Math.round(ms)}ms`
const totalCostTitle = computed(() => [
  `${t('admin.dashboard.actual')}: ¥${formatCost(stats.value?.total_actual_cost)}`,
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

function sumRangeUsage(trend: AdminTrendPoint[]): RangeUsage {
  let requests = 0
  let tokens = 0
  let actual = 0
  let standard = 0
  let account: number | null = 0
  for (const point of trend) {
    requests += point.requests
    tokens += point.total_tokens
    actual += point.actual_cost
    standard += point.cost
    account = account == null || point.account_cost == null ? null : account + point.account_cost
  }
  return { requests, tokens, actual, standard, account }
}

const loadDashboardSnapshot = async (range: DashboardRange, includeStats: boolean) => {
  const currentSeq = ++chartLoadSeq
  if (includeStats) pricingAnomalyLoadSeq = currentSeq
  if (includeStats && !stats.value) loading.value = true
  chartsLoading.value = true
  chartsFailed.value = false
  groupCacheRateWindow.value = ''
  const precise = 'start_time' in range
  const requestedGranularity = precise ? 'minute' : granularity.value
  try {
    const response = await adminAPI.dashboard.getSnapshotV2({
      ...range,
      match_usage_filters: 1,
      granularity: requestedGranularity,
      include_stats: includeStats,
      ...(includeStats ? { include_pricing_anomalies: true } : {}),
      include_trend: true,
      include_trend_breakdown: true,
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
    shownTrendRange.value = range
    shownGranularity.value = requestedGranularity
    trendAsOf.value = response.generated_at || new Date().toISOString()
    trendData.value = response.trend || []
    if (precise) {
      const today = stats.value
      displayedUsage.value = today ? {
        requests: today.today_requests,
        tokens: today.today_tokens,
        actual: today.today_actual_cost,
        standard: today.today_cost,
        account: today.today_account_cost
      } : null
    } else {
      displayedUsage.value = sumRangeUsage(trendData.value)
    }
    modelStats.value = response.models || []
    groupStats.value = response.groups || []
    groupCacheRateWindow.value = 'start_time' in range ? displayAdminWindow(range.start_time, range.end_time) : [response.start_date || range.start_date, response.end_date || range.end_date].join(' – ')
  } catch (error) {
    if (includeStats && currentSeq === pricingAnomalyLoadSeq) pricingAnomalies.value = null
    if (currentSeq !== chartLoadSeq) return
    chartsFailed.value = true
    displayedUsage.value = null
    shownTrendRange.value = range
    shownGranularity.value = requestedGranularity
    trendAsOf.value = new Date().toISOString()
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
  returnPoint.value = null
  recentMode.value = minutes
  return loadChartData()
}
const onDateRangeChange = (range: DateSelection, keepReturn = false, restoredGranularity?: 'day' | 'hour') => {
  if (!keepReturn) returnPoint.value = null
  startDate.value = range.startDate
  endDate.value = range.endDate
  pickerPreset.value = range.preset
  recentMode.value = null
  granularity.value = restoredGranularity ?? getGranularityForDateRange(startDate.value, endDate.value)
  return loadChartData()
}

const selectDatePreset = (preset: DashboardDatePreset) => {
  const range = getDashboardDatePreset(preset)
  return onDateRangeChange({ startDate: range.start, endDate: range.end, preset })
}
const viewDay = (date: string) => {
  returnPoint.value = {
    startDate: startDate.value,
    endDate: endDate.value,
    preset: pickerPreset.value,
    granularity: granularity.value,
    label: selectedRangeLabel.value
  }
  return onDateRangeChange({ startDate: date, endDate: date, preset: null }, true)
}
const returnToDateRange = () => {
  const range = returnPoint.value
  if (range) return onDateRangeChange(range, false, range.granularity)
}
onMounted(loadDashboardStats)
</script>

<style scoped>
.dashboard-layout {
  container: admin-dashboard / inline-size;
}

.dashboard-primary,
.dashboard-secondary {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 1.5rem;
}

.dashboard-cache {
  order: -1;
}

.dashboard-model :deep(.model-distribution-content) {
  flex-direction: column;
  gap: 1rem;
}

.dashboard-model :deep(.model-distribution-doughnut) {
  width: 10rem;
  height: 10rem;
}

@container admin-dashboard (min-width: 1120px) {
  .dashboard-primary {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }

  .dashboard-cache {
    order: 0;
  }

  .dashboard-secondary {
    grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
  }
}
</style>
