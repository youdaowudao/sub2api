<template>
  <section ref="card" class="card" data-testid="ws-ingress-settings">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t(key + 'title') }}</h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t(key + 'description') }}</p>
    </div>
    <div v-if="!config" class="p-6 text-sm text-gray-500">{{ t(key + 'unavailable') }}</div>
    <div v-else class="space-y-5 p-6 text-sm">
      <p v-if="config.config_state === 'degraded'" role="alert" class="rounded-md bg-amber-50 p-3 text-amber-800 dark:bg-amber-900/20 dark:text-amber-200">{{ t(key + 'degraded') }}</p>
      <div class="flex items-start justify-between gap-3">
        <div>
          <label class="input-label">{{ t(key + 'enabled') }}</label>
          <p class="text-xs text-gray-500">{{ t(key + 'enabledHint') }}</p>
          <p class="mt-1 text-xs text-gray-500">{{ t(key + 'effective', { value: config.effective.enabled ? t(key + 'on') : t(key + 'off') }) }}</p>
          <button v-if="draft.enabled !== null" type="button" :disabled="saving" class="mt-1 text-xs text-primary-600 hover:underline" @click="draft.enabled = null">{{ t(key + 'inherit') }}</button>
        </div>
        <Toggle :model-value="draft.enabled ?? config.deployment.enabled" :aria-label="t(key + 'enabled')" :disabled="saving" @update:model-value="draft.enabled = $event" />
      </div>
      <div class="space-y-2">
        <label for="ws-budget-mode" class="input-label">{{ t(key + 'budget') }}</label>
        <select id="ws-budget-mode" v-model="draft.budget_mode" class="input max-w-xs" :disabled="saving || config.deployment.budget_bytes === 0" @change="onBudgetModeChange">
          <option value="inherit">{{ t(key + 'inherit') }} ({{ budgetMode(config.deployment.budget_mode) }} · {{ formatMiB(config.deployment.budget_bytes) }})</option>
          <option value="auto">{{ t(key + 'automatic') }} ({{ formatMiB(config.automatic_budget_bytes) }})</option>
          <option value="manual" :disabled="config.manual_budget_max_bytes === 0">{{ t(key + 'manual') }}</option>
        </select>
        <div v-if="draft.budget_mode === 'manual'" class="flex items-center gap-2">
          <input id="ws-budget-mib" v-model="budgetMiB" type="number" @keydown.enter.prevent :min="expandedSettings ? 1 : 1024" :max="Math.floor(config.manual_budget_max_bytes / MiB)" step="1" class="input max-w-xs" :disabled="saving" :aria-label="t(key + 'budget')" />
          <span>MiB</span>
        </div>
        <p class="text-xs text-gray-500">{{ t(key + 'budgetHint') }}</p>
        <p class="text-xs text-gray-500">{{ t(key + 'effective', { value: budgetMode(config.effective.budget_mode) + ' · ' + formatMiB(config.effective.budget_bytes) }) }}<span v-if="!expandedSettings"> · {{ t(key + 'wsHalf') }}</span></p>
        <template v-if="expandedSettings && config.deployment.budget_bytes > 0">
          <div class="flex flex-wrap gap-2">
            <button type="button" class="btn btn-secondary btn-sm" :disabled="saving" @click="preset(false)">{{ t(key + 'defaultPreset') }}</button>
            <button type="button" class="btn btn-secondary btn-sm" :disabled="saving || config.manual_budget_max_bytes < 6144 * MiB" @click="preset(true)">{{ t(key + 'largePreset') }}</button>
          </div>
          <p v-if="config.manual_budget_max_bytes < 6144 * MiB" class="text-xs text-gray-500">{{ t(key + 'largeUnavailable') }}</p>
          <div class="grid gap-3 sm:grid-cols-3">
            <div v-for="field in innerBudgets" :key="field.key">
              <label :for="field.key" class="input-label">{{ t(key + field.label) }}</label>
              <input :id="field.key" v-model.number="quotaDraft[field.key]" type="number" min="1" step="1" class="input" :placeholder="formatMiB(config.effective[field.key] ?? 0)" :disabled="saving" @input="quotaTouched[field.key] = true" />
              <p class="mt-1 text-xs text-gray-500">{{ t(key + 'effective', { value: formatMiB(config.effective[field.key] ?? 0) }) }}</p>
            </div>
          </div>
          <p class="text-xs text-gray-500">{{ t(key + 'quotaHint') }}</p>
          <p class="text-xs text-gray-500">{{ t(key + 'httpRemaining', { value: formatMiB(config.effective.budget_bytes - (config.effective.ws_budget_bytes ?? 0)) }) }}</p>
          <p v-if="config.manual_budget_max_bytes > 0 && config.effective.budget_bytes > config.manual_budget_max_bytes" class="text-xs text-amber-600">{{ t(key + 'fixedDefaultAboveRange') }}</p>
          <p v-if="(config.effective.ws_user_budget_bytes ?? 0) > (config.effective.ws_budget_bytes ?? 0) - (config.effective.ws_connection_budget_bytes ?? 0)" class="text-xs text-amber-600">{{ t(key + 'legacyIsolation') }}</p>
        </template>
        <p v-if="config.deployment.budget_bytes === 0" class="text-xs text-amber-600">{{ t(key + 'disabledGuard') }}</p>
        <p v-else-if="config.manual_budget_max_bytes === 0" class="text-xs text-gray-500">{{ t(key + 'unknownMemory') }}</p>
        <p v-else class="text-xs text-gray-500">{{ t(key + 'budgetRange', { max: Math.floor(config.manual_budget_max_bytes / MiB) }) }}</p>
      </div>
      <div class="grid gap-4 sm:grid-cols-2">
        <div>
          <label for="ws-first-timeout" class="input-label">{{ t(key + 'timeout') }}</label>
          <input id="ws-first-timeout" v-model="timeout" type="number" @keydown.enter.prevent min="1" max="120" step="1" class="input" :placeholder="String(config.deployment.first_message_timeout_seconds)" :disabled="saving" />
          <p class="mt-1 text-xs text-gray-500">{{ t(key + 'inheritNumber', { value: config.deployment.first_message_timeout_seconds, current: config.effective.first_message_timeout_seconds }) }}</p>
        </div>
        <div>
          <label for="ws-message-mib" class="input-label">{{ t(key + 'messageLimit') }}</label>
          <input id="ws-message-mib" v-model="messageMiB" type="number" @keydown.enter.prevent min="1" :max="messageMaxMiB" step="1" class="input" :placeholder="String(config.deployment.client_read_limit_bytes / MiB)" :disabled="saving" />
          <p class="mt-1 text-xs text-gray-500">{{ t(key + 'inheritNumber', { value: config.deployment.client_read_limit_bytes / MiB, current: config.effective.client_read_limit_bytes / MiB }) }}</p>
          <div v-if="expandedSettings" class="mt-2 flex flex-wrap gap-1">
            <button v-for="size in messagePresets" :key="size" type="button" class="btn btn-secondary btn-sm" :disabled="saving || size > messageMaxMiB" @click="messageMiB = size">{{ size }} MiB</button>
          </div>
          <p v-if="expandedSettings" class="text-xs text-gray-500">{{ t(key + 'readCapacityHint') }}</p>
        </div>
        <div>
          <label for="ws-key-limit" class="input-label">{{ t(key + 'keyLimit') }}</label>
          <select v-if="expandedSettings" id="ws-key-mode" v-model="keyMode" class="input mb-2" :disabled="saving || config.deployment.max_ingress_connections_per_api_key === 0">
            <option value="inherit">{{ t(key + 'inherit') }}</option>
            <option value="auto">{{ t(key + 'followConcurrency') }}</option>
            <option value="fixed">{{ t(key + 'manual') }}</option>
          </select>
          <input v-if="!expandedSettings || keyMode === 'fixed'" id="ws-key-limit" v-model="keyLimit" type="number" @keydown.enter.prevent min="1" :max="expandedSettings ? Number.MAX_SAFE_INTEGER : 64" step="1" class="input" :placeholder="String(config.deployment.max_ingress_connections_per_api_key)" :disabled="saving || config.deployment.max_ingress_connections_per_api_key === 0" />
          <div v-if="expandedSettings && keyMode === 'fixed'" class="mt-2 flex flex-wrap gap-1">
            <button v-for="count in [64, 128, 256, 512, 1024]" :key="count" type="button" class="btn btn-secondary btn-sm" :disabled="saving || config.deployment.max_ingress_connections_per_api_key === 0" @click="keyLimit = count">{{ count }}</button>
          </div>
          <p v-if="expandedSettings" class="text-xs text-gray-500">{{ t(key + 'keyModeHint') }}</p>
          <p v-if="config.deployment.max_ingress_connections_per_api_key === 0" class="mt-1 text-xs text-amber-600">{{ t(key + 'disabledGuard') }}</p>
          <p v-else-if="config.effective.key_connection_follow_user_concurrency" class="mt-1 text-xs text-gray-500">{{ t(key + 'effective', { value: t(key + 'followConcurrency') }) }}</p>
          <p v-else class="mt-1 text-xs text-gray-500">{{ t(key + 'inheritNumber', { value: config.deployment.max_ingress_connections_per_api_key, current: config.effective.max_ingress_connections_per_api_key }) }}</p>
        </div>
      </div>
      <p class="text-xs text-gray-500">{{ t(key + 'newConnectionsHint') }}</p>
      <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <div class="flex flex-wrap items-center justify-between gap-2">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="resetToDeployment">{{ t(key + 'inherit') }}</button>
        <button type="button" data-testid="ws-settings-save" class="btn btn-primary" :disabled="saving || !canSave" @click="save">{{ saving ? t('common.saving') : t('common.save') }}</button>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api'
