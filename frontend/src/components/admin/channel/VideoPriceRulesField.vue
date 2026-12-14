<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { VideoRelayPriceRule } from '@/types/videoRelay'
import { OPENAI_VIDEO_MAX_SECONDS } from '@/components/account/openAIVideoSettings'

const rows = defineModel<VideoRelayPriceRule[]>({ required: true })
defineProps<{ cost?: boolean; resetUnitPrice?:boolean }>()
const { t } = useI18n()

function add() {
  if (rows.value.length >= 64) return
  rows.value = [...rows.value, { resolution: '', min_seconds: 5, max_seconds: 15, unit: 'per_second', price: null, has_reference_video: false }]
}

function remove(index: number) {
  rows.value = rows.value.filter((_, i) => i !== index)
}

// Draft rules are editable; the backend independently checks verified routes.
const dynamicReferenceAvailable = true
function setReference(row: VideoRelayPriceRule, checked: boolean) {
  row.has_reference_video = checked
  if (!checked) clearMode(row)
}
function clearMode(row: VideoRelayPriceRule) {
  delete row.reference_billing_mode
  delete row.reference_price
}
function setMode(row: VideoRelayPriceRule, event: Event) {
  if ((event.target as HTMLSelectElement).value === 'reference_seconds') {
    row.reference_billing_mode = 'reference_seconds'
    row.reference_price = null
  } else clearMode(row)
}
function referencePriceChange(row: VideoRelayPriceRule, event: Event) {
  const value = (event.target as HTMLInputElement).value
  row.reference_price = value === '' ? null : Number(value)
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
          <select v-model="row.unit" @change="resetUnitPrice && (row.price=null)" class="input mt-1">
            <option value="per_second">{{ t('admin.videoRelay.per_second') }}</option>
            <option value="per_item">{{ t('admin.videoRelay.per_item') }}</option>
          </select>
        </label>
        <label class="min-w-0 text-xs">{{ t('admin.videoRelay.price') }}
          <input :value="row.price ?? ''" type="number" step="any" :min="cost ? 0 : undefined" class="input mt-1" required @input="priceChange(row,$event)" />
        </label>
        <label class="min-w-0 flex items-center gap-2 text-xs">
          <input  :checked="row.has_reference_video" type="checkbox" class="rounded" @change="setReference(row, ($event.target as HTMLInputElement).checked)" />
          {{ t('admin.videoRelay.referenceVideo') }}
        </label>
        <template v-if="row.has_reference_video">
          <label class="min-w-0 text-xs">{{ t('admin.videoRelay.referenceMode') }}
            <select :value="row.reference_billing_mode ?? ''" class="input mt-1" :disabled="!dynamicReferenceAvailable" @change="setMode(row,$event)">
              <option value="">{{ t('admin.videoRelay.referenceFixed') }}</option>
              <option value="reference_seconds">{{ t('admin.videoRelay.referenceSecondsMode') }}</option>
            </select>
          </label>
          <label v-if="row.reference_billing_mode === 'reference_seconds'" class="min-w-0 text-xs">{{ t('admin.videoRelay.referencePrice') }}
            <input :value="row.reference_price ?? ''" :disabled="!dynamicReferenceAvailable" type="number" min="0" step="any" class="input mt-1" :required="!cost" @input="referencePriceChange(row,$event)" />
          </label>
          <p class="col-span-full text-xs text-gray-500">{{ t(dynamicReferenceAvailable ? (cost ? 'admin.videoRelay.referenceCostHelp' : 'admin.videoRelay.referenceSecondsHelp') : 'admin.videoRelay.referenceDisabled') }}</p>
          <p v-if="!cost && dynamicReferenceAvailable" class="col-span-full text-xs text-gray-500">{{ t('admin.videoRelay.evidenceComparisonNote') }}</p>
        </template>
      </div>
      <button type="button" class="text-xs text-red-600" @click="remove(index)">{{ t('common.delete') }}</button>
    </div>
    <button type="button" class="btn btn-secondary text-xs" data-testid="add-video-rule" :disabled="rows.length >= 64" @click="add">+ {{ t('admin.videoRelay.addRule') }}</button>
  </div>
</template>
