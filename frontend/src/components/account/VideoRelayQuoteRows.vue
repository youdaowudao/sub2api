<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VideoRelayQuoteGroup } from '@/types/videoRelay'

const props=defineProps<{groups: VideoRelayQuoteGroup[]; mappings: Array<{from:string;to:string}>; allowedModels: string[]; base?:string; excludedBases?:string[]; unrestrictedModels?:boolean; modelsBySeconds?:Record<string,string>}>()
const {t}=useI18n()
function matches(pattern:string, name:string):boolean {
  return pattern===name || pattern.endsWith('*')&&name.startsWith(pattern.slice(0,-1))
}
function mapped(mapping: Record<string,string>, model:string, caseInsensitive=false):string {
  const key=caseInsensitive?model.toLowerCase():model
  const entries=Object.entries(mapping).map(([k,v])=>[caseInsensitive?k.toLowerCase():k,v] as const)
  const exact=entries.find(([k])=>k===key)
  if(exact)return exact[1]
  const wildcard=entries.filter(([k])=>matches(k,key)).sort((a,b)=>b[0].length-a[0].length)[0]
  return wildcard?.[1]??model
}
const accountMapping=computed(()=>{
  const mapping:Record<string,string>=Object.create(null)
  for(const name of props.allowedModels)mapping[name]=name
  for(const item of props.mappings)if(item.from.trim()&&item.to.trim())mapping[item.from.trim()]=item.to.trim()
  return mapping
})
const rows=computed(()=>props.groups.map(g=>{
  const cards=g.model_pricing??[]
  const channelMapping=g.channel?.mapping?.openai??{}
  const candidates=new Set<string>()
  const patterns=new Set<string>()
  function add(name:string){if(name.endsWith('*'))patterns.add(name);else if(name)candidates.add(name)}
  for(const card of cards)if(card.billing_mode==='video')card.models.forEach(add)
  Object.keys(accountMapping.value).forEach(add)
  Object.keys(channelMapping).forEach(add)
  for(const card of g.channel?.pricing??[])card.models.forEach(add)
  const supported=(name:string)=>props.unrestrictedModels||Object.keys(accountMapping.value).length===0||Object.keys(accountMapping.value).some(pattern=>matches(pattern,name))
  const forRow=(base:string)=>props.base?base===props.base:!(props.excludedBases??[]).includes(base)
  const pricing=(name:string)=>{
    const key=name.toLowerCase()
    return cards.find(c=>c.models.some(p=>p.toLowerCase()===key))??cards.find(c=>c.models.some(p=>p.endsWith('*')&&matches(p.toLowerCase(),key)))
  }
  const channelAllows=(name:string)=>(g.channel?.pricing??[]).some(c=>c.models.some(p=>matches(p.toLowerCase(),name.toLowerCase())))
  const permitted=(requested:string,channel:string,base:string)=>{
    if(!g.channel?.restrict_models)return true
    const source=g.channel.billing_model_source
    return channelAllows(source==='upstream'?base:source==='requested'?requested:channel)
  }
  const restrictedSeconds=()=>g.channel?.restrict_models&&g.channel.billing_model_source==='upstream'
    ? Object.entries(props.modelsBySeconds??{}).filter(([,final])=>!channelAllows(final)).map(([seconds])=>seconds)
    : []
  const concrete=[...candidates].sort().flatMap(name=>{
    const channel=mapped(channelMapping,name,true)
    const base=mapped(accountMapping.value,channel)
    if(!supported(channel)||!forRow(base))return []
    const card=pricing(name)
    const restricted=!permitted(name,channel,base)
    return [{name,card:card?.billing_mode==='video'?card:null,restricted,restrictedSeconds:restrictedSeconds()}]
  })
  const unknown:string[]=[]
  for(const pattern of [...patterns].sort()){
    const prefix=pattern.slice(0,-1)
    let probe=prefix+'video-relay-price-check'
    while(candidates.has(probe))probe+='-check'
    const channel=mapped(channelMapping,probe,true)
    const base=mapped(accountMapping.value,channel)
    const card=pricing(probe)
    const fixed=(channel!==probe||base!==probe)&&supported(channel)
    const overlap=[...patterns].some(other=>other!==pattern&&other.slice(0,-1).startsWith(prefix))
    if(fixed&&forRow(base)&&!overlap&&card?.billing_mode==='video'){
      concrete.push({name:pattern,card,restricted:!permitted(probe,channel,base),restrictedSeconds:restrictedSeconds()})
    }else if(forRow(base)||!fixed){
      unknown.push(pattern)
    }
  }
  return {group:g,concrete,unknown}
}))
</script>

<template>
  <div class="space-y-1 text-xs text-gray-600 dark:text-gray-300">
    <p class="font-medium">{{ t('admin.videoRelay.associatedPrices') }}</p>
    <p>{{ t('admin.videoRelay.groupRate') }}</p>
    <p v-if="groups.length===0">{{ t('admin.videoRelay.missingQuote') }}</p>
    <template v-for="row in rows" :key="row.group.id">
      <p v-if="!row.concrete.length&&!row.unknown.length">{{ row.group.name }} · {{ t('admin.videoRelay.missingQuote') }}</p>
      <div v-for="name in row.unknown" :key="name" class="break-words">{{ row.group.name }} · {{ name }} · {{ t('admin.videoRelay.unknown_pattern') }}</div>
      <div v-for="item in row.concrete" :key="item.name" class="rounded border border-gray-200 p-2 dark:border-dark-600 break-words">
        <p class="font-medium">{{ row.group.name }} · {{ item.name }}</p>
        <p v-if="item.restricted">{{ t('admin.videoRelay.restricted') }}</p>
        <p v-else-if="item.restrictedSeconds.length">{{ t('admin.videoRelay.restrictedSeconds',{seconds:item.restrictedSeconds.join(', ')}) }}</p>
        <p v-if="!item.card">{{ t('admin.videoRelay.missing_price') }}</p>
        <template v-else-if="item.card.video_rules?.length">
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
