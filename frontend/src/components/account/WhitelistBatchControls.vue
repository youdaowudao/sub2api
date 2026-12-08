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
    <details v-if="batchStopping" class="text-xs text-gray-500">
      <summary>{{ t('admin.accounts.batchTest.finishingCount', { count: Object.values(immediateResults || {}).filter(row => row.status === 'running').length }) }}</summary>
      <p v-for="(row, model) in immediateResults" :key="model">{{ model }} · {{ t('admin.accounts.batchTest.' + row.status) }}</p>
    </details>
    <p v-if="startNotice && !startNoticeInPanel" class="text-xs text-gray-600" role="status">{{ startNotice }}</p>
    <p v-if="stopNotice" class="text-xs text-gray-600" role="status">
      <span class="font-medium">{{ t(stoppedEarlierRound ? 'admin.accounts.batchTest.previousStopFeedback' : 'admin.accounts.batchTest.stopFeedback') }}</span>
      {{ stopNotice.message }}
    </p>
    <p v-if="explicitRestart" class="text-xs text-amber-600">{{ t('admin.accounts.batchTest.unknownRestartCost') }}</p>
    <p class="text-xs text-gray-500">{{ t('admin.accounts.quickTest.costHint') }}</p>
    <p v-if="!backgroundEntry" class="text-xs text-gray-500">{{ t('admin.accounts.batchTest.immediateHint', { count: concurrencyInput }) }}</p>
    <div v-if="Object.keys(immediateResults || {}).length" data-testid="whitelist-immediate-history" class="space-y-1 rounded border border-gray-200 p-2 text-xs">
      <p class="font-medium">{{ t('admin.accounts.batchTest.immediateHistory') }}</p>
      <details v-for="(row, model) in immediateResults" :key="model" :data-model="model">
        <summary>{{ model }} · {{ t('admin.accounts.batchTest.' + row.status) }} <span v-if="row.elapsed !== undefined">· {{ (row.elapsed / 1000).toFixed(1) }}s</span> <span v-if="draftModels && !draftModels.includes(String(model))">· {{ t('admin.accounts.batchTest.removedFromDraft') }}</span></summary>
        <p v-if="row.actualModel" class="break-all">{{ row.actualModel }}</p>
        <pre v-if="row.text" class="max-h-32 overflow-auto whitespace-pre-wrap break-all">{{ row.text }}</pre>
        <pre v-if="row.error" class="whitespace-pre-wrap break-all text-red-600">{{ row.error }}</pre>
      </details>
    </div>
    <p v-if="manualAvailable && !backgroundEntry && !active && !applied" class="text-xs text-amber-600 dark:text-amber-400">{{ t('admin.accounts.batchTest.saveWhitelistFirst') }}</p>
    <div v-if="manualAvailable" class="min-w-0 rounded-lg border border-gray-200 p-2 text-xs dark:border-dark-600" data-testid="whitelist-manual-run" :data-run-id="batch?.run_id">
      <p class="text-gray-500">{{ t('admin.accounts.batchTest.backgroundHint') }}</p>
      <div class="mt-2 flex flex-wrap items-center justify-between gap-2">
        <span v-if="currentActive" class="font-medium">{{ batch?.cancelled ? t('admin.accounts.batchTest.stopping') : t('admin.accounts.batchTest.backgroundActive') }}</span>
        <span v-else-if="startNoticeInPanel" class="text-gray-500" role="status">{{ startNotice }}</span>
        <span v-else-if="batch" class="font-medium">{{ t('admin.accounts.batchTest.backgroundDone') }}</span>
        <span v-else-if="!run || pendingControl || explicitRestart || manualError" class="text-gray-500">{{ t(readBusy ? 'common.loading' : 'admin.accounts.batchTest.control.unconfirmed') }}</span>
        <span v-else class="text-gray-500">{{ t('admin.accounts.batchTest.noRun') }}</span>
        <div class="flex flex-wrap gap-2">
          <button type="button" data-testid="whitelist-refresh-run" class="btn btn-secondary btn-sm" :disabled="readBusy || !canRead" @click="emit('refresh')">{{ t('admin.accounts.batchTest.refreshResults') }}</button>
          <button v-if="currentActive && batch && !batch.cancelled" data-testid="whitelist-stop-run" type="button" class="btn btn-secondary btn-sm" @click="emit('cancel')">{{ t('admin.accounts.batchTest.stop') }}</button>
          <button v-if="!active && batch?.models.some(row => ['unknown', 'pending', 'waiting_retry'].includes(row.status))" type="button" class="btn btn-secondary btn-sm" :disabled="!canStartManual || manualBusy || batchRunning || quickBusy || !validConcurrency || explicitRestart" @click="emit('retry')">{{ t('admin.accounts.batchTest.retryIncomplete') }}</button>
          <button v-if="!active && run?.applicable && !applied" type="button" data-testid="whitelist-apply-filter" class="btn btn-primary btn-sm" :disabled="!canApply || manualBusy || !run.remove_models?.length || batchRunning || quickBusy" @click="emit('apply')">{{ t('admin.accounts.batchTest.applyFilter') }}</button>
        </div>
      </div>
      <p v-if="manualError" class="mt-2 whitespace-pre-wrap break-all text-red-600 dark:text-red-400">{{ manualError }}</p>
      <div v-if="startingModels && !active" data-testid="whitelist-starting-models" class="mt-2 text-gray-500">
        <p v-for="model in startingModels" :key="model" class="break-all">{{ model }} · {{ t('admin.accounts.batchTest.pending') }}</p>
      </div>
      <p v-if="nextReadAt" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.nextCheck', { time: new Date(nextReadAt).toLocaleTimeString() }) }}</p>
      <p v-if="draftChanged" class="mt-2 text-amber-600">{{ t('admin.accounts.batchTest.draftChanged') }}</p>
      <div v-if="applied" class="mt-2 rounded bg-emerald-50 p-2 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300" data-testid="whitelist-filter-applied">
        {{ t('admin.accounts.batchTest.applied', { success: applied.success, removed: applied.removed, skipped: applied.skipped }) }}
        <button type="button" class="ml-2 underline" @click="emit('undo')">{{ t('admin.accounts.batchTest.undoFilter') }}</button>
      </div>
      <p v-if="currentActive && batch?.cancelled" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.finishingCount', { count: batch.models.filter(row => row.status === 'running').length }) }}</p>
      <p v-if="currentActive && batch" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.stateCounts', { running: batch.models.filter(row => row.status === 'running').length, waiting: batch.models.filter(row => row.status === 'waiting_retry').length, pending: batch.models.filter(row => row.status === 'pending').length }) }}</p>
      <p v-if="currentActive && batch?.models.some(row => row.status === 'waiting_retry')" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.retryWaitHint') }}</p>
      <p v-if="showingPreviousResult" class="mt-2 font-medium text-gray-500">{{ t('admin.accounts.batchTest.lastResult') }}</p>
      <p v-if="run?.apply_reason && !active && run.apply_reason !== 'not_started' && run.apply_reason !== 'no_result'" class="mt-2 text-amber-600 dark:text-amber-400">{{ t('admin.accounts.batchTest.applyReason.' + run.apply_reason) }}</p>
      <p v-if="run?.applicable && !run.remove_models?.length" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.noneToRemove') }}</p>
      <WhitelistTestBatchDetails v-if="batch" :batch="batch" :draft-models="draftModels" class="mt-2" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ManualWhitelistTestRun } from '@/types'
