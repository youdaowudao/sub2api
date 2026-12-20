<template>
 <template v-if="visible.length">
  <p class="vm-hint px-4 py-3">{{ t('videoSpecs.adminSaleNotice') }}</p>
  <div class="vm-tablewrap">
   <AdminColumnTable layout-key="video-specs-sale" class="vm-table vm-stack" data-testid="video-specs-table">
    <thead><tr><th data-column-key="spec" style="width:21%">{{ t('videoSpecs.spec') }}</th><th data-column-key="mode" style="width:13%">{{ t('videoSpecs.colMode') }}</th><th data-column-key="official" style="width:16%">{{ t('videoSpecs.colOfficial') }}</th><th data-column-key="price" style="width:14%">{{ t('videoSpecs.colPrice') }}</th><th data-column-key="discount" style="width:11%">{{ t('videoSpecs.colDiscount') }}</th><th data-column-key="cost" style="width:13%">{{ t('videoSpecs.colCost') }}</th><th data-column-key="profit" style="width:12%">{{ t('videoSpecs.colProfit') }}</th></tr></thead>
    <tbody v-for="{model,rows} in visible" :key="model.id" :class="'vm-fam-'+familyIndex(model.id)">
     <tr class="vm-model"><td colspan="7"><div class="vm-model-in">
      <div class="vm-name"><span :class="'vm-mono vm-mono-'+familyIndex(model.id)">{{ monogram(model.id) }}</span><div class="vm-name-text"><div class="vm-name-main"><b>{{ splitModelName(model.id).main }}</b><button type="button" class="vm-ic-sm" :title="t('videoSpecs.copyName')" :aria-label="t('videoSpecs.copyName')" @click="copyToClipboard(model.id)" v-html="ICON.copy" /></div><div v-if="splitModelName(model.id).sub" class="vm-name-sub">{{ splitModelName(model.id).sub }}</div></div></div>
      <div class="vm-model-side"><button v-for="action in (['pause','delist'] as const)" :key="action" type="button" class="vm-btn vm-btn-sec vm-btn-sm" :disabled="!canEdit" @click="emit('sale',model.id,action)">{{ t('videoSpecs.'+action) }}</button><span v-for="line in costs[model.id]?.lines ?? []" :key="line.account_id" class="vm-line" :title="line.account_name+' › '+line.base_model"><b>{{ line.account_name }}</b><i>›</i><span>{{ line.base_model }}</span></span><span v-if="model.video.presentation?.note" class="vm-chip vm-chip-mute">{{ t('videoSpecs.hasNote') }}</span><button type="button" class="vm-btn vm-btn-sec vm-btn-sm" :disabled="!canEdit" @click="emit('manage',model)">{{ t('videoSpecs.manage') }}</button></div>
     </div><p v-for="(pause,pi) in model.video.sale_notices" :key="pi" class="vm-note">{{ pause.resolution.toUpperCase() }} · {{ durationText(pause,t) }} · {{ t(pause.with_video?'videoSpecs.withVideo':'videoSpecs.withoutVideo') }} · {{ t('videoSpecs.paused') }}</p><p v-if="model.video.combinations.some(c=>hasSourceVideo(c) && !c.price.reference_billing_mode)" class="vm-note">{{ t('videoSpecs.sourceVideoIncluded') }}</p></td></tr>
     <template v-for="(row,index) in rows" :key="index">
      <tr :class="['vm-row',{'vm-warn':row.level==='lo','vm-bad':row.level==='neg'}]">
       <td class="vm-c-spec">
       <button type="button" class="vm-btn vm-btn-sec vm-btn-sm" :disabled="!canEdit" @click="emit('manage',model,'spec')">{{ t('videoSpecs.editSpec') }}</button>
       <div class="vm-spec"><span class="vm-reslist"><span v-for="res in row.res" :key="res" :class="['vm-res',resolutionClass(res)]">{{ resolutionLabel(res) }}</span></span><span class="vm-dur">{{ durationText(row,t) }}</span></div><p v-for="note in noteLines(row.combinations[0],row.seconds)" :key="note" class="vm-note">{{ note }}</p>
       <details v-if="canEdit" class="mt-1 text-xs"><summary class="cursor-pointer">{{ t('videoSpecs.expandSpecs') }}</summary>
        <template v-for="(c,ci) in row.combinations" :key="ci"><div v-for="spec in specTargets(c,row.seconds)" :key="spec.min_seconds" class="my-1">
         {{ specLabel(spec,t) }}
         <button type="button" class="vm-btn vm-btn-sec vm-btn-sm" @click="emit('sale',model.id,'pause',spec)">{{ t('videoSpecs.pauseSpec') }}</button>
        </div></template>
       </details>
       <VideoSuccessInfo :changed="!!model.supply && !!presentation?.[model.id]?.success?.supply && presentation[model.id].success?.supply!==model.supply" :value="row.combinations[0].upstream_success" /></td>
       <td :tabindex="canEdit?0:undefined" :class="{'cursor-pointer hover:bg-gray-50 dark:hover:bg-gray-800':canEdit}" @click="!($event.target as Element).closest('button,a') && emit('manage',model,'spec')" @keydown.enter.self="emit('manage',model,'spec')" :data-label="t('videoSpecs.colMode')"><div class="vm-modes"><span v-if="row.modes.includes('no')" class="vm-chip vm-chip-mute">{{ t('videoSpecs.modeNo') }}</span><span v-if="row.modes.includes('ref')" class="vm-chip vm-chip-ref">{{ t(row.combinations.some(c=>c.references.single_video_url_required)?'videoSpecs.requiredLink':'videoSpecs.withVideo') }}</span><span v-if="row.price.reference_billing_mode==='reference_seconds'" class="vm-pending-tag">{{ t('videoSpecs.modeDynamic') }}</span><button type="button" class="vm-ic-sm" :title="t('videoSpecs.details')" :aria-label="t('videoSpecs.details')" :aria-expanded="open[model.id]===index" @click="toggle(model.id,index)" v-html="ICON.info" /></div></td>
       <td :tabindex="canEdit?0:undefined" :class="{'cursor-pointer hover:bg-gray-50 dark:hover:bg-gray-800':canEdit}" @click="!($event.target as Element).closest('button,a') && emit('manage',model,'official')" @keydown.enter.self="emit('manage',model,'official')" :data-label="t('videoSpecs.colOfficial')">
        <VideoOfficialDetails v-if="row.quote?.offer" :combo="row.combinations[0]" :offer="row.quote.offer" part="price"/>
        <small v-if="row.quote?.reason&&row.quote.reason!=='discountMismatch'">{{ t('videoSpecs.'+row.quote.reason) }}</small>
       </td>
       <td :tabindex="canEdit?0:undefined" :class="{'cursor-pointer hover:bg-gray-50 dark:hover:bg-gray-800':canEdit}" @click="!($event.target as Element).closest('button,a') && emit('manage',model,'price')" @keydown.enter.self="emit('manage',model,'price')" :data-label="t('videoSpecs.colPrice')"><div class="vm-price"><div class="admin-cell-flex vm-amt"><b class="admin-cell-number" :title="formatVideoPrice(row.price.amount) + ' ' + t(row.price.unit==='per_output_second'?'videoSpecs.unitSecond':'videoSpecs.unitItem')">{{ formatVideoPrice(row.price.amount) }}</b><span>{{ t(row.price.unit==='per_output_second'?'videoSpecs.unitSecond':'videoSpecs.unitItem') }}</span></div><template v-if="row.price.reference_billing_mode==='reference_seconds'"><div class="vm-plus">{{ t('videoSpecs.refPlus',{amount:formatVideoPrice(row.price.reference_price_per_second!)}) }}</div><div class="vm-sub vm-wrap">{{ t('videoSpecs.refHold') }}</div><div v-for="cap in referenceCaps(row.combinations[0],t)" :key="cap" class="vm-sub">{{ cap }}</div></template><div v-else-if="row.modes.includes('ref') && !row.combinations.some(c=>hasSourceVideo(c))" class="vm-sub">{{ t('videoSpecs.referenceIncluded') }}</div></div></td>
       <td :tabindex="canEdit?0:undefined" :class="{'cursor-pointer hover:bg-gray-50 dark:hover:bg-gray-800':canEdit}" @click="!($event.target as Element).closest('button,a') && emit('manage',model,'official')" @keydown.enter.self="emit('manage',model,'official')" :data-label="t('videoSpecs.colDiscount')">
        <small v-if="row.quote?.reason==='discountMismatch'">{{ t('videoSpecs.discountMismatch') }}</small>
        <VideoOfficialDetails v-else-if="row.quote?.offer&&!row.quote.offer.unavailable" :combo="row.combinations[0]" :offer="row.quote.offer" part="discount"/>
        <span v-else>—</span>
       </td>
       <td :tabindex="canEdit?0:undefined" :class="{'cursor-pointer hover:bg-gray-50 dark:hover:bg-gray-800':canEdit}" @click="!($event.target as Element).closest('button,a') && emit('manage',model,'lines')" @keydown.enter.self="emit('manage',model,'lines')" :data-label="t('videoSpecs.colCost')">
        <div v-if="costUnavailable" class="vm-na"><b>—</b></div>
        <template v-else-if="row.level==='unk'">
         <span class="vm-cost-miss">{{ t(reasonKey(row.worst?.cost_reason)) }} · <router-link :to="row.worst?.cost_reason==='ambiguous'?'/admin/channels':'/admin/accounts?account_id='+row.worst?.account_id">{{ t(row.worst?.cost_reason==='ambiguous'?'videoSpecs.goChannels':'videoSpecs.goAccount') }}</router-link></span>
         <div v-if="row.costs.length>1" class="vm-sub">{{ t('videoSpecs.linesNoCost',{count:row.costs.filter(c=>!c.cost).length}) }}</div>
        </template>
        <div v-else-if="row.worst?.cost" class="vm-price">
         <template v-if="row.worst.cost.unit==='mixed'"><b>{{ t('videoSpecs.costTiered') }}</b><div class="vm-sub">{{ t('videoSpecs.costTieredHint') }}</div></template>
         <div v-else class="admin-cell-flex vm-amt"><b class="admin-cell-number" style="font-size:14px;font-weight:600" :title="formatVideoPrice(row.worst.cost.min) + (row.worst.cost.min!==row.worst.cost.max?'–'+formatVideoPrice(row.worst.cost.max):'') + ' ' + t(row.worst.cost.unit==='per_output_second'?'videoSpecs.unitSecond':'videoSpecs.unitItem')">{{ formatVideoPrice(row.worst.cost.min) }}{{ row.worst.cost.min!==row.worst.cost.max?'–'+formatVideoPrice(row.worst.cost.max):'' }}</b><span>{{ t(row.worst.cost.unit==='per_output_second'?'videoSpecs.unitSecond':'videoSpecs.unitItem') }}</span></div>
         <div v-if="row.price.reference_billing_mode==='reference_seconds'" class="vm-plus">{{ t('videoSpecs.refCost',{amount:formatVideoPrice(row.worst.reference_cost_per_second!)}) }}</div>
         <div v-if="row.costs.length>1" class="vm-sub">{{ t('videoSpecs.linesWorst',{count:row.costs.length}) }}</div>
        </div>
       </td>
       <td :tabindex="canEdit?0:undefined" :class="{'cursor-pointer hover:bg-gray-50 dark:hover:bg-gray-800':canEdit}" @click="!($event.target as Element).closest('button,a') && emit('manage',model,'lines')" @keydown.enter.self="emit('manage',model,'lines')" :data-label="t('videoSpecs.colProfit')">
        <div :class="'vm-profit vm-'+row.level"><div v-if="row.price.reference_billing_mode==='reference_seconds'" class="text-xs text-gray-500">{{ t('videoSpecs.componentMargin') }}</div><div class="admin-cell-flex vm-pct"><b class="admin-cell-number" :title="profitText(row.margin,true)">{{ profitText(row.margin,true) }}</b><span v-if="row.margin!==null" class="vm-bar"><i :style="{width:profitWidth(row.margin,line)+'%'}" /></span></div>
         <template v-if="row.level!=='unk' && row.worst?.cost">
          <div v-if="row.price.reference_billing_mode==='reference_seconds'" class="vm-sub">{{ t('videoSpecs.profitSplit',{base:profitText(row.worst.margin_percent),ref:profitText(row.worst.reference_margin_percent)}) }}</div><div v-if="row.price.reference_billing_mode==='reference_seconds' && row.orderMargin!==null" class="vm-sub">{{ t('videoSpecs.orderMargin',{value:row.orderMargin.toFixed(1)+'%'}) }}</div>
          <div v-if="row.price.reference_billing_mode!=='reference_seconds' && row.worst.cost.unit===row.price.unit && row.worst.cost.min===row.worst.cost.max" class="vm-sub">{{ t(row.price.unit==='per_output_second'?'videoSpecs.diffPerSecond':'videoSpecs.diffPerItem',{amount:(row.price.amount-row.worst.cost.min>=0?'+':'−')+formatVideoPrice(Math.abs(row.price.amount-row.worst.cost.min))}) }}</div>
         </template>
        </div>
       </td>
      </tr>
      <tr v-if="open[model.id]===index" class="vm-detail"><td colspan="7"><div class="vm-detail-grid"><div v-for="(c,i) in row.combinations" :key="i"><h4>{{ resolutionLabel(c.resolution) }} · {{ t(c.references.min_videos>0?'videoSpecs.withVideo':'videoSpecs.withoutVideo') }}</h4><ul><li v-for="(item,j) in detailItems(c,t,formatBytes,model.video.max_create_body_bytes)" :key="j">{{ item }}</li></ul></div></div></td></tr>
     </template>
    </tbody>
   </AdminColumnTable>
  </div>
 </template>
 <div v-else class="vm-empty">{{ t(hasModels?'videoSpecs.noMatch':'videoSpecs.empty') }}</div>
 <div class="vm-foot">{{ t('videoSpecs.adminFoot') }}</div>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import VideoOfficialDetails from './VideoOfficialDetails.vue'
