<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VideoRelaySpecFields, VideoRelayReferenceLimits, VideoRelayReferenceUpstreamLimits } from './openAIVideoSettings'

const row = defineModel<Partial<VideoRelaySpecFields>>({ required: true })
const props = defineProps<{ defaults?: VideoRelaySpecFields }>()
const { t } = useI18n()
const resolutions = computed(() => row.value.resolutions ?? props.defaults?.resolutions ?? [])
const legacy = (): VideoRelayReferenceLimits => ({
  max_images: 1, max_videos: 0, max_audios: 0, max_total: 1,
  allow_first_frame: false, allow_last_frame: false, allow_image_base64: false,
  image_base64_max_bytes: 0, base64_total_max_bytes: 0,
  allow_audio_only: false, require_image_or_video: false, reference_resolutions: [...resolutions.value]
})
const effective = computed(() => row.value.reference_limits ?? props.defaults?.reference_limits ?? legacy())
const quantities = [
  { key: 'max_images', max: 30 }, { key: 'max_videos', max: 10 },
  { key: 'max_audios', max: 10 }, { key: 'max_total', max: 50 }
] as const
const baseFlags = ['allow_first_frame', 'allow_last_frame', 'allow_image_base64', 'allow_audio_only', 'require_image_or_video'] as const
const extendedFlags = ['allow_frames_with_references', 'allow_last_frame_without_first', 'count_frames_as_images', 'allow_previous_video', 'allow_mute_voice'] as const
type Flag = typeof baseFlags[number] | typeof extendedFlags[number]
const format = computed(() => row.value.reference_format ?? props.defaults?.reference_format ?? 'arrays')
const booleans = computed<Flag[]>(() => [
  ...baseFlags,
  ...extendedFlags.filter(key => format.value === 'arrays' || effective.value[key])
])
const durations = ['video_min_seconds', 'video_max_seconds', 'video_total_max_seconds', 'audio_total_max_seconds'] as const
function customLimits(enabled: boolean) {
  if (enabled) row.value.reference_limits = JSON.parse(JSON.stringify(effective.value)) as VideoRelayReferenceLimits
  else delete row.value.reference_limits
}
function customUpstream(enabled: boolean) {
  if (enabled) row.value.reference_upstream_limits = { ...props.defaults?.reference_upstream_limits }
  else delete row.value.reference_upstream_limits
}
function updateDuration(key: typeof durations[number], event: Event) {
  const value = (event.target as HTMLInputElement).value
  if (row.value.reference_upstream_limits) row.value.reference_upstream_limits[key] = value === '' ? null : Number(value)
}
function updateRelative(event: Event) {
  const value = (event.target as HTMLSelectElement).value
  if (row.value.reference_upstream_limits) row.value.reference_upstream_limits.video_total_le_output = value === '' ? null : value === 'true'
}
function toggleFlag(key: Flag, event: Event) {
  const limits = row.value.reference_limits
  if (!limits) return
  const checked = (event.target as HTMLInputElement).checked
  if (extendedFlags.some(flag => flag === key) && !checked) {
    delete limits[key as typeof extendedFlags[number]]
  } else {
    limits[key] = checked
  }
  if (key === 'allow_image_base64' && !limits[key]) {
    limits.image_base64_max_bytes = 0
    limits.base64_total_max_bytes = 0
  }
}
function upstreamText(value: VideoRelayReferenceUpstreamLimits | undefined, key: typeof durations[number]) {
  return value?.[key] ?? t('admin.videoRelay.referenceUnknown')
}
</script>

