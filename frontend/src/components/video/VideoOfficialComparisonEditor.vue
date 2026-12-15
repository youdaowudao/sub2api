<template>
  <fieldset class="space-y-3" :disabled="disabled">
    <p class="text-sm text-gray-500">{{ t('videoSpecs.officialHint') }}</p>
    <p v-for="key in unmatched" :key="key" class="vm-hint">
      {{ t(pausedKeys?.has(key)?'videoSpecs.paused':'videoSpecs.oldSlot') }} {{ key }}
      <button type="button" class="vm-btn vm-btn-sec" @click="emit('change',key,draftFor())">{{ t('videoSpecs.officialClear') }}</button>
    </p>
    <div v-for="{ slot, combo, draft } in rows" :key="slot.key" class="rounded-lg border border-gray-200 p-3 dark:border-dark-600">
      <p class="flex flex-wrap items-baseline gap-x-2 text-sm">
        <span :class="['vm-res', resolutionClass(combo.resolution)]">{{ resolutionLabel(combo.resolution) }}</span>
        <span>{{ durationText({ seconds: slot.seconds ? { values: [slot.seconds] } : combo.seconds }, t) }}</span>
        <span>{{ t(combo.references.min_videos > 0 ? 'videoSpecs.withVideo' : 'videoSpecs.withoutVideo') }}</span>
        <span>{{ t('videoSpecs.officialSitePrice') }} <b>{{ formatVideoPrice(combo.price.amount) }}</b> {{ unit(combo) }}</span>
      </p>
      <p v-if="combo.price.reference_price_per_second !== undefined" class="mt-1 vm-plus">
        {{ t('videoSpecs.refPlus', { amount: formatVideoPrice(combo.price.reference_price_per_second) }) }}
      </p>
      <label class="mt-2 block">{{ t('videoSpecs.comparisonMode') }}
        <select class="vm-select" :value="draft.examples?'examples':draft.unavailable?'unavailable':'direct'" @change="mode(slot,combo,$event)">
          <option v-for="(label, m) in modeLabels" :key="m" :value="m">{{ label }}</option>
        </select>
      </label>
      <template v-if="draft.examples">
        <div v-for="(e,i) in draft.examples" :key="i" class="mt-2 flex flex-wrap gap-2">
          <label v-for="field in (e.output_unit ? splitFields : fields)" :key="field" class="text-sm">
            {{ t('videoSpecs.'+field) }}
            <input class="input mt-1 w-28" :type="field==='aspect_ratio'?'text':'number'" step="any" :value="e[field]" :disabled="(field==='reference_seconds'||field==='reference_price_per_second')&&!combo.references.min_videos" @input="updateExample(slot.key,draft,i,field,$event)">
          </label>
          <label class="text-sm"><input type="checkbox" :checked="!!e.output_unit" @change="toggleSplit(slot.key,draft,i,e)" /> {{ t('videoSpecs.splitOfficial') }}</label>
          <select v-if="e.output_unit" class="vm-select" :value="e.output_unit" @change="updateExample(slot.key,draft,i,'output_unit',$event)">
            <option value="per_second">{{ t('videoSpecs.unitSecond') }}</option>
            <option value="per_item">{{ t('videoSpecs.unitItem') }}</option>
          </select>
          <span v-if="e.output_unit && officialTotal(e)>0">{{ formatVideoPrice(officialTotal(e)) }}</span>
          <button type="button" class="vm-btn vm-btn-sec" @click="emit('change',slot.key,{...draft,examples:draft.examples.length===1?undefined:draft.examples.filter((_,j)=>j!==i)})">{{ t('videoSpecs.removeExample') }}</button>
        </div>
        <button type="button" class="vm-btn vm-btn-sec" @click="emit('change',slot.key,{...draft,examples:[...draft.examples,blank(slot,combo)]})">{{ t('videoSpecs.addExample') }}</button>
      </template>
      <button v-if="draft.unavailable" type="button" class="vm-btn vm-btn-sec" @click="emit('change',slot.key,draftFor())">{{ t('videoSpecs.officialClear') }}</button>
      <div v-else class="mt-2 grid grid-cols-2 gap-2 sm:grid-cols-[1fr_1fr_auto] sm:items-end">
        <label class="min-w-0 text-sm">
          {{ t('videoSpecs.officialAmount') }} {{ unit(combo) }}
          <input class="input mt-1 w-full" data-testid="video-official-amount" inputmode="decimal" :value="draft.amount" @input="edit(slot.key, 'amount', $event)" />
        </label>
        <label class="min-w-0 text-sm">
          {{ t('videoSpecs.officialDiscount') }}
          <input class="input mt-1 w-full" data-testid="video-official-discount" readonly :value="directDiscount(combo.price.amount,Number(draft.amount)) ?? ''" />
        </label>
        <button type="button" class="vm-btn vm-btn-sec" :disabled="!draft.amount && !draft.examples" @click="emit('change', slot.key, { amount: '', discount: '' })">
          {{ t('videoSpecs.officialClear') }}
        </button>
      </div>
      <p v-if="!validOfficialDraft(draft,slot.key)" class="mt-2 vm-hint" role="status">{{ t(draft.examples?'videoSpecs.exampleInvalid':'videoSpecs.officialInvalid') }}</p>

    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VideoCatalogModel,VideoOfficialSlot,VideoOfficialExample } from '@/api/videoModels'
