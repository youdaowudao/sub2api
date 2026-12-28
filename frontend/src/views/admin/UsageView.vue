<template>
  <AppLayout>
    <div class="space-y-4">
      <template v-if="activeTab !== 'running'">
        <div class="card p-3 sm:p-4">
          <div class="flex flex-wrap items-center gap-2">
            <button v-for="minutes in recentMinutes" :key="minutes" type="button" :class="['btn', recentMode === minutes ? 'btn-primary' : 'btn-secondary']" :aria-pressed="recentMode === minutes" @click="selectRecent(minutes)">{{ minutes === 60 ? t('admin.dashboard.lastHour') : t('admin.usage.recentRange.' + minutes) }}</button>
            <button type="button" class="btn btn-secondary" @click="selectToday">{{ t('dates.today') }}</button>
            <span v-if="preciseWindow" class="text-xs text-gray-500">{{ displayAdminWindow(preciseWindow.start_time, preciseWindow.end_time) }}</span>
            <span v-if="invalidRange" class="text-sm text-rose-600">{{ t('admin.usage.recentRange.invalid') }}</span>
            <div class="flex items-center gap-2">
              <span class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.dashboard.timeRange') }}:</span>
              <DateRangePicker
                v-model:start-date="startDate"
                v-model:end-date="endDate"
                @change="onDateRangeChange"
              />
            </div>
            <div v-if="recentMode === null && !sessionMode" class="flex items-center gap-2">
              <span class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.dashboard.granularity') }}:</span>
              <div class="w-28">
                <Select v-model="granularity" :options="granularityOptions" @change="changeChartGranularity" />
              </div>
            </div>
            <button type="button" class="btn btn-secondary" v-if="!sessionMode" :aria-expanded="overviewVisible" :disabled="focusMode" @click="toggleOverview">{{ t(overviewVisible ? 'admin.usage.collapseOverview' : 'admin.usage.expandOverview') }}</button>
            <button type="button" class="btn btn-secondary" :aria-pressed="focusMode" @click="toggleFocus">{{ t(focusMode ? 'admin.usage.exitFocus' : 'admin.usage.focusMode') }}</button>
          </div>
        </div>
      <div v-if="!sessionMode" v-show="overviewVisible" class="space-y-6">
      <UsageStatsCards stable :stats="usageStats" :cache-hit-rate="cacheHitRateTotal" />
      <p class="h-5 overflow-auto text-xs text-gray-500">{{ cacheHitRateTotal.window ? t(preciseWindow ? 'usage.cacheRateWindow' : 'usage.cacheRateDateWindow', { range: cacheHitRateTotal.window }) : '' }}</p>
      <!-- Charts Section -->
      <div class="space-y-4">
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <ModelDistributionChart admin-layout-key="usage-model" stable
            v-model:source="modelDistributionSource"
            v-model:metric="modelDistributionMetric"
            :model-stats="requestedModelStats"
            :upstream-model-stats="upstreamModelStats"
            :mapping-model-stats="mappingModelStats"
            :loading="modelStatsLoading"
            :show-source-toggle="true"
            :show-metric-toggle="true"
            :start-date="preciseWindow ? undefined : startDate"
            :end-date="preciseWindow ? undefined : endDate"
            :filters="breakdownFilters"
          />
          <GroupDistributionChart admin-layout-key="usage-group" stable
            v-model:metric="groupDistributionMetric"
            :group-stats="groupStats"
            :show-cache-hit-rate="true"
            :cache-rate-window="groupCacheRateWindow"
            :date-mode="!preciseWindow"
            :cache-rate-error="chartCacheRateError"
            :loading="chartsLoading"
            :show-metric-toggle="true"
            :start-date="preciseWindow ? undefined : startDate"
            :end-date="preciseWindow ? undefined : endDate"
            :filters="groupBreakdownFilters"
          />
        </div>
        <div class="grid grid-cols-1 gap-6 lg:grid-cols-2">
          <EndpointDistributionChart admin-layout-key="usage-endpoint" stable
            v-model:source="endpointDistributionSource"
            v-model:metric="endpointDistributionMetric"
            :endpoint-stats="inboundEndpointStats"
            :upstream-endpoint-stats="upstreamEndpointStats"
            :endpoint-path-stats="endpointPathStats"
            :loading="endpointStatsLoading"
            :show-source-toggle="true"
            :show-metric-toggle="true"
            :title="t('usage.endpointDistribution')"
            :start-date="preciseWindow ? undefined : startDate"
            :end-date="preciseWindow ? undefined : endDate"
            :filters="breakdownFilters"
          />
          <TokenUsageTrend stable :trend-data="trendData" :loading="chartsLoading" :unavailable-reason="trendUnavailableReason" :date-buckets="!preciseWindow" :may-use-preaggregates="true" />
        </div>
      </div>
      <AccountPerformanceTable admin-layout-key="usage-account-performance" stable :loading="cacheHitRateAccounts.loading" :error="cacheHitRateAccounts.error" :result="cacheHitRateAccounts.result" :filters="cacheHitRateAccounts.params" />
      </div>
      </template>
      <!-- 明细区：tab 栏 + 筛选 + 内容收进同一张卡片，消除割裂感 -->
      <div ref="detailSection" class="card scroll-mt-24">
        <div v-if="!sessionMode" class="flex flex-wrap items-center border-b border-gray-200 px-2 dark:border-dark-700 sm:px-4">
          <button
            v-for="tab in detailTabs"
            :key="tab.key"
            type="button"
            data-testid="usage-detail-tab"
            class="-mb-px inline-flex items-center gap-1.5 border-b-2 px-3 py-3 text-sm font-medium transition-colors sm:px-4"
            :class="activeTab === tab.key
              ? 'border-primary-500 text-primary-600 dark:text-primary-400'
              : 'border-transparent text-gray-500 hover:border-gray-300 hover:text-gray-700 dark:text-gray-400 dark:hover:border-dark-500 dark:hover:text-gray-200'"
            @click="switchTab(tab.key)"
          >
            <Icon :name="tab.icon" size="sm" />
            {{ tab.label }}
          </button>
        </div>

        <RunningRequestsPanel v-if="activeTab === 'running'" :filters="runningFilters" @update:filters="updateRunningFilters" />
        <template v-else>
        <div v-if="sessionMode" class="flex flex-wrap items-center gap-2 border-b p-3 text-sm">
          <span>{{ t('admin.usage.observation.session') }} {{ sessionMode.id }} · API Key #{{ sessionMode.apiKeyID }}</span>
          <button class="btn btn-secondary" type="button" @click="clearSessionMode">{{ t('admin.usage.observation.clearSession') }}</button>
          <button class="btn btn-secondary" type="button" @click="refreshData">{{ t('common.refresh') }}</button>
        </div>
        <UsageFilters v-show="!sessionMode" :default-group-id="initialDefaultGroup" v-model="filters" ref="usageFiltersRef" flat :mode="activeTab" class="border-b border-gray-100 dark:border-dark-700/50" :start-date="startDate" :end-date="endDate" :exporting="exporting" :disable-cleanup="!!preciseWindow || invalidRange" :model-options="modelNameOptions" :model-ranking-available="modelRankingAvailable" :account-candidates="accountCandidates" :candidate-window="accountCandidateWindow" :candidate-previous="!!filters.account_id" @clear-preserve-time="clearFiltersKeepTime" @change="applyFilters" @refresh="refreshData" @reset="resetFilters" @cleanup="openCleanupDialog" @export="exportToExcel">
          <template #after-reset>
            <label v-if="activeTab === 'errors'" class="flex min-h-[42px] items-center gap-2 whitespace-nowrap text-sm text-gray-600 dark:text-gray-300"><input type="checkbox" :checked="errorDisplay === 'grouped'" @change="toggleErrorDisplay" />{{ t('admin.ops.records.merge') }}</label>
            <div v-if="activeTab === 'errors'" class="flex items-center gap-2">
              <Select v-model="errorRecoveryState" :options="errorRecoveryOptions" :disabled="errorRecoveryOutside && !errorRecoveryState" :aria-label="t('admin.ops.records.recovery.filter')" @change="changeErrorRecovery" />
              <span class="text-xs text-gray-500">{{ t('admin.ops.records.recovery.window') }} · {{ t('admin.ops.records.recovery.observation') }}</span>
              <span v-if="errorRecoveryNotice" role="status" class="text-xs text-gray-500">{{ t('admin.ops.records.recovery.' + errorRecoveryNotice) }}</span>
            </div>
            <div v-if="activeTab !== 'ranking'" class="md:relative" ref="columnDropdownRef">
              <button
                data-testid="usage-column-settings"
                @click="showColumnDropdown = !showColumnDropdown"
                class="btn btn-secondary px-2 md:px-3"
                :title="t('admin.users.columnSettings')"
              >
                <svg class="h-4 w-4 md:mr-1.5" fill="none" stroke="currentColor" viewBox="0 0 24 24" stroke-width="1.5">
                  <path stroke-linecap="round" stroke-linejoin="round" d="M9 4.5v15m6-15v15m-10.875 0h15.75c.621 0 1.125-.504 1.125-1.125V5.625c0-.621-.504-1.125-1.125-1.125H4.125C3.504 4.5 3 5.004 3 5.625v12.75c0 .621.504 1.125 1.125 1.125z" />
                </svg>
                <span class="hidden md:inline">{{ t('admin.users.columnSettings') }}</span>
              </button>
              <div
                v-if="showColumnDropdown"
                class="absolute right-0 top-full z-50 mt-1 max-h-80 w-48 overflow-y-auto rounded-lg border border-gray-200 bg-white py-1 shadow-lg dark:border-dark-600 dark:bg-dark-800"
              >
                <button type="button" class="flex w-full items-center px-4 py-2 text-left text-sm text-primary-600 dark:text-primary-400" @click="activeTab === 'usage' ? usageLayoutRef?.resetLayout() : errorLayoutRef?.resetLayout()">{{ t('common.resetColumnLayout') }}</button>
                <button
                  v-for="col in currentToggleableColumns"
                  :key="col.key"
                  :data-testid="`usage-column-toggle-${col.key}`"
                  @click="toggleCurrentColumn(col.key)"
                  class="flex w-full items-center justify-between px-4 py-2 text-left text-sm text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-700"
                >
                  <span>{{ col.label }}</span>
                  <Icon
                    v-if="isCurrentColumnVisible(col.key)"
                    name="check"
                    size="sm"
                    class="text-primary-500"
                    :stroke-width="2"
                  />
                </button>
              </div>
            </div>
            <span v-if="activeTab === 'errors'" class="ml-auto text-xs text-gray-500 dark:text-gray-400">{{ errorDisplay === 'grouped' ? t('admin.ops.records.groups', { groups: errorTotal, count: errorTotalRecords }) : t('admin.ops.records.rawCount', { count: errorTotalRecords }) }}</span>
          </template>
        </UsageFilters>

        <div v-show="activeTab === 'usage'" class="overflow-hidden rounded-b-2xl">
          <div v-if="sessionMode && sessionError" role="alert" class="m-3 text-sm text-rose-600">
            {{ sessionError }} <button type="button" class="underline" @click="loadLogs">{{ t('admin.ops.records.retry') }}</button>
          </div>
          <div v-if="sessionMode && !loading && !sessionError" class="p-3 text-xs space-y-1">
            <p class="font-medium">{{ t('admin.usage.observation.pageComparison') }}</p>
            <p v-for="line in sessionComparisons" :key="line">{{ line }}</p>
            <p v-for="line in sessionCompactions" :key="line">{{ line }}</p>
            <p v-if="!sessionComparisons.length && !sessionCompactions.length" class="text-gray-500">{{ t('admin.usage.observation.comparisonUnknown') }}</p>
          </div>
          <UsageTable admin-layout-key="usage-details"
            ref="usageLayoutRef"
            flat
            column-width-storage-key="admin-usage-column-widths"
            :data="usageLogs"
            :session-comparison="!!sessionMode"
            :loading="loading"
            :columns="visibleColumns"
            :server-side-sort="true"
            :default-sort-key="'created_at'"
            :default-sort-order="'desc'"
            :controlled-sort="sessionMode ? { key: 'created_at', order: 'asc' } : usageAppliedSort.displayed.value"
            :sort-failed="usageAppliedSort.failed.value"
            top-horizontal-scroll :quick-filters="!sessionMode"
            @quick-filter="applyQuickFilter" @manage-account="manageAccount" @view-session="viewSession"
            @sort="handleSort"
            @userClick="handleUserClick"
            @ipGeoBatchFailed="handleIpGeoBatchFailed"
          />
          <Pagination
            v-if="pagination.total > 0"
            :page="pagination.page"
            :total="pagination.total"
            :total-is-lower-bound="pagination.totalIsLowerBound"
            :page-size="pagination.page_size"
            @update:page="handlePageChange"
            @update:pageSize="handlePageSizeChange"
          />
        </div>
        <div v-if="errorsMounted && !sessionMode" v-show="activeTab === 'errors'" class="rounded-b-2xl">
          <div v-if="errorListError" role="alert" class="m-4 rounded-lg bg-rose-50 p-3 text-sm text-rose-700 dark:bg-rose-900/20 dark:text-rose-300">
            {{ errorListError }}
            <button type="button" class="ml-2 underline" @click="loadErrorRequests">{{ t('admin.ops.records.retry') }}</button>
          </div>
          <OpsErrorLogTable admin-layout-key="usage-errors"
            ref="errorLayoutRef"
            v-else
            flat
            user-clickable
            column-width-storage-key="admin-usage-error-column-widths"
            :rows="errorRows"
            :record-meta="errorMeta" record-scope="request"
            :column-order="errorRecordColumnOrder"
            top-horizontal-scroll quick-filters
            @quick-filter="applyQuickFilter"
            :total="errorTotal"
            :loading="errorLoading"
            :page="errorPage"
            :page-size="errorPageSize"
            :page-size-options="errorPageSizeOptions"
            :sort-by="errorListError && activeErrorParams ? activeErrorParams.sort_by || errorSortBy : errorSortBy"
            :sort-order="errorListError && activeErrorParams ? activeErrorParams.sort_order || errorSortOrder : errorSortOrder"
            :sort-failed="!!(errorListError && activeErrorParams && errorRows.length && (activeErrorParams.sort_by !== errorSortBy || activeErrorParams.sort_order !== errorSortOrder))"
            :visible-column-keys="errorVisibleColumnKeys"
            @sort="sortErrors"
            @update:page="changeErrorPage"
            @update:pageSize="changeErrorPageSize"
            @userClick="handleUserClick"
            @openErrorDetail="openErrorDetail"
            @ipGeoBatchFailed="handleIpGeoBatchFailed"
          />
          <OpsErrorRecordMembersDialog admin-layout-key="usage-error-members" :members="errorMembers" scope="request" column-width-storage-key="admin-usage-error-members-column-widths" quick-filters @openErrorDetail="id => openErrorDetail(id, true)" @userClick="handleUserClick" @quick-filter="applyQuickFilter" />
          <OpsErrorDetailModal prevent-scroll-on-focus :show="showErrorDetail" @update:show="value => { if (!value) backFromErrorDetail() }" :error-id="errorDetailId" :error-type="errorDetailType" :record="errorDetailRecord" back-to-list @back="backFromErrorDetail" />
        </div>
        <!-- 懒挂载：首次切到该 tab 才请求排行数据，之后随筛选自动刷新 -->
        <div v-if="rankingMounted && !invalidRange && !sessionMode" v-show="activeTab === 'ranking'" class="overflow-hidden rounded-b-2xl">
          <UserTokenRanking
            ref="rankingRef"
            :start-date="preciseWindow ? undefined : startDate"
            :end-date="preciseWindow ? undefined : endDate"
            :filters="breakdownFilters"
            :model="filters.model"
            @select-user="handleRankingSelectUser"
          />
        </div>
        </template>
      </div>
    </div>
  </AppLayout>
  <UsageExportProgress :show="exportProgress.show" :progress="exportProgress.progress" :current="exportProgress.current" :total="exportProgress.total" :estimated-time="exportProgress.estimatedTime" @cancel="cancelExport" />
  <UsageCleanupDialog
    :show="cleanupDialogVisible"
    :model-options="modelNameOptions"
    :filters="filters"
    :start-date="startDate"
    :end-date="endDate"
    @close="cleanupDialogVisible = false"
  />
  <!-- Balance history modal triggered from usage table user click -->
  <UserBalanceHistoryModal
    :show="showBalanceHistoryModal"
    :user="balanceHistoryUser"
    :hide-actions="true"
    @close="showBalanceHistoryModal = false; balanceHistoryUser = null"
  >
    <template #query-actions><button type="button" class="btn btn-primary" @click="queryBalanceUser">{{ t('admin.usage.queryThisUser') }}</button></template>
  </UserBalanceHistoryModal>
