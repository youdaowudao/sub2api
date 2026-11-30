<template>
  <AppLayout>
    <TablePageLayout>
      <template #filters>
        <form class="card space-y-4 p-4 sm:p-6" @submit.prevent="search">
          <div class="flex flex-wrap items-end gap-4">
            <label class="w-full sm:w-48">
              <span class="input-label">{{ t('admin.videoTasks.columns.status') }}</span>
              <Select v-model="status" :options="statuses" />
            </label>
            <label class="w-full sm:w-40">
              <span class="input-label">{{ t('admin.videoTasks.userId') }}</span>
              <input
                v-model.trim="userId" class="input" type="text" inputmode="numeric"
                :aria-invalid="filterError === 'invalidUserId' || undefined"
                :aria-describedby="filterError === 'invalidUserId' ? 'video-filter-error' : undefined"
              />
            </label>
            <label class="w-full sm:w-72">
              <span class="input-label">{{ t('admin.videoTasks.columns.task_id') }}</span>
              <input
                v-model.trim="taskId" class="input font-mono" type="text"
                :aria-invalid="filterError === 'invalidTaskId' || undefined"
                :aria-describedby="filterError === 'invalidTaskId' ? 'video-filter-error' : undefined"
              />
            </label>
            <label class="flex items-center gap-2 self-center text-sm">
              <input v-model="riskOnly" type="checkbox" class="rounded border-gray-300 text-primary-600 dark:border-dark-600" />
              {{ t(authStore.isSimpleMode ? 'admin.videoTasks.riskFilter' : 'admin.videoTasks.checkedRiskFilter') }}
            </label>
            <button class="btn btn-primary" type="submit">{{ t('common.search') }}</button>
            <button class="btn btn-secondary" type="button" @click="loadPage()">{{ t('common.refresh') }}</button>
            <div ref="columnDropdownRef" class="relative">
              <button type="button" class="btn btn-secondary" :aria-expanded="showColumnDropdown"
                :title="t('admin.videoTasks.columnSettings')" @click="showColumnDropdown = !showColumnDropdown">
                <Icon name="grid" size="md" class="mr-2" />
                {{ t('admin.videoTasks.columnSettings') }}
              </button>
              <div v-if="showColumnDropdown" class="absolute right-0 top-full z-50 mt-1 max-h-80 w-48 overflow-y-auto rounded-lg border border-gray-200 bg-white py-1 shadow-lg dark:border-dark-600 dark:bg-dark-800">
                <button v-for="col in toggleableColumns" :key="col.key" type="button"
                  :aria-pressed="!hiddenColumns.has(col.key)" @click="toggleColumn(col.key)"
                  class="flex w-full items-center justify-between px-4 py-2 text-left text-sm text-gray-700 hover:bg-gray-100 dark:text-gray-300 dark:hover:bg-dark-700">
                  <span>{{ col.label }}</span>
                  <Icon v-if="!hiddenColumns.has(col.key)" name="check" size="sm" class="text-primary-500" :stroke-width="2" />
                </button>
              </div>
            </div>
          </div>
          <p v-if="filterError" id="video-filter-error" class="text-sm text-red-600 dark:text-red-400" role="alert">
            {{ t(`admin.videoTasks.${filterError}`) }}
          </p>
          <p class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.riskExplanation') }}</p>
          <p v-if="checkNotice" class="break-words text-sm text-gray-700 dark:text-gray-300" role="status">{{ checkNotice }}</p>
        </form>
      </template>

      <template #table>
        <div v-if="failed" class="card py-8 text-center" role="alert">
          <p class="mb-3">{{ t('admin.videoTasks.loadFailed') }}</p>
          <button class="btn btn-secondary" type="button" data-test="retry-video-tasks" @click="loadPage()">
            {{ t('common.tryAgain') }}
          </button>
        </div>
        <DataTable admin-layout-key="video-tasks" v-else :columns="columns" :data="sortedTasks" :loading="loading" row-key="task_id" data-testid="video-task-data">
          <template #mobile-sort>
            <AdminSortHeader :label="t('admin.sort.pickMetric')" sort-key="" :active-key="localSort.key.value" :order="localSort.order.value" :options="columns" page-only @sort="localSort.select" />
          </template>
          <template v-for="column in columns" :key="column.key" #[`header-${column.key}`]>
            <AdminSortHeader :label="column.label" :sort-key="column.key" :active-key="localSort.key.value" :order="localSort.order.value" page-only @sort="localSort.select" />
          </template>
          <template #cell-task_id="{ value }">
            <span class="font-mono text-xs break-all md:break-normal">{{ value }}</span>
          </template>
          <template #cell-user_id="{ row }">
            <span class="break-all md:break-normal">{{ row.user_email || (!row.user_name ? '—' : '') }}</span>
            <span v-if="row.user_name" class="block text-xs text-gray-500 dark:text-gray-400">{{ row.user_name }}</span>
          </template>
          <template #cell-group_id="{ row }"><span class="break-all md:break-normal">{{ row.group_name || '—' }}</span></template>
          <template #cell-account_id="{ row }">
            <span class="break-all md:break-normal">{{ row.account_name || t('admin.videoTasks.deletedAccount') }}</span>
            <span v-if="row.account_name && row.account_deleted" class="ml-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.deleted') }}</span>
          </template>
          <template #cell-model="{ value }"><span class="break-all md:break-normal">{{ value }}</span></template>
          <template #cell-upstream_model="{ value }"><span class="break-all md:break-normal">{{ value }}</span></template>
          <template #cell-seconds="{ value }">{{ t('admin.videoTasks.duration', { seconds: value }) }}</template>
          <template #cell-hold_amount="{ value }">${{ formatCostFixed(value) }}</template>
          <template #cell-upstream_cost="{ value }"><span data-testid="video-task-cost" class="break-all md:break-normal">{{ value == null ? '—' : '$'+formatCostFixed(value,8) }}</span></template>
          <template #cell-profit="{ value }"><span data-testid="video-task-profit" class="break-all md:break-normal" :class="value != null && value < 0 ? 'text-red-600' : ''">{{ value == null ? '—' : '$'+formatCostFixed(value,8) }}</span></template>
          <template #cell-status="{ value }">{{ t(`admin.videoTasks.statuses.${value}`) }}</template>
          <template #cell-billing_state="{ value }">{{ t(`admin.videoTasks.billing.${value}`) }}</template>
          <template #cell-failure_reason="{ row }">
            <span>{{ row.failure_reason ? t(`admin.videoTasks.reasons.${row.failure_reason}`) : '—' }}</span>
            <span v-if="row.risk && (authStore.isSimpleMode || !row.upstream_charge_check)" class="badge badge-warning mt-1 block w-fit">
              {{ t('admin.videoTasks.providerCostBadge') }}
            </span>
            <div v-if="!authStore.isSimpleMode && (row.risk || row.upstream_charge_check)" class="mt-1 min-w-0 space-y-1 text-xs">
              <template v-if="row.upstream_charge_check">
                <p data-testid="upstream-charge-quota" class="break-all font-medium">
                  {{ row.upstream_charge_check.quota === '0'
                    ? t('admin.videoTasks.chargeZero')
                    : t('admin.videoTasks.chargeQuota', { quota: row.upstream_charge_check.quota }) }}
                </p>
                <template v-if="row.upstream_charge_check.quota !== '0'">
                  <p data-testid="upstream-charge-amount" class="break-all">
                    {{ row.upstream_charge_check.quota_per_unit
                      ? t('admin.videoTasks.chargeAmount', { amount: row.upstream_charge_check.below_display_precision ? '<0.00000001' : row.upstream_charge_check.amount })
                      : t('admin.videoTasks.chargeConversionUnknown') }}
                  </p>
                  <p v-if="row.upstream_charge_check.quota_per_unit" class="break-all text-gray-500 dark:text-gray-400">
                    {{ t('admin.videoTasks.chargeRatio', { ratio: row.upstream_charge_check.quota_per_unit, time: row.upstream_charge_check.ratio_checked_at ? formatDateTime(row.upstream_charge_check.ratio_checked_at) : '—' }) }}
                    <span v-if="row.upstream_charge_check.display_type">{{ t('admin.videoTasks.chargeDisplayType', { type: row.upstream_charge_check.display_type }) }}</span>
                  </p>
                  <p class="break-words text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.chargeGrossNote') }}</p>
                </template>
                <p class="break-words text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.chargeCheckedAt', { time: formatDateTime(row.upstream_charge_check.checked_at) }) }}</p>
              </template>
              <button type="button" class="btn btn-secondary max-w-full whitespace-normal break-words px-2 py-1 text-xs"
                data-testid="check-upstream-charge" :disabled="checking.has(row.task_id)" @click="checkCharge(row)">
                {{ t(checking.has(row.task_id) ? 'admin.videoTasks.chargeChecking' : 'admin.videoTasks.chargeCheck') }}
              </button>
              <p v-if="checkMessages.get(row.task_id)" data-testid="upstream-charge-message" role="status"
                class="break-words text-gray-600 dark:text-gray-300">{{ checkMessages.get(row.task_id) }}</p>
            </div>
          </template>
          <template #cell-storage_state="{ row }">
            <div class="max-w-[15rem] min-w-0 space-y-1 whitespace-normal break-words text-xs" data-testid="video-task-storage">
              <p class="font-medium" data-testid="video-storage-state">{{ t('admin.videoTasks.storage.states.' + storageDisplayState(row)) }}</p>
              <template v-if="row.storage_state">
                <p v-if="row.retention_expires_at != null">{{ t('admin.videoTasks.storage.expiresAt', { time: formatDateTime(new Date(row.retention_expires_at * 1000)) }) }}</p>
                <p v-if="row.storage_size != null">{{ t('admin.videoTasks.storage.size', { size: formatBytes(row.storage_size) }) }}</p>
                <p>{{ t('admin.videoTasks.storage.attempts', { count: row.storage_attempts }) }}</p>
                <p v-if="row.storage_error" class="text-amber-700 dark:text-amber-400" data-testid="video-storage-reason">{{ storageReason(row) }}</p>
                <p v-if="row.storage_versioned" class="text-amber-700 dark:text-amber-400" data-testid="video-storage-versioned">{{ t('admin.videoTasks.storage.versioned') }}</p>
              </template>
            </div>
          </template>
          <template #cell-upstream_task_id="{ row, value }">
            <div class="max-w-[15rem] min-w-0 whitespace-normal text-xs">
              <span class="font-mono break-all" data-testid="video-original-query-id">{{ value || '—' }}</span>
              <div v-if="row.upstream_status_ids?.id || row.upstream_status_ids?.task_id" class="mt-1 space-y-2" data-testid="video-status-ids">
                <template v-for="source in statusIDSources" :key="source">
                  <div v-if="row.upstream_status_ids?.[source]" :data-testid="`video-status-id-${source}`" class="space-y-1">
                    <p class="font-medium">{{ t('admin.videoTasks.statusIDs.' + source) }}</p>
                    <p class="break-all">{{ t('admin.videoTasks.statusIDs.first') }}: <span class="font-mono" data-testid="video-status-id-first">{{ row.upstream_status_ids[source].first }}</span></p>
                    <p v-if="row.upstream_status_ids[source].latest !== row.upstream_status_ids[source].first" class="break-all">{{ t('admin.videoTasks.statusIDs.latest') }}: <span class="font-mono" data-testid="video-status-id-latest">{{ row.upstream_status_ids[source].latest }}</span></p>
                  </div>
                </template>
                <p class="break-words text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.statusIDs.help') }}</p>
              </div>
            </div>
          </template>
          <template #cell-created_at="{ value }">{{ formatDateTime(value) }}</template>
          <template #cell-settled_at="{ value }">{{ value ? formatDateTime(value) : '—' }}</template>
          <template #empty>
            <p class="py-8 text-center text-sm text-gray-500 dark:text-gray-400">{{ t('admin.videoTasks.empty') }}</p>
          </template>
        </DataTable>
      </template>

      <template #pagination>
        <Pagination
          v-if="!failed && total > 0"
          :total="total"
          :page="page"
          :page-size="pageSize"
          @update:page="changePage"
          @update:page-size="changePageSize"
        />
      </template>
    </TablePageLayout>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { adminAPI } from '@/api/admin'
