<template>
 <div v-for="line in lines" :key="line.account_id" style="display:flex;flex-direction:column;gap:14px;margin-bottom:14px">
  <div style="display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap"><span class="vm-line" style="max-width:none"><b>{{ line.account_name }}</b><i>›</i><span>{{ line.base_model }}</span></span><router-link :to="'/admin/accounts?account_id='+line.account_id" class="vm-btn vm-btn-sec vm-btn-sm"><span v-html="ICON.ext" />{{ t('videoSpecs.goAccount') }}</router-link></div>
  <p v-if="costUnavailable" class="vm-hint">{{ t('videoSpecs.costUnavailable') }}</p>
  <p v-else-if="line.cost_rules===null" class="vm-hint">{{ t('videoSpecs.costInvalid') }}</p>
  <p v-else-if="!line.cost_rules.length" class="vm-hint">{{ t('videoSpecs.costNotSet') }}</p>
  <AdminColumnTable v-else layout-key="video-specs-cost-rules" class="vm-sub-table">
   <thead><tr><th data-column-key="resolution">{{ t('videoSpecs.resolution') }}</th><th data-column-key="duration">{{ t('videoSpecs.colDuration') }}</th><th data-column-key="mode">{{ t('videoSpecs.colMode') }}</th><th data-column-key="cost">{{ t('videoSpecs.colCost') }}</th><th data-column-key="ref_cost">{{ t('videoSpecs.colRefCost') }}</th></tr></thead>
   <tbody><tr v-for="(rule,i) in line.cost_rules" :key="i">
    <td><span v-if="!rule.resolution" class="vm-chip vm-chip-mute">{{ t('common.all') }}</span><span v-else :class="['vm-res',resolutionClass(rule.resolution)]">{{ resolutionLabel(rule.resolution) }}</span></td>
    <td>{{ ruleDuration(rule) }}</td>
    <td><span :class="['vm-chip',rule.has_reference_video?'vm-chip-ref':'vm-chip-mute']">{{ t(rule.has_reference_video?'videoSpecs.withVideo':'videoSpecs.modeNo') }}</span></td>
    <td><span v-if="rule.price==null" class="vm-sub">{{ t('videoSpecs.costMissing') }}</span><span v-else-if="!Number.isFinite(rule.price)||rule.price<0" class="vm-sub">{{ t('videoSpecs.costBad') }}</span><div v-else class="vm-amt"><b>{{ formatVideoPrice(rule.price) }}</b><span>{{ t(rule.unit==='per_second'?'videoSpecs.unitSecond':'videoSpecs.unitItem') }}</span></div></td>
    <td><template v-if="rule.has_reference_video && rule.reference_billing_mode==='reference_seconds'"><span v-if="rule.reference_price==null" class="vm-sub">{{ t('videoSpecs.costMissing') }}</span><span v-else-if="!Number.isFinite(rule.reference_price)||rule.reference_price<=0" class="vm-sub">{{ t('videoSpecs.costBad') }}</span><template v-else>{{ formatVideoPrice(rule.reference_price) }} {{ t('videoSpecs.unitReferenceSecond') }}</template></template><template v-else>—</template></td>
   </tr></tbody>
  </AdminColumnTable>
  <p class="vm-hint">{{ line.reference_upstream_limits===null?t('videoSpecs.refLimitsNone'):t('videoSpecs.refLimits',{items:limitsText(line.reference_upstream_limits)}) }}</p>
 </div>
 <p class="vm-hint">{{ t('videoSpecs.linesHint') }}</p>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import type { VideoCatalogLine } from '@/api/videoModels'
import { ICON, resolutionClass, resolutionLabel, durationText, formatVideoPrice } from './videoSpecDisplay'
defineProps<{lines:VideoCatalogLine[];costUnavailable:boolean}>()
const {t}=useI18n()
function ruleDuration(rule:NonNullable<VideoCatalogLine['cost_rules']>[number]){return durationText({seconds:{min:rule.min_seconds,max:rule.max_seconds}},t)}
function limitsText(l:NonNullable<VideoCatalogLine['reference_upstream_limits']>){return [...(l.video_max_seconds!==undefined?[t('videoSpecs.refSingleMax',{seconds:l.video_max_seconds})]:[]),...(l.video_total_max_seconds!==undefined?[t('modelPlaza.video.videoTotalSeconds',{seconds:l.video_total_max_seconds})]:[]),...(l.video_total_le_output?[t('modelPlaza.video.videoWithinOutput')]:[])].join(' · ')}
</script>
