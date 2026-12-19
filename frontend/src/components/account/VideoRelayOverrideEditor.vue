<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import VideoRelayAdvancedSettings from './VideoRelayAdvancedSettings.vue'
import VideoRelayReferenceSettings from './VideoRelayReferenceSettings.vue'
import { normalizeVideoResolution, OPENAI_VIDEO_MAX_SECONDS, type VideoRelayModelOverride, type VideoRelaySpecFields } from './openAIVideoSettings'

const row = defineModel<VideoRelayModelOverride>({required:true})
const props = defineProps<{ defaults: VideoRelaySpecFields; specOnly?: boolean }>()
const {t} = useI18n()
const seconds=['min_seconds','default_seconds','max_seconds'] as const

function changeReferenceFormat(event: Event) {
  const value = (event.target as HTMLSelectElement).value
  if (value === 'arrays' || value === 'frame_and_references' || value === 'single_video_url' || value === 'fit_h3') row.value.reference_format = value
  else delete row.value.reference_format
}

function chooseResolutions(event: Event) {
  const input=event.target as HTMLInputElement
  const values=input.value.split(/[,，\s]+/).filter(Boolean).map(normalizeVideoResolution)
  const valid=values.length>0 && values.every(Boolean)
  input.setCustomValidity(valid?'':t('admin.videoRelay.invalidResolution'))
  if(valid)row.value.resolutions=[...new Set(values as string[])].sort((a,b)=>parseInt(a)-parseInt(b))
}
function toggleResolution(event:Event) {
  if((event.target as HTMLInputElement).checked)row.value.resolutions=[...props.defaults.resolutions]
  else delete row.value.resolutions
}
function toggleSeconds(key: typeof seconds[number],event:Event) {
  if((event.target as HTMLInputElement).checked)row.value[key]=props.defaults[key]
  else delete row.value[key]
}
</script>

<template>
  <div class="space-y-3">
    <label class="flex items-center gap-2 text-xs">
      <input type="checkbox" :checked="row.resolutions!==undefined" @change="toggleResolution" />
      {{ t('admin.videoRelay.customResolution') }}
    </label>
    <input v-if="row.resolutions!==undefined" :value="row.resolutions.join(', ')" class="input" required @change="chooseResolutions" />
    <div v-else class="text-xs text-gray-500">{{ t('admin.videoRelay.inherit') }}: {{ defaults.resolutions.join(', ') }}</div>
    <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
      <label v-for="key in seconds" :key="key" class="text-xs">
        <span class="flex items-center gap-2">
          <input type="checkbox" :checked="row[key]!==undefined" @change="toggleSeconds(key,$event)" />
          {{ t('admin.videoRelay.'+key) }}
        </span>
        <input v-if="row[key]!==undefined" v-model.number="row[key]" type="number" min="1" :max="OPENAI_VIDEO_MAX_SECONDS" step="1" class="input mt-1" required />
        <span v-else class="block text-gray-500">{{ t('admin.videoRelay.inherit') }}: {{ defaults[key] }}</span>
      </label>
    </div>
    <label class="block min-w-0 text-sm">{{ t('admin.videoRelay.submitFormat') }}
      <select :value="row.reference_format ?? ''" class="input mt-1 min-w-0 max-w-full" data-testid="video-model-reference-format" @change="changeReferenceFormat">
        <option value="">{{ t('admin.videoRelay.referenceInheritAccount') }}</option>
        <option value="arrays">{{ t('admin.videoRelay.referenceArrays') }}</option>
        <option value="frame_and_references">{{ t('admin.videoRelay.referenceFrames') }}</option>
        <option value="single_video_url">{{ t('admin.videoRelay.referenceSingleVideo') }}</option>
        <option value="fit_h3">FIT H3</option>
      </select>
      <span v-if="row.reference_format === 'single_video_url'" class="mt-1 block break-words text-xs text-gray-500">{{ t('admin.videoRelay.referenceSingleVideoHelp') }}</span>
      <span v-else-if="row.reference_format === 'fit_h3'" class="mt-1 block break-words text-xs text-gray-500">{{ t('admin.videoRelay.fitH3Help') }}</span>
    </label>
    <VideoRelayReferenceSettings :model-value="row" :defaults="defaults" />
    <VideoRelayAdvancedSettings :model-value="row" :defaults="defaults" :spec-only="specOnly" />
  </div>
</template>
