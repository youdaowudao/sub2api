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
          <input id="ws-budget-mib" v-model="budgetMiB" type="number" @keydown.enter.prevent min="1024" :max="Math.floor(config.manual_budget_max_bytes / MiB)" step="1" class="input max-w-xs" :disabled="saving" :aria-label="t(key + 'budget')" />
          <span>MiB</span>
        </div>
        <p class="text-xs text-gray-500">{{ t(key + 'budgetHint') }}</p>
        <p class="text-xs text-gray-500">{{ t(key + 'effective', { value: budgetMode(config.effective.budget_mode) + ' · ' + formatMiB(config.effective.budget_bytes) }) }} · {{ t(key + 'wsHalf') }}</p>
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
          <input id="ws-message-mib" v-model="messageMiB" type="number" @keydown.enter.prevent min="1" max="64" step="1" class="input" :placeholder="String(config.deployment.client_read_limit_bytes / MiB)" :disabled="saving" />
          <p class="mt-1 text-xs text-gray-500">{{ t(key + 'inheritNumber', { value: config.deployment.client_read_limit_bytes / MiB, current: config.effective.client_read_limit_bytes / MiB }) }}</p>
        </div>
        <div>
          <label for="ws-key-limit" class="input-label">{{ t(key + 'keyLimit') }}</label>
          <input id="ws-key-limit" v-model="keyLimit" type="number" @keydown.enter.prevent min="1" max="64" step="1" class="input" :placeholder="String(config.deployment.max_ingress_connections_per_api_key)" :disabled="saving || config.deployment.max_ingress_connections_per_api_key === 0" />
          <p v-if="config.deployment.max_ingress_connections_per_api_key === 0" class="mt-1 text-xs text-amber-600">{{ t(key + 'disabledGuard') }}</p>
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
const saving = ref(false)
const error = ref('')

function apply(o: WSIngressOverrides) {
  draft.value = { ...o }
  budgetMiB.value = o.budget_bytes === null ? '' : o.budget_bytes / MiB
  timeout.value = o.first_message_timeout_seconds ?? ''
  messageMiB.value = o.client_read_limit_bytes === null ? '' : o.client_read_limit_bytes / MiB
  keyLimit.value = o.max_ingress_connections_per_api_key ?? ''
}
watch(() => props.config, view => { if (view) apply(view.overrides) }, { immediate: true })

const optionalNumber = (value: string | number) => value === '' ? null : Number(value)
const candidate = computed<WSIngressOverrides>(() => ({
  enabled: draft.value.enabled,
  budget_mode: draft.value.budget_mode,
  budget_bytes: draft.value.budget_mode === 'manual' && budgetMiB.value !== '' ? Number(budgetMiB.value) * MiB : null,
  first_message_timeout_seconds: optionalNumber(timeout.value),
  client_read_limit_bytes: messageMiB.value === '' ? null : Number(messageMiB.value) * MiB,
  max_ingress_connections_per_api_key: optionalNumber(keyLimit.value)
}))
const canSave = computed(() => !!props.config && (props.config.config_state === 'degraded' ||
  (Object.keys(candidate.value) as (keyof WSIngressOverrides)[]).some(k => candidate.value[k] !== props.config!.overrides[k])))

function budgetMode(mode: string) { return t(key + (mode === 'auto' ? 'automatic' : 'manual')) }
function formatMiB(n: number) { return `${(n / MiB).toLocaleString(undefined, { maximumFractionDigits: 2 })} MiB` }
function resetToDeployment() { apply(defaults()); error.value = '' }
function onBudgetModeChange() {
  if (draft.value.budget_mode === 'manual' && budgetMiB.value === '' && props.config) {
    budgetMiB.value = Math.floor(props.config.effective.budget_bytes / MiB)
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
  if (data.budget_mode === 'manual' && (data.budget_bytes == null || !valid(data.budget_bytes, 1024 * MiB, config.manual_budget_max_bytes) || data.budget_bytes % MiB !== 0)) {
    error.value = t(key + 'invalidBudget'); return
  }
  if (!valid(data.first_message_timeout_seconds, 1, 120) ||
    !valid(data.client_read_limit_bytes, MiB, 64 * MiB) ||
    (data.client_read_limit_bytes != null && data.client_read_limit_bytes % MiB !== 0) ||
    !valid(data.max_ingress_connections_per_api_key, 1, 64)) {
    error.value = t(key + 'invalidValues'); return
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
