<template>
  <section class="card" data-testid="failure-rules" aria-labelledby="failure-title">
    <header class="space-y-1 border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 id="failure-title" class="text-lg font-semibold text-gray-900 dark:text-white">{{ label('title') }}</h2>
      <p class="text-sm text-gray-600 dark:text-gray-300">{{ label('intro') }}</p>
    </header>
    <div class="space-y-4 p-6 text-sm">
      <div class="grid gap-x-6 md:grid-cols-2">
        <button v-for="link in links" :key="link.id" type="button" :data-rule-target="link.id"
          class="flex items-center justify-between gap-2 border-b border-gray-100 py-2 text-left dark:border-dark-700"
          @click="locate(link.id)">
          <span>{{ t('admin.settings.' + link.title) }} <span class="text-xs text-gray-500 dark:text-gray-400">· {{ label(link.scope) }}</span></span>
          <span class="shrink-0 text-xs text-primary-700 dark:text-primary-300">{{ label('locate') }} ↓</span>
        </button>
      </div>
      <div class="divide-y divide-gray-200 rounded-lg bg-gray-50 px-4 dark:divide-dark-600 dark:bg-dark-800">
        <details v-for="row in readOnly" :key="row.id" class="py-2" :data-rule="row.id">
          <summary class="cursor-pointer">
            {{ label(row.id) }}
            <span class="ml-1 text-xs text-gray-600 dark:text-gray-300">{{ row.source }}</span>
          </summary>
          <p v-if="row.detail" class="mt-2 max-w-4xl leading-6">{{ row.detail }}</p>
        </details>
      </div>
      <p class="text-xs leading-5 text-gray-600 dark:text-gray-300">{{ label('local') }}</p>
      <div class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-700">
        <h3 id="rule-refusal" tabindex="-1" class="scroll-mt-40 font-semibold">{{ label('refusal') }}</h3>
        <template v-if="current">
          <p class="text-xs text-gray-600 dark:text-gray-300">
            {{ label('current', { mode: label(current.mode), revision: current.revision }) }}
          </p>
          <fieldset class="grid gap-3 md:grid-cols-2" :disabled="busy || pending" aria-labelledby="rule-refusal">
            <label v-for="mode in modes" :key="mode" class="flex cursor-pointer items-start gap-3 rounded-lg border p-3"
              :class="draft === mode ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/20' : 'border-gray-200 dark:border-dark-600'">
              <input v-model="draft" type="radio" name="openai403" :value="mode" class="mt-1" @change="choose" />
              <span>
                <strong class="block font-medium">{{ label(mode) }}</strong>
                <span class="mt-1 block text-xs leading-5">{{ label(mode + 'Help', { ...current }) }}</span>
              </span>
            </label>
          </fieldset>
          <p class="max-w-4xl text-xs leading-5 text-gray-600 dark:text-gray-300">{{ label('scope') }}</p>
          <p v-if="draft === 'escalate' && current.mode !== draft" class="text-sm text-amber-800 dark:text-amber-300">{{ label('previous') }}</p>
          <div class="flex flex-wrap gap-2">
            <button type="button" class="btn btn-primary" data-testid="save-refusal" :disabled="busy || pending || confirmDraft || draft === current.mode" @click="save">
              {{ label('save') }}
            </button>
            <button v-if="pending" type="button" class="btn btn-secondary" :disabled="busy" data-testid="reload-refusal" @click="reload">{{ label('reload') }}</button>
            <button v-if="confirmDraft" type="button" class="btn btn-secondary" data-testid="confirm-refusal" @click="choose">{{ label('confirm') }}</button>
            <button v-if="draft !== current.mode && !pending" type="button" class="btn btn-secondary" :disabled="busy" @click="reset">{{ label('reset') }}</button>
          </div>
          <p v-if="notice" role="status" class="text-sm text-gray-700 dark:text-gray-200">{{ label(notice) }}</p>
        </template>
        <p v-else role="alert">{{ label('missing') }}</p>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getSettings, saveOpenAI403Policy, type OpenAI403Policy, type UpstreamFailureRules } from '@/api/admin/settings'

const props = defineProps<{ rules?: UpstreamFailureRules }>()
const { t } = useI18n()
const label = (key: string, params: Record<string, unknown> = {}) => t('admin.settings.failureRules.' + key, params)
const links = [
  { id: 'refusal', title: 'failureRules.refusal', scope: 'account' },
  { id: 'rate', title: 'rateLimit429Cooldown.title', scope: 'account' },
  { id: 'overload', title: 'overloadCooldown.title', scope: 'account' },
  { id: 'automatic', title: 'autoCooldown.title', scope: 'modelScope' },
  { id: 'timeout', title: 'streamTimeout.title', scope: 'account' },
  { id: 'balance', title: 'gatewayForwarding.upstreamBalanceAutoPause', scope: 'pool' },
  { id: 'charged-failure', title: 'gatewayForwarding.upstreamChargedFailure', scope: 'conversation' },
  { id: 'usage', title: 'scheduling.accountSchedulingThresholdsTitle', scope: 'window' },
]

