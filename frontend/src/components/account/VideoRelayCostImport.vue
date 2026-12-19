<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { previewVideoPricing } from '@/api/admin/accounts'
import type { VideoPricingPreviewRequest, VideoPricingPreviewResult, VideoPricingPreviewRow, VideoRelayPriceRule } from '@/types/videoRelay'
import type { OpenAIVideoSettings, VideoRelaySpecFields } from './openAIVideoSettings'

const props = defineProps<{
  settings: OpenAIVideoSettings
  selectedModels: string[]
  baseUrl: string
  proxyId: number | null
}>()
const emit = defineEmits<{ apply: [settings: OpenAIVideoSettings]; cancel: [] }>()
const { t, te } = useI18n()
const conversion = ref('')
const group = ref('')
const groupOptions = ref<string[]>([])
const result = ref<VideoPricingPreviewResult | null>(null)
const selectedCandidates = ref<string[]>([])
const busy = ref(false)
const error = ref('')
const errorDetail = ref('')
const resultVersion = ref('')
let request: AbortController | undefined

const version = computed(() => JSON.stringify({
  settings: props.settings, models: props.selectedModels, base: props.baseUrl,
  proxy: props.proxyId, conversion: conversion.value, group: group.value
}))
const canPreview = computed(() => !busy.value && !!props.baseUrl.trim() && props.selectedModels.length > 0
  && props.selectedModels.length <= 500 && /^(?:[0-9]+(?:\.[0-9]+)?|\.[0-9]+)$/.test(conversion.value)
  && conversion.value.length <= 32 && Number(conversion.value) > 0)
const applicableRows = computed(() => (result.value?.rows ?? []).filter(
  row => Array.isArray(row.cost_rules) && props.selectedModels.includes(row.model)
))
const hasPriceSegments = computed(() => result.value?.rows?.some(row => row.segments?.length) ?? false)
const chosenRows = computed(() => applicableRows.value.filter(row => selectedCandidates.value.includes(row.model)))
const canApply = computed(() => !!result.value && resultVersion.value === version.value && chosenRows.value.length > 0)
const own = (obj: object, key: string) => Object.prototype.hasOwnProperty.call(obj, key)
function detach<T>(value: T): T { return JSON.parse(JSON.stringify(value)) as T }

const previewFields = ['resolutions', 'min_seconds', 'max_seconds', 'default_seconds', 'allowed_seconds',
  'models_by_seconds', 'cost_rules', 'expected_minutes', 'longest_observed_minutes', 'timing_note'] as const
function previewRow(row: Partial<VideoRelaySpecFields>): Partial<Pick<VideoRelaySpecFields, typeof previewFields[number]>> {
  return Object.fromEntries(previewFields.filter(field => own(row, field)).map(field => [field, row[field]]))
}
function buildRequest(): VideoPricingPreviewRequest {
  const draft = detach(props.settings)
  const overrides = Object.fromEntries(props.selectedModels.map(model =>
    [model, draft.model_overrides && own(draft.model_overrides, model) ? previewRow(draft.model_overrides[model]) : {}]
  ))
  return {
    base_url: props.baseUrl.trim(), proxy_id: props.proxyId || null,
    openai_videos: { ...previewRow(draft), resolutions: draft.resolutions, min_seconds: draft.min_seconds,
      max_seconds: draft.max_seconds, default_seconds: draft.default_seconds, model_overrides: overrides },
    models: [...props.selectedModels], conversion_factor: conversion.value,
    ...(group.value.trim() ? { upstream_group: group.value.trim() } : {})
  }
}
function invalidate(message = 'stale') {
  request?.abort()
  request = undefined
  busy.value = false
  result.value = null
  resultVersion.value = ''
  selectedCandidates.value = []
  error.value = message
  errorDetail.value = ''
}
watch(version, () => {
  if (request || result.value) invalidate()
}, { flush: 'sync' })
watch(() => props.baseUrl, () => { groupOptions.value = [] })
onBeforeUnmount(() => { request?.abort(); request = undefined })