</template>

<script setup lang="ts">
import { getTodayRangeDates } from '@/utils/dateRange'
import type { CacheHitRateResult } from '@/types'
import AccountPerformanceTable from '@/components/admin/usage/AccountPerformanceTable.vue'
import { recentMinutes, makeRecentRange, restoreRecentRange, displayAdminWindow, localMinuteLabel, type RecentMinutes, type PreciseAdminRange } from '@/utils/adminRecentRange'
import { extractApiErrorMessage } from '@/utils/apiError'
import { ref, reactive, computed, onMounted, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { saveAs } from 'file-saver'
import { useRoute, useRouter } from 'vue-router'
import RunningRequestsPanel from '@/components/admin/usage/RunningRequestsPanel.vue'
import { readRunningFilter, runningFilterQuery, type RunningFilter } from '@/api/admin/runningRequests'
import { useAppStore } from '@/stores/app'; import { adminAPI } from '@/api/admin'; import { adminUsageAPI } from '@/api/admin/usage'
import { getPersistedPageSize } from '@/composables/usePersistedPageSize'
import { formatDateLocalInput, formatReasoningEffort, calculateCacheHitRate } from '@/utils/format'
import { getConfiguredTablePageSizeOptions } from '@/utils/tablePreferences'
import { opsAPI, type OpsErrorLog, type OpsErrorRecord, type OpsErrorRecordsParams } from '@/api/admin/ops'
import OpsErrorLogTable from './ops/components/OpsErrorLogTable.vue'
import OpsErrorDetailModal from './ops/components/OpsErrorDetailModal.vue'
import { attachRecovery, recoveryTimezone, recoveryWindowNotice, recoveryOutsideWindow } from './ops/errorRecoveryPresentation'
import { errorRecordRows, errorRecordMeta, readRecordPreference, saveRecordPreference } from './ops/useOpsErrorRecords'
import { useErrorRecordMembers } from './ops/useErrorRecordMembers'
import OpsErrorRecordMembersDialog from './ops/components/OpsErrorRecordMembersDialog.vue'
import { errorRecordColumnOrder, errorRecordDefaultVisible, errorRecordAlwaysVisible } from './ops/errorRecordPresentation'
import type { UsageQuickFilter } from '@/utils/usageQuickFilter'
import { resolveUsageRequestType, requestTypeToLegacyStream } from '@/utils/usageRequestType'
import AppLayout from '@/components/layout/AppLayout.vue'; import Pagination from '@/components/common/Pagination.vue'; import Select from '@/components/common/Select.vue'; import DateRangePicker from '@/components/common/DateRangePicker.vue'
import { useAdminUserHistory } from '@/composables/useAdminUserHistory'
import { useAdminAppliedSort } from '@/composables/useAdminAppliedSort'
import UsageStatsCards from '@/components/admin/usage/UsageStatsCards.vue'; import UsageFilters from '@/components/admin/usage/UsageFilters.vue'
import UsageTable from '@/components/admin/usage/UsageTable.vue'; import UsageExportProgress from '@/components/admin/usage/UsageExportProgress.vue'
import UserTokenRanking from '@/components/admin/usage/UserTokenRanking.vue'
import UsageCleanupDialog from '@/components/admin/usage/UsageCleanupDialog.vue'
import UserBalanceHistoryModal from '@/components/admin/user/UserBalanceHistoryModal.vue'
import ModelDistributionChart from '@/components/charts/ModelDistributionChart.vue'; import GroupDistributionChart from '@/components/charts/GroupDistributionChart.vue'; import TokenUsageTrend from '@/components/charts/TokenUsageTrend.vue'
import EndpointDistributionChart from '@/components/charts/EndpointDistributionChart.vue'
import Icon from '@/components/icons/Icon.vue'
import type { AdminUsageLog, TrendDataPoint, ModelStat, GroupStat, EndpointStat, AdminUser } from '@/types'; import type { AdminUsageStatsResponse, AdminUsageQueryParams } from '@/api/admin/usage'

const { t } = useI18n()
const appStore = useAppStore()
const userHistory = useAdminUserHistory()
type DistributionMetric = 'tokens' | 'actual_cost'
type EndpointSource = 'inbound' | 'upstream' | 'path'
type ModelDistributionSource = 'requested' | 'upstream' | 'mapping'
const route = useRoute()
const router = useRouter()
const detailSection = ref<HTMLElement | null>(null)
const overviewExpanded = ref(readRecordPreference('admin-usage-', 'overview-expanded', true, (v): v is boolean => typeof v === 'boolean'))
const focusMode = ref(false)
let previousSidebar = false
const sessionMode = ref<{ id: string; apiKeyID: number } | null>(null)
const sessionError = ref('')
const overviewVisible = computed(() => !sessionMode.value && overviewExpanded.value && !focusMode.value)
const toggleOverview = () => { if (focusMode.value) return; overviewExpanded.value = !overviewExpanded.value; saveRecordPreference('admin-usage-', 'overview-expanded', overviewExpanded.value) }
const toggleFocus = () => { if (!focusMode.value) { previousSidebar = appStore.sidebarCollapsed; appStore.setSidebarCollapsed(true); focusMode.value = true } else { appStore.setSidebarCollapsed(previousSidebar); focusMode.value = false } }
const scrollToDetails = () => detailSection.value?.scrollIntoView?.({ block: 'start' })
const usageStats = ref<AdminUsageStatsResponse | null>(null); const usageLogs = ref<AdminUsageLog[]>([]); const loading = ref(false); const exporting = ref(false)
const trendData = ref<TrendDataPoint[]>([]); const requestedModelStats = ref<ModelStat[]>([]); const upstreamModelStats = ref<ModelStat[]>([]); const mappingModelStats = ref<ModelStat[]>([]); const groupStats = ref<GroupStat[]>([]); const chartsLoading = ref(false); const modelStatsLoading = ref(false); const granularity = ref<'day' | 'hour' | 'minute'>('hour'); const recentMode = ref<RecentMinutes | null>(null); const preciseWindow = ref<PreciseAdminRange | null>(null); const invalidRange = ref(false)
const modelDistributionMetric = ref<DistributionMetric>('tokens')
const modelDistributionSource = ref<ModelDistributionSource>('requested')
const loadedModelSources = reactive<Record<ModelDistributionSource, boolean>>({
  requested: false,
  upstream: false,
  mapping: false,
})
const groupDistributionMetric = ref<DistributionMetric>('tokens')
const endpointDistributionMetric = ref<DistributionMetric>('tokens')
const endpointDistributionSource = ref<EndpointSource>('inbound')
const inboundEndpointStats = ref<EndpointStat[]>([])
const upstreamEndpointStats = ref<EndpointStat[]>([])
const endpointPathStats = ref<EndpointStat[]>([])
const endpointStatsLoading = ref(false)
let abortController: AbortController | null = null; let exportAbortController: AbortController | null = null
let chartReqSeq = 0
let statsReqSeq = 0
let modelStatsReqSeq = 0
type UsageContext = {
  detailsReady: boolean
  force: boolean
  accountSent: boolean
  statsSent: boolean
  chartSent: boolean
  chartForce: boolean
}
let currentUsageContext: UsageContext | undefined
const pendingModelSources = new Set<ModelDistributionSource>()
const attemptedModelSources = new Set<ModelDistributionSource>()
let disposed = false
const exportProgress = reactive({ show: false, progress: 0, current: 0, total: 0, estimatedTime: '' })
const cleanupDialogVisible = ref(false)
// Balance history modal state
const showBalanceHistoryModal = ref(false)
const balanceHistoryUser = ref<AdminUser | null>(null)

const breakdownFilters = computed(() => {
  const f: Record<string, any> = { ...(preciseWindow.value ?? {}) }
  if (filters.value.user_id) f.user_id = filters.value.user_id
  if (filters.value.api_key_id) f.api_key_id = filters.value.api_key_id
  if (filters.value.account_id) f.account_id = filters.value.account_id
  if (filters.value.group_id) f.group_id = filters.value.group_id
  if (filters.value.request_type != null) f.request_type = filters.value.request_type
  if (filters.value.native_compaction_v2 != null) f.native_compaction_v2 = filters.value.native_compaction_v2
  if (filters.value.billing_type != null) f.billing_type = filters.value.billing_type
  return f
})

const groupBreakdownFilters = computed(() => ({
  ...breakdownFilters.value,
  match_usage_filters: 1,
  model: filters.value.model,
  stream: filters.value.request_type ? undefined : filters.value.stream,
  billing_mode: filters.value.billing_mode,
  upstream_model_mismatch: filters.value.upstream_model_mismatch
}))

const stableCandidateKey = (params: Record<string, any>, omit: string[]) => JSON.stringify(Object.entries(params).filter(([key, value]) => !omit.includes(key) && value != null && value !== '').sort(([a], [b]) => a.localeCompare(b)))
const modelContext = () => {
  const request = filters.value.request_type
  const stream = request ? requestTypeToLegacyStream(request) : filters.value.stream
  return stableCandidateKey({ ...rangeParams(), user_id: filters.value.user_id, api_key_id: filters.value.api_key_id, account_id: filters.value.account_id, group_id: filters.value.group_id, request_type: request, stream, native_compaction_v2: filters.value.native_compaction_v2, billing_type: filters.value.billing_type, upstream_model_mismatch: filters.value.upstream_model_mismatch }, [])
}
const modelRankingKey = ref('')
const modelRankingAvailable = computed(() => modelRankingKey.value !== '' && modelRankingKey.value === modelContext() && requestedModelStats.value.length > 0)
const modelNameOptions = computed(() => {
  if (!modelRankingAvailable.value) return []
  return requestedModelStats.value.filter(m => !!m.model).slice().sort((a,b) => (b.total_tokens ?? 0) - (a.total_tokens ?? 0) || (b.requests ?? 0) - (a.requests ?? 0) || a.model.localeCompare(b.model)).map(m => ({ value: m.model, label: `${m.model} · ${(m.total_tokens ?? 0).toLocaleString()} Token · ${(m.requests ?? 0).toLocaleString()} ${t('admin.accounts.stats.requests')}` }))
})

const handleUserClick = async (userId: number) => {
  const actor = userHistory.adminId.value
  try {
    const user = await adminAPI.users.getById(userId, true)
    userHistory.record(user.id, user.email, actor)
    balanceHistoryUser.value = user
    showBalanceHistoryModal.value = true
  } catch {
    appStore.showError(t('admin.usage.failedToLoadUser'))
  }
}

// Drill down from the per-user token ranking: scope the whole usage view to
// that user and jump to the usage-detail tab so the drill-down is visible.
const setQuickUser = (id: number, email: string) => {
  const changed = filters.value.user_id !== id
  userHistory.record(id, email || '#' + id)
  if (changed) { filters.value.user_id = id; filters.value.api_key_id = undefined; usageFiltersRef.value?.setApiKeyKeyword?.('') }
  usageFiltersRef.value?.setUserKeyword?.(email || '#' + id)
  return changed
}
const handleRankingSelectUser = (userId: number, email: string) => {
  setQuickUser(userId, email)
  activeTab.value = 'usage'
  applyFilters()
  scrollToDetails()
}
const queryBalanceUser = () => {
  const user = balanceHistoryUser.value
  if (!user) return
  const changed = setQuickUser(user.id, user.email)
  showBalanceHistoryModal.value = false; balanceHistoryUser.value = null
  if (changed) { errorMembers.closeGroup(); showErrorDetail.value = false; applyFilters() }
  scrollToDetails()
}
const applyQuickFilter = (filter: UsageQuickFilter) => {
  let changed = false
  if (filter.field === 'api_key_id' && filter.userId) changed = setQuickUser(filter.userId, filter.userLabel || '') || changed
  changed = filters.value[filter.field] !== filter.value || changed
  Object.assign(filters.value, { [filter.field]: filter.value })
  if (filter.field === 'account_id') usageFiltersRef.value?.setAccountKeyword?.(filter.label || '#' + filter.value)
  if (filter.field === 'api_key_id') usageFiltersRef.value?.setApiKeyKeyword?.(filter.label || '#' + filter.value)
  if (filter.field === 'group_id') usageFiltersRef.value?.setGroupLabel?.(filter.label || '#' + filter.value)
  errorMembers.closeGroup(); showErrorDetail.value = false
  if (changed) applyFilters()
  scrollToDetails()
}
const manageAccount = (id: number) => { void router.push({ path: '/admin/accounts', query: { account_id: String(id) } }) }

const granularityOptions = computed(() => [{ value: 'day', label: t('admin.dashboard.day') }, { value: 'hour', label: t('admin.dashboard.hour') }])
// Use local timezone to avoid UTC timezone issues
const getGranularityForRange = (start: string, end: string): 'day' | 'hour' => {
  const startTime = new Date(`${start}T00:00:00`).getTime()
  const endTime = new Date(`${end}T00:00:00`).getTime()
  const daysDiff = Math.ceil((endTime - startTime) / (1000 * 60 * 60 * 24))
  return daysDiff <= 1 ? 'hour' : 'day'
}
const defaultRange = getTodayRangeDates()
const startDate = ref(defaultRange.start); const endDate = ref(defaultRange.end)
const filters = ref<AdminUsageQueryParams>({ user_id: undefined, model: undefined, group_id: undefined, request_type: undefined, native_compaction_v2: null, billing_type: null, start_date: startDate.value, end_date: endDate.value })
const pagination = reactive({ page: 1, page_size: getPersistedPageSize(), total: 0, totalIsLowerBound: false })
const sortState = reactive(readUsageSort('usage'))
const usageAppliedSort = useAdminAppliedSort(sortState, loading)

const getSingleQueryValue = (value: string | null | Array<string | null> | undefined): string | undefined => {
  if (Array.isArray(value)) return value.find((item): item is string => typeof item === 'string' && item.length > 0)
  return typeof value === 'string' && value.length > 0 ? value : undefined
}

const getNumericQueryValue = (value: string | null | Array<string | null> | undefined): number | undefined => {
  const raw = getSingleQueryValue(value)
  if (!raw) return undefined
  const parsed = Number(raw)
  return Number.isFinite(parsed) ? parsed : undefined
}

const applyRouteQueryFilters = () => {
  const queryStartDate = getSingleQueryValue(route.query.start_date)
  const queryEndDate = getSingleQueryValue(route.query.end_date)
  const queryUserId = getNumericQueryValue(route.query.user_id)
  const hasExact = route.query.start_time !== undefined || route.query.end_time !== undefined
  if (hasExact) {
    const restored = restoreRecentRange(route.query.start_time, route.query.end_time)
    if (!restored || route.query.start_date !== undefined || route.query.end_date !== undefined) invalidRange.value = true
    else { recentMode.value = restored.minutes; preciseWindow.value = restored.range }
  }

  if (queryStartDate) {
    startDate.value = queryStartDate
  }
  if (queryEndDate) {
    endDate.value = queryEndDate
  }

  filters.value = {
    ...filters.value,
    user_id: queryUserId,
    start_date: startDate.value,
    end_date: endDate.value
  }
  for (const key of restoredStringFilters) { const value = getSingleQueryValue(route.query[key]); if (value) Object.assign(filters.value, { [key]: value }) }
  for (const key of restoredNumberFilters) { const value = getNumericQueryValue(route.query[key]); if (value !== undefined) Object.assign(filters.value, { [key]: value }) }
  if (filters.value.account_id) usageFiltersRef.value?.setAccountKeyword?.('#' + filters.value.account_id)
  if (filters.value.api_key_id) usageFiltersRef.value?.setApiKeyKeyword?.('#' + filters.value.api_key_id)
  for (const key of restoredBooleanFilters) { const value = getSingleQueryValue(route.query[key]); if (value === 'true' || value === 'false') Object.assign(filters.value, { [key]: value === 'true' }) }
  granularity.value = preciseWindow.value ? 'minute' : getGranularityForRange(startDate.value, endDate.value)
}

const loadRouteUserFilterLabel = async () => {
  const requestedUserId = filters.value.user_id
  const actor = userHistory.adminId.value
  if (!requestedUserId) return
  const userSearchRevision = usageFiltersRef.value?.getUserSearchRevision?.()

  const routeUserFilterIsCurrent = () => (
    filters.value.user_id === requestedUserId
    && usageFiltersRef.value?.getUserSearchRevision?.() === userSearchRevision
  )

  try {
    const user = await adminAPI.users.getById(requestedUserId, true)
    if (!routeUserFilterIsCurrent()) return
    userHistory.record(user.id, user.email, actor)
    usageFiltersRef.value?.setUserKeyword?.(user.email || String(requestedUserId))
  } catch {
    if (!routeUserFilterIsCurrent()) return
    usageFiltersRef.value?.setUserKeyword?.(String(requestedUserId))
  }
}

const onDateRangeChange = (range: { startDate: string; endDate: string; preset: string | null }) => {
  invalidRange.value = false; recentMode.value = null; preciseWindow.value = null
  startDate.value = range.startDate
  endDate.value = range.endDate
  filters.value = {
    ...filters.value,
    start_date: range.startDate,
    end_date: range.endDate
  }
  granularity.value = getGranularityForRange(range.startDate, range.endDate)
  applyFilters()
}

const selectRecent = (minutes: RecentMinutes) => {
  invalidRange.value = false; recentMode.value = minutes; preciseWindow.value = makeRecentRange(minutes)
  granularity.value = 'minute'; cleanupDialogVisible.value = false
  applyFilters()
}
const selectToday = () => { const today = getTodayRangeDates(); onDateRangeChange({ startDate: today.start, endDate: today.end, preset: 'today' }) }
const rangeParams = () => preciseWindow.value ?? { start_date: startDate.value, end_date: endDate.value }
const readFilters = () => {
  const rest = { ...filters.value }
  delete rest.start_date; delete rest.end_date; delete rest.start_time; delete rest.end_time
  return { ...rest, ...rangeParams() }
}

const buildUsageListParams = (
  page: number,
  pageSize: number,
  exactTotal: boolean
): AdminUsageQueryParams => {
  if (sessionMode.value) return { page, page_size: pageSize, exact_total: true, ...rangeParams(),
    session_id: sessionMode.value.id, api_key_id: sessionMode.value.apiKeyID, sort_by: 'created_at', sort_order: 'asc' }
  const requestType = filters.value.request_type
  const legacyStream = requestType ? requestTypeToLegacyStream(requestType) : filters.value.stream
  return {
    page,
    page_size: pageSize,
    exact_total: exactTotal,
    ...readFilters(),
    stream: legacyStream === null ? undefined : legacyStream,
    sort_by: sortState.sort_by,
    sort_order: sortState.sort_order
  }
}

const loadLogs = async () => {
  if (invalidRange.value) return
  if (sessionMode.value) { sessionError.value = ''; usageLogs.value = []; pagination.total = 0 }
  const context = currentUsageContext
  if (context) context.detailsReady = false
  abortController?.abort(); const c = new AbortController(); abortController = c; loading.value = true
  const requestedSort = usageAppliedSort.begin()
  try {
    const res = await adminAPI.usage.list(
      buildUsageListParams(pagination.page, pagination.page_size, false),
      { signal: c.signal }
    )
    if (!c.signal.aborted) {
      usageLogs.value = res.items
      pagination.total = res.total
      pagination.totalIsLowerBound = res.total_is_lower_bound === true
      usageAppliedSort.accept(requestedSort)
    }
  } catch (error: any) {
    if (!c.signal.aborted && error?.name !== 'AbortError') {
      usageAppliedSort.reject(requestedSort, usageLogs.value.length > 0)
      if (sessionMode.value) sessionError.value = extractApiErrorMessage(error)
      console.error('Failed to load usage logs:', error)
    }
  } finally {
    if (abortController === c && !c.signal.aborted && context === currentUsageContext && !disposed) {
      loading.value = false
      if (context) {
        context.detailsReady = true
        scheduleUsageStatistics()
      }
    }
  }
}
const cacheHitRateTotal = reactive({ loading: false, error: null as string | null, rate: null as number | null, window: '' })
const groupCacheRateWindow = ref('')
const chartCacheRateError = ref<string | null>(null)
const trendUnavailableReason = ref('')
const cacheHitRateAccounts = reactive({ loading: false, error: null as string | null, result: null as CacheHitRateResult | null, params: {} as AdminUsageQueryParams })
const accountRankingSnapshot = ref<{ key: string; result: CacheHitRateResult } | null>(null)
const accountCandidateKey = (params: Record<string, any>) => stableCandidateKey(params, ['account_id','nocache'])
const accountCandidateResult = computed(() => {
  const key = accountCandidateKey(readFilters())
  if (!filters.value.account_id && cacheHitRateAccounts.loading) return null
  return accountRankingSnapshot.value?.key === key ? accountRankingSnapshot.value.result : null
})
const accountCandidates = computed(() => (accountCandidateResult.value?.items ?? []).filter(row => row.requests > 0).slice().sort((a,b) => b.requests-a.requests || a.id-b.id).slice(0,20).map(row => ({ id: row.id, name: row.name || '#' + row.id, requests: row.requests, deleted: row.account_exists === false })))
const accountCandidateWindow = computed(() => {
  const r = accountCandidateResult.value
  if (!r) return ''
  const range = displayAdminWindow(r.window_start, r.window_end) || [r.start_date, r.end_date].join(' – ')
  return !preciseWindow.value && (r.start_date !== startDate.value || r.end_date !== endDate.value) ? t('usage.cacheRateLimitedWindow', { range }) : range
})
let cacheHitRateReqSeq = 0
const loadAccountPerformance = async (force = false) => {
  const seq = ++cacheHitRateReqSeq
  const params = { ...readFilters(), ...(force ? { nocache: 1 } : {}) }
  const state = cacheHitRateAccounts
  state.loading = true; state.error = null; state.result = null
  if (!params.account_id) accountRankingSnapshot.value = null
  try {
    const result = await adminAPI.usage.getCacheHitRate({ ...params, dimension: 'account', include_performance: 1 })
    if (seq !== cacheHitRateReqSeq) return
    state.result = result; state.params = params
    if (!params.account_id) accountRankingSnapshot.value = { key: accountCandidateKey(params), result }
  } catch (error) {
    if (seq === cacheHitRateReqSeq) state.error = extractApiErrorMessage(error)
  } finally {
    if (seq === cacheHitRateReqSeq) state.loading = false
  }
}
const selectedWindowLabel = (range: ReturnType<typeof rangeParams>) => 'start_time' in range
  ? displayAdminWindow(range.start_time, range.end_time)
  : [range.start_date, range.end_date].join(' – ')

const loadStats = async (force = false) => {
  if (invalidRange.value) return
  const seq = ++statsReqSeq
  const range = rangeParams()
  Object.assign(cacheHitRateTotal, { loading: true, error: null, rate: null, window: '' })
  endpointStatsLoading.value = true
  try {
    const requestType = filters.value.request_type
    const legacyStream = requestType ? requestTypeToLegacyStream(requestType) : filters.value.stream
    const s = await adminAPI.usage.getStats({
      ...readFilters(),
      stream: legacyStream === null ? undefined : legacyStream,
      ...(force ? { nocache: 1 } : {}),
    })
    if (seq !== statsReqSeq) return
    usageStats.value = s
    cacheHitRateTotal.rate = calculateCacheHitRate(s.total_input_tokens, s.total_cache_creation_tokens, s.total_cache_read_tokens)
    cacheHitRateTotal.window = selectedWindowLabel(range)
    inboundEndpointStats.value = s.endpoints || []
    upstreamEndpointStats.value = s.upstream_endpoints || []
    endpointPathStats.value = s.endpoint_paths || []
  } catch (error) {
    if (seq !== statsReqSeq) return
    console.error('Failed to load usage stats:', error)
    cacheHitRateTotal.error = extractApiErrorMessage(error)
    inboundEndpointStats.value = []
    upstreamEndpointStats.value = []
    endpointPathStats.value = []
  } finally {
    if (seq === statsReqSeq) { endpointStatsLoading.value = false; cacheHitRateTotal.loading = false }
  }
}

// 失效模型统计缓存:仅标记需要重取,保留旧数据直到新数据到达(避免刷新时图表闪空)。
const invalidateModelStatsCache = () => {
  loadedModelSources.requested = false
  loadedModelSources.upstream = false
  loadedModelSources.mapping = false
}

const loadModelStats = async (source: ModelDistributionSource) => {
  if (invalidRange.value || loadedModelSources[source] || pendingModelSources.has(source)) return
  pendingModelSources.add(source)
  attemptedModelSources.add(source)
  const seq = modelStatsReqSeq
  modelStatsLoading.value = true
  try {
    const requestType = filters.value.request_type
    const legacyStream = requestType ? requestTypeToLegacyStream(requestType) : filters.value.stream
    const baseParams = {
      ...rangeParams(),
      user_id: filters.value.user_id,
      model: filters.value.model,
      api_key_id: filters.value.api_key_id,
      account_id: filters.value.account_id,
      group_id: filters.value.group_id,
      request_type: requestType,
      stream: legacyStream === null ? undefined : legacyStream,
      native_compaction_v2: filters.value.native_compaction_v2,
      billing_type: filters.value.billing_type,
	  upstream_model_mismatch: filters.value.upstream_model_mismatch,
    }

    const candidateKey = modelContext()
    const response = await adminAPI.dashboard.getModelStats({ ...baseParams, model_source: source })

    if (seq !== modelStatsReqSeq) return

    const models = response.models || []
    if (source === 'requested') {
      requestedModelStats.value = models; modelRankingKey.value = candidateKey
    } else if (source === 'upstream') {
      upstreamModelStats.value = models
    } else {
      mappingModelStats.value = models
    }
    loadedModelSources[source] = true
  } catch (error) {
    if (seq !== modelStatsReqSeq) return
    console.error('Failed to load model stats:', error)
    if (source === 'requested') {
      requestedModelStats.value = []; modelRankingKey.value = ''
    } else if (source === 'upstream') {
      upstreamModelStats.value = []
    } else {
      mappingModelStats.value = []
    }
    loadedModelSources[source] = false
  } finally {
    if (seq === modelStatsReqSeq) {
      pendingModelSources.delete(source)
      modelStatsLoading.value = pendingModelSources.has(modelDistributionSource.value)
    }
  }
}

const loadChartData = async (force = false) => {
  if (invalidRange.value) return
  const seq = ++chartReqSeq
  const range = rangeParams()
  groupCacheRateWindow.value = ''; chartCacheRateError.value = null; trendUnavailableReason.value = ''
  chartsLoading.value = true
  try {
    const requestType = filters.value.request_type
    const legacyStream = requestType ? requestTypeToLegacyStream(requestType) : filters.value.stream
    const snapshot = await adminAPI.dashboard.getSnapshotV2({
      ...range,
      match_usage_filters: 1,
      billing_mode: filters.value.billing_mode || undefined,
      ...(force ? { nocache: 1 } : {}),
      granularity: granularity.value,
      user_id: filters.value.user_id,
      model: filters.value.model,
      api_key_id: filters.value.api_key_id,
      account_id: filters.value.account_id,
      group_id: filters.value.group_id,
      request_type: requestType,
      stream: legacyStream === null ? undefined : legacyStream,
      native_compaction_v2: filters.value.native_compaction_v2,
      billing_type: filters.value.billing_type,
	  upstream_model_mismatch: filters.value.upstream_model_mismatch,
      include_stats: false,
      include_trend: true,
      include_model_stats: false,
      include_group_stats: true,
      include_users_trend: false
    })
    if (seq !== chartReqSeq) return
    trendData.value = preciseWindow.value ? (snapshot.trend || []).map(point => ({ ...point, date: localMinuteLabel(point.date) })) : snapshot.trend || []
    groupStats.value = snapshot.groups || []
    trendUnavailableReason.value = snapshot.trend_unavailable_reason || ''
    groupCacheRateWindow.value = selectedWindowLabel(range)
  } catch (error) { if (seq === chartReqSeq) { trendData.value = []; groupStats.value = []; chartCacheRateError.value = extractApiErrorMessage(error); trendUnavailableReason.value = ''; console.error('Failed to load chart data:', error) } } finally { if (seq === chartReqSeq) chartsLoading.value = false }
}
const scheduleUsageStatistics = () => {
  const context = currentUsageContext
  if (sessionMode.value || disposed || activeTab.value === 'running' || invalidRange.value || !context?.detailsReady) return
  if (!context.accountSent) {
    context.accountSent = true
    void loadAccountPerformance(context.force)
  }
  if (!attemptedModelSources.has(modelDistributionSource.value)) void loadModelStats(modelDistributionSource.value)
  modelStatsLoading.value = pendingModelSources.has(modelDistributionSource.value)
  if (!overviewVisible.value) return
  if (!context.statsSent) {
    context.statsSent = true
    void loadStats(context.force)
  }
  if (!context.chartSent) {
    context.chartSent = true
    void loadChartData(context.chartForce)
  }
}
const changeChartGranularity = () => {
  if (!currentUsageContext || invalidRange.value) return
  if (currentUsageContext.chartSent) currentUsageContext.chartForce = false
  currentUsageContext.chartSent = false
  chartReqSeq++
  chartsLoading.value = true
  trendData.value = []; groupStats.value = []
  groupCacheRateWindow.value = ''; chartCacheRateError.value = null; trendUnavailableReason.value = ''
  scheduleUsageStatistics()
}
const reloadUsageContext = (force = false) => {
  if (activeTab.value === 'running') return
  abortController?.abort()
  statsReqSeq++; chartReqSeq++; modelStatsReqSeq++; cacheHitRateReqSeq++
  invalidateModelStatsCache()
  pendingModelSources.clear(); attemptedModelSources.clear()
  currentUsageContext = { detailsReady: false, force, accountSent: false, statsSent: false, chartSent: false, chartForce: force }
  const waiting = !invalidRange.value
  usageStats.value = null
  Object.assign(cacheHitRateTotal, { loading: waiting, error: null, rate: null, window: '' })
  Object.assign(cacheHitRateAccounts, { loading: waiting, error: null, result: null, params: readFilters() })
  if (!filters.value.account_id || accountRankingSnapshot.value?.key !== accountCandidateKey(readFilters())) accountRankingSnapshot.value = null
  if (modelRankingKey.value !== modelContext()) {
    requestedModelStats.value = []; modelRankingKey.value = ''
  }
  upstreamModelStats.value = []; mappingModelStats.value = []
  inboundEndpointStats.value = []; upstreamEndpointStats.value = []; endpointPathStats.value = []
  trendData.value = []; groupStats.value = []
  groupCacheRateWindow.value = ''; chartCacheRateError.value = null; trendUnavailableReason.value = ''
  chartsLoading.value = waiting; modelStatsLoading.value = waiting; endpointStatsLoading.value = waiting
  if (invalidRange.value) { loading.value = false; return }
  void loadLogs()
}
const applyFilters = () => {
  pagination.page = 1
  errorPage.value = 1
  if (activeTab.value === 'errors') void loadErrorRequests()
  else resetErrorRequests()
  reloadUsageContext()
}
const viewSession = (row: AdminUsageLog) => {
  if (!row.session_id || !row.api_key_id) return
  usageLogs.value = []; pagination.total = 0; sessionError.value = ''
  sessionMode.value = { id: row.session_id, apiKeyID: row.api_key_id }
  activeTab.value = 'usage'
  applyFilters()
}
const clearSessionMode = () => {
  sessionMode.value = null
  usageLogs.value = []; pagination.total = 0; sessionError.value = ''
  applyFilters()
}
const sessionRows = computed(() => sessionMode.value && !loading.value && !sessionError.value
  ? usageLogs.value.filter(row => row.api_key_id === sessionMode.value?.apiKeyID && row.session_id === sessionMode.value?.id) : [])
const sessionComparisons = computed(() => {
  if (!sessionMode.value) return []
  const rows = sessionRows.value
  const lines: string[] = []
  for (let i = 1; i < rows.length; i++) {
    const before = rows[i - 1], after = rows[i]
    const a = before.request_observation, b = after.request_observation
    if (!a?.received_at || !b?.received_at || Date.parse(before.created_at) >= Date.parse(b.received_at) || Date.parse(a.received_at) >= Date.parse(b.received_at)) continue
    const delta = (x?: number, y?: number) => x == null || y == null ? '—' : (y - x > 0 ? '+' : '') + (y - x).toLocaleString()
    const comparable = (before.upstream_response_model || before.upstream_model || before.model) === (after.upstream_response_model || after.upstream_model || after.model)
    const beforeTokens = before.input_tokens + before.cache_read_tokens + before.cache_creation_tokens
    const afterTokens = after.input_tokens + after.cache_read_tokens + after.cache_creation_tokens
    const fullSnapshots = a.has_previous_response === false && b.has_previous_response === false
    lines.push(t('admin.usage.observation.delta', {
      id: after.id, tokens: comparable ? delta(beforeTokens, afterTokens) : '—',
      cached: comparable ? delta(before.cache_read_tokens, after.cache_read_tokens) : '—',
      images: fullSnapshots ? delta(a.input_images, b.input_images) : '—',
      bytes: fullSnapshots ? delta(a.body_bytes, b.body_bytes) : '—'
    }))
  }
  return lines
})
const sessionCompactions = computed(() => {
  if (!sessionMode.value) return []
  const lines: string[] = []
  const rows = sessionRows.value
  const compact = (row: AdminUsageLog) => row.native_compaction_v2 || row.inbound_endpoint?.endsWith('/compact')
  const tokens = (row: AdminUsageLog) => row.input_tokens + row.cache_read_tokens + row.cache_creation_tokens
  for (let i = 1; i + 1 < rows.length; i++) {
    const before = rows[i - 1], middle = rows[i], after = rows[i + 1]
    if (!compact(middle) || compact(before) || compact(after)) continue
    const sequential = middle.request_observation?.received_at && after.request_observation?.received_at &&
      Date.parse(before.created_at) < Date.parse(middle.request_observation.received_at) &&
      Date.parse(middle.created_at) < Date.parse(after.request_observation.received_at)
    const sameModel = (before.upstream_response_model || before.upstream_model || before.model) === (after.upstream_response_model || after.upstream_model || after.model)
    if (!sequential) {
      lines.push(t('admin.usage.observation.compactionUnordered',{id:middle.id,tokens:tokens(middle).toLocaleString()}))
      continue
    }
    const percent = sameModel && tokens(before) > 0 ? ((1 - tokens(after) / tokens(before)) * 100).toFixed(1) + '%' : '—'
    lines.push(t('admin.usage.observation.compactionComparison',{before:tokens(before).toLocaleString(),compact:tokens(middle).toLocaleString(),after:tokens(after).toLocaleString(),percent}))
  }
  return lines
})
const refreshData = () => {
  const old = preciseWindow.value?.end_time
  if (recentMode.value !== null) preciseWindow.value = makeRecentRange(recentMode.value)
  reloadUsageContext(true)
  if (activeTab.value === 'errors') void loadErrorRequests()
  if (!sessionMode.value && rankingMounted.value && old === preciseWindow.value?.end_time) rankingRef.value?.reload()
}
const clearQueryLabels = () => { usageFiltersRef.value?.setUserKeyword?.(''); usageFiltersRef.value?.setApiKeyKeyword?.(''); usageFiltersRef.value?.setAccountKeyword?.(''); usageFiltersRef.value?.setGroupLabel?.('') }
const clearFiltersKeepTime = () => {
  errorRecoveryState.value = ''
  clearQueryLabels()
  filters.value = { start_date: startDate.value, end_date: endDate.value, request_type: undefined, native_compaction_v2: null, billing_type: null, billing_mode: undefined }; applyFilters()
}
const resetFilters = () => {
  errorRecoveryState.value = ''
  clearQueryLabels()
  invalidRange.value = false; recentMode.value = null; preciseWindow.value = null
  const range = getTodayRangeDates()
  startDate.value = range.start
  endDate.value = range.end
  filters.value = { start_date: startDate.value, end_date: endDate.value, request_type: undefined, native_compaction_v2: null, billing_type: null, billing_mode: undefined }
  granularity.value = getGranularityForRange(startDate.value, endDate.value)
  applyFilters()
}
const handlePageChange = (p: number) => { pagination.page = p; loadLogs() }
const handlePageSizeChange = (s: number) => { pagination.page_size = s; pagination.page = 1; loadLogs() }
function readUsageSort(mode: 'usage' | 'errors'): {sort_by: string; sort_order: 'asc' | 'desc'} {
  const allowed = mode === 'usage' ? ['created_at','model'] : ['created_at','model','status_code']
  return readRecordPreference('admin-usage-', mode + '-sort', { sort_by: 'created_at', sort_order: 'desc' as 'asc' | 'desc' }, (v): v is {sort_by: string; sort_order: 'asc' | 'desc'} => !!v && typeof v === 'object' && allowed.includes((v as any).sort_by) && ['asc','desc'].includes((v as any).sort_order))
}
const handleSort = (key: string, order: 'asc' | 'desc') => {
  if (sessionMode.value) return
  sortState.sort_by = key
  sortState.sort_order = order
  saveRecordPreference('admin-usage-', 'usage-sort', { ...sortState })
  pagination.page = 1
  loadLogs()
}

const handleIpGeoBatchFailed = () => {
  appStore.showError(t('usage.ipGeo.batchFailed'))
}
const cancelExport = () => exportAbortController?.abort()
const openCleanupDialog = () => { if (!sessionMode.value && !preciseWindow.value && !invalidRange.value) cleanupDialogVisible.value = true }
const getRequestTypeLabel = (log: AdminUsageLog): string => {
  const requestType = resolveUsageRequestType(log)
  if (requestType === 'cyber') return t('usage.cyber')
  if (requestType === 'live') return t('usage.live')
  if (requestType === 'ws_v2') return t('usage.ws')
  if (requestType === 'stream') return t('usage.stream')
  if (requestType === 'sync') return t('usage.sync')
  return t('usage.unknown')
}

const exportToExcel = async () => {
  if (sessionMode.value) return
  if (exporting.value || invalidRange.value) return; exporting.value = true; exportProgress.show = true
  const c = new AbortController(); exportAbortController = c
  try {
    let p = 1; let total = pagination.total; let exportedCount = 0
    const frozenParams = buildUsageListParams(1, 100, true)
    const XLSX = await import('xlsx')
    const headers = [
      t('usage.time'), t('admin.usage.user'), t('admin.usage.username'), t('usage.apiKeyFilter'),
      t('admin.usage.account'), t('usage.requestedModel'), t('usage.sentUpstreamModel'), t('usage.upstreamResponseModel'), t('usage.upstreamModelMismatch'), t('usage.requestedReasoningEffort'), t('usage.reasoningEffort'), t('admin.usage.group'),
      t('usage.inboundEndpoint'), t('usage.upstreamEndpoint'),
      t('usage.type'),
      t('admin.usage.inputTokens'), t('admin.usage.outputTokens'),
      t('admin.usage.cacheReadTokens'), t('admin.usage.cacheCreationTokens'),
      t('admin.usage.inputCost'), t('admin.usage.outputCost'),
      t('usage.imageInputCost'), t('usage.imageOutputCost'),
      t('admin.usage.cacheReadCost'), t('admin.usage.cacheCreationCost'),
      t('usage.rate'), t('usage.accountMultiplier'), t('usage.original'), t('usage.userBilled'), t('usage.accountBilled') + ' · ' + t('usage.videoCostEstimateNote'),
      t('usage.firstToken'), t('usage.duration'),
      t('admin.usage.requestId'), t('admin.usage.upstreamRequestId'), t('usage.userAgent'), t('admin.usage.ipAddress')
    ]
    const ws = XLSX.utils.aoa_to_sheet([headers])
    while (true) {
      const res = await adminUsageAPI.list(
        { ...frozenParams, page: p },
        { signal: c.signal }
      )
      if (c.signal.aborted) break; if (p === 1) { total = res.total; exportProgress.total = total }
      const rows = (res.items || []).map((log: AdminUsageLog) => [
        log.created_at, log.user?.email || '', log.user?.username?.trim() || '', log.api_key?.name || '', log.account?.name || '', log.model,
        log.upstream_model || log.model, log.upstream_response_model || '', log.upstream_model_mismatch == null ? '' : t(log.upstream_model_mismatch ? 'common.yes' : 'common.no'), formatReasoningEffort(log.reasoning_effort), formatReasoningEffort(log.upstream_reasoning_effort || log.reasoning_effort), log.group?.name || '',
        log.inbound_endpoint || '', log.upstream_endpoint || '', getRequestTypeLabel(log),
        log.input_tokens, log.output_tokens, log.cache_read_tokens, log.cache_creation_tokens,
        log.input_cost ?? 0, log.output_cost ?? 0,
        log.image_input_cost ?? 0, log.image_output_cost ?? 0,
        log.cache_read_cost ?? 0, log.cache_creation_cost ?? 0,
        log.rate_multiplier?.toPrecision(4) || '1.00', (log.account_rate_multiplier ?? 1).toPrecision(4),
        log.total_cost?.toFixed(6) || '0.000000', log.actual_cost?.toFixed(6) || '0.000000',
        ((log.account_stats_cost ?? log.total_cost) * (log.account_rate_multiplier ?? 1)).toFixed(6), log.first_token_ms ?? '', log.duration_ms,
        log.request_id || '', log.upstream_request_id || '', log.user_agent || '', log.ip_address || ''
      ])
      if (rows.length) {
        XLSX.utils.sheet_add_aoa(ws, rows, { origin: -1 })
      }
      exportedCount += rows.length
      exportProgress.current = exportedCount
      exportProgress.progress = total > 0 ? Math.min(100, Math.round(exportedCount / total * 100)) : 0
      if (exportedCount >= total || res.items.length < 100) break; p++
    }
    if(!c.signal.aborted) {
      const wb = XLSX.utils.book_new()
      XLSX.utils.book_append_sheet(wb, ws, 'Usage')
      // Use `type: 'buffer'` with ZIP compression so SheetJS returns a Uint8Array
      // directly in browsers without routing through an intermediate binary string array.
      const workbookBytes = XLSX.write(wb, {
        bookType: 'xlsx',
        type: 'buffer',
        compression: true
      })
      saveAs(
        new Blob([workbookBytes], {
          type: 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet'
        }),
        `usage_${filters.value.start_date}_to_${filters.value.end_date}.xlsx`
      )
      appStore.showSuccess(t('usage.exportSuccess'))
    }
  } catch (error) { console.error('Failed to export:', error); appStore.showError('Export Failed') }
  finally { if(exportAbortController === c) { exportAbortController = null; exporting.value = false; exportProgress.show = false } }
}

// Column visibility
const ALWAYS_VISIBLE = ['user', 'created_at']
const DEFAULT_HIDDEN_COLUMNS = ['reasoning_effort', 'request_id', 'upstream_request_id', 'user_agent']
const HIDDEN_COLUMNS_KEY = 'usage-hidden-columns'
const HIDDEN_COLUMNS_VERSION_KEY = 'usage-hidden-columns-version'
// 隐藏列版本链：每级只把当级新增列加入隐藏集，不重置用户已显式打开的列。
const HIDDEN_COLUMNS_PREV_VERSION = 'request-id-hidden-by-default'
const HIDDEN_COLUMNS_CURRENT_VERSION = 'upstream-request-id-hidden-by-default'

const allColumns = computed(() => [
  { key: 'user', label: t('admin.usage.user'), sortable: false },
  { key: 'username', label: t('admin.usage.username'), sortable: false },
  { key: 'api_key', label: t('usage.apiKeyFilter'), sortable: false },
  { key: 'account', label: t('admin.usage.account'), sortable: false },
  { key: 'model', label: t('usage.model'), sortable: true },
  { key: 'reasoning_effort', label: t('usage.reasoningEffort'), sortable: false },
  { key: 'endpoint', label: t('usage.endpoint'), sortable: false },
  { key: 'group', label: t('admin.usage.group'), sortable: false },
  { key: 'request_observation', label: t('admin.usage.observation.title'), sortable: false },
  { key: 'session', label: t('admin.usage.observation.session'), sortable: false },
  { key: 'stream', label: t('usage.type'), sortable: false },
  { key: 'billing_mode', label: t('admin.usage.billingMode'), sortable: false },
  { key: 'tokens', label: t('usage.tokens'), sortable: false },
  { key: 'cost', label: t('usage.cost'), sortable: false },
  { key: 'latency', label: t('usage.latency'), sortable: false },
  { key: 'created_at', label: t('usage.time'), sortable: true },
  { key: 'request_id', label: t('admin.usage.requestId'), sortable: false },
  { key: 'upstream_request_id', label: t('admin.usage.upstreamRequestId'), sortable: false },
  { key: 'user_agent', label: t('usage.userAgent'), sortable: false },
  { key: 'ip_address', label: t('admin.usage.ipAddress'), sortable: false }
])

const hiddenColumns = reactive<Set<string>>(new Set())

const toggleableColumns = computed(() =>
  allColumns.value.filter(col => !ALWAYS_VISIBLE.includes(col.key))
)

const visibleColumns = computed(() =>
  allColumns.value.filter(col =>
    ALWAYS_VISIBLE.includes(col.key) || !hiddenColumns.has(col.key) || (!!sessionMode.value && ['session', 'request_observation'].includes(col.key))
  )
)

const isColumnVisible = (key: string) => !hiddenColumns.has(key)

const toggleColumn = (key: string) => {
  if (hiddenColumns.has(key)) {
    hiddenColumns.delete(key)
  } else {
    hiddenColumns.add(key)
    if (sortState.sort_by === key) handleSort('created_at', 'desc')
  }
  try {
    localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
    localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
  } catch (e) {
    console.error('Failed to save columns:', e)
  }
}

// ---- 错误请求 tab 列设置(与用量明细同机制,独立存储) ----
const ERROR_ALWAYS_VISIBLE = errorRecordAlwaysVisible
const ERROR_DEFAULT_HIDDEN_COLUMNS = errorRecordColumnOrder.filter(key => !errorRecordDefaultVisible.includes(key))
const ERROR_HIDDEN_COLUMNS_KEY = 'usage-error-hidden-columns'

// key 集合须与 OpsErrorLogTable 内部 allColumns 一致
const errorColumns = computed(() => [
  { key: 'user', label: t('admin.ops.errorLog.user') },
  { key: 'api_key', label: t('admin.ops.errorLog.apiKey') },
  { key: 'account', label: t('admin.ops.errorLog.account') },
  { key: 'platform', label: t('admin.ops.errorLog.platform') },
  { key: 'model', label: t('admin.ops.errorLog.model') },
  { key: 'endpoint', label: t('admin.ops.errorLog.endpoint') },
  { key: 'group', label: t('admin.ops.errorLog.group') },
  { key: 'type', label: t('admin.ops.errorLog.type') },
  { key: 'category', label: t('usage.errors.category') },
  { key: 'status', label: t('admin.ops.errorLog.status') },
  { key: 'message', label: t('admin.ops.errorLog.message') },
  { key: 'created_at', label: t('admin.ops.errorLog.time') },
  { key: 'user_agent', label: t('usage.userAgent') },
  { key: 'client_ip', label: t('admin.ops.errorLog.ip') },
  { key: 'actions', label: t('admin.ops.errorLog.action') },
])

const errorHiddenColumns = reactive(new Set(readErrorHiddenColumns()))

function readErrorHiddenColumns(): string[] {
  try {
    const value: unknown = JSON.parse(localStorage.getItem(ERROR_HIDDEN_COLUMNS_KEY) ?? 'null')
    if (Array.isArray(value) && value.every(item => typeof item === 'string')) return value
  } catch {
    // A malformed saved preference falls back to the defaults.
  }
  return ERROR_DEFAULT_HIDDEN_COLUMNS
}

const errorToggleableColumns = computed(() =>
  errorColumns.value.filter(col => !ERROR_ALWAYS_VISIBLE.includes(col.key))
)

const errorVisibleColumnKeys = computed(() =>
  errorColumns.value
    .filter(col => ERROR_ALWAYS_VISIBLE.includes(col.key) || !errorHiddenColumns.has(col.key))
    .map(col => col.key)
)

const toggleErrorColumn = (key: string) => {
  if (errorHiddenColumns.has(key)) {
    errorHiddenColumns.delete(key)
  } else {
    errorHiddenColumns.add(key)
    if (key === (errorSortBy.value === 'status_code' ? 'status' : errorSortBy.value)) sortErrors('created_at', 'desc')
  }
  try {
    localStorage.setItem(ERROR_HIDDEN_COLUMNS_KEY, JSON.stringify([...errorHiddenColumns]))
  } catch (e) {
    console.error('Failed to save error columns:', e)
  }
}

const currentToggleableColumns = computed(() =>
  activeTab.value === 'errors' ? errorToggleableColumns.value : toggleableColumns.value
)
const isCurrentColumnVisible = (key: string) =>
  activeTab.value === 'errors' ? !errorHiddenColumns.has(key) : isColumnVisible(key)
const toggleCurrentColumn = (key: string) =>
  activeTab.value === 'errors' ? toggleErrorColumn(key) : toggleColumn(key)

const loadSavedColumns = () => {
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    if (saved) {
      (JSON.parse(saved) as string[]).forEach((key) => {
        hiddenColumns.add(key)
      })
      const savedVersion = localStorage.getItem(HIDDEN_COLUMNS_VERSION_KEY)
      if (savedVersion !== HIDDEN_COLUMNS_CURRENT_VERSION) {
        if (savedVersion !== HIDDEN_COLUMNS_PREV_VERSION) {
          hiddenColumns.add('request_id')
        }
        hiddenColumns.add('upstream_request_id')
        localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns]))
        localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
      }
    } else {
      DEFAULT_HIDDEN_COLUMNS.forEach((key) => {
        hiddenColumns.add(key)
      })
      localStorage.setItem(HIDDEN_COLUMNS_VERSION_KEY, HIDDEN_COLUMNS_CURRENT_VERSION)
    }
  } catch {
    DEFAULT_HIDDEN_COLUMNS.forEach((key) => {
      hiddenColumns.add(key)
    })
  }
}

