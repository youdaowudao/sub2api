<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import VideoPriceRulesField from '@/components/admin/channel/VideoPriceRulesField.vue'
import { type VideoRelaySpecFields } from './openAIVideoSettings'
import type { VideoRelayPriceRule } from '@/types/videoRelay'

const settings = defineModel<Partial<VideoRelaySpecFields>>({required:true})
const props = defineProps<{ defaults?: VideoRelaySpecFields; specOnly?: boolean }>()
const { t } = useI18n()

const discrete = computed(() => (settings.value.allowed_seconds?.length ?? 0) > 0)
const mode = computed(() => props.defaults && settings.value.allowed_seconds === undefined ? 'inherit' : discrete.value ? 'discrete' : 'range')

const durationFields=['min_seconds','max_seconds','default_seconds','allowed_seconds'] as const
type DurationDraft=Pick<Partial<VideoRelaySpecFields>,typeof durationFields[number]>
const durationDrafts=new Map<string,DurationDraft>()
let mappingDraft:VideoRelaySpecFields['models_by_seconds']

function setMode(value: string) {
  const row=settings.value
  durationDrafts.set(mode.value,{
    min_seconds:row.min_seconds,max_seconds:row.max_seconds,default_seconds:row.default_seconds,
    allowed_seconds:row.allowed_seconds?.slice()
  })
  const prior=durationDrafts.get(value)
  if(prior){
    for(const field of durationFields)delete row[field]
    for(const [key,v] of Object.entries(prior))if(v!==undefined)Object.assign(row,{[key]:v})
    return
  }
  if(value==='inherit'){
    delete row.allowed_seconds
  }else if(value==='discrete'){
    const first=row.default_seconds??props.defaults?.default_seconds??5
    row.allowed_seconds=[first]
    if(!props.defaults)row.min_seconds=row.max_seconds=first
  }else{
    row.allowed_seconds=[]
  }
}

function secondsChange(event: Event) {
  const input = event.target as HTMLInputElement
  const tokens = input.value.split(/[,，\s]+/).filter(Boolean)
  const values = tokens.map(Number)
  const valid = values.length > 0 && values.length <= 32 && values.every(v => Number.isInteger(v) && v >= 1 && v <= 2147483647)
  input.setCustomValidity(valid ? '' : t(values.length > 32 ? 'admin.videoRelay.limit32' : 'admin.videoRelay.invalidSeconds'))
  if (!valid) return
  settings.value.allowed_seconds = [...new Set(values)].sort((a,b) => a-b)
  if (!props.defaults) {
    settings.value.min_seconds = Math.min(...values)
    settings.value.max_seconds = Math.max(...values)
  }
}

const switchText = computed(() => Object.entries(settings.value.models_by_seconds ?? {}).map(([seconds,model]) => seconds + '=' + model).join('\n'))
function switchChange(event: Event) {
  const input = event.target as HTMLTextAreaElement
  const rows: Record<string,string> = {}
  const lines = input.value.split('\n').map(x=>x.trim()).filter(Boolean)
  let valid = lines.length <= 32
  for (const line of lines) {
    const at = line.indexOf('=')
    const seconds = line.slice(0,at).trim()
    const model = line.slice(at+1).trim()
    if (at < 1 || !/^[1-9][0-9]*$/.test(seconds) || Number(seconds) > 2147483647 || model.length === 0 || [...model].length > 100 || rows[seconds]) {valid=false;break}
    rows[seconds]=model
  }
  input.setCustomValidity(valid ? '' : t(lines.length > 32 ? 'admin.videoRelay.limit32' : 'admin.videoRelay.invalidSwitch'))
  if (valid) settings.value.models_by_seconds = rows
}

function toggleSwitch(event:Event) {
 if((event.target as HTMLInputElement).checked) settings.value.models_by_seconds=mappingDraft??{}
 else {mappingDraft=settings.value.models_by_seconds;delete settings.value.models_by_seconds}
}
function setCostMode(value: string) {
  if (value === 'inherit') delete settings.value.cost_rules
  else settings.value.cost_rules = []
}
function updateCosts(value: VideoRelayPriceRule[]) {settings.value.cost_rules=value}
type TimingKey = 'expected_minutes'|'longest_observed_minutes'|'timing_note'
const timingKeys=['expected_minutes','longest_observed_minutes'] as const
function timingValue(key:TimingKey) {
  return settings.value[key] !== undefined ? settings.value[key] : props.defaults?.[key]
}
function timingLabel(key:TimingKey) {
  const value=timingValue(key)
  const filled=value!==undefined&&value!==null&&value!==''
  const label=filled?String(value):t('admin.videoRelay.notFilled')
  return props.defaults&&settings.value[key]===undefined
    ? t('admin.videoRelay.inheritedTiming',{value:label})
    : filled ? t('admin.videoRelay.explicitTiming',{value:label}) : label
}
function setTimingMode(value: string) {
  if (value === 'inherit') {
    delete settings.value.expected_minutes; delete settings.value.longest_observed_minutes; delete settings.value.timing_note
  } else if (value === 'custom') {
    settings.value.expected_minutes = props.defaults?.expected_minutes ?? null
    settings.value.longest_observed_minutes = props.defaults?.longest_observed_minutes ?? null
    settings.value.timing_note = props.defaults?.timing_note ?? ''
  } else {
    settings.value.expected_minutes = null
    settings.value.longest_observed_minutes = null
    settings.value.timing_note = ''
  }
}
const timingExplicit = computed(() => settings.value.expected_minutes !== undefined || settings.value.longest_observed_minutes !== undefined || settings.value.timing_note !== undefined)
function timeChange(key: 'expected_minutes'|'longest_observed_minutes', event: Event) {
  const value = (event.target as HTMLInputElement).value
  settings.value[key] = value === '' ? null : Number(value)
}
function noteChange(event:Event) {
  const input=event.target as HTMLInputElement
  input.setCustomValidity([...input.value].length > 200 ? t('admin.videoRelay.limit200') : '')
  settings.value.timing_note=input.value
}
</script>

