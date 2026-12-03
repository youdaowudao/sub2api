<template>
  <div class="w-full min-w-0 space-y-2">
    <div class="flex flex-wrap justify-end gap-2">
      <button type="button" data-testid="whitelist-test-all" class="btn btn-secondary btn-sm" :disabled="batchRunning || quickBusy || !testableCount || manualBusy || active" @click="emit('test')">{{ t('admin.accounts.batchTest.all') }}</button>
      <button v-if="batchRunning" type="button" class="btn btn-secondary btn-sm" @click="emit('stop')">{{ t('admin.accounts.batchTest.stop') }}</button>
      <button v-if="manualAvailable" type="button" data-testid="whitelist-test-and-keep" class="btn btn-secondary btn-sm" :disabled="!canStartManual || manualBusy || batchRunning || quickBusy" @click="emit('start-manual')">{{ t('admin.accounts.batchTest.allAndKeep') }}</button>
    </div>
    <p class="text-xs text-gray-500">{{ t('admin.accounts.quickTest.costHint') }}</p>
    <p v-if="manualAvailable && !canStartManual && !active && !applied" class="text-xs text-amber-600 dark:text-amber-400">{{ t('admin.accounts.batchTest.saveWhitelistFirst') }}</p>
    <div v-if="manualAvailable" class="min-w-0 rounded-lg border border-gray-200 p-2 text-xs dark:border-dark-600" data-testid="whitelist-manual-run">
      <p class="text-gray-500">{{ t('admin.accounts.batchTest.backgroundHint') }}</p>
      <div class="mt-2 flex flex-wrap items-center justify-between gap-2">
        <span v-if="active" class="font-medium">{{ batch?.cancelled ? t('admin.accounts.batchTest.stopping') : t('admin.accounts.batchTest.backgroundActive') }}</span>
        <span v-else-if="batch" class="font-medium">{{ t('admin.accounts.batchTest.backgroundDone') }}</span>
        <span v-else class="text-gray-500">{{ t('admin.accounts.batchTest.noRun') }}</span>
        <div class="flex flex-wrap gap-2">
          <button type="button" data-testid="whitelist-refresh-run" class="btn btn-secondary btn-sm" :disabled="manualBusy" @click="emit('refresh')">{{ t('admin.accounts.batchTest.refreshResults') }}</button>
          <button v-if="active && batch && !batch.cancelled" type="button" class="btn btn-secondary btn-sm" :disabled="manualBusy" @click="emit('cancel')">{{ t('common.cancel') }}</button>
          <button v-if="!active && run?.applicable && !applied" type="button" data-testid="whitelist-apply-filter" class="btn btn-primary btn-sm" :disabled="!canApply || manualBusy || !run.remove_models?.length || batchRunning || quickBusy" @click="emit('apply')">{{ t('admin.accounts.batchTest.applyFilter') }}</button>
        </div>
      </div>
      <p v-if="manualError" class="mt-2 whitespace-pre-wrap break-all text-red-600 dark:text-red-400">{{ manualError }}</p>
      <p v-if="run?.apply_reason && !active && run.apply_reason !== 'not_started' && run.apply_reason !== 'no_result'" class="mt-2 text-amber-600 dark:text-amber-400">{{ t('admin.accounts.batchTest.applyReason.' + run.apply_reason) }}</p>
      <p v-if="run?.applicable && !run.remove_models?.length" class="mt-2 text-gray-500">{{ t('admin.accounts.batchTest.noneToRemove') }}</p>
      <div v-if="applied" class="mt-2 rounded bg-emerald-50 p-2 text-emerald-800 dark:bg-emerald-900/30 dark:text-emerald-300" data-testid="whitelist-filter-applied">
        {{ t('admin.accounts.batchTest.applied', { success: applied.success, removed: applied.removed, skipped: applied.skipped }) }}
        <button type="button" class="ml-2 underline" @click="emit('undo')">{{ t('admin.accounts.batchTest.undoFilter') }}</button>
      </div>
      <WhitelistTestBatchDetails v-if="batch" :batch="batch" :skipped-models="skippedModels" class="mt-2" />
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ManualWhitelistTestRun } from '@/types'
import WhitelistTestBatchDetails from '@/components/admin/account/WhitelistTestBatchDetails.vue'

const props = defineProps<{
  batchRunning: boolean; quickBusy: boolean; testableCount: number; manualAvailable: boolean;
  canStartManual: boolean; canApply: boolean; manualBusy: boolean; manualError: string;
  run: ManualWhitelistTestRun | null; skippedModels: string[];
  applied: { success: number; removed: number; skipped: number } | null
}>()
const emit = defineEmits<{ test: []; stop: []; 'start-manual': []; refresh: []; cancel: []; apply: []; undo: [] }>()
const { t } = useI18n()
const active = computed(() => !!props.run?.plan?.enabled || !!props.run?.plan?.batch)
const batch = computed(() => props.run?.plan?.batch ?? props.run?.result?.batch)
</script>
