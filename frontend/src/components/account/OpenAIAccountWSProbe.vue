<template>
  <div class="mt-3 space-y-2">
    <div class="flex flex-wrap items-end gap-2">
      <div class="min-w-0 flex-1">
        <label class="input-label">{{ t('admin.accounts.openai.wsProbeModel') }}</label>
        <input
          v-model="model"
          class="input"
          data-testid="openai-ws-probe-model"
          :placeholder="t('admin.accounts.openai.wsProbeDefaultModel')"
          :disabled="running"
        />
      </div>
      <button
        type="button"
        class="btn btn-secondary"
        data-testid="openai-ws-probe-start"
        :disabled="connectionDirty || !active || !accountId"
        @click="running ? cancel() : start()"
      >{{ running ? t('common.cancel') : t('admin.accounts.openai.wsProbeTest') }}</button>
    </div>
    <p class="input-hint">
      {{ t(connectionDirty ? 'admin.accounts.openai.wsProbeSaveFirst' : 'admin.accounts.openai.wsProbeHint') }}
    </p>
    <div v-if="result" class="space-y-1 text-sm" role="status" data-testid="openai-ws-probe-result">
      <p :class="result.status === 'success' ? 'text-green-600 dark:text-green-400' : result.status === 'failure' ? 'text-red-600 dark:text-red-400' : 'text-gray-500 dark:text-gray-400'">
        {{ t(result.status === 'success' ? 'admin.accounts.openai.wsProbeSuccess' : result.status === 'failure' ? 'admin.accounts.openai.wsProbeFailure' : 'admin.accounts.openai.wsProbeUnknown') }}
      </p>
      <p v-if="result.actualModel" class="break-all text-xs text-gray-500">{{ result.actualModel }}</p>
      <p v-if="result.text" class="whitespace-pre-wrap break-words text-gray-600 dark:text-gray-300">{{ result.text }}</p>
      <p v-if="result.error" class="whitespace-pre-wrap break-words text-red-600 dark:text-red-400">{{ result.error }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { probeAccountText, type TextProbeResult } from '@/utils/accountTextProbe'

const props = defineProps<{
  accountId?: number
  active: boolean
  connectionDirty: boolean
}>()

const { t } = useI18n()
const model = ref('')
const running = ref(false)
const result = ref<TextProbeResult | null>(null)
let controller: AbortController | undefined

function reset() {
  controller?.abort()
  controller = undefined
  running.value = false
  result.value = null
}

function cancel() {
  reset()
  result.value = { status: 'unknown', text: t('admin.accounts.openai.wsProbeStopped') }
}

async function start() {
  if (!props.accountId || !props.active || props.connectionDirty || running.value) return
  const request = new AbortController()
  controller = request
  running.value = true
  result.value = null
  try {
    const response = await probeAccountText(props.accountId, model.value.trim(), 'responses_ws', undefined, request.signal)
    if (controller === request) result.value = response
  } catch {
    if (controller === request) result.value = { status: 'unknown', text: t('admin.accounts.openai.wsProbeRequestFailed') }
  } finally {
    if (controller === request) {
      controller = undefined
      running.value = false
    }
  }
}

watch([() => props.accountId, () => props.active], () => {
  reset()
  model.value = ''
}, { flush: 'sync' })
watch([() => props.connectionDirty, model], reset, { flush: 'sync' })
onBeforeUnmount(reset)
</script>
