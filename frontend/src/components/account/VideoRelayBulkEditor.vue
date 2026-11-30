<script setup lang="ts">
import { computed, reactive, ref, shallowRef, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { OpenAIVideoSettings } from './openAIVideoSettings'
import {
  VIDEO_RELAY_BULK_FIELDS, VIDEO_RELAY_BULK_HEADER, VideoRelayBulkError,
  parseVideoRelayBulk, previewVideoRelayBulk, templateVideoRelayPatch,
  type BulkAction, type BulkField, type BulkFieldState, type BulkPreview,
} from './videoRelayBulk'

const props = defineProps<{ settings: OpenAIVideoSettings; selectedModels: string[] }>()
const emit = defineEmits<{ apply: [next: OpenAIVideoSettings]; cancel: [] }>()
const { t } = useI18n()
const label = (key: string, values: Record<string, string | number> = {}) => t(`admin.videoRelay.bulk.${key}`, values)

const mode = ref<'template' | 'paste'>('template')
const actions = reactive<Record<BulkField, BulkAction>>({
  resolutions: 'keep', min_seconds: 'keep', default_seconds: 'keep', max_seconds: 'keep', allowed_seconds: 'keep',
})
const values = reactive<Record<BulkField, string>>({
  resolutions: '', min_seconds: '', default_seconds: '', max_seconds: '', allowed_seconds: '',
})
const paste = ref('')
const error = shallowRef<VideoRelayBulkError | null>(null)
const result = shallowRef<BulkPreview | null>(null)
const stale = ref(false)
let previewSnapshot = ''
const sides = ['before', 'after'] as const

const selectedCount = computed(() => new Set(props.selectedModels).size)
const example = computed(() => JSON.stringify([
  { model: props.selectedModels[0] ?? 'exact-upstream-model', resolutions: ['480p', '720p'], default_seconds: 5, allowed_seconds: [5, 10], min_seconds: null },
], null, 2))

function snapshot(): string {
  return JSON.stringify([props.settings, props.selectedModels, mode.value, actions, values, paste.value])
}

watch([() => props.settings, () => props.selectedModels, mode, actions, values, paste], () => {
  if (result.value && previewSnapshot !== snapshot()) stale.value = true
  error.value = null
}, { deep: true })

function makePreview(): void {
  result.value = null
  error.value = null
  stale.value = false
  try {
    const patches = mode.value === 'paste' ? parseVideoRelayBulk(paste.value) : (() => {
      const patch = templateVideoRelayPatch(actions, values)
      return [...new Set(props.selectedModels)].map(model => ({ model, patch }))
    })()
    result.value = previewVideoRelayBulk(props.settings, props.selectedModels, patches)
    previewSnapshot = snapshot()
  } catch (err) {
    error.value = err instanceof VideoRelayBulkError ? err : new VideoRelayBulkError('badRow')
  }
}

function applyPreview(): void {
  if (!result.value?.next) return
  if (stale.value || previewSnapshot !== snapshot()) {
    stale.value = true
    return
  }
  emit('apply', result.value.next)
  result.value = null
}

function formatValue(value: BulkFieldState['value'], field: BulkField): string {
  if (field === 'allowed_seconds' && (value === undefined || (Array.isArray(value) && !value.length))) return label('continuous')
  return Array.isArray(value) ? value.join(', ') : (value === undefined || String(value) === '' ? label('notFilled') : String(value))
}

function fieldLabel(field: string): string {
  return VIDEO_RELAY_BULK_FIELDS.some(item => item === field) ? label(field) : field
}
</script>

<template>
  <section class="min-w-0 space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600" data-testid="video-relay-bulk-editor">
    <div class="space-y-1">
      <h5 class="text-sm font-medium">{{ label('title') }}</h5>
      <p class="break-words text-xs text-gray-500">{{ label('selectedCount', { count: selectedCount }) }} · {{ label('onlySpecs') }}</p>
    </div>
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-secondary text-xs" :class="{ 'ring-1 ring-primary-500': mode === 'template' }" :aria-pressed="mode === 'template'" data-testid="video-relay-bulk-mode-template" @click="mode = 'template'">
        {{ label('template') }}
      </button>
      <button type="button" class="btn btn-secondary text-xs" :class="{ 'ring-1 ring-primary-500': mode === 'paste' }" :aria-pressed="mode === 'paste'" data-testid="video-relay-bulk-mode-paste" @click="mode = 'paste'">
        {{ label('paste') }}
      </button>
    </div>
    <div v-if="mode === 'template'" class="space-y-2">
      <p class="text-xs text-gray-500">{{ label('templateHelp') }}</p>
      <div v-for="field in VIDEO_RELAY_BULK_FIELDS" :key="field" class="grid min-w-0 grid-cols-1 gap-1 sm:grid-cols-2 sm:items-end">
        <label class="min-w-0 text-xs">
          {{ label(field) }}
          <select v-model="actions[field]" class="input mt-1 min-w-0" :data-testid="`video-relay-bulk-action-${field}`">
            <option value="keep">{{ label('keep') }}</option>
            <option value="set">{{ label('set') }}</option>
            <option value="inherit">{{ label('inherit') }}</option>
            <option v-if="field === 'allowed_seconds'" value="clear">{{ label('clear') }}</option>
          </select>
        </label>
        <input
          v-if="actions[field] === 'set'" v-model="values[field]" class="input min-w-0"
          :aria-label="label('valueFor', { field: label(field) })" :data-testid="`video-relay-bulk-value-${field}`"
          :placeholder="field === 'resolutions' ? '480p, 720p, 4k' : field === 'allowed_seconds' ? '5, 10' : '5'"
          :inputmode="field === 'resolutions' || field === 'allowed_seconds' ? 'text' : 'numeric'"
        />
      </div>
    </div>
    <div v-else class="min-w-0 space-y-2">
      <p class="text-xs text-gray-500">{{ label('pasteHelp') }}</p>
      <label class="block min-w-0 text-xs">
        {{ label('paste') }}
        <textarea v-model="paste" class="input mt-1 min-w-0 resize-y" rows="6" :placeholder="label('pastePlaceholder')" data-testid="video-relay-bulk-paste" />
      </label>
      <details class="min-w-0 text-xs">
        <summary class="cursor-pointer">{{ label('examples') }}</summary>
        <label class="mt-2 block min-w-0">
          {{ label('jsonExample') }}
          <textarea readonly class="input mt-1 min-w-0 font-mono" rows="4" :value="example" @focus="($event.target as HTMLTextAreaElement).select()" />
        </label>
        <label class="mt-2 block min-w-0">
          {{ label('tsvHeader') }}
          <textarea readonly class="input mt-1 min-w-0 font-mono" rows="2" :value="VIDEO_RELAY_BULK_HEADER" @focus="($event.target as HTMLTextAreaElement).select()" />
        </label>
      </details>
    </div>
    <div v-if="error" role="alert" class="break-words text-xs text-red-600 dark:text-red-400" data-testid="video-relay-bulk-error">
      <p v-if="error.line !== undefined">{{ label('rowNumber', { number: error.line }) }}<span v-if="error.field"> · {{ fieldLabel(error.field) }}</span></p>
      <p v-else-if="error.field">{{ fieldLabel(error.field) }}</p>
      <p>{{ label(error.code) }} {{ label('notApplied') }}</p>
    </div>
    <button type="button" class="btn btn-secondary w-full whitespace-normal text-sm sm:w-auto" :disabled="selectedCount === 0" data-testid="video-relay-bulk-preview" @click="makePreview">
      {{ label('preview') }}
    </button>

    <div v-if="result" class="min-w-0 space-y-2" data-testid="video-relay-bulk-result">
      <p v-if="stale" role="alert" class="text-xs text-amber-700 dark:text-amber-300" data-testid="video-relay-bulk-stale">{{ label('stale') }}</p>
      <p class="text-xs text-gray-500">{{ label('resultCount', { count: result.changedCount }) }}</p>
      <div class="max-h-96 min-w-0 space-y-2 overflow-y-auto">
        <article v-for="row in result.rows" :key="row.model" class="min-w-0 space-y-2 rounded-lg border border-gray-200 p-2 dark:border-dark-600" data-testid="video-relay-bulk-result-row">
          <div class="min-w-0 space-y-1">
            <p class="break-all text-sm font-medium">{{ row.model }}</p>
            <p class="text-xs text-gray-500">{{ label(row.status) }}</p>
          </div>
          <div v-for="item in row.fields" :key="item.field" class="min-w-0 space-y-1 border-t border-gray-100 pt-1 text-xs dark:border-dark-700" :data-testid="`video-relay-bulk-diff-${item.field}`">
            <div class="font-medium" :class="item.changed ? 'text-primary-600 dark:text-primary-400' : ''">{{ label(item.field) }} <span v-if="!item.changed" class="font-normal text-gray-500">· {{ label('keep') }}</span></div>
            <div class="grid min-w-0 grid-cols-1 gap-2 sm:grid-cols-2">
              <div v-for="side in sides" :key="side" class="min-w-0 break-words">
                <span class="block text-gray-500">{{ label(side) }} · {{ label(item[side].explicit ? 'explicit' : 'inherit') }}</span>
                <span class="block break-all" :data-testid="`video-relay-bulk-value-${side}`">{{ formatValue(item[side].value, item.field) }}</span>
                <span v-if="item[side].fromAllowedSeconds" class="block text-gray-500">
                  {{ label('effectiveFromAllowed', { value: formatValue(item[side].effective, item.field) }) }}
                </span>
                <span v-if="side === 'after' && item.after.explicit && item.after.fromAllowedSeconds && item.after.value !== item.after.effective" class="block text-amber-700 dark:text-amber-300">
                  {{ label('savedBoundary', { value: formatValue(item.after.effective, item.field) }) }}
                </span>
              </div>
            </div>
          </div>
          <p v-if="row.invalidDuration" class="text-xs text-amber-700 dark:text-amber-300">{{ label('invalidDuration') }}</p>
          <p v-if="row.switchConflict.length" class="break-words text-xs text-amber-700 dark:text-amber-300">{{ label('switchConflict', { seconds: row.switchConflict.join(', ') }) }}</p>
        </article>
      </div>
      <p v-if="!result.changedCount" class="text-xs text-gray-500">{{ label('noChanges') }}</p>
    </div>
    <p class="break-words text-xs text-gray-500">{{ label('draftOnly') }}</p>
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-primary max-w-full whitespace-normal text-sm" :disabled="!result?.next || stale" data-testid="video-relay-bulk-apply" @click="applyPreview">
        {{ label('apply') }}
      </button>
      <button type="button" class="btn btn-secondary text-sm" data-testid="video-relay-bulk-cancel" @click="emit('cancel')">{{ label('cancel') }}</button>
    </div>
  </section>
</template>