<template>
  <fieldset class="min-w-0 space-y-2 rounded border border-gray-200 p-2 dark:border-dark-600" data-testid="video-reference-limits">
    <legend class="text-sm font-medium">{{ t('admin.videoRelay.referenceLimits') }}</legend>
    <label class="flex items-center gap-2 text-xs">
      <input type="checkbox" :checked="row.reference_limits !== undefined" data-testid="video-reference-custom" @change="customLimits(($event.target as HTMLInputElement).checked)" />
      {{ t('admin.videoRelay.referenceCustom') }}
    </label>
    <p v-if="!row.reference_limits" class="text-xs text-gray-500">
      {{ t(defaults ? 'admin.videoRelay.inherit' : 'admin.videoRelay.referenceLegacy') }} ·
      {{ t('admin.videoRelay.max_images') }}: {{ effective.max_images }} · {{ t('admin.videoRelay.max_videos') }}: {{ effective.max_videos }} ·
      {{ t('admin.videoRelay.max_audios') }}: {{ effective.max_audios }} · {{ t('admin.videoRelay.max_total') }}: {{ effective.max_total }} ·
      {{ t('admin.videoRelay.reference_resolutions') }}: {{ (effective.reference_resolutions || []).join(', ') || '—' }}
      <span v-for="key in booleans.filter(key => effective[key])" :key="key"> · {{ t('admin.videoRelay.' + key) }}</span>
      <span v-if="effective.allow_last_frame && !effective.allow_last_frame_without_first"> · {{ t('admin.videoRelay.lastFrameRequiresFirst') }}</span>
      <span v-if="effective.allow_image_base64"> · {{ effective.image_base64_max_bytes }} / {{ effective.base64_total_max_bytes }}</span>
    </p>
    <template v-else>
      <p class="text-xs text-gray-500">{{ t('admin.videoRelay.referenceLimitsHelp') }}</p>
      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
        <label v-for="item in quantities" :key="item.key" class="min-w-0 text-xs">
          {{ t('admin.videoRelay.' + item.key) }}
          <input v-model.number="row.reference_limits[item.key]" type="number" min="0" :max="item.max" step="1" required class="input mt-1" :data-testid="'video-reference-' + item.key" />
        </label>
      </div>
      <label v-for="key in booleans" :key="key" class="flex items-center gap-2 text-xs">
        <input type="checkbox" :checked="row.reference_limits[key]" :data-testid="'video-reference-' + key" @change="toggleFlag(key, $event)" />
        {{ t('admin.videoRelay.' + key) }}
      </label>
      <p v-if="row.reference_limits.allow_last_frame && !row.reference_limits.allow_last_frame_without_first" class="text-xs text-gray-500">{{ t('admin.videoRelay.lastFrameRequiresFirst') }}</p>
      <div v-if="row.reference_limits.allow_image_base64" class="grid grid-cols-1 gap-2 sm:grid-cols-2">
        <label class="min-w-0 text-xs">
          {{ t('admin.videoRelay.image_base64_max_bytes') }}
          <input v-model.number="row.reference_limits.image_base64_max_bytes" type="number" min="1" max="29999999" step="1" required class="input mt-1" />
        </label>
        <label class="min-w-0 text-xs">
          {{ t('admin.videoRelay.base64_total_max_bytes') }}
          <input v-model.number="row.reference_limits.base64_total_max_bytes" type="number" min="1" max="50331648" step="1" required class="input mt-1" />
        </label>
      </div>
      <p class="text-xs">{{ t('admin.videoRelay.reference_resolutions') }}</p>
      <div class="flex flex-wrap gap-2">
        <label v-for="resolution in [...new Set([...resolutions, ...(row.reference_limits.reference_resolutions || [])])]" :key="resolution" class="flex items-center gap-2 text-xs">
          <input v-model="row.reference_limits.reference_resolutions" type="checkbox" :value="resolution" />
          {{ resolution }}
        </label>
      </div>
    </template>
    <div class="space-y-2 border-t pt-2 dark:border-dark-600" data-testid="video-reference-upstream">
      <p class="text-sm font-medium">{{ t('admin.videoRelay.referenceUpstream') }}</p>
      <p class="text-xs text-gray-500">{{ t('admin.videoRelay.referenceUpstreamHelp') }} {{ t('admin.videoRelay.referenceBillingLimitHelp') }}</p>
      <label class="flex items-center gap-2 text-xs">
        <input type="checkbox" :checked="row.reference_upstream_limits !== undefined" @change="customUpstream(($event.target as HTMLInputElement).checked)" />
        {{ t('admin.videoRelay.referenceCustom') }}
      </label>
      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
        <label v-for="key in durations" :key="key" class="min-w-0 text-xs">
          {{ t('admin.videoRelay.' + key) }}
          <input v-if="row.reference_upstream_limits" :value="row.reference_upstream_limits[key] ?? ''" type="number" min="0" step="any" class="input mt-1" @input="updateDuration(key, $event)" />
          <span v-else class="block text-gray-500">{{ upstreamText(defaults?.reference_upstream_limits, key) }}</span>
        </label>
      </div>
      <label class="block text-xs">
        {{ t('admin.videoRelay.video_total_le_output') }}
        <select v-if="row.reference_upstream_limits" :value="row.reference_upstream_limits.video_total_le_output == null ? '' : String(row.reference_upstream_limits.video_total_le_output)" class="input mt-1" @change="updateRelative">
          <option value="">{{ t('admin.videoRelay.referenceUnknown') }}</option>
          <option value="true">{{ t('admin.videoRelay.referenceYes') }}</option>
          <option value="false">{{ t('admin.videoRelay.referenceNo') }}</option>
        </select>
        <span v-else class="block text-gray-500">{{ t('admin.videoRelay.' + (defaults?.reference_upstream_limits?.video_total_le_output == null ? 'referenceUnknown' : defaults.reference_upstream_limits.video_total_le_output ? 'referenceYes' : 'referenceNo')) }}</span>
      </label>
    </div>
  </fieldset>
</template>