// Detail tabs
type DetailTab = 'usage' | 'errors' | 'ranking' | 'running'
const routeTab = (value: unknown): DetailTab => value === 'running' || value === 'errors' || value === 'ranking' ? value : 'usage'
const activeTab = ref<DetailTab>(routeTab(route.query.tab))
const usageLayoutRef = ref<InstanceType<typeof UsageTable> | null>(null)
const errorLayoutRef = ref<InstanceType<typeof OpsErrorLogTable> | null>(null)
const runningFilters = ref<RunningFilter>(readRunningFilter(route.query))
let historyInitialized = activeTab.value !== 'running'
let historyQuery = { ...route.query }
function updateRunningFilters(value: RunningFilter) {
  runningFilters.value = value
  void router.replace({ query: { tab: 'running', ...runningFilterQuery(value) } })
}
function cancelHistoryLoads() {
  abortController?.abort(); errorController?.abort()
  currentUsageContext = undefined
  statsReqSeq++; chartReqSeq++; modelStatsReqSeq++; cacheHitRateReqSeq++
  errorMembers.closeGroup(); showErrorDetail.value = false
}

const detailTabs = computed(() => [
  { key: 'usage' as const, label: t('usage.tabs.usage'), icon: 'document' as const },
  { key: 'errors' as const, label: t('usage.tabs.errors'), icon: 'exclamationTriangle' as const },
  { key: 'ranking' as const, label: t('usage.tabs.ranking'), icon: 'chart' as const },
  { key: 'running' as const, label: t('admin.running.title'), icon: 'clock' as const },
])
const usageFiltersRef = ref<InstanceType<typeof UsageFilters> | null>(null)
const rankingMounted = ref(false)
const rankingRef = ref<InstanceType<typeof UserTokenRanking> | null>(null)