import { videoStorageErrors, type VideoTask, type VideoTasksQuery, type VideoTaskStatus, type UpstreamChargeCheck } from '@/api/admin/videoTasks'
import Icon from '@/components/icons/Icon.vue'
import AdminSortHeader from '@/components/admin/AdminSortHeader.vue'
import { useAdminLocalSort } from '@/composables/useAdminLocalSort'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import Select from '@/components/common/Select.vue'
import type { Column } from '@/components/common/types'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import { formatBytes, formatCostFixed, formatDateTime } from '@/utils/format'

const { t } = useI18n()
const statusIDSources = ['id', 'task_id'] as const
const authStore=useAuthStore()
const tasks = ref<VideoTask[]>([])
const loading = ref(false)
const failed = ref(false)
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const status = ref<VideoTaskStatus | ''>('')
const userId = ref('')
const taskId = ref('')
const riskOnly = ref(false)
const checking = ref(new Set<string>())
const checkMessages = ref(new Map<string, string>())
const checkNotice = ref('')
const filterError = ref<'invalidUserId' | 'invalidTaskId' | ''>('')

let latestRequest = 0
let viewGeneration = 0
let checkRevision = 0
// Only keep results that raced with a list fetch. A user navigation discards
// the previous view, but a zero-charge-triggered refresh does not.
type ChargeChange = { revision: number; risk: boolean; evidence?: UpstreamChargeCheck }
const recentChargeChanges = new Map<string, ChargeChange>()
let applied: Omit<VideoTasksQuery, 'page' | 'page_size'> = {}