import type { WSIngressConfigView, WSIngressOverrides } from '@/api/admin/settings'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores'

const props = defineProps<{ config: WSIngressConfigView | null }>()
const emit = defineEmits<{ saved: [view: WSIngressConfigView] }>()
const { t } = useI18n()
const appStore = useAppStore()
const key = 'admin.settings.wsIngress.'
const card = ref<HTMLElement | null>(null)
const MiB = 1024 * 1024
const defaults = (): WSIngressOverrides => ({
  enabled: null, budget_mode: 'inherit', budget_bytes: null,
  first_message_timeout_seconds: null, client_read_limit_bytes: null,
  max_ingress_connections_per_api_key: null
})
const draft = ref<WSIngressOverrides>(defaults())
const budgetMiB = ref<string | number>('')
const timeout = ref<string | number>('')
const messageMiB = ref<string | number>('')
const keyLimit = ref<string | number>('')
const keyMode = ref<'inherit' | 'auto' | 'fixed'>('inherit')
const expandedSettings = computed(() => props.config?.default_ws_budget_bytes !== undefined)
const innerBudgets = [
  { key: 'ws_budget_bytes', label: 'wsBudget' },
  { key: 'ws_connection_budget_bytes', label: 'connectionBudget' },
  { key: 'ws_user_budget_bytes', label: 'userBudget' }
] as const
type QuotaKey = typeof innerBudgets[number]['key']
const quotaDraft = ref<Record<QuotaKey, string | number>>({ ws_budget_bytes: '', ws_connection_budget_bytes: '', ws_user_budget_bytes: '' })
const quotaTouched = ref<Record<QuotaKey, boolean>>({ ws_budget_bytes: false, ws_connection_budget_bytes: false, ws_user_budget_bytes: false })
const messagePresets = computed(() => Array.from(new Set([64, 128, 192, 256, Math.floor((props.config?.http_body_limit_bytes ?? 0) / MiB)])).filter(n => n > 0))
const messageMaxMiB = computed(() => {
  if (!expandedSettings.value || !props.config) return 64
  const config = props.config
  if (config.effective.budget_bytes === 0) return Math.floor((config.message_limit_max_bytes ?? 64 * MiB) / MiB)
  const budgetEdited = draft.value.budget_mode !== config.overrides.budget_mode ||
    (draft.value.budget_mode === 'manual' && Number(budgetMiB.value) * MiB !== config.overrides.budget_bytes)
  const untouched = innerBudgets.every(field => !quotaTouched.value[field.key] &&
    (quotaDraft.value[field.key] === '' || Number(quotaDraft.value[field.key]) * MiB === config.effective[field.key]))
  if (!budgetEdited && untouched && config.message_limit_max_bytes != null) return Math.floor(config.message_limit_max_bytes / MiB)

  const total = draft.value.budget_mode === 'manual' ? Number(budgetMiB.value) * MiB :
    draft.value.budget_mode === 'auto' ? config.automatic_budget_bytes : config.deployment.budget_bytes
  const ws = quotaDraft.value.ws_budget_bytes !== '' ? Number(quotaDraft.value.ws_budget_bytes) * MiB :
    draft.value.budget_mode === 'auto' ? config.default_ws_budget_bytes ?? total / 2 :
    draft.value.budget_mode === 'manual' ? total / 2 : config.deployment.ws_budget_bytes ?? total / 2
  // Inherited S/U depend on the selected message size. Use the largest
  // possible connection share while editing; the server validates the actual
  // joint limits on the single settings save.
  const connection = quotaDraft.value.ws_connection_budget_bytes !== '' ? Number(quotaDraft.value.ws_connection_budget_bytes) * MiB : ws / 2
  const user = quotaDraft.value.ws_user_budget_bytes !== '' ? Number(quotaDraft.value.ws_user_budget_bytes) * MiB : ws
  return Math.max(0, Math.floor((Math.min(total, ws, connection, user) - 265) / (2 * MiB + 24)))
})
const saving = ref(false)
const error = ref('')

