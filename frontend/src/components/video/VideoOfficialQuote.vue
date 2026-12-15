<template>
  <div class="vm-quote">
    <div class="vm-amt">
      <span v-if="resolution">{{ resolutionLabel(resolution) }}</span>
      <span v-if="seconds">{{ t('videoSpecs.secondsOne', { seconds }) }}</span>
      <b>{{ formatVideoPrice(amount) }}</b><span>{{ t(unit === 'per_output_second' ? 'videoSpecs.unitSecond' : 'videoSpecs.unitItem') }}</span>
    </div>
    <VideoOfficialDetails v-if="combo&&official&&(official.examples||official.unavailable||official.mismatch)" :combo="combo" :offer="official"/>
    <div v-else-if="official?.amount!=null" class="vm-official">
      <s :title="'¥' + official.amount">{{ t('videoSpecs.officialQuotedPrice', { price: formatOfficialAmount(official.amount) }) }}</s>
      <span v-if="label" class="vm-official-fold" :class="{ 'vm-official-multiple': label.key === 'officialMultiple' }">
        {{ t('videoSpecs.' + label.key, { value: label.value }) }}
      </span>
      <span v-if="combo?.price.reference_billing_mode" class="vm-sub">{{ t('videoSpecs.baseOnly') }}</span>
    </div>
    <span v-else class="vm-sub">{{ t('videoSpecs.officialUnavailable') }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Offer } from './videoOfficialComparison'
import VideoOfficialDetails from './VideoOfficialDetails.vue'
import { formatVideoPrice, resolutionLabel, type Combination } from './videoSpecDisplay'
import { formatOfficialAmount, officialDiscountLabel } from './videoOfficialComparison'

const props = defineProps<{
  amount: number
  unit: Combination['price']['unit']
  official?: Offer
  combo?:Combination
  resolution?: string
  seconds?: number
}>()
const { t } = useI18n()
const label = computed(() => props.official?.discount === undefined ? undefined : officialDiscountLabel(props.official.discount))
</script>
