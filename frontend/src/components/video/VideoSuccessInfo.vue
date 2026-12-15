<template>
  <div class="vm-sub vm-wrap mt-1" data-test="video-success">
    <template v-if="value && Date.parse(value.expires_at) > now">
      <span v-if="value.source">{{ t(value.source==='feed'?'videoSpecs.autoSource':'videoSpecs.manualSource') }} · </span>
      <strong>{{ t(value.kind === 'output' ? 'videoSpecs.outputRate' : 'videoSpecs.acceptedRate') }} {{ value.percent }}%</strong>
      <div v-if="value.scope === 'model'">{{ t('videoSpecs.modelRate') }}</div>
      <div v-else>{{ t(value.scope==='spec'?'videoSpecs.scopeSpec':'videoSpecs.scopeRes') }}</div>
      <div v-if="value.requests">{{ t('videoSpecs.counts') }} {{ value.successes }} / {{ value.requests }}</div>
      <div v-else>{{ t('videoSpecs.noSamples') }}</div>
      <div>{{ format(value.start) }} – {{ format(value.end) }}</div>
      <div>{{ t('videoSpecs.statsUpdated') }} {{ format(value.updated_at) }}</div>
      <div>{{ t('videoSpecs.statsTime.expires_at') }} {{ format(value.expires_at) }}</div>
    </template>
    <template v-else>{{ t(changed?'videoSpecs.changedSupplyEmpty':'videoSpecs.noStats') }}</template>
  </div>
</template>
<script setup lang="ts">
import { inject, ref, type Ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VideoSuccessDisplay } from '@/api/modelPlaza'
defineProps<{ value?: VideoSuccessDisplay; changed?:boolean }>()
const { t } = useI18n()
const now = inject<Ref<number>>('videoSuccessTime', ref(Date.now()))
const format = (s: string) => new Date(s).toLocaleString()
</script>
