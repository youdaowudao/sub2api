<template>
  <fieldset class="space-y-3" :disabled="disabled">
    <p class="text-sm text-gray-500">{{ t('videoSpecs.officialHint') }}</p>
    <div v-for="{ slot, combo, draft } in rows" :key="slot.key" class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
      <p class="flex flex-wrap items-baseline gap-x-2 text-sm">
        <span :class="['vm-res', resolutionClass(combo.resolution)]">{{ resolutionLabel(combo.resolution) }}</span>
        <span>{{ durationText({ seconds: slot.seconds ? { values: [slot.seconds] } : combo.seconds }, t) }}</span>
        <span>{{ t(combo.references.min_videos > 0 ? 'videoSpecs.withVideo' : 'videoSpecs.withoutVideo') }}</span>
        <span>{{ t('videoSpecs.officialSitePrice') }} <b>{{ formatVideoPrice(combo.price.amount) }}</b> {{ unit(combo) }}</span>
      </p>
      <p v-if="combo.price.reference_price_per_second !== undefined" class="mt-1 vm-plus">
        {{ t('videoSpecs.refPlus', { amount: formatVideoPrice(combo.price.reference_price_per_second) }) }}
      </p>
      <div class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
        <label class="min-w-0 text-sm">
          {{ t('videoSpecs.officialAmount') }} {{ unit(combo) }}
          <input class="input mt-1 w-full" data-testid="video-official-amount" inputmode="decimal" :value="draft.amount" @input="edit(slot.key, 'amount', $event)" />
        </label>
        <label class="min-w-0 text-sm">
          {{ t('videoSpecs.officialDiscount') }}
          <input class="input mt-1 w-full" data-testid="video-official-discount" inputmode="decimal" :value="draft.discount" @input="edit(slot.key, 'discount', $event)" />
        </label>
        <button type="button" class="vm-btn vm-btn-sec" :disabled="draft.amount === '' && draft.discount === ''" @click="emit('change', slot.key, { amount: '', discount: '' })">
          {{ t('videoSpecs.officialClear') }}
        </button>
      </div>
      <p v-if="!validOfficialDraft(draft)" class="mt-2 vm-hint" role="status">{{ t('videoSpecs.officialInvalid') }}</p>
      <p v-else-if="officialDraftDiscountMismatch(combo.price.amount, draft)" class="mt-2 vm-hint" role="status">{{ t('videoSpecs.officialMismatch') }}</p>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VideoCatalogModel } from '@/api/videoModels'
import { durationText, formatVideoPrice, resolutionClass, resolutionLabel, type Combination } from './videoSpecDisplay'
import { officialDraftDiscountMismatch, validOfficialDraft, type OfficialDraft } from './videoOfficialComparison'

const props = defineProps<{ model: VideoCatalogModel; drafts: Record<string, OfficialDraft>; disabled: boolean }>()
const emit = defineEmits<{ change: [key: string, draft: OfficialDraft] }>()
const { t } = useI18n()

const rows = computed(() => [...new Map((props.model.official_slots ?? []).map(slot => [slot.key, slot])).values()]
  .flatMap(slot => {
    const combo = props.model.video.combinations[slot.combination_index]
    const draft = props.drafts[slot.key]
    return combo && draft ? [{ slot, combo, draft }] : []
  }))

function unit(combo: Combination) {
  return t(combo.price.unit === 'per_output_second' ? 'videoSpecs.unitSecond' : 'videoSpecs.unitItem')
}

function edit(key: string, field: keyof OfficialDraft, event: Event) {
  emit('change', key, { ...props.drafts[key], [field]: (event.target as HTMLInputElement).value })
}
</script>
