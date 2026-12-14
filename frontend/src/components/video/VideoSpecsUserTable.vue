<template>
 <div class="vm-card">
  <p class="vm-hint px-4 py-3">{{ t('videoSpecs.saleNotice') }}</p>
  <div class="vm-tablewrap">
   <AdminColumnTable :layout-key="undefined" class="vm-table vm-stack" data-testid="video-specs-table">
    <colgroup><col style="width:30%"><col><col style="width:17%"><col style="width:17%"></colgroup>
    <thead>
     <tr class="vm-h1"><th rowspan="2" data-column-key="spec">{{ t('videoSpecs.spec') }}</th><th rowspan="2" data-column-key="references">{{ t('videoSpecs.references') }}</th><th colspan="2" class="vm-th-group" data-column-key="price">{{ t('videoSpecs.priceGroup') }}</th></tr>
     <tr class="vm-h2"><th data-column-key="without"><span class="vm-th-dot">{{ t('videoSpecs.withoutVideo') }}</span></th><th data-column-key="with"><span class="vm-th-dot ref">{{ t('videoSpecs.withVideo') }}</span></th></tr>
    </thead>
    <tbody v-for="{model,rows} in visible" :key="model.id" :class="'vm-fam-'+familyIndex(model.id)">
     <tr class="vm-model"><td colspan="4"><div class="vm-model-in">
      <div class="vm-name"><span :class="'vm-mono vm-mono-'+familyIndex(model.id)">{{ monogram(model.id) }}</span><div class="vm-name-text"><div class="vm-name-main"><b>{{ splitModelName(model.id).main }}</b><button type="button" class="vm-ic-sm" :title="t('videoSpecs.copyName')" :aria-label="t('videoSpecs.copyName')" @click="copyToClipboard(model.id)" v-html="ICON.copy" /></div><div v-if="splitModelName(model.id).sub" class="vm-name-sub">{{ splitModelName(model.id).sub }}</div></div></div>
     </div><p v-if="model.video.presentation?.note" class="vm-note">{{ model.video.presentation.note }}</p><p v-for="(pause,pi) in model.video.sale_notices" :key="pi" class="vm-note">{{ pause.resolution.toUpperCase() }} · {{ durationText(pause,t) }} · {{ t(pause.with_video?'videoSpecs.withVideo':'videoSpecs.withoutVideo') }} · {{ t('videoSpecs.paused') }}</p><p v-if="model.video.combinations.some(c=>hasSourceVideo(c) && !c.price.reference_billing_mode)" class="vm-note">{{ t('videoSpecs.sourceVideoIncluded') }}</p></td></tr>
     <template v-for="(row,index) in rows" :key="index">
      <tr class="vm-row">
       <td class="vm-c-spec"><div class="vm-spec"><span class="vm-reslist"><span v-for="res in row.res" :key="res" :class="['vm-res',resolutionClass(res)]">{{ resolutionLabel(res) }}</span></span><span class="vm-dur">{{ durationText(row,t) }}</span></div></td>
       <td class="vm-c-mats" :data-label="t('videoSpecs.references')"><div class="vm-mats">
        <span v-if="materialSummary(row).textOnly" class="vm-mat vm-mat-none">{{ t('modelPlaza.video.textOnly') }}</span>
        <template v-else>
         <span v-if="(materialSummary(row).images ?? 0)>0" class="vm-mat vm-mat-img" v-html="ICON.img+t('videoSpecs.images')+' <b>'+materialSummary(row).images+'</b>'" />
         <span v-if="(materialSummary(row).videos ?? 0)>0" class="vm-mat vm-mat-vid" v-html="ICON.vid+t('videoSpecs.videos')+' <b>'+materialSummary(row).videos+'</b>'" />
         <span v-if="(materialSummary(row).audios ?? 0)>0" class="vm-mat vm-mat-aud" v-html="ICON.aud+t('videoSpecs.audios')+' <b>'+materialSummary(row).audios+'</b>'" />
         <span v-if="materialSummary(row).last || materialSummary(row).first" class="vm-mat vm-mat-frame" v-html="ICON.frame+t(materialSummary(row).last?'videoSpecs.frameFirstLast':'videoSpecs.frameFirst')" />
         <span v-if="materialSummary(row).total!==undefined" class="vm-mat vm-mat-total">{{ t('videoSpecs.totalMax',{count:materialSummary(row).total}) }}</span>
        </template>
        <button type="button" class="vm-ic-sm" :title="t('videoSpecs.details')" :aria-label="t('videoSpecs.details')" :aria-expanded="open[model.id]===index" @click="toggle(model.id,index)" v-html="ICON.info" />
       </div></td>
       <td v-for="side in sides" :key="side" :data-label="t(side==='no'?'videoSpecs.withoutVideo':'videoSpecs.withVideo')">
        <div v-if="!row[side]" class="vm-na"><b>—</b><span>{{ t(side==='no' && row.ref?.references.single_video_url_required?'videoSpecs.requiredLink':missingPriceKey(row,side,model.video.combinations)) }}</span></div>
        <template v-else-if="row.steps && !row.official[side].length">
         <div class="vm-ladder"><template v-for="step in row.steps" :key="step.s"><span>{{ t('videoSpecs.secondsOne',{seconds:step.s}) }}</span><b>{{ formatVideoPrice(step[side]!.price.amount) }}</b></template><div class="vm-ladder-u">{{ t(row[side]!.price.unit==='per_output_second'?'videoSpecs.ladderPerSecond':'videoSpecs.ladderPerItem') }}</div></div>
         <div class="vm-sub">{{ t('videoSpecs.officialUnavailable') }}</div>
        </template>
        <div v-else class="vm-price">
         <template v-if="row.official[side].length">
          <VideoOfficialQuote v-for="(line,lineIndex) in row.official[side]" :key="lineIndex" v-bind="line" :unit="row[side]!.price.unit" />
         </template>
         <VideoOfficialQuote v-else :amount="row[side]!.price.amount" :unit="row[side]!.price.unit" />
         <template v-if="row[side]!.price.reference_billing_mode==='reference_seconds'">
          <div class="vm-plus">{{ t('videoSpecs.refPlus',{amount:formatVideoPrice(row[side]!.price.reference_price_per_second!)}) }}</div>
          <div class="vm-sub vm-wrap">{{ t('videoSpecs.refHold') }}</div>
          <div v-for="cap in referenceCaps(row[side]!,t)" :key="cap" class="vm-sub">{{ cap }}</div>
         </template>
         <div v-else-if="!row.steps && row[side]!.price.unit==='per_output_second'" class="vm-sub">{{ t('videoSpecs.startFrom',{seconds:startSecond(row.seconds),amount:formatVideoPrice(row[side]!.price.amount*startSecond(row.seconds))}) }}</div>
        </div>
        <p v-for="note in noteLines(row[side])" :key="note" class="vm-note">{{ note }}</p>
        <div v-if="side==='ref' && includedReference(row.ref) && !hasSourceVideo(row.ref!)" class="vm-sub">{{ t('videoSpecs.referenceIncluded') }}</div>
       <VideoSuccessInfo v-if="row[side]" :value="row[side]?.upstream_success" />
       </td>
      </tr>
      <tr v-if="open[model.id]===index" class="vm-detail"><td colspan="4"><div class="vm-detail-grid"><template v-for="side in sides" :key="side"><div v-if="row[side]"><h4>{{ t(side==='no'?'videoSpecs.withoutVideo':'videoSpecs.withVideo') }}</h4><ul><li v-for="(item,i) in detailItems(row[side]!,t,formatBytes,model.video.max_create_body_bytes)" :key="i">{{ item }}</li></ul></div></template></div></td></tr>
     </template>
    </tbody>
   </AdminColumnTable>
  </div>
 </div>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import VideoSuccessInfo from './VideoSuccessInfo.vue'
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import VideoOfficialQuote from './VideoOfficialQuote.vue'
import type { VideoCatalogModel } from '@/api/videoModels'
import { useClipboard } from '@/composables/useClipboard'
import { formatBytes } from '@/utils/format'
import { ICON, buildUserRows, familyIndex, monogram, splitModelName, resolutionClass, resolutionLabel, durationText, materialSummary, missingPriceKey, formatVideoPrice, hasSourceVideo, noteLines, includedReference, startSecond, referenceCaps, detailItems, type DisplayFilter } from './videoSpecDisplay'
import { indexOfficialOffers, officialPriceLines } from './videoOfficialComparison'
const props=defineProps<{models:VideoCatalogModel[];filter:DisplayFilter;resetKey:number}>()
const {t}=useI18n()
const {copyToClipboard}=useClipboard()
const sides=['no','ref'] as const
const visible=computed(()=>props.models.map(model=>{
 const offers=indexOfficialOffers(model)
 const rows=buildUserRows(model.video.combinations,props.filter).map(row=>({
  ...row,official:{no:officialPriceLines(row,'no',offers),ref:officialPriceLines(row,'ref',offers)},
 }))
 return {model,rows}
}).filter(x=>x.rows.length))
const open=ref<Record<string,number>>({})
function toggle(id:string,index:number){open.value[id]=open.value[id]===index?-1:index}
watch(()=>[props.models,props.filter,props.resetKey],()=>{open.value={}}, {deep:true})
</script>
