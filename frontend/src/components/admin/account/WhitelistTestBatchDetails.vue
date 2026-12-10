<template>
  <div class="min-w-0 space-y-2" data-testid="whitelist-test-batch-details">
    <p class="text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.accounts.batchTest.startedAt', { time: formatDateTime(batch.started_at) }) }}
      · {{ t('admin.accounts.batchTest.completed', { done: completedCount, total: rows.length }) }}
      <span v-if="!rows.some(row => row.status !== 'skipped')"> · {{ t('admin.scheduledTests.waitingConfiguration') }}</span>
      <span v-if="batch.cancelled"> · {{ t('admin.accounts.batchTest.stopReason.' + (batch.stop_reason || 'legacy')) }}</span>
    </p>
    <p class="text-xs text-gray-500" data-testid="whitelist-outcome-counts">{{ t('admin.accounts.batchTest.roundConcurrency', { count: batch.concurrency ?? 1 }) }} · {{ t('admin.accounts.batchTest.outcomeCounts', { ...outcomeCounts, retryLabel: t(batch.cancelled ? 'admin.accounts.batchTest.notRetested' : 'admin.accounts.batchTest.waiting_retry') }) }}</p>
    <div v-if="!summaryOnly" class="max-h-64 overflow-y-auto divide-y divide-gray-200 rounded border border-gray-200 dark:divide-dark-600 dark:border-dark-600">
      <WhitelistTestModelDetails v-for="row in rows" :key="row.model" :model="row.model" :row="row" :cancelled="batch.cancelled" show-model class="px-2 py-1.5" />
      <p v-if="!rows.length" class="p-2 text-xs text-gray-500">{{ t('admin.scheduledTests.waitingConfiguration') }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDateTime } from '@/utils/format'
import type { WhitelistTestBatch } from '@/types'
import WhitelistTestModelDetails from './WhitelistTestModelDetails.vue'

const props = defineProps<{ batch: WhitelistTestBatch; summaryOnly?: boolean }>()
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
</script>
