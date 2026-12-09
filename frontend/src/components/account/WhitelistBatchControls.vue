<template>
  <div class="w-full min-w-0 space-y-2">
    <div class="flex flex-wrap justify-end gap-2">
      <label class="flex items-center gap-2 text-xs">{{ t('admin.accounts.batchTest.concurrency') }}
        <input :value="currentActive ? String(batch?.concurrency ?? 1) : concurrencyInput" data-testid="whitelist-test-concurrency" type="number" min="1" step="1" class="input w-24 py-1 text-xs" :disabled="batchRunning || active || pendingControl" :aria-invalid="!validConcurrency" @input="emit('update:concurrency-input', ($event.target as HTMLInputElement).value)" />
      </label>
      <button type="button" data-testid="whitelist-test-all" class="btn btn-secondary btn-sm" :disabled="batchRunning || quickBusy || !(backgroundEntry ? canStartManual : testableCount && !manualBusy) || active || !validConcurrency" @click="emit('test')">{{ t('admin.accounts.batchTest.all') }}</button>
      <button v-if="batchRunning" type="button" class="btn btn-secondary btn-sm" :disabled="batchStopping" @click="emit('stop')">{{ t('admin.accounts.batchTest.stop') }}</button>
      <button v-if="explicitRestart" type="button" data-testid="whitelist-restart" class="btn btn-secondary btn-sm" :disabled="!manualStartReady || pendingControl || batchRunning || quickBusy || !validConcurrency" @click="emit('restart')">{{ t('admin.accounts.batchTest.restartAll') }}</button>
    </div>
    <p v-if="!validConcurrency" class="text-xs text-red-600">{{ t('admin.accounts.batchTest.invalidConcurrency') }}</p>
    <p v-if="batchStopping" class="text-xs text-gray-500">{{ t('admin.accounts.batchTest.finishingCount', { count: Object.values(immediateResults || {}).filter(row => row.status === 'running').length }) }}</p>
    <p v-if="startNotice && !startNoticeInPanel" class="text-xs text-gray-600" role="status">{{ startNotice }}</p>
    <p v-if="stopNotice" class="text-xs text-gray-600" role="status">
      <span class="font-medium">{{ t(stoppedEarlierRound ? 'admin.accounts.batchTest.previousStopFeedback' : 'admin.accounts.batchTest.stopFeedback') }}</span>
      {{ stopNotice.message }}
    </p>
    <p v-if="explicitRestart" class="text-xs text-amber-600">{{ t('admin.accounts.batchTest.unknownRestartCost') }}</p>
    <p class="text-xs text-gray-500">{{ t('admin.accounts.quickTest.costHint') }}</p>
    <p v-if="connectionDirty" class="text-xs text-amber-600">{{ t('admin.accounts.quickTest.saveConnectionFirst') }}</p>
    <p v-else-if="!testableCount && !active && !pendingControl && !readBusy" class="text-xs text-gray-500">{{ t('admin.accounts.batchTest.noTestableModels') }}</p>
    <p v-if="!backgroundEntry && !connectionDirty && testableCount" class="text-xs text-gray-500">{{ t(supportsDraft ? 'admin.accounts.batchTest.draftImmediateHint' : 'admin.accounts.batchTest.immediateHint', { count: concurrencyInput }) }}</p>
    <p v-if="manualAvailable && !supportsDraft && !batch?.draft && !backgroundEntry && !active && !applied && !connectionDirty" class="text-xs text-amber-600 dark:text-amber-400">{{ t('admin.accounts.batchTest.saveWhitelistFirst') }}</p>
    <component :is="showImmediate && batch ? 'details' : 'div'" v-if="manualAvailable" class="min-w-0 rounded-lg border border-gray-200 p-2 text-xs dark:border-dark-600" data-testid="whitelist-manual-run" :data-run-id="batch?.run_id">
      <summary v-if="showImmediate && batch" class="cursor-pointer font-medium">{{ t('admin.accounts.batchTest.lastResult') }}</summary>
      <p v-if="backgroundEntry && !connectionDirty" class="text-gray-500">{{ t(batch?.draft || (draftChanged && supportsDraft) ? 'admin.accounts.batchTest.draftBackgroundHint' : 'admin.accounts.batchTest.backgroundHint') }}</p>
      <div class="mt-2 flex flex-wrap items-center justify-between gap-2">
        <span v-if="currentActive" class="font-medium">{{ batch?.cancelled ? t('admin.accounts.batchTest.stopping') : t('admin.accounts.batchTest.backgroundActive') }}</span>
        <span v-else-if="startNoticeInPanel" class="text-gray-500" role="status">{{ startNotice }}</span>
        <span v-else-if="batch" class="font-medium">{{ t('admin.accounts.batchTest.backgroundDone') }}</span>
        <span v-else-if="!run || pendingControl || explicitRestart || manualError" class="text-gray-500">{{ t(readBusy ? 'common.loading' : 'admin.accounts.batchTest.control.unconfirmed') }}</span>
        <span v-else class="text-gray-500">{{ t('admin.accounts.batchTest.noRun') }}</span>
        <div class="flex flex-wrap gap-2">
          <button type="button" data-testid="whitelist-refresh-run" class="btn btn-secondary btn-sm" :disabled="readBusy || !canRead" @click="emit('refresh')">{{ t('admin.accounts.batchTest.refreshResults') }}</button>
          <button v-if="currentActive && batch && !batch.cancelled" data-testid="whitelist-stop-run" type="button" class="btn btn-secondary btn-sm" @click="emit('cancel')">{{ t('admin.accounts.batchTest.stop') }}</button>
          <button v-if="!active && batch?.models.some(row => ['unknown', 'pending', 'waiting_retry'].includes(row.status))" type="button" class="btn btn-secondary btn-sm" :disabled="!canRetry || manualBusy || batchRunning || quickBusy || !validConcurrency || explicitRestart" @click="emit('retry')">{{ t('admin.accounts.batchTest.retryIncomplete') }}</button>
          <button v-if="!active && !batch?.draft && run?.applicable && !applied" type="button" data-testid="whitelist-apply-filter" class="btn btn-primary btn-sm" :disabled="!canApply || manualBusy || !run.remove_models?.length || batchRunning || quickBusy" @click="emit('apply')">{{ t('admin.accounts.batchTest.applyFilter') }}</button>
        </div>
      </div>
      <p v-if="manualError" class="mt-2 whitespace-pre-wrap break-all text-red-600 dark:text-red-400">{{ manualError }}</p>
      <p v-if="nextReadAt" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.nextCheck', { time: new Date(nextReadAt).toLocaleTimeString() }) }}</p>
      <p v-if="draftChanged && !supportsDraft && !batch?.draft && !connectionDirty" class="mt-2 text-amber-600">{{ t('admin.accounts.batchTest.draftChanged') }}</p>
      <div v-if="applied" class="mt-2 rounded bg-emerald-50 p-2 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300" data-testid="whitelist-filter-applied">
        {{ t('admin.accounts.batchTest.applied', { success: applied.success, removed: applied.removed, skipped: applied.skipped }) }}
        <button type="button" class="ml-2 underline" @click="emit('undo')">{{ t('admin.accounts.batchTest.undoFilter') }}</button>
      </div>
      <p v-if="currentActive && batch?.cancelled" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.finishingCount', { count: batch.models.filter(row => row.status === 'running').length }) }}</p>
      <p v-if="currentActive && batch" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.stateCounts', { running: batch.models.filter(row => row.status === 'running').length, waiting: batch.models.filter(row => row.status === 'waiting_retry').length, pending: batch.models.filter(row => row.status === 'pending').length }) }}</p>
      <p v-if="currentActive && batch?.models.some(row => row.status === 'waiting_retry')" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.retryWaitHint') }}</p>
      <p v-if="!batch?.draft && run?.apply_reason && !active && run.apply_reason !== 'not_started' && run.apply_reason !== 'no_result'" class="mt-2 text-amber-600 dark:text-amber-400">{{ t('admin.accounts.batchTest.applyReason.' + run.apply_reason) }}</p>
      <p v-if="!batch?.draft && run?.applicable && !run.remove_models?.length" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.noneToRemove') }}</p>
      <details v-if="batch && showingPreviousResult" class="mt-2">
        <summary class="cursor-pointer font-medium">{{ t('admin.accounts.batchTest.lastResult') }}</summary>
        <WhitelistTestBatchDetails :batch="batch" class="mt-2" />
      </details>
      <WhitelistTestBatchDetails v-else-if="batch" :batch="batch" :summary-only="!showImmediate" class="mt-2" />
    </component>
    <details v-if="otherModels.length" data-testid="whitelist-other-models" class="rounded border border-gray-200 p-2 text-xs dark:border-dark-600">
      <summary class="cursor-pointer font-medium">{{ t('admin.accounts.batchTest.otherModels', { count: otherModels.length }) }}</summary>
      <WhitelistTestModelDetails v-for="model in otherModels" :key="model" :model="model" :row="otherRows.get(model)" :immediate="showImmediate ? immediateResults?.[model] : undefined" :cancelled="!startingModels && batch?.cancelled" show-model removed class="mt-1" />
    </details>
    <details v-if="!showImmediate && Object.keys(immediateResults || {}).length" data-testid="whitelist-immediate-history" class="rounded border border-gray-200 p-2 text-xs dark:border-dark-600">
      <summary class="cursor-pointer font-medium">{{ t('admin.accounts.batchTest.immediateHistory') }}</summary>
      <WhitelistTestModelDetails v-for="(row, model) in immediateResults" :key="model" :model="String(model)" :immediate="row" show-model :removed="!draftModels?.includes(String(model))" class="mt-1" />
    </details>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ManualWhitelistTestRun, WhitelistTestModelResult } from '@/types'