const restoredStringFilters = ['model', 'request_type', 'billing_mode', 'error_phase', 'error_category'] as const
const restoredNumberFilters = ['api_key_id', 'account_id', 'group_id', 'billing_type', 'status_code'] as const
const restoredBooleanFilters = ['native_compaction_v2', 'upstream_model_mismatch'] as const
const errorsMounted = ref(false)
const errorRows = ref<OpsErrorLog[]>([])
const errorItems = ref<OpsErrorRecord[]>([])
const errorMeta = computed(() => errorRecordMeta(errorItems.value))
const errorTotalRecords = ref(0)
const errorDisplay = ref(readRecordPreference('usage-error-', 'display', 'grouped' as 'grouped' | 'raw', (v): v is 'grouped' | 'raw' => v === 'grouped' || v === 'raw'))
const activeErrorParams = ref<OpsErrorRecordsParams | null>(null)
const errorMembers = useErrorRecordMembers(activeErrorParams, t)
const errorDetailRecord = ref<OpsErrorRecord>()
const errorRecoveryNotice = ref(''); const errorRecoveryOutside = ref(false)
const errorRecoveryState = ref<'' | NonNullable<OpsErrorRecordsParams['recovery_state']>>('')
const errorRecoveryOptions = computed(() => ['', 'high_risk', 'observing', 'recovered'].map(value => ({ value, label: t(value ? `admin.ops.records.recovery.option_${value}` : 'admin.ops.records.recovery.all'), disabled: !!value && errorRecoveryOutside.value })))
function changeErrorRecovery() { errorPage.value = 1; void loadErrorRequests() }
const errorDetailType = ref<'request' | 'upstream'>('request')
let errorDetailFromGroup = false
const toggleErrorDisplay = () => { errorDisplay.value = errorDisplay.value === 'grouped' ? 'raw' : 'grouped'; saveRecordPreference('usage-error-', 'display', errorDisplay.value); errorPage.value = 1; void loadErrorRequests() }