async function preview() {
  if (!canPreview.value) return
  const payload = buildRequest()
  if (new TextEncoder().encode(JSON.stringify(payload)).length > 2 * 1024 * 1024) {
    error.value = 'VIDEO_PRICING_PREVIEW_LIMIT'
    return
  }
  const snapshot = version.value
  const controller = new AbortController()
  request = controller
  busy.value = true
  error.value = ''
  errorDetail.value = ''
  result.value = null
  selectedCandidates.value = []
  resultVersion.value = ''
  try {
    const data = await previewVideoPricing(payload, controller.signal)
    if (request !== controller || snapshot !== version.value) return
    groupOptions.value = data.upstream_groups ?? []
    result.value = data
    resultVersion.value = snapshot
  } catch (err) {
    if (request !== controller) return
    const info = err as { reason?: string; message?: string; metadata?: { model?: string } }
    const reason = info?.reason
    if (reason === 'VIDEO_PRICING_INVALID_DRAFT') errorDetail.value = info.metadata?.model || info.message || ''
    error.value = reason && te('admin.videoRelay.costImport.errors.' + reason) ? reason : 'VIDEO_PRICING_UNAVAILABLE'
  } finally {
    if (request === controller) {
      request = undefined
      busy.value = false
    }
  }
}
function apply() {
  if (!canApply.value) return
  const next = detach(props.settings)
  const overrides = { ...next.model_overrides }
  for (const row of chosenRows.value) {
    if (!props.selectedModels.includes(row.model) || !row.cost_rules) return
    const existing = own(overrides, row.model) ? overrides[row.model] : {}
    Object.defineProperty(overrides, row.model, {
      value: { ...existing, cost_rules: detach(row.cost_rules) },
      enumerable: true, writable: true, configurable: true
    })
  }
  if (Object.keys(overrides).length > 500) {
    error.value = 'VIDEO_PRICING_PREVIEW_LIMIT'
    return
  }
  next.model_overrides = overrides
  emit('apply', next)
}
function reasonText(reason?: string) {
  if (!reason) return ''
  const key = 'admin.videoRelay.costImport.reasons.' + reason
  return te(key) ? t(key) : t('admin.videoRelay.costImport.reasons.unknown')
}
function ruleText(rule: VideoRelayPriceRule) {
  return `${rule.resolution || t('admin.videoRelay.costImport.anyResolution')} · ${rule.min_seconds}–${rule.max_seconds}s · ${t('admin.videoRelay.' + rule.unit)} · ${rule.price ?? '—'}${rule.has_reference_video ? ' · ' + t('admin.videoRelay.referenceVideo') : ''}${rule.reference_billing_mode === 'reference_seconds' ? ' · ' + t('admin.videoRelay.referencePrice') + ': ' + (rule.reference_price ?? '—') : ''}`
}
function specText(row: VideoPricingPreviewRow) {
  const spec = row.spec
  return `${spec.resolutions.join(', ')} · ${spec.allowed_seconds?.length ? spec.allowed_seconds.join(', ') : spec.min_seconds + '–' + spec.max_seconds}s · ${t('admin.videoRelay.default_seconds')}: ${spec.default_seconds}s`
}
function referencePriceText(quotes: NonNullable<VideoPricingPreviewResult['upstream_reference_video_prices']>, model: string, resolution: string) {
  const byResolution = Object.getOwnPropertyDescriptor(quotes, model)?.value
  const price = byResolution && Object.getOwnPropertyDescriptor(byResolution, resolution)?.value
  return price === undefined
    ? t('admin.videoRelay.costImport.referencePriceUnknown')
    : t('admin.videoRelay.costImport.referencePrice', { price })
}
</script>

