<template>
  <details class="min-w-0 max-w-full text-xs" data-testid="whitelist-model-batch-result" :data-model="model" @click.stop>
    <summary class="cursor-pointer break-all" :class="statusClass">
      <span v-if="showModel" class="mr-1 font-medium">{{ model }}</span>
      {{ label }}
      <span v-if="removed" class="ml-1 text-gray-500">{{ t('admin.accounts.batchTest.removedFromDraft') }}</span>
      <span v-if="row?.action" class="ml-1 text-gray-500">{{ t('admin.accounts.batchTest.action.' + row.action) }}</span>
      <span v-if="row?.retry_at" class="ml-1 text-gray-500">{{ formatDateTime(row.retry_at) }}</span>
    </summary>
    <template v-if="immediate">
      <p v-if="immediate.actualModel || immediate.elapsed !== undefined" class="mt-1 break-all text-gray-500">
        {{ immediate.actualModel }} <span v-if="immediate.elapsed !== undefined">{{ (immediate.elapsed / 1000).toFixed(1) }}s</span>
      </p>
      <pre v-if="immediate.text" class="max-h-32 overflow-auto whitespace-pre-wrap break-all">{{ immediate.text }}</pre>
      <p v-if="immediate.notStartedReason === 'preview_unavailable'" class="mt-1 text-gray-500">{{ t('admin.accounts.batchTest.control.draftRouteUnavailable') }}</p>
      <pre v-if="immediate.error" class="max-h-32 overflow-auto whitespace-pre-wrap break-all text-red-600 dark:text-red-400">{{ immediate.error }}</pre>
      <p v-if="immediate.elapsed === undefined && !immediate.error" class="mt-1 text-gray-500">{{ t('admin.accounts.batchTest.noAttempt') }}</p>
    </template>
    <template v-else-if="row">
      <p v-if="rowReason" class="mt-1 break-all text-gray-500">{{ rowReason }}</p>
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
      <p v-else-if="!rowReason" class="mt-1 text-gray-500">{{ t(row.status === 'skipped' ? 'admin.accounts.batchTest.notEligible' : 'admin.accounts.batchTest.noAttempt') }}</p>
    </template>
  </details>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDateTime } from '@/utils/format'
import type { WhitelistTestModelResult } from '@/types'
import type { TextProbeResult } from '@/utils/accountTextProbe'

const props = defineProps<{
  model: string; row?: WhitelistTestModelResult; immediate?: TextProbeResult
  cancelled?: boolean; showModel?: boolean; removed?: boolean
}>()
const { t } = useI18n()
const status = computed(() => props.row?.status ?? props.immediate?.status ?? 'pending')
const rowReason = computed(() => {
  if (props.row?.reason_code === 'draft_preview_protocol_unknown') return t('admin.accounts.batchTest.draftProtocolUnknown')
  if (props.row?.reason_code === 'draft_model_unsupported') return t('admin.accounts.batchTest.draftModelUnsupported')
  return props.row?.reason
})
const label = computed(() => {
  const attempts = props.row?.attempts?.length ?? 0
  if (status.value === 'success' && attempts > 1) return t('admin.accounts.batchTest.retrySuccess')
  if (status.value === 'failure' && attempts >= 2) return t('admin.accounts.batchTest.twiceFailed')
  if (props.row && props.cancelled && ['pending', 'waiting_retry'].includes(status.value)) return t('admin.accounts.batchTest.cancelled')
  if (props.immediate?.notStartedReason) return t('admin.accounts.batchTest.notDispatched')
  return t('admin.accounts.batchTest.' + status.value)
})
const statusClass = computed(() => status.value === 'success' ? 'text-emerald-600 dark:text-emerald-400' : status.value === 'failure' ? 'text-red-600 dark:text-red-400' : 'text-gray-500')
</script>