const errorTotal = ref(0)
const errorPage = ref(1)
const errorPageSize = ref(readRecordPreference('usage-error-', 'page-size', 20, (v): v is number => typeof v === 'number' && [20,...getConfiguredTablePageSizeOptions().filter(n => n <= 100)].includes(v)))
const errorPageSizeOptions = [
  ...new Set([20, ...getConfiguredTablePageSizeOptions().filter(size => size <= 100)])
].sort((a, b) => a - b)
const errorSortBy = ref(readUsageSort('errors').sort_by)
const errorSortOrder = ref<'asc' | 'desc'>(readUsageSort('errors').sort_order)
const errorListError = ref('')
const errorLoading = ref(false)
const showErrorDetail = ref(false)
const errorDetailId = ref<number | null>(null)
let errorController: AbortController | undefined

const switchTab = (tab: DetailTab) => {
  if (tab === activeTab.value) return
  const wasRunning = activeTab.value === 'running'
  if (activeTab.value === 'errors') {
    errorController?.abort()
    errorMembers.closeGroup(); showErrorDetail.value = false
  }
  if (tab === 'running') {
    cancelHistoryLoads()
    historyQuery = { ...route.query }
    runningFilters.value = readRunningFilter(filters.value as Record<string, unknown>)
    activeTab.value = tab
    void router.replace({ query: { tab: 'running', ...runningFilterQuery(runningFilters.value) } })
    return
  }
  activeTab.value = tab
  if (wasRunning) {
    if (!historyInitialized) {
      const { user_id, api_key_id, group_id, account_id, model } = runningFilters.value
      Object.assign(filters.value, { user_id, api_key_id, group_id, account_id, model })
      initialDefaultGroup.value = undefined
      historyQuery = runningFilterQuery({ user_id, api_key_id, group_id, account_id, model })
      historyInitialized = true
    }
    reloadUsageContext()
    void router.replace({ query: { ...historyQuery, tab } })
  }
  if (tab === 'errors') { errorsMounted.value = true; void loadErrorRequests() }
  if (tab === 'ranking') rankingMounted.value = true
}

