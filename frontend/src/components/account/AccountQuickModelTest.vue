<template>
  <div class="flex min-w-0 flex-wrap items-center gap-1" data-testid="quick-model-test" :data-target="target" @click.stop>
    <button type="button" class="btn btn-secondary btn-sm shrink-0 text-xs" data-testid="quick-model-test-button" :disabled="!canTest || status === 'loading' || batchBusy" :title="disabledReason" @click="start">
      {{ status === 'loading' ? t('admin.accounts.quickTest.testing', { seconds: seconds }) : status === 'idle' ? t('admin.accounts.quickTest.test') : t('admin.accounts.quickTest.retest') }}
    </button>
    <span v-if="!usingBatch && status === 'success'" class="text-xs text-emerald-600 dark:text-emerald-400" role="status" data-testid="quick-model-test-success">
      {{ t('admin.accounts.quickTest.success', { seconds }) }}
      <span v-if="actualModel && actualModel !== target" class="block break-all text-gray-500">{{ actualModel }}</span>
    </span>
    <details v-else-if="!usingBatch && status === 'error'" data-testid="quick-model-test-error" class="min-w-0 max-w-xs text-xs" :class="notStarted ? 'text-gray-500' : 'text-red-600 dark:text-red-400'">
      <summary class="cursor-pointer break-words">{{ resultLabel }} · {{ error.slice(0, 64) }}{{ error.length > 64 ? '…' : '' }}</summary>
      <div class="mt-1 max-h-36 overflow-auto whitespace-pre-wrap break-all">{{ error }}</div>
    </details>
    <details v-if="usingBatch && batchResult" class="min-w-0 max-w-xs text-xs" :class="batchResult.status === 'success' ? 'text-emerald-600' : batchResult.status === 'failure' ? 'text-red-600' : 'text-gray-500'">
      <summary class="cursor-pointer break-words">{{ t('admin.accounts.batchTest.' + batchResult.status) }} <template v-if="batchResult.elapsed !== undefined">· {{ (batchResult.elapsed / 1000).toFixed(1) }}s</template></summary>
      <p v-if="batchResult.actualModel" class="break-all">{{ batchResult.actualModel }}</p>
      <p v-if="batchResult.error" class="max-h-36 overflow-auto whitespace-pre-wrap break-all">{{ batchResult.error }}</p>
      <p v-if="batchResult.text" class="max-h-36 overflow-auto whitespace-pre-wrap break-all">{{ batchResult.text }}</p>
    </details>
    <button v-if="!usingBatch && status === 'loading' && record?.mode === 'text'" type="button" class="text-xs text-gray-500 underline" @click="record && session.explicitCancel(record.key)">{{ t('common.cancel') }}</button>
    <span v-if="record?.result && connectionDirty" class="text-xs text-amber-600">{{ t('admin.accounts.batchTest.savedConnectionResult') }}</span>
    <AccountQuickTestHistory v-if="!injectedSession && session.detail.value" :session="session" :visible="active" :connection-dirty="connectionDirty" />
  </div>
</template>

<script setup lang="ts">
import { computed, watch, toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import type { TextProbeResult } from '@/utils/accountTextProbe'
import { detailedAccountTestMode, isSavedTestTarget, quickTestUnavailable } from '@/utils/accountQuickModelTest'
import { createAccountQuickTestSession, injectAccountQuickTestSession, quickTestKey } from '@/composables/useAccountQuickTestSession'
import AccountQuickTestHistory from './AccountQuickTestHistory.vue'

const props = withDefaults(defineProps<{
  account: Account | null; mappingKey: string; target: string; connectionDirty?: boolean; active?: boolean; batchBusy?: boolean; batchResult?: TextProbeResult; previewProtocol?: string
}>(), { active: true, connectionDirty: false })
const emit = defineEmits<{ busy: [value: boolean] }>()
const { t } = useI18n()
const injectedSession = injectAccountQuickTestSession()
const session = injectedSession ?? createAccountQuickTestSession(toRef(props, 'account'), key => t(key))
const preview = computed(() => props.previewProtocol !== undefined && !!props.account && !isSavedTestTarget(props.account, props.mappingKey, props.target))
const key = computed(() => quickTestKey(props.account?.id ?? 0, props.mappingKey, props.target, detailedAccountTestMode(props.account?.platform, props.target), preview.value))
const record = computed(() => session.records[key.value])
const status = computed(() => record.value?.requestInFlight ? 'loading' : record.value?.result ? record.value.result.status === 'success' ? 'success' : 'error' : 'idle')
const error = computed(() => record.value?.result?.error || '')
const actualModel = computed(() => record.value?.result?.actualModel || '')
const seconds = computed(() => ((record.value?.elapsed ?? 0) / 1000).toFixed(1))
const notStarted = computed(() => record.value?.result?.status === 'not_started')
const resultLabel = computed(() => {
  if (notStarted.value) return t('admin.accounts.quickTest.notStarted')
  if (record.value?.result?.status === 'unknown') return `${t('admin.accounts.batchTest.unknown')} · ${seconds.value}s`
  return t('admin.accounts.quickTest.failure', { seconds: seconds.value })
})
const usingBatch = computed(() => !!props.batchResult && (props.batchResult.status === 'running' || (!preview.value && !record.value?.result)))
const disabledReason = computed(() => {
  if (props.batchBusy) return t('admin.accounts.batchTest.running')
  const reason = quickTestUnavailable(props.account, props.mappingKey, props.target, props.connectionDirty, preview.value)
  return reason ? t('admin.accounts.quickTest.' + reason) : ''
})
const canTest = computed(() => props.active && !disabledReason.value)
watch(() => record.value?.requestInFlight ?? false, value => emit('busy', value), { flush: 'sync' })
function start() {
  if (!canTest.value || !props.account || record.value?.requestInFlight || props.batchBusy) return
  const target = session.recordFor(props.mappingKey, props.target, preview.value ? props.previewProtocol : undefined)
  if (!target) return
  if (target.mode !== 'text') session.openDetailed(target)
  else void session.startText(target)
}
</script>