<template>
  <section class="min-w-0 space-y-3 rounded-lg border border-gray-200 p-2 text-sm dark:border-dark-600" data-testid="video-relay-cost-import">
    <h4 class="font-medium">{{ t('admin.videoRelay.costImport.title') }}</h4>
    <p class="break-words text-xs text-gray-500 dark:text-gray-400">{{ t('admin.videoRelay.costImport.help') }}</p>
    <label class="block">
      <span class="input-label">{{ t('admin.videoRelay.costImport.factor') }}</span>
      <input v-model.trim="conversion" data-testid="video-relay-cost-factor" type="text" inputmode="decimal" maxlength="32" class="input w-full min-w-0" />
    </label>
    <label class="block">
      <span class="input-label">{{ t('admin.videoRelay.costImport.group') }}</span>
      <input v-model.trim="group" data-testid="video-relay-cost-group" type="text" class="input w-full min-w-0" />
    </label>
    <label v-if="groupOptions.length" class="block">
      <span class="input-label">{{ t('admin.videoRelay.costImport.groupOptions') }}</span>
      <select :value="group" class="input w-full min-w-0" data-testid="video-relay-cost-group-options" @change="group = ($event.target as HTMLSelectElement).value">
        <option value="">{{ t('admin.videoRelay.costImport.chooseGroup') }}</option>
        <option v-for="name in groupOptions" :key="name" :value="name">{{ name }}</option>
      </select>
    </label>
    <p v-if="!baseUrl.trim()" class="break-words text-xs text-amber-600">{{ t('admin.videoRelay.costImport.errors.VIDEO_PRICING_INVALID_URL') }}</p>
    <div class="flex flex-wrap gap-2">
      <button type="button" :disabled="!canPreview" class="btn btn-primary max-w-full whitespace-normal text-xs" data-testid="video-relay-cost-preview" @click="preview">{{ t(busy ? 'admin.videoRelay.costImport.loading' : 'admin.videoRelay.costImport.preview') }}</button>
      <button v-if="busy" type="button" class="btn btn-secondary text-xs" data-testid="video-relay-cost-stop" @click="invalidate('cancelled')">{{ t('admin.videoRelay.costImport.stop') }}</button>
      <button type="button" class="btn btn-secondary text-xs" data-testid="video-relay-cost-cancel" @click="emit('cancel')">{{ t('common.cancel') }}</button>
    </div>
    <p v-if="error" role="alert" class="break-words text-xs text-amber-700 dark:text-amber-400">{{ t('admin.videoRelay.costImport.errors.' + error) }} <span v-if="errorDetail" class="break-all">{{ errorDetail }}</span></p>
    <div v-if="result" class="min-w-0 space-y-2" data-testid="video-relay-cost-result">
      <p class="break-words text-xs text-gray-500">{{ t('admin.videoRelay.costImport.success') }}</p>
      <p v-if="result.reason" class="break-words text-amber-700 dark:text-amber-400">{{ reasonText(result.reason) }}</p>
      <p class="break-all text-xs">{{ t('admin.videoRelay.costImport.fetchedAt') }}: {{ result.fetched_at }}</p>
      <p v-if="result.upstream_group" class="break-all text-xs">{{ t('admin.videoRelay.costImport.group') }}: {{ result.upstream_group }} · {{ t('admin.videoRelay.multiplier') }}: {{ result.group_ratio }} · {{ t('admin.videoRelay.costImport.factor') }}: {{ result.conversion_factor }}</p>
      <p v-if="hasPriceSegments" class="break-words text-xs text-gray-500" data-testid="video-relay-reference-price-note">
        {{ t(result.upstream_reference_video_prices ? 'admin.videoRelay.costImport.referencePriceNote' : 'admin.videoRelay.costImport.referencePriceUnavailable') }}
      </p>
      <div class="max-h-96 min-w-0 space-y-2 overflow-y-auto">
        <article v-for="row in result.rows ?? []" :key="row.model" class="min-w-0 space-y-1 rounded border border-gray-200 p-2 dark:border-dark-600" data-testid="video-relay-cost-row">
          <label class="flex min-w-0 items-start gap-2 font-medium">
            <input v-if="Array.isArray(row.cost_rules)" v-model="selectedCandidates" type="checkbox" :value="row.model" class="mt-1 shrink-0 rounded" data-testid="video-relay-cost-candidate" />
            <span class="min-w-0 break-all">{{ row.model }}</span>
          </label>
          <p class="break-all text-xs">{{ specText(row) }}</p>
          <p v-if="row.reason" class="break-words text-xs text-amber-700 dark:text-amber-400">{{ reasonText(row.reason) }}</p>
          <p class="text-xs font-medium">{{ t('admin.videoRelay.costImport.oldCosts') }} — {{ t(row.cost_inherited ? 'admin.videoRelay.inherit' : 'admin.videoRelay.customCost') }}</p>
          <p v-if="!row.old_cost_rules?.length" class="text-xs text-gray-500">{{ t('admin.videoRelay.notFilled') }}</p>
          <ul class="space-y-0.5 text-xs">
            <li v-for="(rule, i) in row.old_cost_rules ?? []" :key="i" class="break-all">{{ ruleText(rule) }}</li>
          </ul>
          <details v-if="row.segments?.length" open class="space-y-1 text-xs">
            <summary class="cursor-pointer font-medium">{{ t('admin.videoRelay.costImport.segments') }}</summary>
            <div v-for="(segment, i) in row.segments" :key="i" class="break-all rounded bg-gray-50 p-1 dark:bg-dark-700">
              <p>{{ segment.final_model }} · {{ segment.resolution }} · {{ segment.min_seconds }}–{{ segment.max_seconds }}s</p>
              <p v-if="segment.old_rule">{{ t('admin.videoRelay.costImport.oldCosts') }}: {{ ruleText(segment.old_rule) }}</p>
              <p v-if="segment.price !== undefined">{{ segment.upstream_price }} × {{ result.group_ratio }} × {{ result.conversion_factor }} = {{ segment.price }} · {{ segment.unit ? t('admin.videoRelay.'+segment.unit) : '' }}</p>
              <p v-if="result.upstream_reference_video_prices" data-testid="video-relay-reference-price">{{ referencePriceText(result.upstream_reference_video_prices, segment.final_model, segment.resolution) }}</p>
              <p v-if="segment.reason" class="text-amber-700 dark:text-amber-400">{{ reasonText(segment.reason) }}</p>
            </div>
          </details>
          <template v-if="row.removed_cost_rules?.length">
            <p class="break-words text-xs font-medium text-amber-700 dark:text-amber-400">{{ t('admin.videoRelay.costImport.removedHelp') }}</p>
            <p v-for="(rule,i) in row.removed_cost_rules" :key="i" class="break-all text-xs">{{ ruleText(rule) }}</p>
          </template>
          <template v-if="row.cost_rules">
            <p v-if="row.cost_inherited" class="break-words text-xs text-amber-700 dark:text-amber-400">{{ t('admin.videoRelay.costImport.inheritance') }}</p>
            <p class="text-xs font-medium">{{ t('admin.videoRelay.costImport.newCosts') }}</p>
            <p v-for="(rule,i) in row.cost_rules" :key="i" class="break-all text-xs">{{ ruleText(rule) }}</p>
          </template>
        </article>
      </div>
      <button type="button" :disabled="!canApply" class="btn btn-primary max-w-full whitespace-normal text-xs" data-testid="video-relay-cost-apply" @click="apply">{{ t('admin.videoRelay.costImport.apply') }}</button>
    </div>
  </section>
</template>
