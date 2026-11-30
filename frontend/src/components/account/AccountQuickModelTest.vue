<template>
  <div class="flex min-w-0 flex-wrap items-center gap-1" data-testid="quick-model-test" :data-target="target" @click.stop>
    <button type="button" class="btn btn-secondary btn-sm shrink-0 text-xs" data-testid="quick-model-test-button" :disabled="!canTest || status === 'loading'" :title="disabledReason" @click="start">
      {{ status === 'loading' ? t('admin.accounts.quickTest.testing', { seconds: seconds }) : status === 'idle' ? t('admin.accounts.quickTest.test') : t('admin.accounts.quickTest.retest') }}
    </button>
    <span v-if="status === 'success'" class="text-xs text-emerald-600 dark:text-emerald-400" role="status" data-testid="quick-model-test-success">
      {{ t('admin.accounts.quickTest.success', { seconds }) }}
      <span v-if="actualModel && actualModel !== target" class="block break-all text-gray-500">{{ actualModel }}</span>
    </span>
    <details v-else-if="status === 'error'" data-testid="quick-model-test-error" class="min-w-0 max-w-xs text-xs text-red-600 dark:text-red-400">
      <summary class="cursor-pointer break-words">{{ t('admin.accounts.quickTest.failure', { seconds }) }} · {{ error.slice(0, 64) }}{{ error.length > 64 ? '…' : '' }}</summary>
      <div class="mt-1 max-h-36 overflow-auto whitespace-pre-wrap break-all">{{ error }}</div>
    </details>
    <button v-if="status === 'loading'" type="button" class="text-xs text-gray-500 underline" @click="cancel(true)">{{ t('common.cancel') }}</button>
    <span v-else-if="status === 'cancelled'" class="text-xs text-gray-500">{{ t('admin.accounts.quickTest.cancelled') }}</span>
    <AccountTestModal v-if="showDetailed" :show="showDetailed" :account="account" :quick-selection="{ mappingKey, target, mode: detailedMode, session: detailedSession }" @close="closeDetailed" @quick-result="applyDetailedResult" />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import { buildApiUrl } from '@/api/client'
import { ADMIN_UI_REQUEST_HEADER } from '@/api/adminUIRequest'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
import { detailedAccountTestMode, isSavedTestTarget } from '@/utils/accountQuickModelTest'

const props = withDefaults(defineProps<{
  account: Account | null
  mappingKey: string
  target: string
  connectionDirty?: boolean
  active?: boolean
}>(), { active: true, connectionDirty: false })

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
const disabledReason = computed(() => {
  if (props.account?.platform === 'typesafe' || (props.account?.platform === 'grok' && props.target.toLowerCase() === 'grok-web-search') || (detailedMode.value === 'video' && props.account?.platform !== 'grok') || detailedMode.value === 'tts' || detailedMode.value === 'realtime') return t('admin.accounts.quickTest.unsupported')
  if (props.connectionDirty || !props.account || !isSavedTestTarget(props.account, props.mappingKey, props.target)) return t('admin.accounts.quickTest.saveFirst')
  return ''
})
const canTest = computed(() => props.active && !disabledReason.value)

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
onBeforeUnmount(() => cancel())

function closeDetailed() { showDetailed.value = false; generation++ }
function applyDetailedResult(result: { success: boolean; elapsed: number; error?: string; model?: string; session?: number }) {
  if (!showDetailed.value || !canTest.value || result.session !== generation) return
  status.value = result.success ? 'success' : 'error'
  elapsed.value = result.elapsed
  actualModel.value = result.model || ''
  error.value = result.error || ''
}

async function start() {
  if (!canTest.value || !props.account || status.value === 'loading') return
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
  let reader: ReadableStreamDefaultReader<Uint8Array> | undefined
  let complete = false
  try {
    const response = await fetch(buildApiUrl(`/admin/accounts/${accountId}/test`), {
      method: 'POST',
      headers: { Authorization: `Bearer ${localStorage.getItem('auth_token')}`, 'Content-Type': 'application/json', [ADMIN_UI_REQUEST_HEADER]: '1' },
      body: JSON.stringify({ model_id: mappingKey, mapping_target: target, ...(props.account.platform === 'grok' ? { mode: 'text' } : {}) }),
      signal: controller.signal,
    })
    if (!response.ok) {
      const message = await response.json().catch(() => null)
      throw new Error(message?.message || `HTTP ${response.status}`)
    }
    reader = response.body?.getReader()
    if (!reader) throw new Error(t('admin.accounts.quickTest.incomplete'))
    const decoder = new TextDecoder()
    let buffer = ''
    const handleLine = (line: string) => {
      if (current !== generation || complete || !line.startsWith('data:')) return
      const event = JSON.parse(line.slice(5).trim()) as { type: string; model?: string; success?: boolean; error?: string }
      if (event.type === 'test_start' && event.model) actualModel.value = event.model
      if (event.type === 'error' || (event.type === 'test_complete' && !event.success)) {
        throw new Error(event.error || t('admin.accounts.testFailed'))
      }
      if (event.type === 'test_complete' && event.success) complete = true
    }
    while (current === generation && !complete) {
      const { done, value } = await reader.read()
      if (done) {
        buffer += decoder.decode()
        if (buffer.trim()) handleLine(buffer.trim())
        break
      }
      buffer += decoder.decode(value, { stream: true })
      const lines = buffer.split('\n')
      buffer = lines.pop() || ''
      for (const line of lines) handleLine(line.trimEnd())
    }
    if (current !== generation) return
    if (!complete) throw new Error(t('admin.accounts.quickTest.incomplete'))
    status.value = 'success'
  } catch (e) {
    if (current !== generation) return
    status.value = 'error'
    error.value = e instanceof Error ? e.message : t('common.unknownError')
  } finally {
    if (reader) void reader.cancel().catch(() => undefined)
    if (current === generation) {
      elapsed.value = performance.now() - started
      stopClock()
      abort = null
    }
  }
}
</script>
