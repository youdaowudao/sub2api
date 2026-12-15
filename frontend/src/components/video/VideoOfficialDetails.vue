<template>
 <span v-if="offer.mismatch && !part" class="vm-sub">{{ t('videoSpecs.exampleMismatch') }}</span>
 <span v-if="offer.unavailable" class="vm-sub">{{ t('videoSpecs.noComparable') }}</span>
 <span v-for="(e,i) in offer.examples" :key="i" class="block text-xs">
  {{ t('videoSpecs.exampleTime',{seconds:e.output_seconds}) }} {{ e.aspect_ratio }}
  <template v-if="e.reference_seconds"> · {{ t('videoSpecs.exampleReference',{seconds:e.reference_seconds}) }}</template>
  <template v-else-if="combo.references.min_videos"> · {{ t('videoSpecs.unknownReference') }}</template>
  <template v-if="part!=='discount'">
   · {{ t('videoSpecs.examplePrice',{amount:formatOfficialAmount(e.amount),site:formatVideoPrice(exampleQuote(combo,e).amount)}) }}
  </template>
  <template v-if="part!=='price'"> · {{ fold(e.discount) }}</template>
 </span>
 <template v-if="offer.amount!=null">
  <span v-if="part!=='discount'">{{ formatOfficialAmount(offer.amount) }} {{ t(combo.price.unit==='per_item'?'videoSpecs.unitItem':'videoSpecs.unitSecond') }}</span>
  <span v-if="part!=='price'&&offer.discount!=null"> {{ fold(offer.discount) }}</span>
  <span v-if="part!=='discount'&&combo.price.reference_billing_mode" class="vm-sub">{{ t('videoSpecs.baseOnly') }}</span>
 </template>
</template>
<script setup lang="ts">
import {useI18n} from 'vue-i18n'
import {exampleQuote,formatOfficialAmount,officialDiscountLabel,type Offer} from './videoOfficialComparison'
import {formatVideoPrice,type Combination} from './videoSpecDisplay'
defineProps<{offer:Offer;combo:Combination;part?:'price'|'discount'}>()
const {t}=useI18n()
function fold(n:number){
 const {key,value}=officialDiscountLabel(n)
 return t('videoSpecs.'+key,{value:value.endsWith('.0')?value.slice(0,-2):value})
}
</script>
