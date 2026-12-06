<template>
  <AppLayout>
    <div class="min-w-0" data-testid="my-videos-page">
      <div v-if="!authStore.isSimpleMode" class="mb-4 flex gap-2 border-b border-gray-200 dark:border-dark-700" role="tablist">
        <button type="button" role="tab" :aria-selected="activeTab==='tasks'" :class="activeTab==='tasks'?'border-primary-500 text-primary-600':'border-transparent text-gray-500'" class="border-b-2 px-4 py-3 text-sm font-medium" @click="switchTab('tasks')">{{ t('videoSpecs.userTasks') }}</button>
        <button type="button" role="tab" data-testid="video-models-tab" :aria-selected="activeTab==='models'" :class="activeTab==='models'?'border-primary-500 text-primary-600':'border-transparent text-gray-500'" class="border-b-2 px-4 py-3 text-sm font-medium" @click="switchTab('models')">{{ t('videoSpecs.title') }}</button>
      </div>
      <VideoModelSpecsTable v-if="activeTab==='models' && !authStore.isSimpleMode" ref="specTable" />
      <TablePageLayout v-else>
        <template #filters>
          <div class="card min-w-0 space-y-3 p-3 sm:p-4">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <div class="flex flex-wrap gap-2">
                <button type="button" data-testid="videos-active" class="btn" :class="view === 'active' ? 'btn-primary' : 'btn-secondary'" @click="setView('active')">{{ t('myVideos.active') }}</button>
                <button type="button" data-testid="videos-all" class="btn" :class="view === 'all' ? 'btn-primary' : 'btn-secondary'" @click="setView('all')">{{ t('myVideos.all') }}</button>
              </div>
              <button type="button" class="btn btn-secondary" data-testid="videos-refresh" :disabled="loading" @click="loadPage(false)">{{ t('common.refresh') }}</button>
            </div>
            <p v-if="view === 'active'" class="text-xs text-gray-500 break-words" data-testid="videos-active-hint">{{ t('myVideos.activeHint') }}</p>
            <form class="flex min-w-0 flex-wrap items-end gap-2" @submit.prevent="applyFilters">
              <label class="min-w-0 flex-1 basis-40">
                <span class="input-label">{{ t('myVideos.keyId') }}</span>
                <input v-model="keyInput" data-testid="videos-key-id" inputmode="numeric" class="input w-full min-w-0" :placeholder="t('myVideos.allKeys')">
              </label>
              <label class="min-w-0 flex-1 basis-48">
                <span class="input-label">{{ t('myVideos.taskId') }}</span>
                <input v-model="taskInput" data-testid="videos-task-id" class="input w-full min-w-0" :placeholder="t('myVideos.taskPlaceholder')">
              </label>
              <button type="submit" class="btn btn-primary" data-testid="videos-filter">{{ t('common.search') }}</button>
              <button type="button" class="btn btn-secondary" @click="resetFilters">{{ t('common.reset') }}</button>
              <button type="button" class="btn btn-secondary" data-testid="videos-choose-key" :aria-expanded="showKeys" @click="toggleKeys">{{ t('myVideos.chooseKey') }}</button>
            </form>
            <div v-if="showKeys" class="min-w-0 space-y-2 rounded-lg border border-gray-200 p-3 dark:border-dark-700" data-testid="videos-key-picker">
              <form class="flex flex-wrap gap-2" @submit.prevent="loadKeys(1)">
                <input v-model="keySearch" class="input min-w-0 flex-1 basis-32" :placeholder="t('myVideos.keySearch')">
                <button class="btn btn-secondary" type="submit" :disabled="keyLoading">{{ t('common.search') }}</button>
              </form>
              <p v-if="keyError" class="text-sm text-red-600">{{ t('myVideos.keyError') }}</p>
              <p v-else-if="keyLoading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
              <p v-else-if="keyOptions.length === 0" class="text-sm text-gray-500">{{ t('myVideos.noKeys') }}</p>
              <button v-for="key in keyOptions" :key="key.id" type="button" class="block max-w-full break-all text-left text-sm text-primary-600" :data-testid="'videos-key-option-'+key.id" @click="chooseKey(key.id)">
                {{ key.name }} (#{{ key.id }})
              </button>
              <div class="flex flex-wrap gap-2">
                <button type="button" class="btn btn-secondary" :disabled="keyPage <= 1 || keyLoading" @click="loadKeys(keyPage-1)">{{ t('myVideos.previous') }}</button>
                <button type="button" class="btn btn-secondary" :disabled="keyPage >= keyPages || keyLoading" @click="loadKeys(keyPage+1)">{{ t('myVideos.next') }}</button>
              </div>
              <p v-if="unsafeKey" class="break-words text-xs text-gray-500">{{ t('myVideos.unsafeKey') }}</p>
              <p class="break-words text-xs text-gray-500">{{ t('myVideos.historyKeyHint') }}</p>
            </div>
            <p v-if="hasSnapshot" class="break-words text-xs text-gray-500" data-testid="videos-updated">{{ t('myVideos.updated', { time: dateTime(serverTime) }) }}</p>
            <p v-if="stale" role="alert" class="break-words text-sm text-amber-700 dark:text-amber-400" data-testid="videos-stale">{{ t('myVideos.stale') }}</p>
            <div v-if="listError" role="alert" class="break-words text-sm text-red-600" data-testid="videos-list-error">
              <p>{{ t('myVideos.listErrors.' + listError) }}</p>
              <button v-if="listError === 'cursor' && after" type="button" class="btn btn-secondary mt-2" data-testid="videos-first" @click="firstPage">{{ t('myVideos.firstPage') }}</button>
            </div>
            <p v-if="downloadError" role="alert" class="break-words text-sm text-red-600" data-testid="videos-download-error">{{ downloadError }}</p>
            <button v-if="downloading && !rows.some(row => row.id === downloading)" type="button" class="btn btn-secondary" @click="cancelDownload">{{ t('myVideos.cancelDownload') }}</button>
          </div>
        </template>
        <template #table>
          <DataTable :columns="columns" :data="rows" :loading="loading && !hasSnapshot" row-key="id" :sticky-first-column="false" :sticky-actions-column="false" :expandable-actions="false" data-testid="my-videos-data">
            <template #empty>
              <p class="p-4 text-center text-sm text-gray-500" data-testid="videos-empty">{{ stale ? t('myVideos.stale') : emptyMessage }}</p>
              <button v-if="view === 'active' && !stale" type="button" class="btn btn-secondary mx-auto block" data-testid="videos-open-history" @click="setView('all')">{{ t('myVideos.all') }}</button>
            </template>
            <template #cell-id="{ row }">
              <div class="max-w-[15rem] min-w-0 whitespace-normal break-all">
                <span data-testid="video-request-id">{{ row.id }}</span>
                <button type="button" class="ml-1 text-primary-600" :aria-label="t('myVideos.copyId')" @click="copyToClipboard(row.id)">{{ t('myVideos.copyId') }}</button>
              </div>
            </template>
            <template #cell-key="{ row }">
              <button type="button" class="max-w-[13rem] min-w-0 whitespace-normal break-all text-right text-primary-600" data-testid="video-row-key" @click="chooseKey(row.api_key_id)">
                {{ row.api_key_name ? row.api_key_name + (row.api_key_deleted ? ' (' + t('myVideos.deleted') + ')' : '') : t('myVideos.missingKey', { id: row.api_key_id }) }}
              </button>
            </template>
            <template #cell-model="{ row }"><span class="block max-w-[12rem] whitespace-normal break-all">{{ row.model }}</span><span class="text-xs text-gray-500">{{ t('myVideos.requestedSpec') }}: {{ row.seconds }}s · {{ row.resolution }}</span></template>
            <template #cell-status="{ row }">
              <div class="min-w-0 max-w-[15rem] whitespace-normal break-words">
                <span class="inline-block max-w-full rounded-full px-2 py-1 text-xs font-medium" :class="stageColor(row)" data-testid="video-stage">{{ row.billing?.state === 'reconciling' ? t('myVideos.reconciling') : t('myVideos.stages.' + row.display_stage) }}</span>
                <p class="mt-1 text-xs text-gray-500">{{ t('myVideos.progress', { value: row.progress }) }}</p>
                <p v-if="row.queue_position !== null" class="text-xs text-gray-500" data-testid="video-queue">{{ t('myVideos.queuePosition', { position: row.queue_position }) }}</p>
                <p v-if="row.error" class="mt-1 break-words text-xs text-red-600" data-testid="video-failure">{{ row.error.message }}</p>
              </div>
            </template>
            <template #cell-times="{ row }">
              <div class="max-w-[14rem] whitespace-normal break-words text-xs">
                <p>{{ t('myVideos.created') }}: {{ dateTime(row.created_at) }}</p>
                <p v-if="row.completed_at !== null">{{ t('myVideos.settled') }}: {{ dateTime(row.completed_at) }}</p>
                <p data-testid="video-elapsed">{{ t(row.billing_state === 'held' ? 'myVideos.elapsed' : 'myVideos.duration', { time: elapsed(row) }) }}</p>
              </div>
            </template>
            <template #cell-amount="{ row }">
              <div v-if="row.billing" class="whitespace-normal break-all" data-testid="video-amount">
                <span class="block">{{ t('myVideos.maximumFrozen') }} ¥{{ row.billing.maximum_amount }}</span>
                <span v-if="row.billing.charged_amount !== null" class="block">{{ t('myVideos.actualCharge') }} ¥{{ row.billing.charged_amount }}</span>
                <span v-if="row.billing.refunded_amount !== null" class="block">{{ t('myVideos.actualRefund') }} ¥{{ row.billing.refunded_amount }}</span>
                <span v-if="row.billing.basis === 'reference_seconds' && row.billing.reference_seconds != null" class="block text-xs">{{ t('myVideos.referenceSeconds', {seconds:row.billing.reference_seconds}) }}</span>
                <span v-else-if="row.billing.basis === 'reference_fee' || row.billing.basis === 'baseline_diff' || row.billing.basis === 'base_fallback'" class="block text-xs whitespace-normal">{{ t('myVideos.basis.'+row.billing.basis) }}</span>
              </div>
              <span v-else class="block whitespace-normal break-all" data-testid="video-amount">{{ t('myVideos.billing.' + row.billing_state) }} ¥{{ row.amount }}</span>
            </template>
            <template #cell-actions="{ row }">
              <div v-if="downloading === row.id || canDownload(row) || retentionState(row) !== 'legacy'" class="min-w-0 max-w-[16rem] space-y-2 whitespace-normal">
                <button v-if="downloading === row.id" type="button" class="btn btn-secondary max-w-full" data-testid="video-cancel-download" @click="cancelDownload">{{ t('myVideos.cancelDownload') }}</button>
                <button v-else-if="canDownload(row)" type="button" :disabled="downloading !== null" class="btn btn-secondary max-w-full" data-testid="video-download" @click="download(row)">{{ t('myVideos.download') }}</button>
                <p v-if="retentionState(row) === 'stored' && canDownload(row) && row.file_size_bytes != null && row.file_size_bytes > 0" class="text-xs text-gray-500" data-testid="video-file-size">{{ t('myVideos.fileSize', { size: formatBytes(row.file_size_bytes) }) }}</p>
                <p v-if="retentionMessage(row)" class="break-words text-xs text-gray-500" data-testid="video-retention">{{ retentionMessage(row) }}</p>
              </div>
              <span v-else class="text-gray-400">—</span>
            </template>
          </DataTable>
        </template>
        <template #pagination>
          <div class="flex flex-wrap items-center justify-end gap-2">
            <button type="button" class="btn btn-secondary" data-testid="videos-prev" :disabled="loading || stack.length === 0" @click="previousPage">{{ t('myVideos.previous') }}</button>
            <button type="button" class="btn btn-secondary" data-testid="videos-next" :disabled="loading || !snapshotMatches || !nextAfter" @click="nextPage">{{ t('myVideos.next') }}</button>
          </div>
        </template>
      </TablePageLayout>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { onBeforeRouteLeave, useRoute, useRouter } from 'vue-router'
import VideoModelSpecsTable from '@/components/video/VideoModelSpecsTable.vue'
import { useAuthStore } from '@/stores/auth'
import AppLayout from '@/components/layout/AppLayout.vue'
import TablePageLayout from '@/components/layout/TablePageLayout.vue'
import DataTable from '@/components/common/DataTable.vue'
import { userVideoTasksAPI, type UserVideoTask, type UserVideoFilters, type VideoView, type VideoRetentionState } from '@/api/userVideoTasks'
import { keysAPI } from '@/api/keys'
import { saveBlob } from '@/api/batchImage'
import { useClipboard } from '@/composables/useClipboard'
import { formatBytes, formatDateTime } from '@/utils/format'

const { t } = useI18n()
const authStore=useAuthStore()
const route = useRoute()
const router = useRouter()
const activeTab = ref<'tasks'|'models'>(!authStore.isSimpleMode && route?.query?.tab==='models'?'models':'tasks')
const specTable = ref<InstanceType<typeof VideoModelSpecsTable>|null>(null)
function switchTab(tab:'tasks'|'models', updateURL=true) {
  if (authStore.isSimpleMode) tab='tasks'
  if (tab===activeTab.value) return
  if (specTable.value && !specTable.value.canLeave()) {
    if (!updateURL && router && route) void router.replace({query:{...route.query,tab:'models'}})
    return
  }
  activeTab.value=tab
  if (tab==='models') {
    clearClock();request?.abort();request=undefined;loading.value=false;closeKeys()
  } else {
    configureClock();void loadPage(false)
  }
  if (updateURL&&router&&route) {
    const query={...route.query}
    if(tab==='models')query.tab='models';else delete query.tab
    void router.replace({query})
  }
}
watch(() => route?.query?.tab, value=>switchTab(value==='models'?'models':'tasks',false))
watch(() => authStore.isSimpleMode, simple=>{if(simple)switchTab('tasks')})
if(route)onBeforeRouteLeave(()=>!specTable.value||specTable.value.canLeave())

const { copyToClipboard } = useClipboard()
const view = ref<VideoView>('active')
const keyInput = ref('')
const taskInput = ref('')
const keyFilter = ref('')
const taskFilter = ref('')
const after = ref('')
const stack = ref<string[]>([])
const rows = ref<UserVideoTask[]>([])
const loading = ref(false)
const stale = ref(false)
const listError = ref('')
const hasSnapshot = ref(false)
const nextAfter = ref<string | null>(null)
const serverTime = ref(0)
const clockTime = ref(0)
const snapshot = ref('')
let snapshotTick = 0
let refreshAt = 0
let timer: ReturnType<typeof setInterval> | undefined
let expiryTimer: ReturnType<typeof setTimeout> | undefined
let request: AbortController | undefined
let mounted = false
const filters = computed<UserVideoFilters>(() => ({
  view: view.value, limit: 20, ...(after.value && { after: after.value }),
  ...(keyFilter.value && { api_key_id: keyFilter.value }), ...(taskFilter.value && { task_id: taskFilter.value })
}))
const snapshotMatches = computed(() => snapshot.value === JSON.stringify(filters.value))
const held = computed(() => snapshotMatches.value && rows.value.some(row => row.billing_state === 'held'))
const emptyMessage = computed(() => t(keyFilter.value || taskFilter.value ? 'myVideos.filteredEmpty' : view.value === 'active' ? 'myVideos.activeEmpty' : 'myVideos.empty'))
const columns = computed(() => [
  { key: 'id', label: t('myVideos.taskId') }, { key: 'key', label: t('myVideos.keyName') },
  { key: 'model', label: t('myVideos.model') }, { key: 'status', label: t('common.status') },
  { key: 'times', label: t('myVideos.time') }, { key: 'amount', label: t('myVideos.amount') },
  { key: 'actions', label: t('common.actions') }
])
function dateTime(seconds: number) { return formatDateTime(new Date(seconds * 1000)) }
function elapsed(row: UserVideoTask) {
  const seconds = Math.max(0, (row.completed_at ?? clockTime.value) - row.created_at)
  const hours = Math.floor(seconds / 3600)
  return `${hours}:${String(Math.floor(seconds / 60) % 60).padStart(2, '0')}:${String(seconds % 60).padStart(2, '0')}`
}
function stageColor(row: UserVideoTask) {
  if (row.billing_state === 'charged') return 'bg-green-100 text-green-800 dark:bg-green-900/50 dark:text-green-300'
  if (row.billing_state === 'refunded') return 'bg-red-100 text-red-800 dark:bg-red-900/50 dark:text-red-300'
  return 'bg-amber-100 text-amber-800 dark:bg-amber-900/50 dark:text-amber-300'
}
function currentServerTime() {
  return serverTime.value + Math.max(0, Math.floor((performance.now() - snapshotTick) / 1000))
}
function retentionState(row: UserVideoTask, at = clockTime.value): VideoRetentionState {
  const state = row.retention_state ?? 'legacy'
  return state !== 'legacy' && row.retention_expires_at != null && at >= row.retention_expires_at ? 'expired' : state
}
function canDownload(row: UserVideoTask, at = clockTime.value) {
  return row.can_download && retentionState(row, at) !== 'expired'
}
function retentionMessage(row: UserVideoTask) {
  switch (retentionState(row)) {
    case 'stored':
      // A missing deadline cannot support a retention promise.
      return row.retention_expires_at != null ? t('myVideos.retentionStored', { time: dateTime(row.retention_expires_at) }) : t('myVideos.retentionUnstored')
    case 'pending':
    case 'failed': return t('myVideos.retentionUnstored')
    case 'expired': return t('myVideos.retentionExpired')
    default: return row.can_download ? t('myVideos.retention') : ''
  }
}
function tick() {
  if (!mounted || activeTab.value!=='tasks' || document.hidden) return
  if (hasSnapshot.value) clockTime.value = currentServerTime()
  if (held.value && !loading.value && performance.now() >= refreshAt) void loadPage(false)
}
function clearClock() {
  if (timer !== undefined) clearInterval(timer)
  if (expiryTimer !== undefined) clearTimeout(expiryTimer)
  timer = undefined
  expiryTimer = undefined
}
function configureClock() {
  clearClock()
  if (!mounted || activeTab.value!=='tasks' || document.hidden) return
  if (hasSnapshot.value) clockTime.value = currentServerTime()
  if (held.value) {
    refreshAt = performance.now() + 60000
    timer = setInterval(tick, 1000)
    return
  }
  // Completed-only pages never poll the network. Use at most one local
  // timeout for the next retention boundary, then recompute the remaining ones.
  if (!hasSnapshot.value) return
  let nextExpiry = Infinity
  for (const row of rows.value) {
    if (retentionState(row) !== 'legacy' && retentionState(row) !== 'expired' && row.retention_expires_at != null) {
      nextExpiry = Math.min(nextExpiry, row.retention_expires_at)
    }
  }
  if (Number.isFinite(nextExpiry)) {
    const delay = (nextExpiry - serverTime.value) * 1000 - Math.max(0, performance.now() - snapshotTick)
    expiryTimer = setTimeout(configureClock, Math.max(1, Math.ceil(delay)))
  }
}
function listFailure(error: unknown): string {
  const failure = error as { status?: number; message?: string } | null
  if (failure?.status !== 400) return ''
  // Only the fixed request-validation errors from this endpoint are shown.
  switch (failure.message) {
    case 'Invalid list cursor. Return to the first page and try again. 分页位置无效，请返回第一页再试。': return 'cursor'
    case 'Use a positive Key ID. Key 编号须为正整数。': return 'key'
    case 'Use a complete video request ID. 请填写完整的本站视频任务号。': return 'task'
    case 'Use a limit from 1 to 100. 每页条数须为1至100。': return 'limit'
    case 'Use active or all for the view. 查看范围须为进行中或全部历史。': return 'view'
    case 'Search by request ID from the first page. 按任务号搜索时请返回第一页。': return 'cursor'
    default: return 'invalid'
  }
}
async function loadPage(replace: boolean) {
  if(activeTab.value!=='tasks')return
  if (loading.value && !replace) return
  if (request) request.abort()
  const controller = new AbortController()
  request = controller
  const params = { ...filters.value }
  loading.value = true
  if (replace) configureClock()
  try {
    const result = await userVideoTasksAPI.list(params, controller.signal)
    if (!mounted || request !== controller || controller.signal.aborted) return
    rows.value = result.items
    nextAfter.value = result.has_more ? result.next_after : null
    snapshot.value = JSON.stringify(params)
    serverTime.value = result.server_time
    clockTime.value = result.server_time
    snapshotTick = performance.now()
    hasSnapshot.value = true
    stale.value = false
    listError.value = ''
  } catch (error) {
    if (mounted && request === controller && !controller.signal.aborted) {
      stale.value = true
      listError.value = listFailure(error)
    }
  } finally {
    if (request === controller) {
      request = undefined
      loading.value = false
      refreshAt = performance.now() + 60000
      configureClock()
    }
  }
}
function firstPage() { after.value = ''; stack.value = []; void loadPage(true) }
function setView(value: VideoView) { if (view.value !== value) { view.value = value; firstPage() } }
function applyFilters() {
  keyFilter.value = keyInput.value.trim()
  taskFilter.value = taskInput.value.trim()
  firstPage()
}
function resetFilters() { keyInput.value = ''; taskInput.value = ''; applyFilters() }
function nextPage() {
  if (loading.value || !snapshotMatches.value || !nextAfter.value) return
  stack.value.push(after.value)
  after.value = nextAfter.value
  void loadPage(true)
}
function previousPage() {
  if (loading.value || !stack.value.length) return
  after.value = stack.value.pop() ?? ''
  void loadPage(true)
}
const showKeys = ref(false)
const keySearch = ref('')
const keyOptions = ref<{ id: string; name: string }[]>([])
const keyPage = ref(1)
const keyPages = ref(1)
const keyLoading = ref(false)
const keyError = ref(false)
const unsafeKey = ref(false)
let keyRequest: AbortController | undefined
async function loadKeys(page: number) {
  keyRequest?.abort()
  const controller = new AbortController()
  keyRequest = controller
  keyLoading.value = true
  keyError.value = false
  try {
    const result = await keysAPI.list(page, 20, { search: keySearch.value.trim() || undefined }, { signal: controller.signal })
    if (!mounted || !showKeys.value || controller !== keyRequest || controller.signal.aborted) return
    keyOptions.value = result.items.filter(key => Number.isSafeInteger(key.id) && key.id > 0).map(key => ({ id: String(key.id), name: key.name }))
    unsafeKey.value = result.items.some(key => !Number.isSafeInteger(key.id) || key.id <= 0)
    keyPage.value = page
    keyPages.value = result.pages
  } catch {
    if (!controller.signal.aborted && keyRequest === controller) keyError.value = true
  } finally {
    if (keyRequest === controller) { keyRequest = undefined; keyLoading.value = false }
  }
}
function closeKeys() { showKeys.value = false; keyRequest?.abort(); keyRequest = undefined; keyLoading.value = false; keyOptions.value = [] }
function toggleKeys() { if (showKeys.value) closeKeys(); else { showKeys.value = true; void loadKeys(1) } }
function chooseKey(id: string) { keyInput.value = id; closeKeys(); applyFilters() }

const downloading = ref<string | null>(null)
const downloadError = ref('')
let downloadRequest: AbortController | undefined
function cancelDownload() { downloadRequest?.abort() }
function downloadFailure(error: unknown) {
  const e = error as { status?: number; retry_after_seconds?: number } | null
  if (e?.status === 429) return typeof e.retry_after_seconds === 'number' ? t('myVideos.downloadErrors.retryAfter', { seconds: e.retry_after_seconds }) : t('myVideos.downloadErrors.rateLimited')
  switch (e?.status) {
    case 404: case 409: case 410: case 416: case 502: case 503: return t('myVideos.downloadErrors.' + e.status)
    default: return t('myVideos.downloadErrors.other')
  }
}
async function download(row: UserVideoTask) {
  if (hasSnapshot.value) clockTime.value = currentServerTime()
  if (downloading.value !== null || !canDownload(row)) return
  const controller = new AbortController()
  downloadRequest = controller
  downloading.value = row.id
  downloadError.value = ''
  try {
    const blob = await userVideoTasksAPI.download(row.id, controller.signal)
    if (mounted && downloadRequest === controller && !controller.signal.aborted) saveBlob(blob, row.id + '.mp4')
  } catch (error) {
    if (mounted && downloadRequest === controller && !controller.signal.aborted) {
      downloadError.value = downloadFailure(error)
      if ((error as { status?: number } | null)?.status === 410) {
        const current = rows.value.find(item => item.id === row.id)
        if (current) {
          current.retention_state = 'expired'
          current.can_download = false
        }
        if (!held.value) configureClock()
      }
    }
  } finally {
    if (downloadRequest === controller) { downloadRequest = undefined; downloading.value = null }
  }
}
onMounted(() => {
  mounted = true
  document.addEventListener('visibilitychange', configureClock)
  configureClock()
  void loadPage(false)
})
onUnmounted(() => {
  mounted = false
  document.removeEventListener('visibilitychange', configureClock)
  clearClock()
  request?.abort()
  closeKeys()
  downloadRequest?.abort()
})
</script>
