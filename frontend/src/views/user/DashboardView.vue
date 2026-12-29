<template>
  <AppLayout>
    <section v-if="isPartner" class="space-y-5">
      <h1 class="text-xl font-semibold">{{ t('nav.dashboard') }}</h1>
      <UserDashboardQuickStart :account-id="user?.id" :stats-account-id="user?.id"
        :account-created-at="user?.created_at" :total-api-keys="stats?.total_api_keys || 0" :total-requests="stats?.total_requests || 0" :balance="user?.balance || 0" />
      <router-link to="/profile" class="btn btn-secondary">{{ t('nav.profile') }}</router-link>
    </section>
    <template v-if="!isPartner" #header-actions>
      <button v-if="!hasQuota && checkin.enabled" data-testid="checkin-header" class="daily-top-sign" :class="{ 'is-done': checkin.details?.status === 'done', 'is-waiting': checkin.details?.status === 'too_new' }" :disabled="headerDisabled" :title="checkin.details?.status === 'too_new' ? t('checkin.accountAgeWait',{hours:(checkin.details.min_account_age_days ?? 1)*24}) : undefined" @click="checkinCard?.fromHeader()">
        <svg viewBox="0 0 24 24" width="17" height="17" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <rect x="3.5" y="5" width="17" height="16" rx="3"/><path d="M7.5 3v4M16.5 3v4M3.5 10h17"/><path v-if="checkin.details?.status==='done'" d="m8 15 2.7 2.7 5.3-5.1"/><path v-else d="M12 12.8v5M9.5 15.3h5"/>
        </svg>
        <span>{{ checkin.details?.status === 'done' ? t('checkin.signed') : checkin.details?.status === 'too_new' ? (checkin.waitingChecking ? t('checkin.waitingConfirm') : checkin.waitingTime ? t('checkin.waitingRemaining', {time:checkin.waitingTime}) : t('checkin.accountAgeWait', {hours:(checkin.details.min_account_age_days ?? 1)*24})) : t('checkin.headerSign') }}</span>
      </button>
    </template>
    <template v-if="!isPartner">
    <div class="redesign">
      <div class="page">
        <EnterpriseNotices v-if="user?.enterprise_id" :status="user" />
        <div v-if="loading" class="flex items-center justify-center py-12"><LoadingSpinner /></div>
        <template v-else-if="stats">
          <UserDashboardQuickStart :employee="hasQuota" :company-owner="isOwner" :is-simple="authStore.isSimpleMode" :account-id="user?.id" :stats-account-id="statsAccountId" :total-api-keys="stats.total_api_keys || 0" :total-requests="stats.total_requests || 0" :balance="user?.balance || 0" />
          <DashboardOverview :stats="stats" :balance="user?.balance || 0" :is-simple="authStore.isSimpleMode" :company-owner="isOwner"
            :company-name="user?.enterprise_short_name || user?.enterprise_name">
            <template v-if="hasQuota" #wallet>
              <AccountDetails compact />
            </template>
          </DashboardOverview>
          <div class="ana" :class="{ ci: !hasQuota, 'no-platform': !showPlatforms }">
            <div class="sec-h">
              <h2>{{ t(user?.enterprise_id ? 'enterprise.selfUsage' : 'dashboard.redesign.analysis') }}</h2>
              <button v-if="insight" type="button" class="ins" :title="t('dashboard.redesign.viewInsight')" @click="showPeak"><span class="ins-ic"><Icon name="sparkles" size="sm" /></span><i18n-t :keypath="'dashboard.redesign.' + insight.key + 'Insight'" tag="span" scope="global"><template #time><em>{{ insight.time }}</em></template><template #requests><em>{{ insight.requests }}</em></template><template #percent><em>{{ insight.percent }}</em></template></i18n-t></button>
              <div class="filters">
                <DateRangePicker :style="{ '--rd-date-suffix': startDate === endDate && startDate === today.start ? `' · ${startDate}'` : 'none' }" :start-date="startDate" :end-date="endDate" @update:startDate="startDate = $event" @update:endDate="endDate = $event" @change="applyDateRange" />
                <button type="button" class="ic-btn" data-testid="dashboard-refresh" :title="t('common.refresh')" :disabled="loadingCharts" @click="refreshAll"><Icon name="refresh" size="sm" /></button>
                <div class="seg"><button v-for="g in (['hour','day'] as const)" :key="g" type="button" :data-testid="'dashboard-grain-'+g" :class="{ on: granularity === g }" @click="setGranularity(g)">{{ t('dashboard.redesign.' + g) }}</button></div>
              </div>
            </div>
            <div class="ana-g">
              <DashboardTrendCard ref="chartRef" :trend="trendData" :start-date="startDate" :end-date="endDate" :granularity="granularity" :loading="loadingCharts" :error="chartsError" />
              <UserDashboardCheckin v-if="!hasQuota" ref="checkinCard" class="ci-card" :checkin="checkin" />
              <DashboardModelCard :models="modelStats" :loading="loadingCharts" :error="chartsError" />
              <UserDashboardRecentUsage :data="recentUsage" :loading="loadingUsage" :error="recentError" :start-date="startDate" :end-date="endDate" />
              <DashboardPlatformCard v-if="showPlatforms" :cards="platformCards" />
            </div>
          </div>
        </template>
      </div>
    </div>
    </template>
  </AppLayout>
