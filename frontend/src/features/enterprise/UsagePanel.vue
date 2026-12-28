<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import DashboardTrendCard from '@/components/user/dashboard/DashboardTrendCard.vue'
import DashboardModelCard from '@/components/user/dashboard/DashboardModelCard.vue'
import DashboardPlatformCard from '@/components/user/dashboard/DashboardPlatformCard.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import { formatNumber, formatTokens } from '@/utils/dashboardMetrics'
import { dashboardPlatformLabel, type FusedPlatformCard } from '@/utils/dashboardPlatforms'
import type { ModelStat, TrendDataPoint } from '@/types'
import { enterprise, type EnterpriseStatus, type Role } from './api'
import { formatDateTimeToMinute } from '@/utils/format'
import UBadge from './ui/UBadge.vue'
import { formatQuotaAmount } from './quota'
import '@/styles/user-redesign.css'

type Totals = { requests: number; tokens: number; cost: number }
type Person = { id: number; email: string; role: Role }
type KeyUsage = { id: number; name: string; platform: string; status: string } & Totals
type UsageRow = { id: number; userId: number; time: string; email: string; model: string; keyName: string; platform: string } & Totals

// 所有统计都对应完整筛选范围。记录分页只影响明细表。
export interface UsageReport extends EnterpriseStatus {
  name: string
  cutoff: string
  groups: { id: number; name: string }[]
  start: string
  end: string
  total: Totals
  trend: TrendDataPoint[]
  models: ModelStat[]
  platforms: FusedPlatformCard[]
  members: (Person & Totals)[]
  keys: KeyUsage[]
  records: UsageRow[]
  people: Person[]
  modelNames: string[]
  platformNames: string[]
}

const props = defineProps<{ overview?: boolean; period: string; report?: UsageReport }>()
const emit = defineEmits<{ company: [string]; status: [EnterpriseStatus] }>()
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const roles = ['owner', 'admin', 'member'] as const
const role = computed(() => roles.find(value => value === route.query.role))
const person = computed(() => !props.overview && /^\d+$/.test(String(route.query.person)) ? String(route.query.person) : '')
const keyFilterActive = computed(() => !!(route.query.model || route.query.platform || route.query.group_id || route.query.key_id))
const data = ref<UsageReport>()
const report = computed(() => props.overview ? props.report : data.value)
const loading = ref(false)
const failed = ref(false)
let request = 0
const personName = computed(() => report.value?.people.find(item => String(item.id) === person.value)?.email)
const title = computed(() => {
  if (props.overview) return t('enterprise.totalUsage')
  if (!person.value) return t('enterprise.usage')
  return personName.value || t('enterprise.person') + ' #' + person.value
})
const money = (amount: number) => formatQuotaAmount(amount)
const page = ref(1)
const pageSize = ref(10)
const records = computed(() => report.value?.records ?? [])
const selectedKey = computed(() => String(route.query.key_id || ''))
const keyName = computed(() => report.value?.keys.find(key => String(key.id) === selectedKey.value)?.name || '#' + selectedKey.value)
const failedPage = ref<number>()
async function load(nextPage?: number) {
  const recordsOnly = nextPage != null && !!data.value
  if (props.overview) return
  const current = ++request
  if (!recordsOnly) {
    page.value = 1
    data.value = undefined
  }
  failed.value = false
  failedPage.value = undefined
  loading.value = true
  try {
    const result = await enterprise.usage({
      period: props.period, person: person.value, role: role.value,
      platform: String(route.query.platform || ''), model: String(route.query.model || ''),
      group_id: String(route.query.group_id || ''), key_id: String(route.query.key_id || ''),
      page: nextPage ?? 1, page_size: pageSize.value,
      cutoff: recordsOnly ? data.value?.cutoff : undefined, records_only: recordsOnly ? 1 : undefined,
    })
    if (current !== request) return
    if (result.report) {
      data.value = result.report
      emit('company', result.report.name)
      emit('status', result.report)
    }
    if (data.value) {
      data.value.records = result.records
      page.value = nextPage ?? 1
    }
  } catch {
    if (current === request) {
      failed.value = true
      failedPage.value = nextPage
    }
  } finally {
    if (current === request) loading.value = false
  }
}
watch(() => route.fullPath, () => void load(), { immediate: true })
function changePage(value: number) {
  void load(value)
}

