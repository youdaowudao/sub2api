<template>
  <div class="space-y-3 p-4" data-testid="running-requests-panel">
    <div class="flex flex-wrap items-center gap-x-5 gap-y-2 text-sm" aria-live="polite">
      <span>{{ t('admin.running.current') }} <strong class="tabular-nums">{{ data?.summary?.running_count ?? '—' }}</strong></span>
      <span>{{ t('admin.running.users') }} <strong class="tabular-nums">{{ data?.summary?.user_count ?? '—' }}</strong></span>
      <span>{{ t('admin.running.longest') }} <strong class="tabular-nums">{{ elapsed(data?.summary?.oldest_started_at, data?.summary?.oldest_started_at_approximate) }}</strong></span>
      <div class="ml-auto flex flex-wrap items-center gap-2">
        <select data-testid="running-refresh-interval" v-model.number="interval" class="input w-auto py-1 text-sm" :aria-label="t('admin.running.refreshInterval')">
          <option :value="0">{{ t('admin.running.paused') }}</option>
          <option v-for="seconds in [5,10,15,30]" :key="seconds" :value="seconds">{{ t('admin.running.seconds', { seconds }) }}</option>
        </select>
        <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="refresh">{{ t('common.refresh') }}</button>
        <button v-if="showOpenUsage" data-testid="running-open-usage" type="button" class="btn btn-secondary btn-sm" @click="openUsage">{{ t('admin.running.openUsage') }}</button>
      </div>
    </div>
    <div class="grid grid-cols-2 gap-2 text-sm md:grid-cols-4 lg:grid-cols-7">
      <label v-for="key in RUNNING_FILTER_IDS" :key="key" class="min-w-0">
        <span class="block text-xs text-gray-500">{{ t('admin.running.filters.'+key) }}</span>
        <input :value="draft[key] ?? ''" type="number" min="1" class="input mt-1 w-full" @input="setFilter(key, ($event.target as HTMLInputElement).value)" />
      </label>
      <label class="min-w-0"><span class="block text-xs text-gray-500">{{ t('admin.running.filters.platform') }}</span><input :value="draft.platform ?? ''" class="input mt-1 w-full" @input="setFilter('platform', ($event.target as HTMLInputElement).value)" /></label>
      <label class="min-w-0"><span class="block text-xs text-gray-500">{{ t('admin.running.filters.model') }}</span><input :value="draft.model ?? ''" class="input mt-1 w-full" @input="setFilter('model', ($event.target as HTMLInputElement).value)" /></label>
      <label class="min-w-0"><span class="block text-xs text-gray-500">{{ t('admin.running.filters.q') }}</span><input :value="draft.q ?? ''" class="input mt-1 w-full" @input="setFilter('q', ($event.target as HTMLInputElement).value)" /></label>
    </div>
    <div class="flex flex-wrap items-center justify-between gap-1 text-xs text-gray-500">
      <button type="button" class="text-primary-600 hover:underline" @click="clear">{{ t('common.reset') }}</button>
      <span v-if="data">{{ t('admin.running.updatedAt', { time: new Date(data.collected_at).toLocaleTimeString() }) }}<template v-if="interval === 0"> · {{ t('admin.running.paused') }}</template></span>
    </div>
    <p v-if="error" role="alert" class="text-sm text-amber-600">{{ t(data ? 'admin.running.refreshFailed' : 'admin.running.unavailable') }} {{ error }}</p>
    <div v-if="data && !data.available" class="py-8 text-center text-sm text-gray-500">{{ t(data.reason === 'preparing' ? 'admin.running.preparing' : 'admin.running.unavailable') }}</div>
    <div v-else-if="data && data.available && data.total === 0" class="py-8 text-center text-sm text-gray-500">{{ t('admin.running.empty') }}</div>
    <DataTable v-else :columns="columns" :data="sortedRunningRows" :loading="loading && !data" row-key="execution_id" admin-layout-key="admin-running-requests" top-horizontal-scroll>
      <template #mobile-sort>
            <AdminSortHeader :label="t('admin.sort.pickMetric')" sort-key="" :active-key="localSort.key.value" :order="localSort.order.value" :options="columns.filter(column => column.key !== 'actions')" page-only @sort="localSort.select" />
          </template>
      <template v-for="column in columns.filter(column => column.key !== 'actions')" :key="column.key" #[`header-${column.key}`]>
        <AdminSortHeader :label="column.label" :sort-key="column.key" :active-key="localSort.key.value" :order="localSort.order.value" page-only @sort="localSort.select" />
      </template>
      <template #cell-user_name="{ row }"><button class="text-primary-600 hover:underline" type="button" @click="quick('user_id', row.user_id)">{{ name(row.user_name, row.user_id) }}</button></template>
      <template #cell-api_key_name="{ row }"><button class="text-primary-600 hover:underline" type="button" @click="quick('api_key_id', row.api_key_id)">{{ name(row.api_key_name, row.api_key_id) }}</button></template>
      <template #cell-group_name="{ row }"><button v-if="row.group_id" class="min-w-0 max-w-full whitespace-normal [overflow-wrap:anywhere] text-primary-600 hover:underline" type="button" @click="quick('group_id', row.group_id)">{{ name(row.group_name, row.group_id) }}</button><span v-else>{{ t('admin.running.ungrouped') }}</span></template>
      <template #cell-account_name="{ row }"><button class="text-primary-600 hover:underline" type="button" @click="quick('account_id', row.account_id)">{{ name(row.account_name, row.account_id) }}</button><div class="text-xs text-gray-500">{{ row.platform }}</div></template>
      <template #cell-requested_model="{ row }"><button v-if="row.requested_model" type="button" class="break-all text-left text-primary-600 hover:underline" @click="quick('model', row.requested_model)">{{ row.requested_model }}</button><span v-else>{{ t(row.requested_model_too_long ? 'admin.running.modelTooLong' : 'admin.running.unknownModel') }}</span><div v-if="row.upstream_model !== row.requested_model || !row.upstream_model" class="break-all text-xs text-gray-500">{{ t('admin.running.upstream') }}: {{ row.upstream_model || t(row.upstream_model_too_long ? 'admin.running.modelTooLong' : 'admin.running.unknownModel') }}</div></template>
      <template #cell-kind="{ row }">{{ t('admin.running.kinds.'+row.kind) }}</template>
      <template #cell-started_at="{ row }"><span class="whitespace-nowrap font-mono tabular-nums">{{ elapsed(row.started_at, row.started_at_approximate) }}</span></template>
      <template #cell-actions="{ row }"><div class="flex flex-wrap gap-2 text-xs"><button class="text-primary-600 hover:underline" type="button" @click="openHistory(row, 'usage')">{{ t('usage.tabs.usage') }}</button><button class="text-primary-600 hover:underline" type="button" @click="openHistory(row, 'errors')">{{ t('usage.tabs.errors') }}</button></div></template>
    </DataTable>
    <Pagination v-if="(data?.total ?? 0)>0" :page="page" :total="data?.total ?? 0" :page-size="pageSize" :page-size-options="[20,50,100]" :persist-page-size="false" @update:page="changePage" @update:pageSize="changePageSize" />
    <p class="text-xs text-gray-500">{{ t('admin.running.finishedHint') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AdminSortHeader from '@/components/admin/AdminSortHeader.vue'
import { useAdminLocalSort } from '@/composables/useAdminLocalSort'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import { getRunningRequests, readRunningFilter, runningFilterQuery, formatRunningElapsed, RUNNING_FILTER_IDS, type RunningFilter, type RunningRequestResult, type RunningRequestRow } from '@/api/admin/runningRequests'
import { formatDateLocalInput } from '@/utils/format'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = withDefaults(defineProps<{ filters: RunningFilter; showOpenUsage?: boolean }>(), { showOpenUsage: false })
const emit = defineEmits<{ 'update:filters': [RunningFilter]; navigate: [] }>()
const { t } = useI18n()
const router = useRouter()
const draft = ref<Partial<Record<keyof RunningFilter, string | number>>>({ ...props.filters })
const active = ref<RunningFilter>({ ...props.filters })
const data = ref<RunningRequestResult | null>(null)
const error = ref('')
const loading = ref(false)
const page = ref(1), pageSize = ref(50), interval = ref(30)
const now = ref(NaN)
let anchorServer = NaN, anchorLocal = 0
let controller: AbortController | null = null
let tick: ReturnType<typeof setInterval> | undefined
let poll: ReturnType<typeof setTimeout> | undefined
let debounce: ReturnType<typeof setTimeout> | undefined
let seq = 0, mounted = false
const keyOf = (f: RunningFilter) => JSON.stringify(runningFilterQuery(f))
const columns = computed(() => [
  { key: 'user_name', label: t('admin.running.user') }, { key: 'api_key_name', label: t('admin.running.key') },
  { key: 'group_name', label: t('admin.running.group') }, { key: 'account_name', label: t('admin.running.account') },
  { key: 'requested_model', label: t('admin.running.model') }, { key: 'kind', label: t('admin.running.kind') },
  { key: 'started_at', label: t('admin.running.elapsed') }, { key: 'actions', label: t('admin.running.actions') }
])
const localSort = useAdminLocalSort()
const sortedRunningRows = computed(() => localSort.rows(data.value?.items ?? [], (row, key) => {
  switch (key) {
    case 'started_at': return row.started_at ? -Date.parse(row.started_at) : null // longest elapsed first
    case 'user_name': return row.user_name || `#${row.user_id}`
    case 'api_key_name': return row.api_key_name || `#${row.api_key_id}`
    case 'group_name': return row.group_name || (row.group_id ? `#${row.group_id}` : null)
    case 'account_name': return row.account_name || `#${row.account_id}`
    case 'requested_model': return row.requested_model || null
    case 'kind': return t('admin.running.kinds.' + row.kind)
    default: return null
  }
}))
function name(label: string, id: number) { return label ? `${label} · #${id}` : `#${id}` }
function elapsed(start?: string | null, approximate?: boolean) { return formatRunningElapsed(start, now.value, approximate) }
function clearPoll() { if (poll !== undefined) clearTimeout(poll); poll = undefined }
function schedule() {
  clearPoll()
  if (mounted && !document.hidden && interval.value > 0) poll = setTimeout(() => void refresh(), interval.value * 1000)
}
function invalidate() { seq++; controller?.abort(); controller = null; loading.value = false; clearPoll() }
async function refresh() {
  if (!mounted || document.hidden || loading.value) return
  clearPoll()
  const marker = ++seq
  const request = new AbortController()
  controller = request
  loading.value = true
  try {
    const result = await getRunningRequests(active.value, page.value, pageSize.value, request.signal)
    if (marker !== seq) return
    page.value = result.page
    data.value = result
    error.value = ''
    anchorServer = Date.parse(result.collected_at)
    anchorLocal = Date.now()
    now.value = anchorServer
  } catch (e) {
    if (marker !== seq) return
    error.value = extractApiErrorMessage(e)
    now.value = anchorServer
  } finally {
    if (marker === seq) {
      controller = null
      loading.value = false
      schedule()
    }
  }
}
function apply(next: RunningFilter, notify = true) {
  if (keyOf(active.value) === keyOf(next)) return
  invalidate()
  active.value = next; draft.value = { ...next }; page.value = 1; data.value = null; error.value = ''; now.value = NaN
  if (notify) emit('update:filters', next)
  void refresh()
}
function setFilter(key: keyof RunningFilter, value: string) {
  draft.value = { ...draft.value, [key]: value }
  if (debounce !== undefined) clearTimeout(debounce)
  debounce = setTimeout(() => apply(readRunningFilter(draft.value)), 350)
}
function quick(key: keyof RunningFilter, value: string | number) {
  if (debounce !== undefined) clearTimeout(debounce)
  apply(readRunningFilter({ ...active.value, [key]: value }))
}
function clear() { if (debounce !== undefined) clearTimeout(debounce); draft.value = {}; apply({}) }
function changePage(value: number) { invalidate(); page.value = value; data.value = null; void refresh() }
function changePageSize(value: number) { invalidate(); pageSize.value = value; page.value = 1; data.value = null; void refresh() }
function openUsage() { emit('navigate'); void router.push({ path: '/admin/usage', query: { tab: 'running', ...runningFilterQuery(active.value) } }) }
function openHistory(row: RunningRequestRow, tab: 'usage' | 'errors') {
  emit('navigate')
  const filter = readRunningFilter({ user_id: row.user_id, api_key_id: row.api_key_id, group_id: row.group_id, account_id: row.account_id, model: row.requested_model })
  void router.push({ path: '/admin/usage', query: { tab, ...runningFilterQuery(filter), start_date: formatDateLocalInput(new Date(row.started_at)), end_date: formatDateLocalInput(new Date()) } })
}
function visibility() {
  if (document.hidden) { invalidate(); return }
  if (interval.value > 0) void refresh()
}
watch(() => props.filters, f => {
  if (keyOf(active.value) !== keyOf(f)) {
    if (debounce !== undefined) clearTimeout(debounce)
    apply(readRunningFilter(f as Record<string, unknown>), false)
  }
}, { deep: true })
watch(interval, () => { if (interval.value === 0) { clearPoll(); now.value = anchorServer } else { void refresh() } })
onMounted(() => {
  mounted = true
  tick = setInterval(() => { if (!document.hidden && !error.value && interval.value > 0 && data.value) now.value = anchorServer + Math.max(0, Date.now() - anchorLocal) }, 1000)
  document.addEventListener('visibilitychange', visibility)
  void refresh()
})
onUnmounted(() => {
  mounted = false; invalidate()
  if (tick !== undefined) clearInterval(tick)
  if (debounce !== undefined) clearTimeout(debounce)
  document.removeEventListener('visibilitychange', visibility)
})
</script>