</template>

<script setup lang="ts">
import { useAppStore } from '@/stores/app'
import { ref, computed, reactive, onMounted, onUnmounted } from 'vue'; import { useAuthStore } from '@/stores/auth'; import { usageAPI, type UserDashboardStats as UserStatsType } from '@/api/usage'
import { useI18n } from 'vue-i18n'
import AccountDetails from '@/features/enterprise/AccountDetails.vue'
import EnterpriseNotices from '@/features/enterprise/EnterpriseNotices.vue'
import { useDashboardCheckin } from '@/composables/useDashboardCheckin'
import UserDashboardCheckin from '@/components/user/dashboard/UserDashboardCheckin.vue'
import AppLayout from '@/components/layout/AppLayout.vue'; import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import UserDashboardRecentUsage from '@/components/user/dashboard/UserDashboardRecentUsage.vue'; import UserDashboardQuickStart from '@/components/user/dashboard/UserDashboardQuickStart.vue'
import '@/styles/user-redesign.css'
import DashboardOverview from '@/components/user/dashboard/DashboardOverview.vue'
import DashboardTrendCard from '@/components/user/dashboard/DashboardTrendCard.vue'
import DashboardModelCard from '@/components/user/dashboard/DashboardModelCard.vue'
import DashboardPlatformCard from '@/components/user/dashboard/DashboardPlatformCard.vue'
import DateRangePicker from '@/components/common/DateRangePicker.vue'
import Icon from '@/components/icons/Icon.vue'
import { insightMessage } from '@/utils/dashboardMetrics'
import { fusePlatformCards } from '@/utils/dashboardPlatforms'
import type { UsageLog, TrendDataPoint, ModelStat, PlatformQuotaItem } from '@/types'
import { getMyPlatformQuotas } from '@/api/user'
import { getAuthToken } from '@/api/auth'
import { captureCanvasIdentity } from '@/features/canvas/session'
import { getTodayRangeDates, getGranularityForDateRange } from '@/utils/dateRange'

const { t } = useI18n()
const appStore = useAppStore()
const isPartner = computed(() => appStore.cachedPublicSettings?.partner_customer === true)
const checkin = reactive(useDashboardCheckin(!isPartner.value))
const checkinCard = ref<InstanceType<typeof UserDashboardCheckin> | null>(null)
const headerDisabled = computed(() => !checkinCard.value || checkin.loading || checkin.submitting || checkinCard.value.actionBusy || !['available','bind_email'].includes(checkin.details?.status || ''))
const chartRef = ref<InstanceType<typeof DashboardTrendCard> | null>(null)
const authStore = useAuthStore()
const user = computed(() => authStore.user)
const isOwner = computed(() => user.value?.enterprise_role === 'owner')
const hasQuota = computed(() => user.value?.enterprise_role === 'admin' || user.value?.enterprise_role === 'member')
const stats = ref<UserStatsType | null>(null); const loading = ref(false); const loadingUsage = ref(false); const loadingCharts = ref(false)
const statsAccountId = ref<number>()
const trendData = ref<TrendDataPoint[]>([]); const modelStats = ref<ModelStat[]>([]); const recentUsage = ref<UsageLog[]>([])
const platformQuotas = ref<PlatformQuotaItem[] | null>(null)