function apply(o: WSIngressOverrides) {
  draft.value = { ...o }
  budgetMiB.value = o.budget_bytes === null ? '' : o.budget_bytes / MiB
  timeout.value = o.first_message_timeout_seconds ?? ''
  messageMiB.value = o.client_read_limit_bytes === null ? '' : o.client_read_limit_bytes / MiB
  keyLimit.value = o.max_ingress_connections_per_api_key ?? ''
  keyMode.value = o.key_connection_follow_user_concurrency === true ? 'auto' :
    o.max_ingress_connections_per_api_key != null ? 'fixed' : 'inherit'
  for (const f of innerBudgets) {
    quotaDraft.value[f.key] = o[f.key] == null ? '' : o[f.key]! / MiB
    quotaTouched.value[f.key] = false
  }
}
watch(() => props.config, view => { if (view) apply(view.overrides) }, { immediate: true })

const optionalNumber = (value: string | number) => value === '' ? null : Number(value)
const candidate = computed<WSIngressOverrides>(() => {
  const data: WSIngressOverrides = {
    enabled: draft.value.enabled,
    budget_mode: draft.value.budget_mode,
    budget_bytes: draft.value.budget_mode === 'manual' && budgetMiB.value !== '' ? Number(budgetMiB.value) * MiB : null,
    first_message_timeout_seconds: optionalNumber(timeout.value),
    client_read_limit_bytes: messageMiB.value === '' ? null : Number(messageMiB.value) * MiB,
    max_ingress_connections_per_api_key: optionalNumber(keyLimit.value)
  }
  if (!expandedSettings.value) return data
  for (const f of innerBudgets) {
    const value = quotaDraft.value[f.key]
    if (value !== '') data[f.key] = Number(value) * MiB
    else if (quotaTouched.value[f.key]) data[f.key] = null
  }
  if (keyMode.value === 'auto') {
    data.key_connection_follow_user_concurrency = true
    data.max_ingress_connections_per_api_key = null
  } else if (keyMode.value === 'fixed') {
    data.key_connection_follow_user_concurrency = false
  } else {
    data.key_connection_follow_user_concurrency = null
    data.max_ingress_connections_per_api_key = null
  }
  return data
})
const canSave = computed(() => !!props.config && (props.config.config_state === 'degraded' ||
  (Object.keys(candidate.value) as (keyof WSIngressOverrides)[]).some(k => (candidate.value[k] ?? null) !== (props.config!.overrides[k] ?? null))))