import type { TextProbeResult } from '@/utils/accountTextProbe'
import WhitelistTestBatchDetails from '@/components/admin/account/WhitelistTestBatchDetails.vue'
import WhitelistTestModelDetails from '@/components/admin/account/WhitelistTestModelDetails.vue'

const props = withDefaults(defineProps<{
  batchRunning: boolean; quickBusy: boolean; testableCount: number; manualAvailable: boolean;
  canStartManual: boolean; manualStartReady?: boolean; canRetry: boolean; canApply: boolean; manualBusy: boolean; manualError: string;
  run: ManualWhitelistTestRun | null;
  applied: { success: number; removed: number; skipped: number } | null
  backgroundEntry?: boolean; concurrencyInput?: string; validConcurrency?: boolean; readBusy?: boolean; canRead?: boolean;
  stopNotice?: { runId: string | null; message: string } | null
  explicitRestart?: boolean; pendingControl?: boolean; draftModels?: string[]; nextReadAt?: number | null; draftChanged?: boolean
  startingModels?: string[] | null; startNotice?: string; awaitingStartResult?: boolean; showingPreviousResult?: boolean
  batchStopping?: boolean
  immediateResults?: Record<string, TextProbeResult>
  supportsDraft?: boolean; showImmediate?: boolean; connectionDirty?: boolean
}>(), { concurrencyInput: '10', validConcurrency: true, canRead: true })
const emit = defineEmits<{ test: []; stop: []; refresh: []; cancel: []; apply: []; undo: []; retry: []; restart: []; 'update:concurrency-input': [value: string] }>()
const { t } = useI18n()
const active = computed(() => !!props.run?.plan?.enabled || !!props.run?.plan?.batch)
const batch = computed(() => props.run?.plan?.batch ?? props.run?.result?.batch)
const currentActive = computed(() => active.value && !props.awaitingStartResult)
const otherRows = computed(() => {
  const rows: WhitelistTestModelResult[] = props.startingModels?.map(model => ({ model, status: 'pending' }))
    ?? (props.showingPreviousResult || props.showImmediate ? [] : batch.value?.models ?? [])
  return new Map(rows.filter(row => row.status !== 'skipped' && !props.draftModels?.includes(row.model)).map(row => [row.model, row]))
})
const otherModels = computed(() => props.showImmediate
  ? Object.keys(props.immediateResults ?? {}).filter(model => !props.draftModels?.includes(model) && props.immediateResults?.[model]?.status !== 'skipped')
  : Array.from(otherRows.value.keys()))
const startNoticeInPanel = computed(() => !currentActive.value && !!props.startNotice && (!!props.startingModels || props.awaitingStartResult))
const stoppedEarlierRound = computed(() => {
  const displayedRunId = batch.value?.run_id
  const stoppedRunId = props.stopNotice?.runId
  if (!displayedRunId || !stoppedRunId) return false
  return props.showingPreviousResult || stoppedRunId !== displayedRunId
})
</script>
