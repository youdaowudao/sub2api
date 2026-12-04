<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { VideoRelayPriceWarning } from '@/types/videoRelay'
defineProps<{warnings:VideoRelayPriceWarning[]; replayed?:boolean; total?:number; truncated?:boolean}>()
defineEmits<{close:[]}>()
const {t}=useI18n()
</script>
<template>
  <section v-if="warnings.length||replayed" data-testid="video-price-warnings" class="card space-y-2 border border-amber-200 p-3 text-sm dark:border-amber-800">
    <div class="flex items-start justify-between gap-2">
      <div>
        <h3 class="font-semibold text-amber-800 dark:text-amber-300">{{ t('admin.videoRelay.warningTitle') }}</h3>
        <p class="text-xs text-gray-500">{{ t('admin.videoRelay.groupRate') }}</p>
        <p class="text-xs text-gray-500">{{ t('admin.videoRelay.amountAtFirst') }}</p>
      </div>
      <button class="btn btn-secondary text-xs" type="button" @click="$emit('close')">{{ t('common.close') }}</button>
    </div>
    <p v-if="total">{{ t('admin.videoRelay.warningTotal',{total}) }} <span v-if="truncated">{{ t('admin.videoRelay.warningTruncated',{count:warnings.length}) }}</span></p>
    <p v-if="replayed">{{ t('admin.videoRelay.replayed') }}</p>
    <div v-for="(w,i) in warnings" :key="i" class="rounded-lg bg-amber-50 p-2 dark:bg-amber-900/20 break-words">
      <p class="font-medium">{{ [w.account_name,w.group_name,w.model,w.resolution].filter(Boolean).join(' · ') }}
        <span v-if="w.min_seconds">{{ w.min_seconds }}<span v-if="w.max_seconds!==w.min_seconds">–{{ w.max_seconds }}</span>s</span>
      </p>
      <p>{{ t('admin.videoRelay.'+w.reason) }} <span v-if="(w.count??1)>1">({{ w.count }})</span></p>
      <p v-if="w.component === 'reference_video'" class="text-xs">{{ t('admin.videoRelay.referencePrice') }}</p>
      <p v-if="w.has_reference_video !== undefined" class="text-xs">{{ t(w.has_reference_video ? 'admin.videoRelay.referenceVideo' : 'admin.videoRelay.noReferenceVideo') }}</p>
      <ul v-if="w.missing_reasons" class="list-disc pl-5 text-xs">
        <li v-for="(count, reason) in w.missing_reasons" :key="reason">{{ t('admin.videoRelay.'+reason) }} ({{ count }})</li>
      </ul>
      <p v-if="w.selling_amount!==undefined || w.cost_amount!==undefined" class="text-xs">
        {{ t('admin.videoRelay.sellingAmount') }}: {{ w.selling_amount ?? '—' }} <span v-if="w.selling_unit">({{ t('admin.videoRelay.'+w.selling_unit) }})</span>
        · {{ t('admin.videoRelay.costAmount') }}: {{ w.cost_amount ?? '—' }} <span v-if="w.cost_unit">({{ t('admin.videoRelay.'+w.cost_unit) }})</span>
      </p>
    </div>
  </section>
</template>
