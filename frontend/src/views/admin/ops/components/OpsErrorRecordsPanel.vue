<template>
  <section id="ops-error-records" ref="panel" class="card scroll-mt-24" data-testid="ops-error-records" :aria-label="t('admin.ops.records.title')">
    <div class="space-y-2 border-b border-gray-100 p-3 dark:border-dark-700 sm:p-4">
      <div class="flex flex-wrap items-center gap-2">
        <h2 class="font-semibold text-gray-900 dark:text-gray-100">{{ t('admin.ops.records.title') }}</h2>
        <div class="inline-flex flex-wrap gap-1 rounded-lg bg-gray-100 p-1 dark:bg-dark-800">
          <button v-for="scope in scopes" :key="scope.value" type="button" :data-testid="`error-scope-${scope.value}`" :aria-pressed="filters.scope === scope.value" class="rounded-md px-3 py-1.5 text-sm transition-colors" :class="filters.scope === scope.value ? 'bg-white font-medium text-primary-700 shadow-sm dark:bg-dark-600 dark:text-primary-300' : 'text-gray-500 dark:text-gray-400'" @click="selectScope(scope.value)">{{ scope.label }}</button>
        </div>
        <label class="flex min-h-[42px] items-center gap-2 whitespace-nowrap text-sm text-gray-600 dark:text-gray-300">
          <input type="checkbox" class="checkbox" :checked="filters.display === 'grouped'" data-testid="error-group-toggle" @change="toggleGrouping" />{{ t('admin.ops.records.merge') }}
        </label>
        <button type="button" class="btn btn-secondary whitespace-nowrap px-3" :aria-expanded="showMore" @click="showMore = !showMore">{{ t('admin.ops.records.more') }}<span v-if="chips.length" class="ml-1 text-primary-600">{{ chips.length }}</span></button>
        <button type="button" class="btn btn-secondary whitespace-nowrap px-3" :disabled="loading" @click="refresh">{{ t('common.refresh') }}</button>
        <button type="button" class="btn btn-secondary whitespace-nowrap px-3" @click="resetPanel">{{ t('admin.ops.records.reset') }}</button>
        <details class="relative ml-auto">
          <summary class="btn btn-secondary cursor-pointer whitespace-nowrap px-3">{{ t('admin.users.columnSettings') }}</summary>
          <div class="absolute right-0 top-full z-40 mt-1 max-h-80 w-48 overflow-auto rounded-lg border border-gray-200 bg-white p-2 shadow-lg dark:border-dark-600 dark:bg-dark-800">
            <label v-for="column in allColumns" :key="column.key" class="flex cursor-pointer items-center gap-2 px-2 py-1.5 text-sm text-gray-700 dark:text-gray-200"><input type="checkbox" :checked="visibleColumns.includes(column.key)" :disabled="['message', 'created_at', 'actions'].includes(column.key)" @change="toggleColumn(column.key)" />{{ column.label }}</label>
            <p class="px-2 py-1.5 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.ops.records.hiddenSortReset') }}</p>
          </div>
        </details>
      </div>
      <div class="flex flex-wrap items-end gap-2">
        <OpsErrorIdentityFilter class="min-w-0 flex-[1_1_10rem]" kind="user" :id="filters.user_id" :label="t('admin.ops.errorLog.user')" @update:id="changeUser" />
        <OpsErrorIdentityFilter class="min-w-0 flex-[1_1_10rem]" kind="key" v-model:id="filters.api_key_id" :user-id="filters.user_id" :label="t('admin.ops.errorLog.apiKey')" @update:id="changeFilters" />
        <OpsErrorIdentityFilter class="min-w-0 flex-[1_1_10rem]" kind="account" v-model:id="filters.account_id" :label="t('admin.ops.errorLog.account')" @update:id="changeFilters" />
        <div class="min-w-0 max-w-full flex-[0_1_200px]">
          <label class="input-label" for="ops-error-group">{{ t('admin.usage.group') }}</label>
          <AdminGroupPicker
            id="ops-error-group"
            :model-value="groupId"
            :groups="groups ?? []"
            :special-options="specialGroupOptions"
            :options="groupOptions ?? []"
            :aria-label="t('admin.usage.group')"
            aria-describedby="ops-error-group-sync"
            @update:model-value="emit('update:group', $event)"
          />
        </div>
        <div class="min-w-0 flex-[1_1_10rem]">
          <label class="input-label">{{ t('admin.ops.records.finance') }}</label>
          <Select v-model="filters.finance" :options="financeOptions" @change="changeFilters" />
        </div>
        <div class="min-w-0 flex-[1_1_10rem]"><label class="input-label">{{ t('admin.ops.records.recovery.filter') }}</label><Select v-model="filters.recovery_state" :options="recoveryOptions" :disabled="recoveryOutside && !filters.recovery_state" :aria-label="t('admin.ops.records.recovery.filter')" @change="changeFilters" /></div>
        <div class="min-w-0 flex-[1_1_13rem]">
          <label class="sr-only" for="ops-error-search">{{ t('admin.ops.records.search') }}</label>
          <input id="ops-error-search" v-model="searchDraft" class="input" :placeholder="t('admin.ops.records.search')" maxlength="512" />
        </div>
      </div>
      <div v-if="showMore" class="flex flex-wrap items-end gap-2 rounded-xl bg-gray-50 p-2 dark:bg-dark-900" data-testid="error-more-filters">
        <div class="min-w-0 flex-[1_1_13rem]"><label class="input-label" for="ops-task-id">{{ t('admin.ops.asyncTask.taskId') }}</label><input id="ops-task-id" :value="filters.task_id" class="input" maxlength="256" @change="setText('task_id', $event)" /></div>
        <div class="min-w-0 flex-[1_1_9rem]"><label class="input-label" for="ops-error-model">{{ t('usage.model') }}</label><input id="ops-error-model" :value="filters.model" class="input" @change="setText('model', $event)" /></div>
        <div class="min-w-0 flex-[1_1_9rem]"><label class="input-label">{{ t('admin.ops.errorLog.type') }}</label><Select v-model="filters.phase" :options="phaseOptions" @change="changeFilters" /></div>
        <div class="min-w-0 flex-[1_1_9rem]"><label class="input-label">{{ t('usage.errors.category') }}</label><Select v-model="filters.category" :options="categoryOptions" @change="changeFilters" /></div>
        <div class="min-w-0 flex-[1_1_9rem]"><label class="input-label">{{ t('admin.ops.errorLog.status') }}</label><Select :model-value="filters.status_codes_other === 'true' ? 'other' : filters.status_codes" :options="statusOptions" @update:model-value="setStatus" /></div>
        <div class="min-w-0 flex-[1_1_9rem]"><label class="input-label">{{ t('admin.ops.records.owner') }}</label><Select v-model="filters.error_owner" :options="ownerOptions" @change="changeFilters" /></div>
        <div class="min-w-0 flex-[1_1_9rem]"><label class="input-label">{{ t('admin.ops.records.view') }}</label><Select v-model="filters.view" :options="viewOptions" @change="changeFilters" /></div>
      </div>
      <div v-if="chips.length" class="flex flex-wrap gap-1.5 text-xs" data-testid="error-active-filters"><span class="py-1 text-gray-400">{{ t('admin.ops.records.activeFilters') }}</span><button v-for="chip in chips" :key="chip.key" type="button" class="rounded-full bg-primary-50 px-2 py-1 text-primary-700 dark:bg-primary-900/20 dark:text-primary-300" :title="t('admin.ops.records.clear')" @click="clearChip(chip.key)">{{ chip.label }} ×</button></div>
      <div class="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-xs text-gray-500 dark:text-gray-400" aria-live="polite">
        <span>{{ filters.display === 'grouped' ? t('admin.ops.records.groups', { groups: total, count: totalRecords }) : t('admin.ops.records.rawCount', { count: totalRecords }) }}</span>
        <span v-if="updatedAt">{{ t('admin.ops.records.updated') }} {{ formatDateTime(updatedAt) }}</span>
        <span v-if="windowRange">{{ t('admin.ops.records.knownWindow', { start: formatDateTime(windowRange.start_time), end: formatDateTime(windowRange.end_time) }) }}</span>
        <span>{{ t('admin.ops.records.recovery.window') }} · {{ t('admin.ops.records.recovery.observation') }}</span>
        <span v-if="recoveryNotice" role="status">{{ t('admin.ops.records.recovery.' + recoveryNotice) }}</span>
        <span id="ops-error-group-sync">{{ t('admin.ops.records.groupSync') }}</span>
        <span class="min-w-0">{{ t('admin.ops.records.countHint') }}</span>
      </div>
      <p v-if="groupOptionsFailed" role="alert" class="text-xs text-rose-700 dark:text-rose-300">
        {{ t('admin.ops.records.groupLoadFailed') }}
        <button type="button" class="underline" @click="emit('retry-groups')">{{ t('admin.ops.records.retry') }}</button>
      </p>
    </div>
    <div v-if="error" role="alert" class="m-4 rounded-lg bg-rose-50 p-3 text-sm text-rose-700 dark:bg-rose-900/20 dark:text-rose-300"><div v-if="updatedAt">{{ t('admin.ops.records.refreshFailed', { time: formatDateTime(updatedAt) }) }}</div>{{ error }} <button type="button" class="ml-2 underline" @click="refresh">{{ t('admin.ops.records.retry') }}</button></div>
    <div v-if="loading" role="status" class="px-4 pt-2 text-xs text-gray-500">{{ t('admin.ops.records.loading') }}</div>
    <OpsErrorLogTable admin-layout-key="ops-errors" v-if="!error || rows.length" :key="tableRevision" flat :rows="rows" :record-meta="meta" :record-scope="filters.scope" :sort-by="displayedSortBy" :sort-order="displayedSortOrder" :sort-failed="sortFailed" :loading="loading" :total="total" :page="page" :page-size="pageSize" :page-size-options="[10, 20, 50]" :visible-column-keys="visibleColumns" :column-order="preferredOrder" :column-width-storage-key="prefix ? prefix + 'column-widths' : undefined" :empty-message="t('admin.ops.records.empty')" user-clickable @openErrorDetail="openRecord" @userClick="openUser" @sort="sort" @update:page="page = $event" @update:pageSize="pageSize = $event" />
    <OpsErrorRecordMembersDialog admin-layout-key="ops-error-members" :members="members" :scope="filters.scope" :column-width-storage-key="prefix ? prefix + 'members-column-widths' : undefined" @openErrorDetail="id => openRecord(id, true)" @userClick="openUser" />
    <OpsErrorDetailModal prevent-scroll-on-focus v-model:show="showDetail" :error-id="detailId" :error-type="detailType" :record="detailRecord" back-to-list @back="backFromDetail" />
    <UserBalanceHistoryModal :show="!!balanceUser" :user="balanceUser" hide-actions @close="balanceUser = null" />
  </section>
