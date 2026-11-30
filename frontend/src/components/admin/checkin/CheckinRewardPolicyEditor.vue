<template>
  <div class="card space-y-4 p-5" data-testid="checkin-reward-policy">
    <div class="flex flex-wrap items-start justify-between gap-3">
      <div>
        <h3 class="font-semibold">{{ text('title') }}</h3>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ text('presetHelp') }}</p>
      </div>
      <button type="button" class="btn btn-secondary btn-sm" data-testid="checkin-reward-preset"
        :disabled="disabled || !preset || thresholdCents === null" @click="applyPreset">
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

    <div v-if="!policy.enabled && preview.valid" class="rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-800">
      <p>{{ text('uniformHelp') }}</p>
      <div class="mt-2 flex flex-wrap gap-x-6 gap-y-1">
        <span>{{ text('mean') }}：¥<strong data-testid="checkin-reward-uniform-mean">{{ formatCheckinExpected(preview.meanCents[0]) }}</strong></span>
        <span>{{ text('expected30') }}：¥<strong data-testid="checkin-reward-uniform-30">{{ formatCheckinExpected(preview.meanCents[0] * 30) }}</strong></span>
      </div>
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
                <span class="font-medium" data-testid="checkin-reward-base-threshold">{{ Number.isFinite(config.veteran_threshold) ? config.veteran_threshold : '—' }}</span>
                <p class="text-xs text-gray-500 dark:text-gray-400">{{ text('baseThreshold') }}</p>
              </template>
              <input v-else type="number" step="0.01" min="0" max="1000000" class="input min-w-24"
                data-testid="checkin-reward-threshold" :aria-label="text('rowThreshold',{row:i+1})" :value="tier.min_recharge"
                :disabled="policyDisabled" @input="updateTier(i,{min_recharge:numberValue($event)})" />
              <p v-if="policy.enabled" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
                {{ i + 1 < rows.length ? text('until',{amount:rows[i+1].min_recharge}) : text('andAbove') }}
              </p>
            </td>
            <td class="p-2 align-top">
              <input type="number" step="0.01" min="0" max="100" class="input min-w-20"
                data-testid="checkin-reward-mean" :aria-label="text('rowMean',{row:i+1})" :value="tier.mean"
                :disabled="policyDisabled" @input="updateTier(i,{mean:numberValue($event)})" />
            </td>
            <td class="p-2 align-top">
              <strong v-if="policy.enabled && preview.valid" data-testid="checkin-reward-expected-30">{{ formatCheckinExpected(preview.meanCents[i]*30) }}</strong>
              <span v-else class="text-gray-500 dark:text-gray-400">—</span>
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
    <button type="button" class="btn btn-secondary btn-sm" data-testid="checkin-reward-add-tier"
      :disabled="policyDisabled || !canAddTier" @click="addTier">{{ text('addTier') }}</button>
    <div class="grid grid-cols-1 items-center gap-2 border-t border-gray-100 pt-4 dark:border-dark-700 sm:grid-cols-[1fr_200px]">
      <label for="checkin-reward-concentration">
        <span class="text-sm font-medium">{{ text('concentration') }}</span>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ text('concentrationHelp') }}</p>
      </label>
      <input id="checkin-reward-concentration" type="number" min="2" max="100" step="1" class="input"
        data-testid="checkin-reward-concentration" :disabled="policyDisabled" :value="policy.concentration" @input="setPolicy({concentration:numberValue($event)})" />
    </div>
    <label class="flex items-center justify-between gap-3 border-t border-gray-100 pt-4 dark:border-dark-700">
      <span>
        <span class="text-sm font-medium">{{ text('luckyEnabled') }}</span>
        <span class="mt-1 block text-xs text-gray-500 dark:text-gray-400">{{ text('luckyHelp') }}</span>
      </span>
      <input type="checkbox" class="h-5 w-5 accent-primary-600" data-testid="checkin-reward-lucky-enabled"
        :checked="policy.lucky_enabled" :disabled="policyDisabled" @change="setPolicy({lucky_enabled:($event.target as HTMLInputElement).checked})" />
    </label>
    <div class="grid grid-cols-1 items-center gap-2 sm:grid-cols-[1fr_200px]">
      <label for="checkin-reward-lucky-probability" class="text-sm font-medium">{{ text('luckyProbability') }}</label>
      <input id="checkin-reward-lucky-probability" type="number" step="0.01" min="0" max="100" class="input"
        data-testid="checkin-reward-lucky-probability" :disabled="luckyDisabled" :value="policy.lucky_probability" @input="setPolicy({lucky_probability:numberValue($event)})" />
      <label for="checkin-reward-lucky-min" class="text-sm font-medium">{{ text('luckyMin') }}</label>
      <input id="checkin-reward-lucky-min" type="number" step="0.01" min="0" max="100" class="input"
        data-testid="checkin-reward-lucky-min" :disabled="luckyDisabled" :value="policy.lucky_min" @input="setPolicy({lucky_min:numberValue($event)})" />
      <span class="text-sm font-medium">{{ text('luckyMax') }}</span>
      <span class="text-sm text-gray-500 dark:text-gray-400">¥{{ Number.isFinite(config.veteran_max) ? config.veteran_max.toFixed(2) : '—' }}</span>
    </div>
    <p v-if="!preview.valid" role="alert" data-testid="checkin-reward-error" class="rounded-lg bg-red-50 p-3 text-sm text-red-700 dark:bg-red-900/20 dark:text-red-300">
      {{ text(preview.error.key,{row:preview.error.row ?? ''}) }} {{ text('notSaved') }}
    </p>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ text('previewHelp') }}</p>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import type { CheckinConfig, CheckinRewardPolicy, CheckinRewardPreset, CheckinRewardTier } from '@/api/admin/checkin'
