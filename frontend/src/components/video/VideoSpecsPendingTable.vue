<template>
 <div v-if="issues.length" class="vm-tablewrap">
  <AdminColumnTable layout-key="video-specs-pending" class="vm-table vm-stack">
   <thead><tr><th data-column-key="issue" style="width:120px">{{ t('videoSpecs.colIssue') }}</th><th data-column-key="model" style="width:30%">{{ t('videoSpecs.colModel') }}</th><th data-column-key="desc">{{ t('videoSpecs.colDesc') }}</th><th data-column-key="actions" data-column-locked style="width:220px">{{ t('common.actions') }}</th></tr></thead>
   <tbody><tr v-for="(issue,i) in issues" :key="i" class="vm-issue">
    <td><span :class="'vm-kind vm-kind-'+meta(issue).style">{{ t('videoSpecs.'+meta(issue).label) }}</span></td>
    <td><div class="vm-issue-id">{{ issue.kind==='invalid'?t('videoSpecs.invalidCard'):issue.model }}</div></td>
    <td><div class="vm-issue-desc">{{ t('videoSpecs.'+meta(issue).desc) }}<small v-for="(line,j) in smalls(issue)" :key="j">{{ line }}</small></div></td>
    <td class="vm-ops"><template v-for="action in actions(issue)" :key="action">
     <router-link v-if="action==='account'||action==='groups'||action==='channels'" :to="action==='account'?'/admin/accounts?account_id='+issue.lines[0]?.account_id:action==='groups'?'/admin/groups':'/admin/channels'" class="vm-btn vm-btn-sec vm-btn-sm"><span v-html="ICON.ext" />{{ t(action==='account'?'videoSpecs.goAccount':action==='groups'?'videoSpecs.goGroups':'videoSpecs.goChannels') }}</router-link>
     <button v-else type="button" :class="['vm-btn','vm-btn-sm',action==='delete'?'vm-btn-danger':action==='new'?'vm-btn-primary':'vm-btn-sec']" :disabled="!canEdit" @click="run(action,issue)">{{ action==='delete'?t(card(issue)?.models.length===1?'videoSpecs.deleteCard':'videoSpecs.removeModel'):t('videoSpecs.'+({price:'editPrice',new:'addPrice',spec:'fixSpec',repair:'repairSpec',clear:'clearNote'}[action])) }}</button>
    </template>
     <template v-if="issue.price_card_index>=0&&issue.model&&!issue.model.includes('*')&&!['disabled','unchecked','shadowed'].includes(issue.kind)">
      <button v-for="a in (['pause','delist'] as const)" :key="a" class="vm-btn vm-btn-sec vm-btn-sm" type="button" :disabled="!canEdit" @click="emit('sale',issue.model,a)">{{ t('videoSpecs.'+a) }}</button>
     </template></td>
   </tr></tbody>
  </AdminColumnTable>
 </div>
 <div v-else class="vm-empty">{{ t('videoSpecs.pendingNone') }}</div>
 <div class="vm-foot">{{ t('videoSpecs.pendingScope') }} {{ t('videoSpecs.onboard') }}</div>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import type { ChannelModelPricing } from '@/api/admin/channels'
import type { VideoSettingsSource } from '@/api/videoModels'
import { ICON, type PendingIssue } from './videoSpecDisplay'
const props=defineProps<{issues:PendingIssue[];cards:ChannelModelPricing[];canEdit:boolean;cardLines:(card:ChannelModelPricing)=>string[]}>()
const emit=defineEmits<{sale:[model:string,action:'pause'|'delist'];price:[card:ChannelModelPricing,model:string];remove:[card:ChannelModelPricing,model:string];new:[model:string];spec:[sources:VideoSettingsSource[]];repair:[];clear:[model:string]}>()
const {t}=useI18n()
function card(issue:PendingIssue){return props.cards[issue.price_card_index]}
function meta(i:PendingIssue){
 return {
 no_route:{style:'route',label:'kindNoRoute',desc:'descNoRoute'},missing_price:{style:'price',label:'kindMissingPrice',desc:'descMissingPrice'},no_sellable:{style:'spec',label:'kindNoSellable',desc:i.restriction==='partial'?'descPartial':'descNoSellable'},restricted:{style:'limit',label:'kindRestricted',desc:i.restriction==='allowlist'?'descAllowlist':'descChannel'},shadowed:{style:'unknown',label:'kindShadowed',desc:'descShadowed'},unverifiable:{style:'unknown',label:'kindUnverifiable',desc:'descUnverifiable'},invalid:{style:'unknown',label:'kindUnverifiable',desc:'invalidCard'},stale_note:{style:'unknown',label:'kindStaleNote',desc:'descStaleNote'},disabled:{style:'limit',label:'kindDisabled',desc:'descDisabled'},unchecked:{style:'unknown',label:'kindUnchecked',desc:'descUnchecked'}
 }[i.kind]
}
function smalls(i:PendingIssue){
 if(i.kind==='invalid')return [t('videoSpecs.invalidCardHint')]
 if(i.kind==='unverifiable')return [t('videoSpecs.hintUnverifiable')]
 if(i.kind==='stale_note')return [i.note||'']
 const blocked=i.kind==='no_sellable'&&card(i)?.video_rules?.some(r=>r.has_reference_video)
  ?i.sources.filter(a=>a.spec_state==='valid'&&(a.overrides[a.base_model??'']?.reference_limits??a.defaults.reference_limits)?.max_videos===0).map(a=>a.name+' · '+t('videoSpecs.noReferenceCapacity')):[]
 return [...blocked,...(['no_route','no_sellable','disabled','unchecked'].includes(i.kind)&&card(i)?props.cardLines(card(i)):[]),...(['missing_price','no_sellable'].includes(i.kind)||i.kind==='restricted'&&i.restriction==='channel'?i.lines.map(l=>l.account_name+' › '+l.base_model):[])]
}
type Action='delete'|'price'|'new'|'account'|'spec'|'groups'|'channels'|'repair'|'clear'
function actions(i:PendingIssue):Action[]{return {no_route:['delete','price'],missing_price:['new','account'],no_sellable:['price','spec'],restricted:['price',i.restriction==='allowlist'?'groups':'channels'],shadowed:['groups'],unverifiable:['price','groups'],invalid:['repair'],stale_note:['clear'],disabled:['price','delete'],unchecked:['price','delete']}[i.kind] as Action[]}
function run(action:Action,i:PendingIssue){
 if(action==='price')emit('price',card(i),i.model)
 else if(action==='delete')emit('remove',card(i),i.model)
 else if(action==='new')emit('new',i.model)
 else if(action==='spec')emit('spec',i.sources)
 else if(action==='repair')emit('repair')
 else if(action==='clear')emit('clear',i.model)
}
</script>