const statuses = computed(() => [
  { label: t('common.all'), value: '' },
  ...(['processing', 'confirmation', 'completed', 'failed'] as const).map(value => ({
    label: t(`admin.videoTasks.statuses.${value}`), value
  }))
])

const allColumns = computed<Column[]>(() => [
  'task_id', 'user_id', 'group_id', 'account_id', 'model', 'upstream_model', 'seconds',
  'resolution', 'hold_amount', ...(!authStore.isSimpleMode?['upstream_cost','profit']:[]), 'status', 'billing_state', 'failure_reason', 'upstream_task_id',
  'created_at', 'settled_at', 'storage_state'
].map(key => ({ key, label: t(`admin.videoTasks.columns.${key}`) })))

const localSort = useAdminLocalSort()
const sortedTasks = computed(() => localSort.rows(tasks.value, (row, key) => {
  if (key === 'user_id') return row.user_email || row.user_name || null
  if (key === 'group_id') return row.group_name || null
  if (key === 'account_id') return row.account_name || null
  if (key === 'storage_state') return storageDisplayState(row)
  if (key === 'created_at' || key === 'settled_at') return row[key] ? Date.parse(row[key]!) : null
  const value = row[key as keyof typeof row]
  return typeof value === 'number' || typeof value === 'string' || typeof value === 'boolean' ? value : null
}))
const HIDDEN_COLUMNS_KEY = 'video-tasks-hidden-columns'
const COLUMN_SETTINGS_VERSION_KEY = 'video-tasks-column-settings-version'
const COLUMN_SETTINGS_VERSION = 1
const hiddenColumns = ref(new Set<string>(['group_id']))
const showColumnDropdown = ref(false)
const columnDropdownRef = ref<HTMLElement | null>(null)
const toggleableColumns = computed(() => allColumns.value.filter(col => col.key !== 'task_id'))
const columns = computed(() => allColumns.value.filter(col => !hiddenColumns.value.has(col.key)))
watch(columns, visible => { if (localSort.key.value && !visible.some(column => column.key === localSort.key.value)) localSort.clear() })

