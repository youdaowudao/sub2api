<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VideoRelayQuoteGroup } from '@/types/videoRelay'

import { collectVideoRelayQuoteCandidates, channelAllowsVideoQuote, type VideoRelayGroupCandidates } from './videoRelayQuoteCandidates'

const props=withDefaults(defineProps<{groups?: VideoRelayQuoteGroup[]; mappings?: Array<{from:string;to:string}>; allowedModels?: string[]; base?:string; excludedBases?:string[]; unrestrictedModels?:boolean; modelsBySeconds?:Record<string,string>; candidates?:VideoRelayGroupCandidates[]; complete?:boolean}>(),{groups:()=>[],mappings:()=>[],allowedModels:()=>[],complete:true})
const {t}=useI18n()
const allRows=computed(()=>props.candidates ?? collectVideoRelayQuoteCandidates(props.groups, props.mappings, props.allowedModels, props.unrestrictedModels))
const rows=computed(()=>allRows.value.map(row=>({
  group:row.group,
  hasAnyMatch:row.concrete.length>0,
  unknown:props.base ? [] : row.unknown,
  concrete:row.concrete.filter(item=>props.base ? item.base===props.base : !(props.excludedBases??[]).includes(item.base)).map(item=>({
    ...item,
    restrictedSeconds:row.group.channel?.restrict_models && row.group.channel.billing_model_source==='upstream'
      ? Object.entries(props.modelsBySeconds??{}).filter(([,final])=>!channelAllowsVideoQuote(row.group,final)).map(([seconds])=>seconds) : []
  }))
})))
</script>

<template>
  <div class="space-y-1 text-xs text-gray-600 dark:text-gray-300">
    <p class="font-medium">{{ t('admin.videoRelay.associatedPrices') }}</p>
    <p>{{ t('admin.videoRelay.groupRate') }}</p>
    <p v-if="!complete && !base" class="text-amber-600" data-testid="video-relay-quote-incomplete">{{ t('admin.videoRelay.incompleteQuote') }}</p>
    <template v-for="row in rows" :key="row.group.id">
      <p v-if="!base && !row.hasAnyMatch && !row.unknown.length && complete">{{ row.group.name }} · {{ t('admin.videoRelay.noMatchingVideoQuote') }}</p>
      <div v-for="name in row.unknown" :key="name" class="break-words">{{ row.group.name }} · {{ name }} · {{ t('admin.videoRelay.unknown_pattern') }}</div>
      <div v-for="item in row.concrete" :key="item.name" class="rounded border border-gray-200 p-2 dark:border-dark-600 break-words">
        <p class="font-medium">{{ row.group.name }} · {{ item.name }}</p>
        <p v-if="item.restricted">{{ t('admin.videoRelay.restricted') }}</p>
        <p v-else-if="item.restrictedSeconds.length">{{ t('admin.videoRelay.restrictedSeconds',{seconds:item.restrictedSeconds.join(', ')}) }}</p>
        <template v-if="item.card.video_rules?.length">
          <p v-for="(rule,i) in item.card.video_rules" :key="i">
            {{ rule.resolution || t('common.all') }} · {{ rule.min_seconds }}–{{ rule.max_seconds }}s · {{ rule.price ?? '—' }} / {{ t('admin.videoRelay.'+rule.unit) }}
            <span>· {{ t(rule.has_reference_video ? 'admin.videoRelay.referenceVideo' : 'admin.videoRelay.noReferenceVideo') }}</span>
          </p>
        </template>
        <template v-else>
          <p v-for="(tier,i) in item.card.intervals" :key="i">{{ tier.tier_label || t('common.all') }} · {{ tier.per_request_price ?? '—' }} / {{ t('admin.videoRelay.per_second') }} · {{ t('admin.videoRelay.noReferenceVideo') }}</p>
          <p>{{ t('admin.videoRelay.defaultPrice') }}: {{ item.card.per_request_price ?? '—' }} / {{ t('admin.videoRelay.per_second') }} · {{ t('admin.videoRelay.noReferenceVideo') }}</p>
        </template>
        <p>{{ t('admin.videoRelay.multiplier') }}: {{ row.group.video_rate_independent ? row.group.video_rate_multiplier : row.group.rate_multiplier }}</p>
      </div>
    </template>
  </div>
</template>
