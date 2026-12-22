<template>
  <div class="mt-3 space-y-2">
    <div class="flex flex-wrap items-end gap-2">
      <div class="min-w-0 flex-1">
        <label class="input-label">{{ t('admin.accounts.openai.wsProbeModel') }}</label>
        <Select
          v-model="model"
          data-testid="openai-ws-probe-model"
          :options="modelOptions"
          :placeholder="t('admin.accounts.openai.wsProbeDefaultModel')"
          :search-placeholder="t('admin.accounts.enterCustomModelName')"
          :creatable-prefix="t('admin.accounts.customModelName')"
          :aria-label="t('admin.accounts.openai.wsProbeModel')"
          :disabled="running"
          searchable
          creatable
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
      <p v-if="displayText" class="whitespace-pre-wrap break-words text-gray-600 dark:text-gray-300">{{ displayText }}</p>
      <div v-if="result.wsHandshake" class="space-y-1 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <p class="font-medium" :class="result.wsHandshake.connected ? 'text-green-600 dark:text-green-400' : 'text-red-600 dark:text-red-400'">
          {{ t(result.wsHandshake.connected ? 'admin.accounts.openai.wsProbeHandshakeSuccess' : 'admin.accounts.openai.wsProbeHandshakeFailure') }}
        </p>
        <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
          <template v-for="row in handshakeRows" :key="row.label">
            <dt class="text-gray-500 dark:text-gray-400">{{ row.label }}</dt>
            <dd class="min-w-0 break-words text-gray-700 dark:text-gray-200">{{ row.value }}</dd>
          </template>
        </dl>
        <p v-if="result.wsHandshake.connected && result.wsHandshake.max_message_bytes !== undefined" class="input-hint">
          {{ t('admin.accounts.openai.wsProbeMaxMessageHint') }}
        </p>
      </div>
      <div v-if="result.wsGeneration" class="space-y-1 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <p class="font-medium">{{ t('admin.accounts.openai.wsProbeGeneration') }}</p>
        <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
          <template v-for="row in generationRows" :key="row.label">
            <dt class="text-gray-500 dark:text-gray-400">{{ row.label }}</dt>
            <dd class="min-w-0 break-words text-gray-700 dark:text-gray-200">{{ row.value }}</dd>
          </template>
        </dl>
      </div>
      <div v-for="section in rateSections" :key="section.label" class="space-y-1 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <p class="font-medium">{{ section.label }}</p>
        <dl class="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 text-xs">
          <template v-for="row in section.rows" :key="row.label">
            <dt class="text-gray-500 dark:text-gray-400">{{ row.label }}</dt>
            <dd class="min-w-0 break-words text-gray-700 dark:text-gray-200">{{ row.value }}</dd>
          </template>
        </dl>
      </div>
      <p v-if="result.error" class="whitespace-pre-wrap break-words text-red-600 dark:text-red-400">{{ result.error }}</p>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Select from '@/components/common/Select.vue'
import { probeAccountText, type TextProbeResult, type WSProbeRateLimits } from '@/utils/accountTextProbe'

const props = defineProps<{
  accountId?: number
  /** Text models from the saved account whitelist, in whitelist order. */
  models?: string[]
  active: boolean
  connectionDirty: boolean
}>()

const { t } = useI18n()
// Newest GPT version first; other names follow in whitelist order.
function modelVersion(name: string) {
  const match = /(?:^|\/)gpt-(\d+)(?:\.(\d+))?/i.exec(name)
  return match ? Number(match[1]) * 1000 + Number(match[2] ?? 0) : -1
}
const sortedModels = computed(() => [...(props.models ?? [])].sort((a, b) => modelVersion(b) - modelVersion(a)))
const modelOptions = computed(() => sortedModels.value.map(value => ({ value, label: value })))
const pickedModel = ref<string | null>(null)
const model = computed({
  get: () => pickedModel.value ?? sortedModels.value[0] ?? '',
  set: (value: string) => { pickedModel.value = value }
})
const running = ref(false)
const result = ref<TextProbeResult | null>(null)
let controller: AbortController | undefined

const label = (key: string) => t(`admin.accounts.openai.wsProbe${key}`)
const displayText = computed(() => {
  const text = result.value?.text
  // The original content event still establishes handshake success for older
  // consumers. The structured result already displays the same fact here.
  return result.value?.wsHandshake?.connected ? text?.replace(/^WS 握手成功\n/, '') : text
})

type DetailRow = { label: string; value: string }
function addRow(rows: DetailRow[], key: string, value: string | number | undefined, suffix = '') {
  if (value !== undefined && value !== '') rows.push({ label: label(key), value: `${value}${suffix}` })
}