function filter(field: string, value: string) {
  const query = { ...route.query, [field]: value || undefined }
  if (field === 'person') { query.role = undefined; query.key_id = undefined }
  if (field === 'role') { query.person = undefined; query.key_id = undefined }
  router.replace({ query })
}

function details(id?: number, selectedRole?: Role) {
  const filters = id && !props.overview ? { platform: route.query.platform, model: route.query.model, group_id: route.query.group_id } : {}
  return { path: '/enterprise', query: { tab: 'usage', period: props.period, person: id, role: selectedRole, ...filters } }
}

const metrics = computed(() => [
  { label: t('usage.totalCost'), value: report.value ? money(report.value.total.cost) : '—' },
  { label: t('usage.totalRequests'), value: report.value ? formatNumber(report.value.total.requests) : '—' },
  { label: t('usage.totalTokens'), value: report.value ? formatTokens(report.value.total.tokens) : '—' },
  person.value
    ? { label: t('enterprise.keyCount'), value: report.value?.keys.length ?? '—' }
    : { label: t('enterprise.activeUsers'), value: report.value ? report.value.members.filter(row => row.requests > 0).length : '—' },
])
const totalsColumns = computed(() => [
  { key: 'requests', label: t('dashboard.requests'), formatter: formatNumber },
  { key: 'tokens', label: 'Token', formatter: formatTokens },
  { key: 'cost', label: t('enterprise.cost'), formatter: money },
])
const memberColumns = computed(() => [
  { key: 'email', label: t('enterprise.person') },
  ...totalsColumns.value,
  { key: 'actions', label: t('enterprise.operation') },
])
const keyColumns = computed(() => [
  { key: 'name', label: t('enterprise.keyName') },
  { key: 'status', label: t('enterprise.status') },
  { key: 'platform', label: t('enterprise.platform'), formatter: dashboardPlatformLabel },
  ...totalsColumns.value,
])
const recordColumns = computed(() => [
  { key: 'time', label: t('enterprise.time'), formatter: (value: string) => formatDateTimeToMinute(value) },
  { key: 'email', label: t('enterprise.person') },
  { key: 'keyName', label: t('enterprise.keyName') },
  { key: 'platform', label: t('enterprise.platform'), formatter: dashboardPlatformLabel },
  { key: 'model', label: t('enterprise.model') },
  ...totalsColumns.value.filter(column => column.key !== 'requests'),
])
</script>

