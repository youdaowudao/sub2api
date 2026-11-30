<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import VideoRelayAdvancedSettings from './VideoRelayAdvancedSettings.vue'
import VideoRelayReferenceSettings from './VideoRelayReferenceSettings.vue'
import VideoRelayOverrideEditor from './VideoRelayOverrideEditor.vue'
import VideoRelayQuoteRows from './VideoRelayQuoteRows.vue'
import VideoRelayBulkEditor from './VideoRelayBulkEditor.vue'
import VideoRelayCostImport from './VideoRelayCostImport.vue'
import type { VideoRelayQuoteGroup } from '@/types/videoRelay'
import { collectVideoRelayQuoteCandidates } from './videoRelayQuoteCandidates'
import { OPENAI_VIDEO_MAX_SECONDS, OPENAI_VIDEO_RESOLUTIONS, normalizeVideoResolution, type OpenAIVideoSettings } from './openAIVideoSettings'

const settings = defineModel<OpenAIVideoSettings>({ required: true })
const { t } = useI18n()
const props=withDefaults(defineProps<{
  advanced?:boolean
  mappings?:Array<{from:string;to:string}>
  allowedModels?:string[]
  quoteGroups?:VideoRelayQuoteGroup[]
  quoteGroupsComplete?:boolean
  unrestrictedModels?:boolean
  bulkEnabled?:boolean
  pricingBaseUrl?:string
  pricingProxyId?:number|null
}>(),{advanced:true,mappings:()=>[],allowedModels:()=>[],quoteGroups:()=>[],quoteGroupsComplete:true})
const customModel=ref('')
const savedNames=computed(()=>Object.keys(settings.value.model_overrides??{}))
const quoteCandidates=computed(()=>collectVideoRelayQuoteCandidates(props.quoteGroups, props.mappings, props.allowedModels, props.unrestrictedModels, savedNames.value))
const confirmedNames=computed(()=>[...new Set(quoteCandidates.value.flatMap(group=>group.concrete.map(row=>row.base)))])
const quotesUncertain=computed(()=>!props.quoteGroupsComplete || quoteCandidates.value.some(group=>group.unknown.length))
const checkedModels = ref<string[]>([])
// Losing quote evidence must not silently clear selections or saved rows.
// Prior selected rows remain visible, but cannot participate in an unapplied
// preview unless they are re-confirmed or explicitly configured as overrides.
const names=computed(()=>[...new Set([...confirmedNames.value, ...savedNames.value, ...checkedModels.value])])
const exactModel = (name:string) => name.trim() === name && name.length > 0 && [...name].length <= 100 && !/[*?]|\p{Cc}/u.test(name)
const editableNames=computed(()=>[...new Set([...confirmedNames.value, ...savedNames.value])].filter(exactModel))
const selectedModels = computed(() => names.value.filter(name => checkedModels.value.includes(name) && exactModel(name)))
const bulkSelectionReady=computed(()=>selectedModels.value.length > 0 && selectedModels.value.length <= 500 && selectedModels.value.every(name=>editableNames.value.includes(name)))
const bulkTool = ref<'spec' | 'cost' | null>(null)
const showBulkTools = computed(() => props.advanced && props.bulkEnabled)
// Both existing preview editors already guard changes of settings/selection.
// Also discard previews when their quote evidence or mapping scope changes.
const quoteScope=computed(()=>JSON.stringify({groups:props.quoteGroups,complete:props.quoteGroupsComplete,mappings:props.mappings,allowed:props.allowedModels,unrestricted:props.unrestrictedModels}))
watch(quoteScope,()=>{bulkTool.value=null},{flush:'sync'})
watch(bulkSelectionReady,ready=>{if(!ready)bulkTool.value=null},{flush:'sync'})
watch(showBulkTools, enabled => {
  if (!enabled) {
    bulkTool.value = null
    checkedModels.value = []
  }
}, { flush: 'sync' })
function selectAllModels() {
  checkedModels.value = [...editableNames.value]
}
function applyBulk(next: OpenAIVideoSettings) {
  if (!showBulkTools.value || !bulkTool.value || !bulkSelectionReady.value) return
  settings.value = next
  bulkTool.value = null
}
const resolutionOptions=computed(()=>[...new Set([...OPENAI_VIDEO_RESOLUTIONS,...settings.value.resolutions])])
function addResolution(event: Event) {
  const input=event.target as HTMLInputElement
  if(!input.value.trim())return
  const resolution=normalizeVideoResolution(input.value)
  input.setCustomValidity(resolution?'':t('admin.videoRelay.invalidResolution'))
  if(resolution){settings.value.resolutions=[...new Set([...settings.value.resolutions,resolution])].sort((a,b)=>parseInt(a)-parseInt(b));input.value=''}
}
function enableOverride(model:string){
  if(!settings.value.model_overrides)settings.value.model_overrides={}
  if(exactModel(model) && !Object.prototype.hasOwnProperty.call(settings.value.model_overrides,model) && Object.keys(settings.value.model_overrides).length < 500) {
    settings.value.model_overrides={...settings.value.model_overrides,[model]:{}}
  }
}
function removeOverride(model:string){
  if(settings.value.model_overrides)delete settings.value.model_overrides[model]
}
function addModel(){
  const value=customModel.value.trim()
  if(exactModel(value)){enableOverride(value);customModel.value=''}
}
function changeStatusIdentity(event: Event) {
  const value = (event.target as HTMLSelectElement).value
  if (value === 'path_bound') settings.value.status_identity = 'path_bound'
  else if (value === 'strict') delete settings.value.status_identity
}
const secondsFields = [
  { field: 'min_seconds', name: 'min', label: 'admin.accounts.openai.videoMinSeconds' },
  { field: 'default_seconds', name: 'default', label: 'admin.accounts.openai.videoDefaultSeconds' },
  { field: 'max_seconds', name: 'max', label: 'admin.accounts.openai.videoMaxSeconds' },
] as const
</script>