function loadSavedColumns() {
  try {
    const saved = localStorage.getItem(HIDDEN_COLUMNS_KEY)
    if (saved === null) {
      saveColumns()
      return
    }
    const parsed: unknown = JSON.parse(saved)
    if (Array.isArray(parsed)) {
      const validKeys = new Set(toggleableColumns.value.map(col => col.key))
      hiddenColumns.value = new Set(parsed.filter((key): key is string => typeof key === 'string' && validKeys.has(key)))
      if (localStorage.getItem(COLUMN_SETTINGS_VERSION_KEY) === null) saveColumns()
    }
  } catch {
    // Keep the default column visibility when storage is unavailable.
  }
}

function saveColumns() {
  try {
    localStorage.setItem(HIDDEN_COLUMNS_KEY, JSON.stringify([...hiddenColumns.value]))
    localStorage.setItem(COLUMN_SETTINGS_VERSION_KEY, String(COLUMN_SETTINGS_VERSION))
  } catch {
    // The current page remains usable even when storage is unavailable.
  }
}

function toggleColumn(key: string) {
  if (!toggleableColumns.value.some(col => col.key === key)) return
  if (hiddenColumns.value.has(key)) hiddenColumns.value.delete(key)
  else hiddenColumns.value.add(key)
  saveColumns()
}