watch(() => route.query, (query) => {
  const tab = routeTab(query.tab)
  if (tab === 'running') {
    if (activeTab.value !== 'running') {
      historyQuery = {}
      historyInitialized = false
      cancelHistoryLoads()
    }
    runningFilters.value = readRunningFilter(query)
    activeTab.value = 'running'
    return
  }
  if (activeTab.value === 'running') {
    activeTab.value = tab
    initialDefaultGroup.value = undefined
    filters.value = { start_date: startDate.value, end_date: endDate.value }
    preciseWindow.value = null; recentMode.value = null; invalidRange.value = false
    historyInitialized = true
    historyQuery = { ...query }
    applyRouteQueryFilters()
    void loadRouteUserFilterLabel()
    reloadUsageContext()
    if (tab === 'errors') { errorsMounted.value = true; void loadErrorRequests() }
    if (tab === 'ranking') rankingMounted.value = true
  }
})

function resetErrorRequests() {
  errorController?.abort()
  errorLoading.value = false
  errorMembers.closeGroup(); showErrorDetail.value = false; activeErrorParams.value = null
  errorRows.value = []; errorItems.value = []; errorRecoveryNotice.value = ''; errorRecoveryOutside.value = false
  errorTotal.value = 0; errorTotalRecords.value = 0
  errorListError.value = ''
}