<template>
  <div class="space-y-3" data-testid="video-settings-specification">
    <fieldset>
      <legend class="input-label mb-2">{{ t('admin.accounts.openai.videoResolutions') }}</legend>
      <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
        <label
          v-for="resolution in resolutionOptions"
          :key="resolution"
          class="flex items-center gap-2 rounded-lg border border-gray-200 px-3 py-2 text-sm dark:border-dark-600"
        >
          <input
            v-model="settings.resolutions"
            type="checkbox"
            class="rounded border-gray-300 text-primary-600 focus:ring-primary-500 dark:border-dark-500"
            :data-testid="`openai-video-resolution-${resolution}`"
            :value="resolution"
            :disabled="settings.resolutions.length === 1 && settings.resolutions[0] === resolution"
          />
          <span class="text-gray-700 dark:text-gray-200">{{ resolution }}</span>
        </label>
      </div>
    <label v-if="advanced" class="mt-2 block text-xs">{{ t('admin.videoRelay.addResolution') }}
        <input class="input mt-1" placeholder="1440p / 4k" @change="addResolution" />
      </label>
    </fieldset>
    <div class="grid grid-cols-1 gap-2 sm:grid-cols-3">
      <label v-for="item in secondsFields" :key="item.field" class="block">
        <span class="input-label">{{ t(item.label) }}</span>
        <input
          v-model.number="settings[item.field]"
          type="number"
          class="input"
          :data-testid="`openai-video-${item.name}-seconds`"
          min="1"
          :max="OPENAI_VIDEO_MAX_SECONDS"
          step="1"
          required
        />
      </label>
    </div>
    <template v-if="advanced">
      <label class="block min-w-0 text-sm">{{ t('admin.videoRelay.statusIdentity') }}
        <select :value="settings.status_identity === 'path_bound' ? 'path_bound' : 'strict'" class="input mt-1 min-w-0 max-w-full" data-testid="video-status-identity" @change="changeStatusIdentity">
          <option value="strict">{{ t('admin.videoRelay.statusIdentityStrict') }}</option>
          <option value="path_bound">{{ t('admin.videoRelay.statusIdentityPathBound') }}</option>
        </select>
        <span class="mt-1 block break-words text-xs text-gray-500 dark:text-gray-400">{{ t('admin.videoRelay.statusIdentityHelp') }}</span>
      </label>
      <label class="block text-sm">{{ t('admin.videoRelay.referenceFormat') }}
        <select :value="settings.reference_format ?? 'arrays'" class="input mt-1" data-testid="video-reference-format" @change="settings.reference_format = ($event.target as HTMLSelectElement).value as 'arrays' | 'frame_and_references'">
          <option value="arrays">{{ t('admin.videoRelay.referenceArrays') }}</option>
          <option value="frame_and_references">{{ t('admin.videoRelay.referenceFrames') }}</option>
        </select>
      </label>
      <VideoRelayReferenceSettings :model-value="settings" />
      <VideoRelayAdvancedSettings :model-value="settings" />
      <VideoRelayQuoteRows :candidates="quoteCandidates" :complete="quoteGroupsComplete" :models-by-seconds="settings.models_by_seconds" :excluded-bases="Object.keys(settings.model_overrides??{})" />
      <section class="space-y-2 border-t border-gray-200 pt-3 dark:border-dark-600">
        <h4 class="font-medium">{{ t('admin.videoRelay.overrides') }}</h4>
        <p v-if="quotesUncertain && quoteGroupsComplete" class="text-xs text-amber-600">{{ t('admin.videoRelay.incompleteQuote') }}</p>
        <p class="text-xs text-gray-500">{{ t('admin.videoRelay.overrideHelp') }} · {{ t('admin.videoRelay.limit500') }}</p>
        <div v-if="showBulkTools" class="space-y-2 rounded-lg border border-gray-200 p-2 dark:border-dark-600" data-testid="video-relay-bulk-tools">
          <div class="flex flex-wrap items-center gap-2 text-sm">
            <span>{{ t('admin.videoRelay.bulk.selectedCount', { count: selectedModels.length }) }}</span>
            <button type="button" class="btn btn-secondary text-xs" data-testid="video-relay-select-all" :disabled="!editableNames.length" @click="selectAllModels">{{ t('admin.videoRelay.bulk.selectAll') }}</button>
            <button type="button" class="btn btn-secondary text-xs" @click="checkedModels = []">{{ t('admin.videoRelay.bulk.clearSelection') }}</button>
          </div>
          <div class="flex flex-wrap gap-2">
            <button type="button" class="btn btn-secondary max-w-full whitespace-normal text-xs" data-testid="video-relay-open-bulk" :disabled="!bulkSelectionReady" @click="bulkTool = 'spec'">{{ t('admin.videoRelay.bulk.title') }}</button>
            <button type="button" class="btn btn-secondary max-w-full whitespace-normal text-xs" data-testid="video-relay-open-cost" :disabled="!bulkSelectionReady" @click="bulkTool = 'cost'">{{ t('admin.videoRelay.costImport.title') }}</button>
          </div>
          <p v-if="selectedModels.length > 500" class="text-xs text-amber-600">{{ t('admin.videoRelay.limit500') }}</p>
          <VideoRelayBulkEditor v-if="bulkTool === 'spec'" :settings="settings" :selected-models="selectedModels" @apply="applyBulk" @cancel="bulkTool = null" />
          <VideoRelayCostImport v-if="bulkTool === 'cost'" :settings="settings" :selected-models="selectedModels" :base-url="pricingBaseUrl ?? ''" :proxy-id="pricingProxyId ?? null" @apply="applyBulk" @cancel="bulkTool = null" />
        </div>
        <div v-for="model in names" :key="model" class="space-y-2 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <label class="flex min-w-0 items-center gap-2">
              <input v-if="showBulkTools && (editableNames.includes(model) || checkedModels.includes(model))" v-model="checkedModels" type="checkbox" :value="model" class="shrink-0 rounded border-gray-300 text-primary-600 dark:border-dark-500" data-testid="video-relay-select-model" />
              <span class="min-w-0 break-all text-sm font-medium">{{ model }}</span>
            </label>
            <button type="button" class="btn btn-secondary text-xs" @click="settings.model_overrides?.[model] ? removeOverride(model) : enableOverride(model)">
              {{ t(settings.model_overrides?.[model]?'admin.videoRelay.removeOverride':'admin.videoRelay.addOverride') }}
            </button>
          </div>
          <p v-if="!confirmedNames.includes(model)" class="text-xs text-amber-600" data-testid="video-relay-unmatched-model">
            {{ t(quotesUncertain ? 'admin.videoRelay.unconfirmedModelQuote' : 'admin.videoRelay.noMatchingVideoQuote') }}
          </p>
          <template v-if="settings.model_overrides?.[model]">
            <VideoRelayOverrideEditor :model-value="settings.model_overrides![model]!" :defaults="settings" />
            <VideoRelayQuoteRows :candidates="quoteCandidates" :complete="quoteGroupsComplete" :models-by-seconds="settings.model_overrides?.[model]?.models_by_seconds ?? settings.models_by_seconds" :base="model" />
          </template>
          <p v-else class="text-xs text-gray-500">{{ t('admin.videoRelay.inherit') }}</p>
        </div>
        <div class="flex flex-wrap items-center gap-2">
          <input v-model="customModel" class="input min-w-0 flex-1" maxlength="100" :placeholder="t('admin.videoRelay.modelName')" />
          <button type="button" class="btn btn-secondary" :disabled="!exactModel(customModel.trim())" @click="addModel">{{ t('admin.videoRelay.addOverride') }}</button>
        </div>
      </section>
    </template>
    <div
      class="rounded-lg bg-amber-50 px-3 py-2 text-xs text-amber-700 dark:bg-amber-900/20 dark:text-amber-300"
      data-testid="openai-video-requirements"
    >
      <p class="font-medium">{{ t('admin.accounts.openai.videoRequirementsTitle') }}</p>
      <ol class="mt-1 list-decimal space-y-1 ps-4">
        <li>{{ t('admin.accounts.openai.videoRequirementsKey') }}</li>
        <li>{{ t('admin.accounts.openai.videoRequirementsQueue') }}</li>
        <li>{{ t('admin.accounts.openai.videoRequirementsRejection') }}</li>
        <li>{{ t('admin.accounts.openai.videoRequirementsRefund') }}</li>
      </ol>
    </div>
  </div>
</template>