const today = getTodayRangeDates()
const startDate = ref(today.start)
const endDate = ref(today.end)
const granularity = ref<'hour' | 'day'>('hour')
const chartsError = ref(false)
const recentError = ref(false)
const platformCards = computed(() => stats.value ? fusePlatformCards(stats.value, platformQuotas.value) : [])
const showPlatforms = computed(() => !authStore.isSimpleMode && platformCards.value.length > 0)
const insight = computed(() => insightMessage(trendData.value, granularity.value, startDate.value, endDate.value))
function showPeak() { if (insight.value) chartRef.value?.highlightPeak(insight.value.date) }
function setGranularity(value: 'day' | 'hour') { if (granularity.value !== value) { granularity.value = value; void loadCharts() } }
let chartsSeq = 0
let recentSeq = 0

const loadStats = async () => {
  loading.value = true
  try {
    const identity = captureCanvasIdentity(authStore)
    const canBindStats = identity.isCurrent(getAuthToken())
    if (user.value?.enterprise_role !== 'member') await authStore.refreshUser()
    if (canBindStats && !identity.isCurrent(getAuthToken())) return

    const result = await usageAPI.getDashboardStats(canBindStats ? { sessionGuard: identity.isCurrent } : undefined)
    if (canBindStats && !identity.isCurrent(getAuthToken())) return
    statsAccountId.value = canBindStats ? identity.accountId : undefined
    stats.value = result
  } catch (error) {
    console.error('Failed to load dashboard stats:', error)
  } finally {
    loading.value = false
  }
}
const loadCharts = async () => {
  const seq = ++chartsSeq
  const start = startDate.value, end = endDate.value, grain = granularity.value
  const current = () => seq === chartsSeq && start === startDate.value && end === endDate.value && grain === granularity.value
  loadingCharts.value = true
  chartsError.value = false
  trendData.value = []
  modelStats.value = []
  try {
    const [trend, models] = await Promise.all([
      usageAPI.getDashboardTrend({ start_date: start, end_date: end, granularity: grain }),
      usageAPI.getDashboardModels({ start_date: start, end_date: end }),
    ])
    if (!current()) return
    trendData.value = trend.trend || []
    modelStats.value = models.models || []
  } catch {
    if (current()) chartsError.value = true
  } finally {
    if (current()) loadingCharts.value = false
  }
}
const loadRecent = async () => {
  const seq = ++recentSeq
  const start = startDate.value, end = endDate.value
  const current = () => seq === recentSeq && start === startDate.value && end === endDate.value
  loadingUsage.value = true
  recentError.value = false
  recentUsage.value = []
  try {
    const res = await usageAPI.getByDateRange(start, end)
    if (current()) recentUsage.value = res.items.slice(0, 15)
  } catch {
    if (current()) recentError.value = true
  } finally {
    if (current()) loadingUsage.value = false
  }
}
const loadRangeData = () => { void loadCharts(); void loadRecent() }
const applyDateRange = () => {
  granularity.value = getGranularityForDateRange(startDate.value, endDate.value)
  loadRangeData()
}
const loadPlatformQuotas = async () => { try { const data = await getMyPlatformQuotas(); platformQuotas.value = data.platform_quotas ?? [] } catch (error) { console.warn('Failed to load platform quotas:', error); platformQuotas.value = [] } }
const refreshAll = () => { loadStats(); loadRangeData(); loadPlatformQuotas() }

onMounted(() => {
  if (isPartner.value) void loadStats()
  else refreshAll()
})
onUnmounted(() => { ++chartsSeq; ++recentSeq })
</script>

<style scoped>
.redesign :deep(.date-picker-trigger) { height: 34px; border-radius: 11px; padding: 0 12px; background: var(--card); border: 1px solid var(--line); color: var(--tx); }
.redesign :deep(.date-picker-value::after) { content: var(--rd-date-suffix, none); }
</style>