import { durationText, formatVideoPrice, resolutionClass, resolutionLabel, type Combination } from './videoSpecDisplay'
import { draftFor,directDiscount,officialTotal, validOfficialDraft, type OfficialDraft } from './videoOfficialComparison'

const props = defineProps<{ pausedKeys?:Set<string>; model: VideoCatalogModel; drafts: Record<string, OfficialDraft>; disabled: boolean }>()
const emit = defineEmits<{ change: [key: string, draft: OfficialDraft] }>()
const { t } = useI18n()
const modeLabels = computed(() => ({
  direct: t('videoSpecs.mode_direct'),
  examples: t('videoSpecs.mode_examples'),
  unavailable: t('videoSpecs.mode_unavailable')
}))

const rows = computed(() => [...new Map((props.model.official_slots ?? []).map(slot => [slot.key, slot])).values()]
  .flatMap(slot => {
    const combo = props.model.video.combinations[slot.combination_index]
    const draft = props.drafts[slot.key]
    return combo && draft ? [{ slot, combo, draft }] : []
  }))

const splitFields=['output_seconds','reference_seconds','aspect_ratio','output_price','reference_price_per_second'] as const
function toggleSplit(key:string,draft:OfficialDraft,index:number,e:VideoOfficialExample){
 const {output_seconds,reference_seconds,aspect_ratio}=e
 const changed:VideoOfficialExample={output_seconds,reference_seconds,aspect_ratio,...(e.output_unit?{amount:officialTotal(e)}:{output_unit:'per_second' as const,output_price:0,reference_price_per_second:0})}
 emit('change',key,{...draft,examples:draft.examples?.map((row,i)=>i===index?changed:row)})
}
const fields=['output_seconds','reference_seconds','aspect_ratio','amount'] as const
const unmatched=computed(()=>Object.keys(props.drafts).filter(key=>!props.model.official_slots?.some(s=>s.key===key)&&JSON.stringify(props.drafts[key])!==JSON.stringify(draftFor())))
function blank(slot:VideoOfficialSlot,c:Combination){
 return {output_seconds:slot.seconds??c.seconds.min??0,reference_seconds:c.price.reference_billing_mode?1:0,aspect_ratio:c.required_aspect_ratios?.[0],amount:0}
}
function mode(slot:VideoOfficialSlot,combo:Combination,event:Event){
 const m=(event.target as HTMLSelectElement).value
 emit('change',slot.key,{...draftFor(),amount:m==='unavailable'?'':props.drafts[slot.key].amount,examples:m==='examples'?[blank(slot,combo)]:undefined,unavailable:m==='unavailable'||undefined})
}
function updateExample(key:string,draft:OfficialDraft,index:number,field:typeof fields[number]|typeof splitFields[number]|'output_unit',event:Event){
 const raw=(event.target as HTMLInputElement).value
 const value=field==='aspect_ratio'||field==='output_unit'?raw.trim()||undefined:raw.trim()?Number(raw):NaN
 emit('change',key,{...draft,examples:draft.examples?.map((e,i)=>i===index?{...e,[field]:value}:e)})
}
function unit(combo: Combination) {
  return t(combo.price.unit === 'per_output_second' ? 'videoSpecs.unitSecond' : 'videoSpecs.unitItem')
}

function edit(key: string, field: keyof OfficialDraft, event: Event) {
  emit('change', key, { ...props.drafts[key], [field]: (event.target as HTMLInputElement).value })
}
</script>