function handleClickOutside(event: MouseEvent) {
  if (columnDropdownRef.value && !columnDropdownRef.value.contains(event.target as Node)) {
    showColumnDropdown.value = false
  }
}

function storageDisplayState(row: VideoTask) {
  switch (row.storage_state) {
    case 'deleted': return 'deleted'
    case 'failed':
      return row.storage_due_at != null ? 'cleanupPending' : 'failed'
    case 'stored':
      if (!row.storage_expired) return 'stored'
      return row.storage_error || row.storage_due_at == null ? 'expiredCleanupFailed' : 'expiredCleanupPending'
    case 'pending':
      if (row.storage_expired) return 'expiredPending'
      return row.storage_attempts > 0 || row.storage_error ? 'retry' : 'pending'
    default: return 'legacy'
  }
}
function storageReason(row: VideoTask) {
  // Only render the known reason vocabulary, never raw provider/storage errors.
  return t(row.storage_error && videoStorageErrors.includes(row.storage_error)
    ? 'admin.videoTasks.storage.reasons.' + row.storage_error : 'admin.videoTasks.storage.unknownReason')
}

function applyChargeChange(row: VideoTask, change: ChargeChange) {
  row.risk = change.risk
  if (change.evidence) row.upstream_charge_check = change.evidence
  else delete row.upstream_charge_check
}

async function loadPage(fromCheck = false) {
  if (!fromCheck) {
    ++viewGeneration
    recentChargeChanges.clear()
    checkMessages.value.clear()
    checkNotice.value = ''
  }
  const request = ++latestRequest
  const revisionAtStart = checkRevision
  loading.value = true
  failed.value = false
  try {
    const result = await adminAPI.videoTasks.list({ page: page.value, page_size: pageSize.value, ...applied })
    if (request === latestRequest) {
      // A different row may finish its POST while the zero-triggered GET
      // is in flight. Preserve the newer result instead of replacing it with
      // the GET's older snapshot. A newer zero result already starts a newer GET.
      for (const row of result.items) {
        const change = recentChargeChanges.get(row.task_id)
        if (change && change.revision > revisionAtStart) applyChargeChange(row, change)
      }
      recentChargeChanges.clear()
      tasks.value = result.items
      total.value = result.total
    }
  } catch {
    if (request === latestRequest) {
      failed.value = true
      tasks.value = []
      total.value = 0
    }
  } finally {
    if (request === latestRequest) loading.value = false
  }
}

