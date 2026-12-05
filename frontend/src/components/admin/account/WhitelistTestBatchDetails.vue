<template>
  <div class="min-w-0 space-y-2" data-testid="whitelist-test-batch-details">
    <p class="text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.accounts.batchTest.startedAt', { time: formatDateTime(batch.started_at) }) }}
      · {{ t('admin.accounts.batchTest.completed', { done: completedCount, total: rows.length }) }}
      <span v-if="!rows.some(row => row.status !== 'skipped')"> · {{ t('admin.scheduledTests.waitingConfiguration') }}</span>
      <span v-if="batch.cancelled"> · {{ t('admin.accounts.batchTest.stopReason.' + (batch.stop_reason || 'legacy')) }}</span>
    </p>
    <p class="text-xs text-gray-500" data-testid="whitelist-outcome-counts">{{ t('admin.accounts.batchTest.roundConcurrency', { count: batch.concurrency ?? 1 }) }} · {{ t('admin.accounts.batchTest.outcomeCounts', { ...outcomeCounts, retryLabel: t(batch.cancelled ? 'admin.accounts.batchTest.notRetested' : 'admin.accounts.batchTest.waiting_retry') }) }}</p>
    <div class="max-h-64 overflow-y-auto divide-y divide-gray-200 rounded border border-gray-200 dark:divide-dark-600 dark:border-dark-600">
      <details v-for="row in rows" :key="row.model" class="px-2 py-1.5 text-xs">
        <summary class="cursor-pointer">
          <span class="break-all font-medium">{{ row.model }}</span>
          <span class="ml-2" :class="statusClass(row.status)">{{ rowLabel(row) }}</span>
          <span v-if="draftModels && !draftModels.includes(row.model)" class="ml-2 text-gray-500">{{ t('admin.accounts.batchTest.removedFromDraft') }}</span>
          <span v-if="row.action" class="ml-2 text-gray-500">{{ t('admin.accounts.batchTest.action.' + row.action) }}</span>
          <span v-if="row.retry_at" class="ml-2 text-gray-500">{{ formatDateTime(row.retry_at) }}</span>
        </summary>
        <p v-if="row.reason && row.attempts?.length" class="mt-1 text-gray-500 break-all">{{ row.reason }}</p>
        <div v-if="row.attempts?.length" class="mt-1 space-y-1 pl-3">
          <div v-for="(attempt, i) in row.attempts" :key="i" class="space-y-0.5">
            <p class="break-all text-gray-500">
              #{{ i + 1 }} · {{ t('admin.accounts.batchTest.' + attempt.status) }}
              · {{ (attempt.elapsed_ms / 1000).toFixed(1) }}s · {{ formatDateTime(attempt.finished_at) }}
              <span v-if="attempt.actual_model"> · {{ attempt.actual_model }}</span>
            </p>
            <pre v-if="attempt.error" class="max-h-32 overflow-auto whitespace-pre-wrap break-all text-red-600 dark:text-red-400">{{ attempt.error }}</pre>
          </div>
        </div>
        <p v-else class="mt-1 text-gray-500">{{ row.reason || (row.status === 'skipped' ? t('admin.accounts.batchTest.notEligible') : t('admin.accounts.batchTest.noAttempt')) }}</p>
      </details>
      <p v-if="!rows.length" class="p-2 text-xs text-gray-500">{{ t('admin.scheduledTests.waitingConfiguration') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDateTime } from '@/utils/format'
import type { WhitelistTestBatch, WhitelistTestModelResult } from '@/types'

const props = defineProps<{ batch: WhitelistTestBatch; draftModels?: string[] }>()
const { t } = useI18n()
const rows = computed(() => props.batch.models || [])
const outcomeCounts = computed(() => ({
  success: rows.value.filter(row => row.status === 'success').length,
  failure: rows.value.filter(row => row.status === 'failure' && (row.attempts?.length || 0) >= 2).length,
  running: rows.value.filter(row => row.status === 'running').length,
  waiting: rows.value.filter(row => row.status === 'waiting_retry').length,
  unknown: rows.value.filter(row => row.status === 'unknown' || (row.status === 'failure' && (row.attempts?.length || 0) < 2)).length,
  skipped: rows.value.filter(row => row.status === 'skipped').length,
  pending: rows.value.filter(row => row.status === 'pending').length
}))
const completedCount = computed(() => rows.value.filter(row => ['success', 'failure', 'unknown', 'skipped'].includes(row.status)).length)
function rowLabel(row: WhitelistTestModelResult) {
  if (row.status === 'success' && (row.attempts?.length || 0) > 1) return t('admin.accounts.batchTest.retrySuccess')
  if (row.status === 'failure' && (row.attempts?.length || 0) >= 2) return t('admin.accounts.batchTest.twiceFailed')
  if (props.batch.cancelled && ['pending', 'waiting_retry'].includes(row.status)) return t('admin.accounts.batchTest.cancelled')
  return t('admin.accounts.batchTest.' + row.status)
}
function statusClass(status: string) {
  return status === 'success' ? 'text-emerald-600 dark:text-emerald-400' : status === 'failure' ? 'text-red-600 dark:text-red-400' : 'text-gray-500'
}
</script>
