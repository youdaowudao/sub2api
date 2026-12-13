<template>
  <section v-if="current && draft" class="card">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 id="rule-automatic" tabindex="-1" class="scroll-mt-40 text-lg font-semibold text-gray-900 dark:text-white">{{ t('admin.settings.autoCooldown.title') }}</h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">{{ t('admin.settings.autoCooldown.description') }}</p>
    </div>
    <div class="space-y-4 p-6">
      <label class="flex items-center justify-between">
        <span>{{ t('admin.settings.autoCooldown.enabled') }}</span>
        <Toggle v-model="draft.enabled" :disabled="busy" />
      </label>
      <div class="grid gap-4 sm:grid-cols-3">
        <label v-for="field in fields" :key="field">
          <span class="input-label">{{ t(`admin.settings.autoCooldown.${field}`) }}</span>
          <input v-model.number="draft[field]" class="input" type="number" step="1" @keydown.enter.prevent="save" @input="invalidField = undefined"
            :aria-invalid="invalidField === field"
            :min="props.settings?.ranges[field].min" :max="props.settings?.ranges[field].max" :disabled="busy" />
          <span v-if="invalidField === field" role="alert" class="mt-1 block text-xs text-rose-600 dark:text-rose-400">
            {{ t('admin.settings.autoCooldown.invalidField', props.settings?.ranges[field] ?? {}) }}
          </span>
        </label>
      </div>
      <div class="flex flex-wrap items-center gap-2">
        <button class="btn btn-primary" type="button" :disabled="busy" @click="save">{{ t('common.save') }}</button>
        <button class="btn btn-secondary" type="button" :disabled="busy" @click="restore">{{ t('admin.settings.autoCooldown.restore') }}</button>
        <button v-if="pending" class="btn btn-secondary" type="button" :disabled="busy" @click="confirmSaved">{{ t('admin.settings.autoCooldown.check') }}</button>
      </div>
      <p v-if="notice" role="status" class="text-sm text-gray-600 dark:text-gray-300">{{ t(notice) }}</p>
      <p v-if="notice === 'admin.settings.autoCooldown.newVersion'" class="text-sm text-gray-600 dark:text-gray-300">
        {{ t('admin.settings.autoCooldown.current', { revision: current.revision, count: current.failure_threshold, window: current.window_seconds, pause: current.cooldown_seconds }) }}
      </p>
    </div>
  </section>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { getSettings, saveAutoUpstreamCooldown, type AutoUpstreamCooldownParams, type AutoUpstreamCooldownPolicy, type AutoUpstreamCooldownView } from '@/api/admin/settings'

const props = defineProps<{ settings: AutoUpstreamCooldownView | null }>()
const { t } = useI18n()
const fields = ['failure_threshold', 'window_seconds', 'cooldown_seconds'] as const
const current = ref<AutoUpstreamCooldownPolicy>()
const draft = ref<AutoUpstreamCooldownParams>()
const pending = ref<{ base: number; params: AutoUpstreamCooldownParams }>()
const busy = ref(false)
const notice = ref('')
const invalidField = ref<typeof fields[number]>()

function params(policy: AutoUpstreamCooldownParams): AutoUpstreamCooldownParams {
  return {
    enabled: policy.enabled,
    failure_threshold: policy.failure_threshold,
    window_seconds: policy.window_seconds,
    cooldown_seconds: policy.cooldown_seconds,
  }
}

watch(() => props.settings, (settings) => {
  if (!settings || pending.value) return
  current.value = settings.current
  draft.value = params(settings.current)
}, { immediate: true })

function restore() {
  if (!draft.value || !props.settings) return
  draft.value = { ...props.settings.preset, enabled: draft.value.enabled }
  invalidField.value = undefined
}

async function save() {
  if (!current.value || !draft.value || !props.settings || busy.value) return
  const attempt = { base: current.value.revision, params: params(draft.value) }
  const ranges = props.settings.ranges
  invalidField.value = fields.find(field => !Number.isInteger(attempt.params[field]) ||
    attempt.params[field] < ranges[field].min || attempt.params[field] > ranges[field].max)
  if (invalidField.value) {
    notice.value = ''
    return
  }
  pending.value = attempt
  busy.value = true
  try {
    current.value = await saveAutoUpstreamCooldown(attempt.params, attempt.base)
    draft.value = params(current.value)
    pending.value = undefined
    notice.value = 'admin.settings.autoCooldown.saved'
  } catch (error) {
    if ((error as { status?: number })?.status === 400) {
      pending.value = undefined
      notice.value = 'admin.settings.autoCooldown.invalid'
    } else {
      notice.value = 'admin.settings.autoCooldown.unconfirmed'
    }
  } finally {
    busy.value = false
  }
}

async function confirmSaved() {
  if (!pending.value || busy.value) return
  const attempt = pending.value
  busy.value = true
  try {
    const refreshed = (await getSettings()).auto_upstream_cooldown?.current
    if (!refreshed) return
    current.value = refreshed
    if (refreshed.enabled === attempt.params.enabled && fields.every((field) => refreshed[field] === attempt.params[field])) {
      pending.value = undefined
      notice.value = 'admin.settings.autoCooldown.confirmed'
    } else {
      notice.value = refreshed.revision === attempt.base
        ? 'admin.settings.autoCooldown.unconfirmed' : 'admin.settings.autoCooldown.newVersion'
    }
  } catch {
    notice.value = 'admin.settings.autoCooldown.readFailed'
  } finally {
    busy.value = false
  }
}
</script>