import type { TextProbeResult } from '@/utils/accountTextProbe'
import WhitelistTestBatchDetails from '@/components/admin/account/WhitelistTestBatchDetails.vue'

const props = withDefaults(defineProps<{
  batchRunning: boolean; quickBusy: boolean; testableCount: number; manualAvailable: boolean;
  canStartManual: boolean; manualStartReady?: boolean; canApply: boolean; manualBusy: boolean; manualError: string;
  run: ManualWhitelistTestRun | null;
  applied: { success: number; removed: number; skipped: number } | null
  backgroundEntry?: boolean; concurrencyInput?: string; validConcurrency?: boolean; readBusy?: boolean; canRead?: boolean;
  stopNotice?: { runId: string | null; message: string } | null
  explicitRestart?: boolean; pendingControl?: boolean; draftModels?: string[]; nextReadAt?: number | null; draftChanged?: boolean
  startingModels?: string[] | null; startNotice?: string; awaitingStartResult?: boolean; showingPreviousResult?: boolean
  batchStopping?: boolean
  immediateResults?: Record<string, TextProbeResult>
}>(), { concurrencyInput: '10', validConcurrency: true, canRead: true })
const emit = defineEmits<{ test: []; stop: []; 'start-manual': []; refresh: []; cancel: []; apply: []; undo: []; retry: []; restart: []; 'update:concurrency-input': [value: string] }>()
const { t } = useI18n()
const active = computed(() => !!props.run?.plan?.enabled || !!props.run?.plan?.batch)
const batch = computed(() => props.run?.plan?.batch ?? props.run?.result?.batch)
const currentActive = computed(() => active.value && !props.awaitingStartResult)
const startNoticeInPanel = computed(() => !currentActive.value && !!props.startNotice && (!!props.startingModels || props.awaitingStartResult))
const stoppedEarlierRound = computed(() => {
  const displayedRunId = batch.value?.run_id
  const stoppedRunId = props.stopNotice?.runId
  if (!displayedRunId || !stoppedRunId) return false
  return props.showingPreviousResult || stoppedRunId !== displayedRunId
})
</script>