const handshakeRows = computed(() => {
  const handshake = result.value?.wsHandshake
  const rows: DetailRow[] = []
  if (!handshake) return rows
  addRow(rows, 'HTTPStatus', handshake.http_status ?? label('UnknownValue'))
  addRow(rows, 'Elapsed', handshake.elapsed_ms, ' ms')
  if (handshake.connected) {
    const bytes = handshake.max_message_bytes
    addRow(rows, 'MaxMessage', bytes === undefined ? label('UnknownValue') : `${bytes.toLocaleString()} bytes (${(bytes / 1048576).toLocaleString(undefined, { maximumFractionDigits: 6 })} MiB)`)
    addRow(rows, 'Compression', handshake.compression || label('NotNegotiated'))
    addRow(rows, 'Subprotocol', handshake.subprotocol || label('NotNegotiated'))
  }
  addRow(rows, 'RequestID', handshake.request_id)
  return rows
})

const generationRows = computed(() => {
  const generation = result.value?.wsGeneration
  const rows: DetailRow[] = []
  if (!generation) return rows
  addRow(rows, 'Elapsed', generation.elapsed_ms, ' ms')
  if (generation.reported_model !== result.value?.actualModel) addRow(rows, 'ReportedModel', generation.reported_model)
  if (generation.close_code !== undefined) {
    addRow(rows, 'CloseCode', generation.close_code)
    addRow(rows, 'CloseReason', generation.close_reason)
  }
  addRow(rows, 'InputTokens', generation.usage?.input_tokens)
  addRow(rows, 'OutputTokens', generation.usage?.output_tokens)
  addRow(rows, 'CachedTokens', generation.usage?.cache_read_input_tokens)
  return rows
})

function rateRows(rates: WSProbeRateLimits): DetailRow[] {
  const rows: DetailRow[] = []
  const codex = rates.codex
  addRow(rows, 'MeteredLimit', rates.metered_limit)
  addRow(rows, 'PrimaryUsed', codex?.primary_used_percent, '%')
  addRow(rows, 'PrimaryWindow', codex?.primary_window_minutes, ' min')
  addRow(rows, 'PrimaryReset', codex?.primary_reset_after_seconds === undefined
    ? rates.primary_reset_at === undefined ? undefined : new Date(rates.primary_reset_at * 1000).toLocaleString()
    : `${codex.primary_reset_after_seconds} s`)
  addRow(rows, 'SecondaryUsed', codex?.secondary_used_percent, '%')
  addRow(rows, 'SecondaryWindow', codex?.secondary_window_minutes, ' min')
  addRow(rows, 'SecondaryReset', codex?.secondary_reset_after_seconds === undefined
    ? rates.secondary_reset_at === undefined ? undefined : new Date(rates.secondary_reset_at * 1000).toLocaleString()
    : `${codex.secondary_reset_after_seconds} s`)
  addRow(rows, 'OverflowRatio', codex?.primary_over_secondary_percent, '%')
  addRow(rows, 'RequestLimit', rates.requests?.limit)
  addRow(rows, 'RequestRemaining', rates.requests?.remaining)
  addRow(rows, 'RequestReset', rates.requests?.reset_at ? new Date(rates.requests.reset_at).toLocaleString() : undefined)
  addRow(rows, 'TokenLimit', rates.tokens?.limit)
  addRow(rows, 'TokenRemaining', rates.tokens?.remaining)
  addRow(rows, 'TokenReset', rates.tokens?.reset_at ? new Date(rates.tokens.reset_at).toLocaleString() : undefined)
  if (rates.retry_after_ms !== undefined) addRow(rows, 'RetryAfter', rates.retry_after_ms, ' ms')
  else addRow(rows, 'RetryAfter', rates.retry_after_seconds, ' s')
  addRow(rows, 'HasCredits', rates.has_credits === undefined ? undefined : t(rates.has_credits ? 'common.yes' : 'common.no'))
  addRow(rows, 'UnlimitedCredits', rates.unlimited_credits === undefined ? undefined : t(rates.unlimited_credits ? 'common.yes' : 'common.no'))
  addRow(rows, 'CreditBalance', rates.credit_balance)
  return rows
}

const rateSections = computed(() => {
  const sources = [
    { key: 'HandshakeRates', rates: result.value?.wsHandshake?.rate_limits },
    { key: 'MetadataRates', rates: result.value?.wsGeneration?.metadata_rate_limits },
    { key: 'CodexRates', rates: result.value?.wsGeneration?.codex_rate_limits }
  ]
  return sources.flatMap(({ key, rates }) => {
    if (!rates) return []
    const rows = rateRows(rates)
    return rows.length ? [{ label: label(key), rows }] : []
  })
})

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
  pickedModel.value = null
}, { flush: 'sync' })
watch([() => props.connectionDirty, model], reset, { flush: 'sync' })
onBeforeUnmount(reset)
</script>
