<template>
  <div class="flex min-w-0 flex-wrap items-center gap-1" data-testid="quick-model-test" :data-target="target" @click.stop>
    <button type="button" class="btn btn-secondary btn-sm shrink-0 text-xs" data-testid="quick-model-test-button" :disabled="!canTest || status === 'loading' || batchBusy" :title="disabledReason" @click="start">
      {{ status === 'loading' ? t('admin.accounts.quickTest.testing', { seconds: seconds }) : status === 'idle' ? t('admin.accounts.quickTest.test') : t('admin.accounts.quickTest.retest') }}
    </button>
    <span v-if="!usingBatch && status === 'success'" class="text-xs text-emerald-600 dark:text-emerald-400" role="status" data-testid="quick-model-test-success">
      {{ t('admin.accounts.quickTest.success', { seconds }) }}
      <span v-if="actualModel && actualModel !== target" class="block break-all text-gray-500">{{ actualModel }}</span>
    </span>
    <details v-else-if="!usingBatch && status === 'error'" data-testid="quick-model-test-error" class="min-w-0 max-w-xs text-xs text-red-600 dark:text-red-400">
      <summary class="cursor-pointer break-words">{{ t('admin.accounts.quickTest.failure', { seconds }) }} · {{ error.slice(0, 64) }}{{ error.length > 64 ? '…' : '' }}</summary>
      <div class="mt-1 max-h-36 overflow-auto whitespace-pre-wrap break-all">{{ error }}</div>
    </details>
    <details v-if="usingBatch && batchResult" class="min-w-0 max-w-xs text-xs" :class="batchResult.status === 'success' ? 'text-emerald-600' : batchResult.status === 'failure' ? 'text-red-600' : 'text-gray-500'">
      <summary class="cursor-pointer break-words">{{ t('admin.accounts.batchTest.' + batchResult.status) }} <template v-if="batchResult.elapsed !== undefined">· {{ (batchResult.elapsed / 1000).toFixed(1) }}s</template></summary>
      <p v-if="batchResult.actualModel" class="break-all">{{ batchResult.actualModel }}</p>
      <p v-if="batchResult.error" class="max-h-36 overflow-auto whitespace-pre-wrap break-all">{{ batchResult.error }}</p>
      <p v-if="batchResult.text" class="max-h-36 overflow-auto whitespace-pre-wrap break-all">{{ batchResult.text }}</p>
    </details>
    <button v-if="!usingBatch && status === 'loading'" type="button" class="text-xs text-gray-500 underline" @click="cancel(true)">{{ t('common.cancel') }}</button>
    <span v-else-if="!usingBatch && status === 'cancelled'" class="text-xs text-gray-500">{{ t('admin.accounts.quickTest.cancelled') }}</span>
    <AccountTestModal v-if="showDetailed" :show="showDetailed" :account="account" :quick-selection="{ mappingKey, target, mode: detailedMode, session: detailedSession }" @close="closeDetailed" @quick-result="applyDetailedResult" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import { probeAccountText, type TextProbeResult } from '@/utils/accountTextProbe'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import { detailedAccountTestMode, quickTestUnavailable } from '@/utils/accountQuickModelTest'

const props = withDefaults(defineProps<{
  account: Account | null
  mappingKey: string
  target: string
  connectionDirty?: boolean
  active?: boolean
  batchBusy?: boolean
  batchResult?: TextProbeResult
}>(), { active: true, connectionDirty: false })

const emit = defineEmits<{ busy: [value: boolean] }>()
const { t } = useI18n()
const status = ref<'idle' | 'loading' | 'success' | 'error' | 'cancelled'>('idle')
const error = ref('')
const actualModel = ref('')
const elapsed = ref(0)
const seconds = computed(() => (elapsed.value / 1000).toFixed(1))
const showDetailed = ref(false)
let abort: AbortController | null = null
let timer: ReturnType<typeof setInterval> | null = null
let generation = 0
const detailedSession = ref(0)
let started = 0
const detailedMode = computed(() => detailedAccountTestMode(props.account?.platform, props.target))
const usingBatch = ref(false)
watch(() => props.batchResult, value => { usingBatch.value = !!value }, { immediate: true })
const disabledReason = computed(() => {
  const reason = quickTestUnavailable(props.account, props.mappingKey, props.target, props.connectionDirty)
  return reason ? t('admin.accounts.quickTest.' + reason) : ''
})
const canTest = computed(() => props.active && !disabledReason.value)
watch(() => status.value === 'loading' || showDetailed.value, value => emit('busy', value), { flush: 'sync' })

function stopClock() {
  if (timer !== null) clearInterval(timer)
  timer = null
}
function cancel(showCancelled = false) {
  generation++
  abort?.abort()
  abort = null
  stopClock()
  showDetailed.value = false
  if (showCancelled) { elapsed.value = performance.now() - started; status.value = 'cancelled' }
  else { status.value = 'idle'; error.value = ''; actualModel.value = ''; elapsed.value = 0 }
}
watch(() => [props.account?.id, props.mappingKey, props.target, props.active, props.connectionDirty], () => cancel())
onBeforeUnmount(() => { cancel(); emit('busy', false) })

function closeDetailed() { showDetailed.value = false; generation++ }
function applyDetailedResult(result: { success: boolean; elapsed: number; error?: string; model?: string; session?: number }) {
  if (!showDetailed.value || !canTest.value || result.session !== generation) return
  status.value = result.success ? 'success' : 'error'
  elapsed.value = result.elapsed
  actualModel.value = result.model || ''
  error.value = result.error || ''
}

async function start() {
  if (!canTest.value || !props.account || status.value === 'loading' || props.batchBusy) return
  usingBatch.value = false
  if (detailedMode.value !== 'text') {
    cancel()
    detailedSession.value = generation
    showDetailed.value = true
    return
  }
  cancel()
  const current = generation
  const controller = new AbortController()
  abort = controller
  status.value = 'loading'
  started = performance.now()
  timer = setInterval(() => { if (current === generation) elapsed.value = performance.now() - started }, 100)
  const accountId = props.account.id
  const mappingKey = props.mappingKey
  const target = props.target
  try {
    const result = await probeAccountText(accountId, mappingKey, props.account.platform === 'grok' ? 'text' : undefined, target, controller.signal)
    if (current !== generation) return
    actualModel.value = result.actualModel || ''
    if (result.status !== 'success') throw new Error(result.error || t('admin.accounts.quickTest.incomplete'))
    status.value = 'success'
  } catch (e) {
    if (current !== generation) return
    status.value = 'error'
    error.value = e instanceof Error ? e.message : t('common.unknownError')
  } finally {
    if (current === generation) {
      elapsed.value = performance.now() - started
      stopClock()
      abort = null
    }
  }
}
</script>