<template>
  <div class="redesign ent-report grid min-w-0 grid-cols-1 gap-4">
    <section class="ent-card space-y-4">
      <div class="ent-heading">
        <div class="flex min-w-0 flex-wrap items-center gap-3">
          <h3 class="[overflow-wrap:anywhere]">{{ title }}</h3>
          <span v-if="report" class="ent-sub">{{ t('enterprise.recordedUsage') }} · {{ formatDateTimeToMinute(report.cutoff) }}</span>
          <span v-else-if="loading" class="ent-sub">{{ t('enterprise.load') }}</span>
          <span v-if="role && !overview" class="ent-sub">{{ t('enterprise.' + role) }}</span>
        </div>
        <router-link v-if="overview" class="ent-link" :to="details()">{{ t('enterprise.usage') }} →</router-link>
        <router-link v-else-if="person || role || keyFilterActive" class="ent-link" :to="details()">{{ t('enterprise.clear') }}</router-link>
      </div>
      <div class="flex flex-wrap gap-3">
        <select class="input w-full sm:w-auto" :value="period" :aria-label="t('enterprise.period')" @change="filter('period', ($event.target as HTMLSelectElement).value)">
          <option v-for="item in ['today', 'week', 'month']" :key="item" :value="item">{{ t('enterprise.' + item) }}</option>
        </select>
        <template v-if="!overview">
          <select class="input min-w-0 flex-1 basis-36" :value="role ?? ''" :aria-label="t('enterprise.role')" @change="filter('role', ($event.target as HTMLSelectElement).value)">
            <option value="">{{ t('enterprise.role') }} · {{ t('enterprise.all') }}</option>
            <option v-for="item in roles" :key="item" :value="item">{{ t('enterprise.' + item) }}</option>
          </select>
          <select class="input min-w-0 flex-1 basis-60" :value="person" :title="personName" :disabled="!report" :aria-label="t('enterprise.person')" @change="filter('person', ($event.target as HTMLSelectElement).value)">
            <option v-if="person && !personName" :value="person">{{ title }}</option>
            <option value="">{{ t('enterprise.person') }} · {{ t('enterprise.all') }}</option>
            <option v-for="item in report?.people" :key="item.id" :value="item.id">{{ item.email }}</option>
          </select>
          <select class="input min-w-0 flex-1 basis-36" :value="route.query.platform || ''" :disabled="!report" :aria-label="t('enterprise.platform')" @change="filter('platform', ($event.target as HTMLSelectElement).value)">
            <option value="">{{ t('enterprise.platform') }} · {{ t('enterprise.all') }}</option>
            <option v-if="route.query.platform && !report?.platformNames.includes(String(route.query.platform))" :value="route.query.platform">{{ dashboardPlatformLabel(String(route.query.platform)) }}</option>
            <option v-for="item in report?.platformNames" :key="item" :value="item">{{ dashboardPlatformLabel(item) }}</option>
          </select>
          <select class="input min-w-0 flex-1 basis-36" :value="route.query.group_id || ''" :disabled="!report" :aria-label="t('enterprise.groups')" @change="filter('group_id', ($event.target as HTMLSelectElement).value)">
            <option value="">{{ t('enterprise.groups') }} · {{ t('enterprise.all') }}</option>
            <option v-if="route.query.group_id && !report?.groups.some(group => String(group.id) === route.query.group_id)" :value="route.query.group_id">{{ '#' + route.query.group_id }}</option>
            <option v-for="item in report?.groups" :key="item.id" :value="item.id">{{ item.name }}</option>
          </select>
          <select class="input min-w-0 flex-1 basis-36" :value="route.query.model || ''" :disabled="!report" :aria-label="t('enterprise.model')" @change="filter('model', ($event.target as HTMLSelectElement).value)">
            <option value="">{{ t('enterprise.model') }} · {{ t('enterprise.all') }}</option>
            <option v-if="route.query.model && !report?.modelNames.includes(String(route.query.model))" :value="route.query.model">{{ route.query.model }}</option>
            <option v-for="item in report?.modelNames" :key="item" :value="item">{{ item }}</option>
          </select>
        </template>
      </div>
      <button v-if="failed" class="ent-link" role="alert" @click="load(failedPage)">{{ t('enterprise.failed') }}</button>
      <div v-if="report" class="grid grid-cols-2 gap-3 lg:grid-cols-4">
        <div v-for="item in metrics" :key="item.label" class="min-w-0 rounded-xl border border-gray-100 bg-gray-50 p-4 dark:border-dark-700/60 dark:bg-dark-900/50">
          <div class="ent-sub">{{ item.label }}</div>
          <strong class="mt-1 block text-xl tabular-nums [overflow-wrap:anywhere]">{{ item.value }}</strong>
        </div>
      </div>
    </section>
    <template v-if="report">
    <section v-if="person" class="ent-card space-y-3">
      <div class="ent-heading">
        <h3>{{ t('enterprise.keyUsage') }}</h3>
        <button v-if="selectedKey" class="ent-link whitespace-normal [overflow-wrap:anywhere]" @click="filter('key_id', '')">{{ keyName }} · {{ t('enterprise.clear') }}</button>
      </div>
      <DataTable :columns="keyColumns" :data="report?.keys ?? []" row-key="id">
        <template #empty>{{ report ? t(keyFilterActive ? 'enterprise.noMatchingKeys' : 'enterprise.noKeys') : '—' }}</template>
        <template #cell-name="{ row }"><button class="ent-link whitespace-normal [overflow-wrap:anywhere]"  :aria-pressed="selectedKey === String(row.id)" :class="{ 'font-bold underline': selectedKey === String(row.id) }" @click="filter('key_id', selectedKey === String(row.id) ? '' : String(row.id))">{{ row.name }}</button></template>
        <template #cell-status="{ row }">
          <UBadge :color="row.status === 'active' ? 'success' : 'neutral'" :label="t(row.status === 'active' ? 'common.active' : 'common.disabled')" />
        </template>
      </DataTable>
    </section>
    <div class="grid min-w-0 gap-4 lg:grid-cols-[minmax(0,1fr)_minmax(0,360px)]">
      <DashboardTrendCard :trend="report.trend" :start-date="report.start" :end-date="report.end" :granularity="period === 'today' ? 'hour' : 'day'" :loading="false" :error="false" actual-only />
      <DashboardPlatformCard v-if="report?.platforms.length" :cards="report.platforms" period-only />
      <section v-else class="ent-card"><h3>{{ t('dashboard.platformBreakdown') }}</h3><div class="ent-empty">{{ report ? t('enterprise.emptyUsage') : '—' }}</div></section>
    </div>
    <section v-if="overview" class="ent-card space-y-3">
      <h3>{{ t('enterprise.usageByRole') }}</h3>
      <p class="ent-sub">{{ t('enterprise.usageByRoleHint') }}</p>
      <router-link v-for="item in roles" :key="item" class="ent-row ent-usage-row" :to="details(undefined, item)">
        <span>{{ t('enterprise.' + item) }}</span>
        <span>{{ t('enterprise.cost') }} {{ report ? money(report.members.filter(row => row.role === item).reduce((sum, row) => sum + row.cost, 0)) : '—' }}</span>
        <span class="ent-link">{{ t('enterprise.details') }} →</span>
      </router-link>
    </section>
    <template v-if="!overview">
      <DashboardModelCard :models="report.models" :loading="false" :error="false" hide-usage-link actual-only />
    </template>
    <section v-if="!person" class="ent-card space-y-3">
      <h3>{{ t('enterprise.memberUsage') }}</h3>
      <DataTable :columns="memberColumns" :data="report?.members ?? []" row-key="id">
        <template #empty>{{ report ? t('enterprise.emptyUsage') : '—' }}</template>
        <template #cell-email="{ row }"><router-link class="ent-link whitespace-normal [overflow-wrap:anywhere]" :to="details(row.id)">{{ row.email }}</router-link></template>
        <template #cell-actions="{ row }">
          <router-link class="ent-link whitespace-nowrap" :to="details(row.id)" :aria-label="t('enterprise.viewUsage') + ' ' + row.email">
            {{ t('enterprise.viewUsage') }} →
          </router-link>
        </template>
      </DataTable>
    </section>
    <section v-if="!overview" class="ent-card space-y-3">
      <h3>{{ t('enterprise.usage') }}</h3>
      <DataTable :columns="recordColumns" :data="records" :loading="loading" row-key="id">
        <template #empty>{{ report ? t('enterprise.emptyUsage') : '—' }}</template>
        <template #cell-email="{ row }"><router-link class="ent-link whitespace-normal [overflow-wrap:anywhere]" :to="details(row.userId)">{{ row.email }}</router-link></template>
        <template #cell-keyName="{ row }"><span class="whitespace-normal [overflow-wrap:anywhere]">{{ row.keyName }}</span></template>
        <template #cell-model="{ row }"><span class="whitespace-normal [overflow-wrap:anywhere]">{{ row.model }}</span></template>
      </DataTable>
      <Pagination v-if="report.total.requests" class="ent-pagination" :total="report.total.requests" :page="page" :page-size="pageSize" :persist-page-size="false" @update:page="changePage" @update:page-size="pageSize = $event; changePage(1)" />
    </section>
    </template>
  </div>
</template>
