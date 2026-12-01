<template>
  <div class="card space-y-4 p-5" data-testid="checkin-reward-policy">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <h3 class="font-semibold">{{ text('title') }}</h3>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ text('presetHelp') }}</p>
      </div>
      <button type="button" class="btn btn-secondary btn-sm" data-testid="checkin-reward-preset"
        :disabled="disabled || !preset" @click="applyPreset">
        {{ text('applyPreset') }}
      </button>
    </div>

    <label class="flex items-center justify-between gap-3 border-t border-gray-100 pt-4 dark:border-dark-700">
      <span>
        <span class="text-sm font-medium">{{ text('enabled') }}</span>
        <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ text('enabledHelp') }}</span>
      </span>
      <input type="checkbox" class="h-5 w-5 accent-primary-600" data-testid="checkin-reward-enabled"
        :checked="policy.enabled" :disabled="disabled" @change="setPolicy({enabled:($event.target as HTMLInputElement).checked})" />
    </label>
    <p v-if="!config.enabled" class="text-sm text-amber-700 dark:text-amber-300">{{ text('activityOff') }}</p>
    <p v-if="dirty" class="text-sm text-amber-700 dark:text-amber-300">{{ text('draft') }}</p>
    <p v-if="policy.enabled && meanRange" class="text-sm text-gray-500 dark:text-gray-400">
      {{ text('meanRange',{min:formatCheckinExpected(meanRange.min),max:formatCheckinExpected(meanRange.max)}) }}
    </p>

    <div v-if="!policy.enabled" class="rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-800">
      <p>{{ text('uniformHelp') }}</p>
      <div v-if="uniformMean !== null" class="mt-2 flex flex-wrap gap-x-6 gap-y-1">
        <span>{{ text('mean') }}：¥<strong data-testid="checkin-reward-uniform-mean">{{ formatCheckinExpected(uniformMean) }}</strong></span>
        <span>{{ text('expected30') }}：¥<strong data-testid="checkin-reward-uniform-30">{{ formatCheckinExpected(uniformMean * 30) }}</strong></span>
      </div>
      <p v-else data-testid="checkin-reward-uniform-unavailable" class="mt-1 text-xs text-red-700 dark:text-red-300">{{ text('uniformUnavailable') }}</p>
    </div>

    <div class="overflow-x-auto">
      <AdminColumnTable layout-key="checkin-reward-policy" class="w-full min-w-[420px] text-sm">
        <thead>
          <tr class="text-left text-xs text-gray-500 dark:text-gray-400">
            <th scope="col" data-column-key="recharge" class="p-2 font-medium">{{ text('threshold') }}</th>
            <th scope="col" data-column-key="mean" class="p-2 font-medium">{{ text('mean') }}</th>
            <th scope="col" data-column-key="expected30" class="p-2 font-medium">{{ text('expected30') }}</th>
            <th scope="col" data-column-key="actions" data-column-locked class="p-2"><span class="sr-only">{{ text('removeTier') }}</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="(tier,i) in rows" :key="i" :data-testid="'checkin-reward-row-'+i"
            class="border-t border-gray-100 dark:border-dark-700">
            <td class="p-2 align-top">
              <template v-if="i === 0">
                <span class="font-medium" data-testid="checkin-reward-base-threshold">0</span>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ text('baseThreshold') }}</p>
                <label v-if="rows.length > 1" class="mt-1 block text-xs text-gray-500 dark:text-gray-400">
                  {{ text('baseUpperLabel') }}
                  <CheckinNumberInput step="0.01" min="0" max="1000000" class="input mt-1 min-w-24 text-sm"
                    data-testid="checkin-reward-base-upper" :aria-label="text('baseUpperLabel')"
                    :model-value="rows[1].min_recharge" :disabled="policyDisabled"
                    @update:model-value="updateTier(1,{min_recharge:$event})" />
                </label>
                <p v-else class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ text('baseAll') }}</p>
                <p v-if="policy.enabled && boundaryErrors[1]" data-testid="checkin-reward-boundary-error" class="mt-1 text-xs text-red-700 dark:text-red-300" role="alert">
                  {{ text(boundaryErrors[1],{row:2}) }} {{ text('notSaved') }}
                </p>
              </template>
              <template v-else>
                <CheckinNumberInput step="0.01" min="0" max="1000000" class="input min-w-24"
                  data-testid="checkin-reward-threshold" :aria-label="text('rowThreshold',{row:i+1})" :model-value="tier.min_recharge"
                  :disabled="policyDisabled" @update:model-value="updateTier(i,{min_recharge:$event})" />
                <p v-if="policy.enabled && boundaryErrors[i+1] === 'thresholdOrder'" data-testid="checkin-reward-boundary-error" class="mt-1 text-xs text-red-700 dark:text-red-300" role="alert">
                  {{ text('thresholdOrder',{row:i+2}) }} {{ text('notSaved') }}
                </p>
                <p v-else-if="policy.enabled" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                  {{ i + 1 < rows.length ? (boundaryErrors[i+1] ? text('boundaryPending') : text('until',{amount:rows[i+1].min_recharge})) : text('andAbove') }}
                </p>
                <p v-if="policy.enabled && boundaryErrors[i]" data-testid="checkin-reward-boundary-error" class="mt-1 text-xs text-red-700 dark:text-red-300" role="alert">
                  {{ text(boundaryErrors[i],{row:i+1}) }} {{ text('notSaved') }}
                </p>
              </template>
            </td>
            <td class="p-2 align-top">
              <CheckinNumberInput step="0.01" min="0" max="100" class="input min-w-20"
                data-testid="checkin-reward-mean" :aria-label="text('rowMean',{row:i+1})" :model-value="tier.mean"
                :disabled="policyDisabled" @update:model-value="updateTier(i,{mean:$event})" />
            </td>
            <td class="p-2 align-top">
              <template v-if="policy.enabled">
                <input type="number" step="0.30" min="0" max="3000" class="input min-w-20"
                  data-testid="checkin-reward-expected-30" :aria-label="text('rowExpected30',{row:i+1})"
                  :value="expected30(tier.mean)" :disabled="policyDisabled" @change="updateExpected30(i,$event)" />
                <p v-if="reverseError === i" role="alert" class="mt-1 text-xs text-red-700 dark:text-red-300">{{ text('invalidExpected30') }}</p>
                <p v-if="expected30(tier.mean) === ''" role="alert" data-testid="checkin-reward-expected-30-error" class="mt-1 text-xs text-red-700 dark:text-red-300">{{ text('expected30Unavailable') }}</p>
                <p v-if="!preview.valid && preview.error.row === i+1 && !boundaryErrors[i]" role="alert" data-testid="checkin-reward-error"
                  class="mt-1 text-xs text-red-700 dark:text-red-300">
                  {{ text(preview.error.key,{row:i+1}) }} {{ text('notSaved') }}
                </p>
              </template>
              <span v-else class="text-gray-500 dark:text-gray-400">{{ text('tierInactive') }}</span>
            </td>
            <td class="p-2 align-top">
              <button v-if="i>0" type="button" class="btn btn-secondary btn-sm" data-testid="checkin-reward-remove-tier"
                :aria-label="text('removeRow',{row:i+1})" :disabled="policyDisabled" @click="removeTier(i)">
                {{ text('removeTier') }}
              </button>
            </td>
          </tr>
        </tbody>
      </AdminColumnTable>
    </div>
    <p v-if="policy.enabled" class="text-xs text-gray-500 dark:text-gray-400">{{ text('expected30EditHelp') }}</p>
    <button type="button" class="btn btn-secondary btn-sm" data-testid="checkin-reward-add-tier"
      :disabled="policyDisabled || !canAddTier" @click="addTier">{{ text('addTier') }}</button>
    <div class="grid grid-cols-1 items-center gap-2 border-t border-gray-100 pt-4 dark:border-dark-700 sm:grid-cols-[1fr_200px]">
      <label for="checkin-reward-concentration">
        <span class="text-sm font-medium">{{ text('concentration') }}</span>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ text('concentrationHelp') }}</p>
      </label>
      <CheckinNumberInput id="checkin-reward-concentration" min="2" max="100" step="1" class="input"
        data-testid="checkin-reward-concentration" :disabled="policyDisabled" :model-value="policy.concentration" @update:model-value="setPolicy({concentration:$event})" />
    </div>
    <p v-if="!preview.valid && (!policy.enabled || preview.error.row === undefined)" role="alert" data-testid="checkin-reward-error" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">
      {{ text(preview.error.key,{row:preview.error.row ?? ''}) }} {{ text('notSaved') }}
    </p>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ text('previewHelp') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import CheckinNumberInput from './CheckinNumberInput.vue'