async function checkCharge(row: VideoTask) {
  if (authStore.isSimpleMode || (!row.risk && !row.upstream_charge_check) || checking.value.has(row.task_id)) return
  const taskId = row.task_id
  const generation = viewGeneration
  checking.value.add(taskId)
  checkMessages.value.delete(taskId)
  checkNotice.value = ''
  try {
    const result = await adminAPI.videoTasks.checkUpstreamCharge(taskId)
    if (generation !== viewGeneration) return
    const current = tasks.value.find(task => task.task_id === taskId)
    if (result.outcome === 'confirmed' && result.upstream_charge_check) {
      const wasRisk = current?.risk === true
      const change = { revision: ++checkRevision, risk: result.risk, evidence: result.upstream_charge_check }
      if (current) applyChargeChange(current, change)
      if (loading.value) recentChargeChanges.set(taskId, change)
      if (applied.risk_only && !result.risk) {
        checkNotice.value = t('admin.videoTasks.chargeZeroRemoved', { task: taskId })
        if (wasRisk) total.value = Math.max(0, total.value - 1)
        page.value = Math.min(page.value, Math.max(1, Math.ceil(total.value / pageSize.value)))
        await loadPage(true)
      }
    } else if (result.outcome === 'invalidated') {
      const change = { revision: ++checkRevision, risk: true }
      if (current) applyChargeChange(current, change)
      if (loading.value) recentChargeChanges.set(taskId, change)
      checkMessages.value.set(taskId, t('admin.videoTasks.chargeInvalidated'))
    } else {
      const message = t(`admin.videoTasks.chargeReasons.${result.reason ?? 'read_failed'}`)
      checkMessages.value.set(taskId, (current ?? row).upstream_charge_check
        ? t('admin.videoTasks.chargePreviousKept', { reason: message }) : message)
    }
  } catch (error: unknown) {
    if (generation !== viewGeneration) return
    const code = typeof error === 'object' && error !== null && 'status' in error ? error.status : undefined
    const message = t(code === 409 || code === 404
      ? 'admin.videoTasks.chargeChanged'
      : code === 403 || code === 423 || code === 401
        ? 'admin.videoTasks.chargeNotAllowed'
        : code === 429 ? 'admin.videoTasks.chargeRateLimited' : 'admin.videoTasks.chargeSaveFailed')
    const current = tasks.value.find(task => task.task_id === taskId)
    checkMessages.value.set(taskId, (current ?? row).upstream_charge_check
      ? t('admin.videoTasks.chargePreviousKept', { reason: message }) : message)
  } finally {
    checking.value.delete(taskId)
  }
}

function isValidUserId(value: string) {
  if (!/^\+?[0-9]+$/.test(value)) return false
  const id = BigInt(value)
  return id > 0n && id <= 9223372036854775807n
}

function search() {
  checkNotice.value = ''
  if (userId.value && !isValidUserId(userId.value)) {
    filterError.value = 'invalidUserId'
    return
  }
  if (taskId.value && !/^video_[0-9a-f]{32}$/.test(taskId.value)) {
    filterError.value = 'invalidTaskId'
    return
  }
  filterError.value = ''
  applied = {
    status: status.value || undefined,
    user_id: userId.value || undefined,
    task_id: taskId.value || undefined,
    risk_only: riskOnly.value ? true : undefined
  }
  page.value = 1
  void loadPage()
}

function changePage(value: number) {
  checkNotice.value = ''
  page.value = value
  void loadPage()
}

function changePageSize(value: number) {
  checkNotice.value = ''
  pageSize.value = value
  page.value = 1
  void loadPage()
}

watch([status, riskOnly], search)
onMounted(() => {
  loadSavedColumns()
  document.addEventListener('click', handleClickOutside)
  void loadPage()
})
onUnmounted(() => {
  ++latestRequest
  ++viewGeneration
  document.removeEventListener('click', handleClickOutside)
})
</script>
