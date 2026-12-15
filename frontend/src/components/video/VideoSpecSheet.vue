<script setup lang="ts">
import { computed,ref,watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdminVideoCatalogGroup,VideoCatalogModel,VideoPresentationPatch } from '@/api/videoModels'
import type { ChannelModelPricing } from '@/api/admin/channels'
import { specLabel } from './videoSpecDisplay'
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'

const props=defineProps<{group:AdminVideoCatalogGroup;models:VideoCatalogModel[];locked:boolean;saveError:string}>()
const emit=defineEmits<{close:[];dirty:[flag:boolean];presentation:[patch:VideoPresentationPatch];prices:[cards:ChannelModelPricing[]]}>()
const {t}=useI18n()
const columns={tabNote:['family','variant','tabNote'],slotNote:['slotNote'],tabOfficial:['colOfficial'],tabPrice:['basePrice','refPrice']}
type Mode=keyof typeof columns
type Row={id:string;label:string;values:(string|undefined)[];key?:string;ruleIndex?:number;card?:ChannelModelPricing}
const mode=ref<Mode>('tabNote'),review=ref(false),error=ref('')
const edits=ref<Record<string,string>>({})
const numeric=computed(()=>mode.value==='tabPrice'||mode.value==='tabOfficial')
const rows=computed<Row[]>(()=>{
 const out:Row[]=[]
 for(const m of props.models){
  const id=m.id,p=props.group.presentation?.[id]
  if(mode.value==='tabNote'){
   out.push({id,label:'',values:[p?.family??'',p?.variant??'',p?.note??'']})
  }else if(mode.value==='tabPrice'){
   const card=props.group.price_cards[m.source?.price_card_index??-1]
   const editable=card?.models.length===1&&card.models[0]===id&&!id.includes('*')&&card.billing_mode==='video'
   if(!card?.video_rules?.length)out.push({id,label:t('videoSpecs.manage'),values:[]})
   card?.video_rules?.forEach((rule,ruleIndex)=>{
    const label=specLabel({...rule,resolution:rule.resolution||t('common.all'),with_video:rule.has_reference_video},t)+' · '+t(rule.unit==='per_second'?'videoSpecs.unitSecond':'videoSpecs.unitItem')
    out.push({id,label,card,ruleIndex,values:[editable?String(rule.price??''):undefined,editable&&rule.reference_billing_mode?String(rule.reference_price??''):undefined]})
   })
  }else{
   const slots=new Set(m.official_slots?.map(s=>s.key))
   if(mode.value==='slotNote')for(const key of Object.keys(p?.slot_notes??{}))slots.add(key)
   for(const key of slots){
    const [resolution,min,max,video,unit,reference]=key.split('/')
    const label=specLabel({resolution,min_seconds:Number(min),max_seconds:Number(max),with_video:video==='true'},t)+' · '+t(unit==='per_item'?'videoSpecs.unitItem':'videoSpecs.unitSecond')+(reference?' · '+t('videoSpecs.modeDynamic'):'')
    const old=!m.official_slots?.some(s=>s.key===key)
    const saved=p?.official_comparisons?.[key]
    const value=mode.value==='slotNote'?p?.slot_notes?.[key]??'':saved?.unavailable?undefined:String(saved?.amount??'')
    out.push({id,key,label:(old?t('videoSpecs.oldSlot')+' · ':'')+label,values:[value]})
   }
  }
 }
 return out
})
const changes=computed(()=>Object.entries(edits.value).map(([pos,value])=>{
 const [i,j]=pos.split(',').map(Number)
 const row=rows.value[i]
 return {row,col:j,title:columns[mode.value][j],before:row.values[j],value}
}))
watch(()=>changes.value.length,n=>emit('dirty',n>0),{flush:'sync'})
function reset(){edits.value={};error.value='';review.value=false}
function changeMode(next:Mode){
 if(next===mode.value||changes.value.length&&!window.confirm(t('videoSpecs.discard')))return
 reset();mode.value=next
}
function valid(v:string){
 if(!numeric.value)return [...v].length<=300
 if(!v&&mode.value==='tabOfficial')return true
 return /^(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(v)&&Number.isFinite(Number(v))&&Number(v)>0
}
function update(i:number,j:number,v:string){
 error.value=''
 if(v===rows.value[i].values[j])delete edits.value[[i,j].join()]
 else edits.value[[i,j].join()]=v
}
function applyPaste(e:ClipboardEvent,i:number,j:number){
 // A saved column layout can place the editable fields in a different order.
 const tr=(e.currentTarget as HTMLElement).closest('tr')
 const order=Array.from(tr?.querySelectorAll<HTMLElement>('[data-field-index]')??[],cell=>Number(cell.dataset.fieldIndex))
 const start=order.indexOf(j)
 if(start<0)return
 const text=e.clipboardData?.getData('text/plain')??''
 const cells=text.replace(/\r\n?/g,'\n').replace(/\n$/,'').split('\n').map(line=>line.split('\t'))
 const pending:[number,number,string][]=[]
 const targets=new Set<string>()
 for(const [di,line] of cells.entries())for(const [dj,raw] of line.entries()){
  const a=i+di,b=order[start+dj],row=rows.value[a],v=raw.trim()
  if(!v)continue
  const id=JSON.stringify([row?.id,row?.key,row?.ruleIndex,b])
  if(row?.values[b]===undefined||targets.has(id)||!valid(v)){
   error.value=t('videoSpecs.sheetInvalid',{row:a+1,col:start+dj+1});return
  }
  targets.add(id);pending.push([a,b,v])
 }
 for(const args of pending)update(...args)
}
function move(event:KeyboardEvent,i:number,j:number){
 const shift=event.key==='ArrowUp'?-1:event.key==='ArrowDown'||event.key==='Enter'?1:0
 if(!shift)return
 event.preventDefault()
 const table=(event.target as HTMLElement).closest('table')
 for(let a=i+shift;rows.value[a];a+=shift){
  const input=table?.querySelector<HTMLInputElement>('[data-cell="'+a+','+j+'"]')
  if(input){input.focus();input.select();return}
 }
}
const invalid=computed(()=>changes.value.some(c=>!valid(c.value.trim())))
function submit(){
 if(invalid.value||props.locked||!changes.value.length||error.value)return
 if(!review.value){review.value=true;return}
 const prices=new Map<string,ChannelModelPricing>()
 const patch:VideoPresentationPatch={}
 for(const {row:{id,key,ruleIndex,card},title,value} of changes.value){
  const v=value.trim()
  if(mode.value==='tabPrice'&&card&&ruleIndex!==undefined){
   const draft=prices.get(id)??{...card,video_rules:card.video_rules!.map(r=>({...r}))}
   draft.video_rules![ruleIndex][title==='basePrice'?'price':'reference_price']=Number(v)
   prices.set(id,draft)
  }else if(mode.value==='tabOfficial'&&key){
   const examples=props.group.presentation?.[id]?.official_comparisons?.[key]?.examples
   const values=patch.official_comparisons??=Object.create(null)
   const slots=values[id]??=Object.create(null)
   slots[key]=v||examples?{...(v?{amount:Number(v)}:{}),...(examples?{examples}:{})}:null
  }else if(mode.value==='slotNote'&&key){
   const notes=patch.slot_notes??=Object.create(null)
   const slots=notes[id]??=Object.create(null)
   slots[key]=v||null
  }else if(title==='tabNote'){
   const notes=patch.notes??=Object.create(null)
   notes[id]=v
  }else{
   const data=patch.categories??=Object.create(null)
   const saved=props.group.presentation?.[id]
   data[id]={family:saved?.family,variant:saved?.variant,...data[id],[title]:v}
  }
 }
 if(prices.size)emit('prices',[...prices.values()])
 else emit('presentation',patch)
}
</script>

<template>
 <BaseDialog :show="true" :title="t('videoSpecs.sheet')+' · '+group.name" width="extra-wide" :show-close-button="!locked" @close="emit('close')">
  <fieldset :disabled="locked" class="vm min-w-0">
   <div class="vm-tabs"><button v-for="(_,key) in columns" :key="key" type="button" :class="{on:mode===key}" @click="changeMode(key)">{{ t('videoSpecs.'+key) }}</button></div>
   <p class="vm-hint">{{ t('videoSpecs.sheetHelp') }}</p>
   <div v-if="!review" class="max-h-[55vh] overflow-auto">
    <AdminColumnTable :key="mode" :layout-key="'video-spec-sheet-'+mode" class="w-full text-left text-sm">
     <thead class="sticky top-0 bg-white dark:bg-dark-800"><tr><th data-column-key="model" data-column-locked class="p-2">{{ t('videoSpecs.model') }}</th><th v-for="title in columns[mode]" :data-column-key="title" :key="title" class="p-2">{{ t('videoSpecs.'+title) }}</th></tr></thead>
     <tbody><tr v-for="(row,i) in rows" :key="i" class="border-t dark:border-dark-600">
      <td class="max-w-xs break-all p-2">{{ i+1 }} · {{ row.id }}<p class="vm-hint">{{ row.label }}</p></td>
      <td v-for="(title,j) in columns[mode]" :data-field-index="j" :key="title" class="min-w-40 p-1">
       <div v-if="row.values[j]!==undefined" class="flex items-center gap-1">
        <input class="input" :class="{'ring-1 ring-blue-500':edits[[i,j].join()]!==undefined,'!border-red-500':edits[[i,j].join()]!==undefined&&!valid(edits[[i,j].join()].trim())}"
         :data-cell="[i,j].join()" :aria-label="row.id+' '+t('videoSpecs.'+title)" :value="edits[[i,j].join()]??row.values[j]"
         @input="update(i,j,($event.target as HTMLInputElement).value)" @paste.prevent="applyPaste($event,i,j)" @keydown="move($event,i,j)">
        <button v-if="mode!=='tabPrice'" type="button" class="vm-ic-sm" :title="t('videoSpecs.sheetClear')" @click="update(i,j,'')">×</button>
       </div><span v-else>—</span>
      </td>
     </tr></tbody>
    </AdminColumnTable>
   </div>
   <div v-else class="space-y-2 text-sm">
    <strong>{{ t('videoSpecs.sheetTarget') }} · {{ group.name }}</strong>
    <p v-for="(change,i) in changes" :key="i" class="break-all">{{ change.row.id }} · {{ change.row.label }} · {{ t('videoSpecs.'+change.title) }} · {{ change.before||'—' }} → <b>{{ change.value||'—' }}</b></p>
   </div>
   <p v-if="error||props.saveError" role="alert" class="text-red-600">{{ error||props.saveError }}</p>
  </fieldset>
  <template #footer>
   <button class="btn btn-secondary" :disabled="locked" @click="review?review=false:reset()">{{ t(review?'videoSpecs.backToEdit':'videoSpecs.sheetReset') }}</button>
   <button class="btn btn-primary" :disabled="locked||invalid||!!error||!changes.length" @click="submit">{{ t(review?'videoSpecs.confirmChange':'videoSpecs.sheetReview') }}</button>
  </template>
 </BaseDialog>
</template>