import type { CheckinConfig, CheckinRewardPolicy, CheckinRewardPreset, CheckinRewardTier } from '@/api/admin/checkin'
import { MAX_CHECKIN_REWARD_TIERS, applyCheckinRewardPreset, checkinMoneyCents, checkinRewardMeanRange, checkinRewardPreview, formatCheckinExpected } from '@/utils/checkinRewardPolicy'

const props = defineProps<{config:CheckinConfig; preset?:CheckinRewardPreset; disabled:boolean;dirty:boolean}>()
const emit = defineEmits<{(e:'update:config',config:CheckinConfig):void}>()
const {t} = useI18n()
const text = (key:string, params:Record<string,string|number>={}) => t('admin.checkin.rewardPolicy.'+key,params)
const policy = computed(()=>props.config.reward_policy)
const rows = computed(()=>[{min_recharge:0,mean:policy.value.base_mean},...policy.value.tiers])
const policyDisabled = computed(()=>props.disabled || !policy.value.enabled)
const preview = computed(()=>checkinRewardPreview(props.config))
const meanRange = computed(()=>checkinRewardMeanRange(props.config))
const uniformMean = computed(()=>meanRange.value ? (meanRange.value.min+meanRange.value.max)/2 : null)
const boundaryErrors = computed(()=>rows.value.map((tier,i)=>{
  if(i===0)return ''
  const current=checkinMoneyCents(tier.min_recharge,1000000)
  if(current===null)return 'invalidBoundary'
  const previous=checkinMoneyCents(rows.value[i-1].min_recharge,1000000)
  return previous!==null && current<=previous ? 'thresholdOrder' : ''
}))
const reverseError = ref<number|null>(null)
const lastThreshold = computed(()=>checkinMoneyCents(rows.value[rows.value.length-1].min_recharge,1000000))
const canAddTier = computed(()=>rows.value.length < MAX_CHECKIN_REWARD_TIERS && lastThreshold.value !== null && lastThreshold.value < 100000000)
function setPolicy(patch:Partial<CheckinRewardPolicy>) {
  if(props.disabled)return
  reverseError.value=null
  emit('update:config',{...props.config,reward_policy:{...policy.value,...patch}})
}
function applyPreset(){
  if(!props.preset || props.disabled)return
  reverseError.value=null
  emit('update:config',applyCheckinRewardPreset(props.config,props.preset))
}
function updateTier(i:number,patch:Partial<CheckinRewardTier>){
  if(policyDisabled.value)return
  if(i===0){if(patch.mean!==undefined)setPolicy({base_mean:patch.mean});return}
  setPolicy({tiers:policy.value.tiers.map((tier,index)=>index===i-1?{...tier,...patch}:tier)})
}
function expected30(mean:number):string {
  const cents=checkinMoneyCents(mean)
  return cents===null?'':formatCheckinExpected(cents*30)
}
function updateExpected30(i:number,event:Event){
  if(policyDisabled.value)return
  const input=event.target as HTMLInputElement
  const cents=checkinMoneyCents(input.valueAsNumber,3000)
  if(cents===null || cents%30!==0){
    input.value=expected30(rows.value[i].mean)
    reverseError.value=i
    return
  }
  updateTier(i,{mean:cents/30/100})
}
function removeTier(i:number){
  if(!policyDisabled.value && i>0)setPolicy({tiers:policy.value.tiers.filter((_,index)=>index!==i-1)})
}
function addTier(){
  if(policyDisabled.value || !canAddTier.value || lastThreshold.value===null)return
  setPolicy({tiers:[...policy.value.tiers,{min_recharge:Math.min(100000000,lastThreshold.value+10000)/100,mean:rows.value[rows.value.length-1].mean}]})
}
</script>