<template>
  <div class="space-y-3">
    <label class="block text-sm">{{ t('admin.videoRelay.durationMode') }}
      <select :value="mode" class="input mt-1" @change="setMode(($event.target as HTMLSelectElement).value)">
        <option v-if="defaults" value="inherit">{{ t('admin.videoRelay.inherit') }}</option>
        <option value="range">{{ t('admin.videoRelay.continuous') }}</option>
        <option value="discrete">{{ t('admin.videoRelay.discrete') }}</option>
      </select>
    </label>
    <label v-if="mode==='discrete'" class="block text-sm">{{ t('admin.videoRelay.allowedSeconds') }} · {{ t('admin.videoRelay.limit32') }}
      <input :value="settings.allowed_seconds?.join(', ')" class="input mt-1" placeholder="5, 10, 15" required @change="secondsChange" />
    </label>
    <div class="space-y-1">
      <label v-if="defaults" class="flex items-center gap-2 text-xs">
        <input type="checkbox" :checked="settings.models_by_seconds !== undefined" @change="toggleSwitch" />
        {{ t('admin.videoRelay.customSwitch') }}
      </label>
      <label v-if="!defaults || settings.models_by_seconds!==undefined" class="block text-sm">{{ t('admin.videoRelay.modelSwitch') }} · {{ t('admin.videoRelay.limit32') }}
        <textarea :value="switchText" class="input mt-1 min-h-16" placeholder="5=video-5s" @change="switchChange" />
      </label>
    </div>
    <div v-if="!specOnly" class="space-y-1">
      <label v-if="defaults" class="block text-sm">{{ t('admin.videoRelay.costRules') }}
        <select :value="settings.cost_rules===undefined?'inherit':'custom'" class="input mt-1" @change="setCostMode(($event.target as HTMLSelectElement).value)">
          <option value="inherit">{{ t('admin.videoRelay.inherit') }}</option>
          <option value="custom">{{ t('admin.videoRelay.customCost') }}</option>
        </select>
      </label>
      <VideoPriceRulesField v-if="!defaults || settings.cost_rules!==undefined" :model-value="settings.cost_rules ?? []" cost @update:model-value="updateCosts" />
    </div>
    <div v-if="!specOnly" class="space-y-2">
      <label v-if="defaults" class="flex items-center gap-2 text-xs">
        <input type="checkbox" :checked="timingExplicit" @change="setTimingMode(($event.target as HTMLInputElement).checked?'custom':'inherit')" />
        {{ t('admin.videoRelay.customTiming') }}
      </label>
      <div class="grid grid-cols-1 gap-2 sm:grid-cols-2" data-testid="video-timing-values">
        <label v-for="key in timingKeys" :key="key" class="text-xs">
          {{ t('admin.videoRelay.'+key) }}
          <span class="block text-gray-500 break-words">{{ timingLabel(key) }}</span>
          <input v-if="!defaults || timingExplicit" :value="timingValue(key) ?? ''" type="number" min="1" step="1" class="input mt-1" @input="timeChange(key,$event)" />
        </label>
      </div>
      <label class="block text-xs">
        {{ t('admin.videoRelay.timingNote') }} · {{ t('admin.videoRelay.limit200') }}
        <span class="block text-gray-500 break-words">{{ timingLabel('timing_note') }}</span>
        <input v-if="!defaults || timingExplicit" :value="timingValue('timing_note') ?? ''" class="input mt-1" @input="noteChange" />
      </label>
      <p class="text-xs text-gray-500">{{ t('admin.videoRelay.timingHelp') }}</p>
      <button v-if="timingExplicit" type="button" class="text-xs text-gray-500" @click="setTimingMode('clear')">{{ t('admin.videoRelay.clearTiming') }}</button>
    </div>
  </div>
</template>