function budgetMode(mode: string) { return t(key + (mode === 'auto' ? 'automatic' : 'manual')) }
function formatMiB(n: number) { return `${(n / MiB).toLocaleString(undefined, { maximumFractionDigits: 2 })} MiB` }
function resetToDeployment() {
  apply(defaults())
  for (const f of innerBudgets) quotaTouched.value[f.key] = true
  error.value = ''
}
function preset(large: boolean) {
  draft.value.budget_mode = large ? 'manual' : 'auto'
  budgetMiB.value = large ? 6144 : ''
  for (const f of innerBudgets) quotaTouched.value[f.key] = true
  quotaDraft.value = large
    ? { ws_budget_bytes: 4608, ws_connection_budget_bytes: 1536, ws_user_budget_bytes: 2304 }
    : { ws_budget_bytes: 2048, ws_connection_budget_bytes: 768, ws_user_budget_bytes: 1024 }
}
function onBudgetModeChange() {
  if (draft.value.budget_mode === 'manual' && budgetMiB.value === '' && props.config) {
    budgetMiB.value = Math.floor(props.config.effective.budget_bytes / MiB)
    if (expandedSettings.value && Number.isInteger((props.config.effective.ws_budget_bytes ?? 0) / MiB)) quotaDraft.value.ws_budget_bytes = (props.config.effective.ws_budget_bytes ?? 0) / MiB
  }
}
const valid = (n: number | null, min: number, max: number) => n === null || Number.isSafeInteger(n) && n >= min && n <= max