async function loadErrorRequests() {
  resetErrorRequests()
  if (invalidRange.value) { errorListError.value = t('admin.usage.recentRange.invalid'); return }
  const start = new Date(startDate.value + 'T00:00:00')
  const end = new Date(endDate.value + 'T00:00:00')
  if (!preciseWindow.value && (!startDate.value || !endDate.value ||
      formatDateLocalInput(start) !== startDate.value ||
      formatDateLocalInput(end) !== endDate.value || start > end)) {
    errorListError.value = t('admin.ops.records.invalid')
    return
  }
  // Set the next day's wall-clock midnight even if this day's midnight was skipped.
  end.setHours(24, 0, 0, 0)

  const controller = new AbortController()
  errorController = controller
  errorLoading.value = true
  const { user_id, api_key_id, account_id, group_id, model, error_phase, error_category, status_code } = filters.value
  try {
    const query: OpsErrorRecordsParams = {
      scope: 'request', view: 'all', finance: 'include', display: errorDisplay.value,
      timezone: recoveryTimezone(), recovery_state: errorRecoveryState.value || undefined,
      ...(preciseWindow.value ?? { start_time: start.toISOString(), end_time: end.toISOString() }),
      user_id: user_id ?? undefined,
      api_key_id: api_key_id ?? undefined,
      account_id: account_id ?? undefined,
      group_id: group_id ?? undefined,
      model: model || undefined,
      phase: error_phase || undefined,
      category: error_category || undefined,
      status_codes: status_code == null ? undefined : String(status_code),
      page: errorPage.value,
      page_size: errorPageSize.value,
      sort_by: errorSortBy.value,
      sort_order: errorSortOrder.value,
    }
    const response = await opsAPI.listErrorRecords(query, { signal: controller.signal })
    if (controller.signal.aborted) return
    errorRecoveryNotice.value = recoveryWindowNotice(response); errorRecoveryOutside.value = recoveryOutsideWindow(response)
    errorItems.value = attachRecovery(response); errorRows.value = errorRecordRows(errorItems.value, 'request')
    errorTotal.value = response.total; errorTotalRecords.value = response.total_records ?? response.total
    activeErrorParams.value = { ...query, start_time: response.window_start || query.start_time, end_time: response.window_end || query.end_time, time_range: undefined }
  } catch (error) {
    if (controller.signal.aborted) return
    const failure = error as { code?: string; reason?: string } | null
    if (failure?.code === 'OPS_DISABLED') {
      errorListError.value = t('admin.ops.records.disabled')
    } else if (failure?.reason === 'OPS_ERROR_RECORDS_QUERY_TIMEOUT') {
      errorListError.value = t('usage.errors.queryTimeout')
    } else {
      errorListError.value = t('usage.errors.retryLoad')
    }
  } finally {
    if (!controller.signal.aborted) errorLoading.value = false
  }
}