</template>
<script setup lang="ts">
import { computed, ref, watch, onUnmounted, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAdminUserHistory } from '@/composables/useAdminUserHistory'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { adminAPI } from '@/api/admin'
import type { OpsErrorRecord } from '@/api/admin/ops'
import type { AdminUser } from '@/types'
import Select from '@/components/common/Select.vue'
import AdminGroupPicker from '@/components/admin/AdminGroupPicker.vue'
import OpsErrorRecordMembersDialog from './OpsErrorRecordMembersDialog.vue'
import { errorRecordColumnOrder, errorRecordDefaultVisible, errorRecordAlwaysVisible } from '../errorRecordPresentation'
import UserBalanceHistoryModal from '@/components/admin/user/UserBalanceHistoryModal.vue'
import OpsErrorLogTable from './OpsErrorLogTable.vue'
import OpsErrorDetailModal from './OpsErrorDetailModal.vue'
import OpsErrorIdentityFilter from './OpsErrorIdentityFilter.vue'
import { useOpsErrorRecords, errorRecordRows, errorRecordMeta, readRecordPreference, saveRecordPreference, type RecordFilters } from '../useOpsErrorRecords'
import { formatDateTime } from '../utils/opsFormatters'
import { COMMON_ERROR_STATUS_CODES } from '@/utils/errorBadges'
const props = withDefaults(defineProps<{
  timeRange: string
  customStartTime?: string | null
  customEndTime?: string | null
  platform?: string
  groupId?: number | null
  groupOptions?: Array<{ value: number | string | null; label: string; kind?: string; disabled?: boolean }>
  groups?: Array<{ id: number; name: string; platform: string; display_category?: string; sort_order?: number }>
  groupOptionsFailed?: boolean
  refreshToken?: number
}>(), { platform: '', groupId: null, refreshToken: 0 })
const emit = defineEmits<{
  'update:group': [value: string | number | boolean | null]
  'retry-groups': []
}>()
const { t } = useI18n(); const auth = useAuthStore(); const app = useAppStore()
const specialGroupOptions = computed(() => (props.groupOptions ?? [])
  .filter(option => option.value === null)
  .map(option => ({ value: null, label: option.label })))