async function save() {
  const config = props.config
  if (!config || !canSave.value || saving.value) return
  if (card.value && Array.from(card.value.querySelectorAll('input')).some(input => !input.validity.valid)) {
    error.value = t(key + 'invalidValues'); return
  }
  const data = candidate.value
  if (data.budget_mode === 'manual' && (data.budget_bytes == null || !valid(data.budget_bytes, (expandedSettings.value ? 1 : 1024) * MiB, config.manual_budget_max_bytes) || data.budget_bytes % MiB !== 0)) {
    error.value = t(key + 'invalidBudget'); return
  }
  if (!valid(data.first_message_timeout_seconds, 1, 120) ||
    !valid(data.client_read_limit_bytes, MiB, expandedSettings.value ? Number.MAX_SAFE_INTEGER : 64 * MiB) ||
    (data.client_read_limit_bytes != null && data.client_read_limit_bytes % MiB !== 0) ||
    !valid(data.max_ingress_connections_per_api_key, 1, expandedSettings.value ? Number.MAX_SAFE_INTEGER : 64)) {
    error.value = t(key + 'invalidValues'); return
  }
  if (expandedSettings.value) {
    for (const f of innerBudgets) {
      const v = data[f.key]
      if (v != null && (!Number.isSafeInteger(v) || v <= 0 || v % MiB !== 0)) {
        error.value = t(key + 'invalidBudget'); return
      }
    }
    if (data.budget_mode === 'manual' && (data.budget_bytes !== config.overrides.budget_bytes || data.budget_mode !== config.overrides.budget_mode) && data.ws_budget_bytes == null) {
      error.value = t(key + 'explicitWS'); return
    }
    if (keyMode.value === 'fixed' && data.max_ingress_connections_per_api_key == null) {
      error.value = t(key + 'invalidValues'); return
    }
  }
  error.value = ''
  saving.value = true
  try {
    const updated = await adminAPI.settings.updateWSIngressSettings(data)
    apply(updated.overrides)
    emit('saved', updated)
    appStore.showSuccess(t(key + 'saved'))
  } catch (e: unknown) {
    const message = (e as { message?: string })?.message
    error.value = t(key + 'saveFailed', { reason: message || t(key + 'unavailable') })
  } finally { saving.value = false }
}
</script>