import VideoSuccessInfo from './VideoSuccessInfo.vue'
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import type { VideoCatalogModel, VideoCatalogModelCost } from '@/api/videoModels'
import { useClipboard } from '@/composables/useClipboard'
import { formatBytes } from '@/utils/format'
import { ICON, buildAdminRows, costLevel, familyIndex, monogram, splitModelName, resolutionClass, resolutionLabel, durationText, formatVideoPrice, hasSourceVideo, noteLines, specTargets, specLabel, worstOrderMargin, referenceCaps, detailItems, profitText, profitWidth, type DisplayFilter } from './videoSpecDisplay'
const props=defineProps<{presentation?:import('@/api/videoModels').AdminVideoCatalogGroup['presentation'];invalid?:boolean;officialFilter?:string;models:VideoCatalogModel[];hasModels:boolean;costs:Record<string,VideoCatalogModelCost>;filter:DisplayFilter;line:number;costUnavailable:boolean;onlyLow:boolean;canEdit:boolean;resetKey:number}>()
const emit=defineEmits<{sale:[model:string,action:'pause'|'delist',spec?:import('@/api/videoModels').VideoSpecPause];manage:[model:VideoCatalogModel,tab?:'price'|'spec'|'official'|'lines'|'note'|'success']}>()
const {t}=useI18n()
const {copyToClipboard}=useClipboard()
const visible=computed(()=>props.models.map(model=>({model,rows:buildAdminRows(model,{...props.filter,saved:props.presentation?.[model.id]?.official_comparisons,invalid:props.invalid,officialFilter:props.officialFilter,cost:props.costs[model.id],line:props.line,costUnavailable:props.costUnavailable,onlyLow:props.onlyLow}).map(row=>({...row,...costLevel(row.costs,row.price,props.line,props.costUnavailable),orderMargin:props.costUnavailable?null:worstOrderMargin(row)}))})).filter(x=>x.rows.length))
const open=ref<Record<string,number>>({})
function toggle(id:string,index:number){open.value[id]=open.value[id]===index?-1:index}
watch(()=>[props.models,props.filter,props.onlyLow,props.resetKey],()=>{open.value={}}, {deep:true})
function reasonKey(reason?:string){const keys:Record<string,string>={missing:'costMissing',uncovered:'costUncovered',invalid:'costBad',ambiguous:'costAmbiguous'};return 'videoSpecs.'+(keys[reason??'']??'costMissing')}
</script>
