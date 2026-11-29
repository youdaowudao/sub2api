<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { VideoRelayPriceRule } from '@/types/videoRelay'
import { OPENAI_VIDEO_MAX_SECONDS } from '@/components/account/openAIVideoSettings'

const rows = defineModel<VideoRelayPriceRule[]>({ required: true })
defineProps<{ cost?: boolean }>()
const { t } = useI18n()

function add() {
  if (rows.value.length >= 64) return
  rows.value = [...rows.value, { resolution: '', min_seconds: 5, max_seconds: 15, unit: 'per_second', price: null, has_reference_video: false }]
}

function remove(index: number) {
  rows.value = rows.value.filter((_, i) => i !== index)
}

function priceChange(row: VideoRelayPriceRule, event: Event) {
  const value = (event.target as HTMLInputElement).value
  row.price = value === '' ? null : Number(value)
}
</script>

<template>
  <div class="space-y-2" data-testid="video-price-rules">
    <div class="space-y-1 text-xs text-gray-600 dark:text-gray-300">
      <p class="font-medium">{{ t(cost ? 'admin.videoRelay.costRules' : 'admin.videoRelay.ruleGuideTitle') }}</p>
      <p>{{ t(cost ? 'admin.videoRelay.costHelp' : 'admin.videoRelay.ruleGuide') }}</p>
      <p>{{ t('admin.videoRelay.overlapHelp') }}</p>
      <p>{{ t('admin.videoRelay.limit64') }}</p>
      <p v-if="!cost">{{ t('admin.videoRelay.ruleExample') }}</p>
    </div>
    <div v-for="(row,index) in rows" :key="index" class="rounded-lg border border-gray-200 p-2 space-y-2 dark:border-dark-600">
      <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
        <label class="min-w-0 text-xs">{{ t('admin.videoRelay.resolution') }}
          <input v-model.trim="row.resolution" class="input mt-1" placeholder="720p" :aria-label="t('admin.videoRelay.resolution')" />
        </label>
        <label class="min-w-0 text-xs">{{ t('admin.videoRelay.minSeconds') }}
          <input v-model.number="row.min_seconds" type="number" :min="1" :max="OPENAI_VIDEO_MAX_SECONDS" step="1" class="input mt-1" required />
        </label>
        <label class="min-w-0 text-xs">{{ t('admin.videoRelay.maxSeconds') }}
          <input v-model.number="row.max_seconds" type="number" :min="1" :max="OPENAI_VIDEO_MAX_SECONDS" step="1" class="input mt-1" required />
        </label>
        <label class="min-w-0 text-xs">{{ t('admin.videoRelay.unit') }}
          <select v-model="row.unit" class="input mt-1">
            <option value="per_second">{{ t('admin.videoRelay.per_second') }}</option>
            <option value="per_item">{{ t('admin.videoRelay.per_item') }}</option>
          </select>
        </label>
        <label class="min-w-0 text-xs">{{ t('admin.videoRelay.price') }}
          <input :value="row.price ?? ''" type="number" step="any" :min="cost ? 0 : undefined" class="input mt-1" required @input="priceChange(row,$event)" />
        </label>
        <label class="min-w-0 flex items-center gap-2 text-xs">
          <input v-model="row.has_reference_video" type="checkbox" class="rounded" />
          {{ t('admin.videoRelay.referenceVideo') }}
        </label>
      </div>
      <button type="button" class="text-xs text-red-600" @click="remove(index)">{{ t('common.delete') }}</button>
    </div>
    <button type="button" class="btn btn-secondary text-xs" data-testid="add-video-rule" :disabled="rows.length >= 64" @click="add">+ {{ t('admin.videoRelay.addRule') }}</button>
  </div>
</template>