function changeErrorPage(page: number) {
  errorPage.value = page
  void loadErrorRequests()
}

function changeErrorPageSize(size: number) {
  errorPageSize.value = size
  saveRecordPreference('usage-error-', 'page-size', size)
  changeErrorPage(1)
}

function sortErrors(key: string, order: 'asc' | 'desc') {
  errorSortBy.value = key
  errorSortOrder.value = order
  saveRecordPreference('admin-usage-', 'errors-sort', {sort_by: key, sort_order: order})
  changeErrorPage(1)
}

function openErrorDetail(id: number, fromGroup = false) {
  const record = (fromGroup ? errorRecordMeta(errorMembers.memberItems.value) : errorMeta.value)[id]
  if (!fromGroup && record?.representative && record.count > 1) { errorMembers.openGroup(record); return }
  errorDetailFromGroup = fromGroup
  if (fromGroup) errorMembers.showGroup.value = false
  errorDetailRecord.value = record
  errorDetailId.value = id
  errorDetailType.value = record?.is_request_error === false ? 'upstream' : 'request'
  showErrorDetail.value = true
}
function backFromErrorDetail() {
  showErrorDetail.value = false
  if (errorDetailFromGroup && errorMembers.group.value) errorMembers.showGroup.value = true
}

const showColumnDropdown = ref(false)
const columnDropdownRef = ref<HTMLElement | null>(null)

const handleColumnClickOutside = (event: MouseEvent) => {
  if (columnDropdownRef.value && !columnDropdownRef.value.contains(event.target as HTMLElement)) {
    showColumnDropdown.value = false
  }
}

// 从仪表盘排行、订阅等页面带筛选条件跳转进来时，不套用默认分组，避免只看到默认分组内的数据
const routeFilterKeys = ['user_id', ...restoredStringFilters, ...restoredNumberFilters, ...restoredBooleanFilters] as const
const initialDefaultGroup = ref<number>()
const initializeDefaultGroup = () => {
  if (routeFilterKeys.some(key => route.query[key] !== undefined)) return
  let groupId: number
  try {
    const value = JSON.parse(localStorage.getItem('account-filter-values') ?? 'null')?.default_group
    if (typeof value !== 'string' || !/^[1-9]\d*$/.test(value)) return
    groupId = Number(value)
  } catch {
    return
  }
  if (!Number.isSafeInteger(groupId) || groupId <= 0) return
  initialDefaultGroup.value = groupId
  filters.value.group_id = groupId
}

onMounted(async () => {
  loadSavedColumns()
  if (!errorVisibleColumnKeys.value.includes(errorSortBy.value === 'status_code' ? 'status' : errorSortBy.value)) { errorSortBy.value = 'created_at'; errorSortOrder.value = 'desc'; saveRecordPreference('admin-usage-', 'errors-sort', {sort_by: 'created_at',sort_order: 'desc'}) }
  if (!visibleColumns.value.some(col => col.key === sortState.sort_by)) { sortState.sort_by = 'created_at'; sortState.sort_order = 'desc'; saveRecordPreference('admin-usage-', 'usage-sort', {...sortState}) }
  if (activeTab.value !== 'running') {
    applyRouteQueryFilters()
    void loadRouteUserFilterLabel()
    initializeDefaultGroup()
    reloadUsageContext()
    if (activeTab.value === 'errors') { errorsMounted.value = true; void loadErrorRequests() }
    if (activeTab.value === 'ranking') rankingMounted.value = true
  }
  document.addEventListener('click', handleColumnClickOutside)
})
onUnmounted(() => { disposed = true; currentUsageContext = undefined; modelStatsReqSeq++; if (focusMode.value) appStore.setSidebarCollapsed(previousSidebar); cacheHitRateReqSeq++; statsReqSeq++; chartReqSeq++; abortController?.abort(); exportAbortController?.abort(); errorController?.abort(); document.removeEventListener('click', handleColumnClickOutside) })

watch(modelDistributionSource, (source) => {
  if (!loadedModelSources[source] && !pendingModelSources.has(source)) attemptedModelSources.delete(source)
  scheduleUsageStatistics()
})
watch(overviewVisible, (visible) => { if (visible) scheduleUsageStatistics() })

defineExpose({ requestedModelStats, refreshData })
</script>