import { MAX_CHECKIN_REWARD_TIERS, applyCheckinRewardPreset, checkinMoneyCents, checkinRewardPreview, formatCheckinExpected } from '@/utils/checkinRewardPolicy'

const props = defineProps<{config:CheckinConfig; preset?:CheckinRewardPreset; disabled:boolean;dirty:boolean}>()
const emit = defineEmits<{(e:'update:config',config:CheckinConfig):void}>()
const {t} = useI18n()
const text = (key:string, params:Record<string,string|number>={}) => t('admin.checkin.rewardPolicy.'+key,params)
const policy = computed(()=>props.config.reward_policy)
const rows = computed(()=>[{min_recharge:props.config.veteran_threshold,mean:policy.value.base_mean},...policy.value.tiers])
const thresholdCents = computed(()=>checkinMoneyCents(props.config.veteran_threshold,1000000))
const policyDisabled = computed(()=>props.disabled || !policy.value.enabled)
const luckyDisabled = computed(()=>policyDisabled.value || !policy.value.lucky_enabled)
const preview = computed(()=>checkinRewardPreview(props.config))
const lastThreshold = computed(()=>checkinMoneyCents(rows.value[rows.value.length-1].min_recharge,1000000))
const canAddTier = computed(()=>rows.value.length < MAX_CHECKIN_REWARD_TIERS && lastThreshold.value !== null && lastThreshold.value < 100000000)
function numberValue(event:Event){return (event.target as HTMLInputElement).valueAsNumber}
function setPolicy(patch:Partial<CheckinRewardPolicy>) {
  if(props.disabled)return
  emit('update:config',{...props.config,reward_policy:{...policy.value,...patch}})
}
function applyPreset(){
  if(!props.preset || props.disabled || thresholdCents.value===null)return
  emit('update:config',applyCheckinRewardPreset(props.config,props.preset))
}
function updateTier(i:number,patch:Partial<CheckinRewardTier>){
  if(policyDisabled.value)return
  if(i===0){if(patch.mean!==undefined)setPolicy({base_mean:patch.mean});return}
  setPolicy({tiers:policy.value.tiers.map((tier,index)=>index===i-1?{...tier,...patch}:tier)})
}
function removeTier(i:number){
  if(!policyDisabled.value && i>0)setPolicy({tiers:policy.value.tiers.filter((_,index)=>index!==i-1)})
}
function addTier(){
  if(policyDisabled.value || !canAddTier.value || lastThreshold.value===null)return
  setPolicy({tiers:[...policy.value.tiers,{min_recharge:Math.min(100000000,lastThreshold.value+10000)/100,mean:rows.value[rows.value.length-1].mean}]})
}
</script>