function locate(id: string) {
  const target = document.getElementById('rule-' + id)
  target?.focus({ preventScroll: true })
  target?.scrollIntoView({ block: 'start', behavior: 'instant' })
}

const positive = (...values: number[]) => values.every(v => Number.isSafeInteger(v) && v > 0)
const readOnly = computed(() => {
  const { model, proxy, transport, health } = props.rules ?? {}
  const missing = label('missing')
  const source = (enabled: boolean, origin: string) => label(origin) + ' · ' + label(enabled ? 'enabled' : 'disabled')
  const hasModel = model && positive(model.second_seconds, model.later_seconds, model.observe_minutes)
  const hasProxy = proxy && typeof proxy.enabled === 'boolean' && positive(proxy.threshold, proxy.window_seconds, proxy.pause_seconds, proxy.collapse_seconds)
  const hasTransport = transport && typeof transport.enabled === 'boolean' && positive(transport.reachability_seconds, transport.proxy_auth_seconds)
  const hasHealth = health && typeof health.enabled === 'boolean' && typeof health.is_default === 'boolean' &&
    positive(health.failure_threshold, health.window_minutes, health.cooldown_minutes)
  return [
    { id: 'model', source: hasModel ? label('fixed') : missing, detail: hasModel && label('modelHelp', { ...model }) },
    { id: 'proxy', source: hasProxy ? source(proxy.enabled, 'deployment') : missing, detail: hasProxy && label('proxyHelp', { ...proxy }) },
    { id: 'transport', source: hasTransport ? source(transport.enabled, 'deployment') : missing, detail: hasTransport && label('transportHelp', { ...transport }) },
    { id: 'health', source: hasHealth ? source(health.enabled, health.is_default ? 'defaultValue' : 'configured') : health === null ? label('invalidHealth') : missing,
      detail: hasHealth && label('healthHelp', { ...health }) },
  ]
})

const modes = ['escalate', 'temp_only'] as const
const current = ref<OpenAI403Policy>()
const draft = ref<OpenAI403Policy['mode']>()
const busy = ref(false)
const pending = ref(false)
const confirmDraft = ref(false)
const notice = ref('')

function valid(value?: OpenAI403Policy | null): value is OpenAI403Policy {
  return !!value && modes.includes(value.mode) && Number.isSafeInteger(value.revision) && value.revision >= 0 &&
    positive(value.threshold, value.pause_minutes, value.window_minutes)
}

watch(() => props.rules?.openai_403, (value) => {
  if (busy.value || pending.value) return
  if (valid(value) && current.value && value.revision < current.value.revision) return
  current.value = valid(value) ? value : undefined
  reset()
}, { immediate: true })

function choose() {
  confirmDraft.value = false
  notice.value = ''
}

function reset() {
  draft.value = current.value?.mode
  choose()
}

async function save() {
  const before = current.value
  const mode = draft.value
  if (!before || !mode || busy.value || pending.value || confirmDraft.value || mode === before.mode) return
  busy.value = true
  notice.value = ''
  try {
    const result = await saveOpenAI403Policy(mode, before.revision)
    if (!valid(result) || result.mode !== mode || result.revision !== before.revision + 1) {
      pending.value = true
      notice.value = 'unknown'
      return
    }
    current.value = result
    notice.value = 'saved'
  } catch (error) {
    const status = (error as { status?: number })?.status
    pending.value = status !== 400 && status !== 401 && status !== 403
    if (status === 409) notice.value = 'conflict'
    else if (status === 400) notice.value = 'invalid'
    else notice.value = pending.value ? 'unknown' : 'denied'
  } finally {
    busy.value = false
  }
}

async function reload() {
  if (busy.value || !pending.value || !current.value) return
  busy.value = true
  try {
    const value = (await getSettings()).upstream_failure_rules?.openai_403
    if (!valid(value) || value.revision < current.value.revision) {
      notice.value = 'reloadFailed'
      return
    }
    current.value = value
    pending.value = false
    confirmDraft.value = draft.value !== value.mode
    notice.value = confirmDraft.value ? 'review' : 'confirmed'
  } catch {
    notice.value = 'reloadFailed'
  } finally {
    busy.value = false
  }
}
</script>