const userHistory = useAdminUserHistory()
const prefix = computed(() => auth.user?.id ? `admin-ops-error-records:${auth.user.id}:` : undefined)
const { members, filters, page, pageSize, sortBy, displayedSortBy, displayedSortOrder, sortFailed, items, total, totalRecords, loading, error, updatedAt, windowRange, recoveryNotice, recoveryOutside, changeFilters, reset, refresh, sort, group, showGroup, memberItems, openGroup } = useOpsErrorRecords(props, () => prefix.value, t)
const rows = computed(() => errorRecordRows(items.value, filters.scope)); const meta = computed(() => errorRecordMeta(items.value))
const memberMeta = computed(() => errorRecordMeta(memberItems.value))
const panel = ref<HTMLElement | null>(null); const showMore = ref(false); const tableRevision = ref(0)
const scopes = computed(() => (['all', 'request', 'upstream'] as const).map(value => ({ value, label: t(`admin.ops.records.${value}`) })))
const recoveryOptions = computed(() => ['', 'high_risk', 'observing', 'recovered'].map(value => ({ value, label: t(value ? `admin.ops.records.recovery.option_${value}` : 'common.all'), disabled: !!value && recoveryOutside.value })))
const financeOptions = computed(() => ['hide', 'include', 'only'].map(value => ({ value, label: t(`admin.ops.records.${value}`) })))
const viewOptions = computed(() => [{ value: 'all', label: t('admin.ops.records.viewAll') }, { value: 'errors', label: t('admin.ops.records.viewErrors') }, { value: 'excluded', label: t('admin.ops.records.viewExcluded') }])
const ownerOptions = computed(() => [{ value: '', label: t('admin.ops.records.ownerAll') }, ...['provider', 'client', 'platform'].map(value => ({ value, label: t(`admin.ops.records.owner${value[0].toUpperCase() + value.slice(1)}`) }))])
const phaseOptions = computed(() => [{ value: '', label: t('common.all') }, { value: 'network', label: t('admin.ops.records.network') }, ...Object.entries({ request: 'typeRequest', auth: 'typeAuth', account_auth: 'typeAccountAuth', routing: 'typeRouting', upstream: 'typeUpstream', internal: 'typeInternal' }).map(([value, key]) => ({ value, label: t(`admin.ops.errorLog.${key}`) }))])
const categoryOptions = computed(() => [{ value: '', label: t('common.all') }, ...['auth', 'rate_limit', 'quota', 'invalid_request', 'service_unavailable', 'upstream', 'internal', 'cyber'].map(value => ({ value, label: t(`usage.errors.categories.${value}`) }))])
const statusOptions = computed(() => [{ value: '', label: t('common.all') }, { value: '0', label: filters.scope === 'upstream' ? t('admin.ops.records.noUpstreamStatus') : '0' }, ...COMMON_ERROR_STATUS_CODES.map(code => ({ value: String(code), label: String(code) })), { value: 'other', label: t('admin.ops.records.otherStatus') }])
const preferredOrder = errorRecordColumnOrder
const allColumns = computed(() => preferredOrder.map(key => ({ key, label: key === 'category' ? t('usage.errors.category') : key === 'user_agent' ? t('usage.userAgent') : t(`admin.ops.errorLog.${({ api_key: 'apiKey', created_at: 'time', actions: 'action', client_ip: 'ip' } as Record<string, string>)[key] || key}`) })))
const hidden = ref<string[]>(readRecordPreference(prefix.value, 'hidden-columns', preferredOrder.filter(key => !errorRecordDefaultVisible.includes(key)), (v): v is string[] => Array.isArray(v) && v.every(x => typeof x === 'string')))
const visibleColumns = computed(() => preferredOrder.filter(key => errorRecordAlwaysVisible.includes(key) || !hidden.value.includes(key)))
function toggleColumn(key: string) {
  const willHide = !hidden.value.includes(key)
  hidden.value = willHide ? [...hidden.value, key] : hidden.value.filter(x => x !== key)
  if (willHide && sortBy.value === (key === 'status' ? 'status_code' : key)) sort('created_at', 'desc')
  saveRecordPreference(prefix.value, 'hidden-columns', hidden.value)
}
function selectScope(scope: RecordFilters['scope']) { filters.scope = scope; changeFilters() }
function toggleGrouping(event: Event) { filters.display = (event.target as HTMLInputElement).checked ? 'grouped' : 'raw'; changeFilters() }
function setText(key: 'model' | 'task_id', event: Event) { filters[key] = (event.target as HTMLInputElement).value.trim(); changeFilters() }
function setStatus(value: unknown) { filters.status_codes = value === 'other' ? '' : String(value ?? ''); filters.status_codes_other = value === 'other' ? 'true' : ''; changeFilters() }
function changeUser(id: number | undefined) { filters.user_id = id; filters.api_key_id = undefined; changeFilters() }
function resetPanel() { searchDraft.value = ''; reset(); tableRevision.value++ }
const searchDraft = ref(filters.q); let searchTimer: ReturnType<typeof setTimeout> | undefined
watch(searchDraft, value => { clearTimeout(searchTimer); if (value === filters.q) return; searchTimer = setTimeout(() => { filters.q = value.trim(); changeFilters() }, 300) })
watch(() => filters.q, value => { if (value !== searchDraft.value.trim()) { clearTimeout(searchTimer); searchDraft.value = value } })
onUnmounted(() => clearTimeout(searchTimer))
const chips = computed(() => {
  const labels: Partial<Record<keyof RecordFilters, string>> = { task_id: t('admin.ops.asyncTask.taskId'), recovery_state: t('admin.ops.records.recovery.filter'), user_id: t('admin.ops.errorLog.user'), api_key_id: t('admin.ops.errorLog.apiKey'), account_id: t('admin.ops.errorLog.account'), model: t('usage.model'), phase: t('admin.ops.errorLog.type'), category: t('usage.errors.category'), status_codes: t('admin.ops.errorLog.status'), status_codes_other: t('admin.ops.errorLog.status'), error_owner: t('admin.ops.records.owner'), error_source: t('admin.ops.records.source'), resolved: t('admin.ops.records.resolved'), view: t('admin.ops.records.view') }
  return (Object.keys(labels) as Array<keyof RecordFilters>).filter(key => filters[key] !== '' && filters[key] != null && !(key === 'view' && filters.view === 'all')).map(key => {
    const value = filters[key]
    const choices = key === 'recovery_state' ? recoveryOptions.value : key === 'view' ? viewOptions.value : key === 'phase' ? phaseOptions.value : key === 'category' ? categoryOptions.value : key === 'error_owner' ? ownerOptions.value : []
    return { key, label: `${labels[key]}: ${key === 'status_codes_other' ? t('admin.ops.records.otherStatus') : key === 'resolved' ? t(filters.resolved === 'true' ? 'admin.ops.records.yesResolved' : 'admin.ops.records.noResolved') : choices.find(x => x.value === value)?.label || value}` }
  })
})
function clearChip(key: keyof RecordFilters) { if (['user_id', 'api_key_id', 'account_id'].includes(key)) Object.assign(filters, { [key]: undefined }); else Object.assign(filters, { [key]: key === 'view' ? 'all' : '' }); changeFilters() }
const detailRecord = ref<OpsErrorRecord>(); const showDetail = ref(false); const detailId = ref<number | null>(null); const detailType = ref<'request' | 'upstream'>('request'); let detailFromGroup = false
function openRecord(id: number, fromGroup = false) {
  const record = (fromGroup ? memberMeta.value : meta.value)[id]
  if (!record) return
  if (!fromGroup && record.representative && record.count > 1) { openGroup(record); return }
  detailFromGroup = fromGroup; if (fromGroup) showGroup.value = false
  detailRecord.value = record; detailId.value = id; detailType.value = record.is_request_error ? 'request' : 'upstream'; showDetail.value = true
}
function backFromDetail() { showDetail.value = false; if (detailFromGroup && group.value) showGroup.value = true }
const balanceUser = ref<AdminUser | null>(null)
async function openUser(id: number) { const actor = userHistory.adminId.value; try { const user = await adminAPI.users.getById(id, true); userHistory.record(user.id, user.email, actor); balanceUser.value = user } catch { app.showError(t('admin.usage.failedToLoadUser')) } }
async function focus() { await nextTick(); panel.value?.scrollIntoView?.({ block: 'start', behavior: 'smooth' }) }
defineExpose({ focus, refresh })
</script>
