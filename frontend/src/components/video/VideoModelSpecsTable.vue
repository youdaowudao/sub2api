<template>
  <section class="min-w-0 space-y-4" data-testid="video-model-specs">
    <div class="card space-y-3 p-4">
      <div class="flex flex-wrap items-end justify-between gap-3">
        <div class="min-w-0 flex-1">
          <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('videoSpecs.title') }}</h2>
          <p class="mt-1 text-sm text-gray-500 dark:text-dark-400">{{ t(admin ? 'videoSpecs.adminIntro' : 'videoSpecs.userIntro') }}</p>
        </div>
        <button class="btn btn-secondary" :disabled="loading || saving" type="button" @click="refresh">{{ t('common.refresh') }}</button>
      </div>
      <div class="flex flex-wrap items-end gap-3">
        <label class="min-w-0 flex-1 basis-44">
          <span class="input-label">{{ t('videoSpecs.group') }}</span>
          <select :value="groupId" :disabled="loading || saving" class="input" data-testid="video-catalog-group" @change="changeGroup">
            <option v-for="group in groups" :key="group.id" :value="group.id">{{ group.name }}{{ group.status !== 'active' ? ' · ' + t('videoSpecs.inactive') : '' }}</option>
          </select>
        </label>
        <label class="min-w-0 flex-1 basis-44">
          <span class="input-label">{{ t('common.search') }}</span>
          <input v-model="search" :disabled="sorting" class="input" :placeholder="t('videoSpecs.searchHint')" />
        </label>
        <label class="min-w-0 flex-1 basis-28">
          <span class="input-label">{{ t('videoSpecs.resolution') }}</span>
          <select v-model="resolution" :disabled="sorting" class="input">
            <option value="">{{ t('common.all') }}</option>
            <option v-for="value in resolutions" :key="value" :value="value">{{ value }}</option>
          </select>
        </label>
        <label class="min-w-0 flex-1 basis-32">
          <span class="input-label">{{ t('videoSpecs.references') }}</span>
          <select v-model="material" :disabled="sorting" class="input">
            <option value="">{{ t('common.all') }}</option>
            <option value="images">{{ t('videoSpecs.images') }}</option>
            <option value="videos">{{ t('videoSpecs.videos') }}</option>
            <option value="audios">{{ t('videoSpecs.audios') }}</option>
          </select>
        </label>
      </div>
      <div v-if="admin && selected" class="flex flex-wrap gap-2">
        <button class="btn btn-secondary" type="button" :disabled="!canEdit || sorting" @click="openNewPrice">{{ t('videoSpecs.addPrice') }}</button>
        <button class="btn btn-secondary" type="button" :disabled="!canEdit || sorting" @click="openRepair">{{ t('videoSpecs.repairSpec') }}</button>
        <button class="btn btn-secondary" type="button" :disabled="!canEdit || sorting || !catalog?.models.length || !!catalog?.video_catalog" @click="startSort">{{ t('videoSpecs.sort') }}</button>
      </div>
      <p v-if="error" role="alert" class="break-words text-sm text-red-600 dark:text-red-400">{{ error }}</p>
      <p v-if="notice" role="status" class="break-words text-sm text-primary-600 dark:text-primary-400">{{ notice }}</p>
      <p v-if="loading" class="text-sm text-gray-500" role="status">{{ t('common.loading') }}</p>
      <p v-else-if="catalog?.video_catalog" class="text-sm text-gray-500">{{ t('videoSpecs.unavailable') }}</p>
      <p v-else-if="admin && selected && !selected.enabled" class="text-sm text-gray-500">{{ t('videoSpecs.notEnabled') }}</p>
      <p v-else-if="!catalog || !catalog.models.length" class="text-sm text-gray-500">{{ t('videoSpecs.empty') }}</p>
    </div>

    <div v-if="sorting" class="card space-y-3 p-4">
      <p class="text-sm text-gray-500">{{ t('videoSpecs.sortHint') }}</p>
      <VueDraggable v-model="sortDraft" handle=".video-sort-handle" :disabled="saving" class="space-y-2">
        <div v-for="(id, index) in sortDraft" :key="id" class="flex min-w-0 items-center gap-3 rounded-lg border border-gray-200 bg-gray-50 p-3 dark:border-dark-600 dark:bg-dark-800">
          <button type="button" class="video-sort-handle cursor-grab px-2 text-gray-500" :aria-label="t('videoSpecs.drag')">⠿</button>
          <span class="text-xs tabular-nums text-gray-500">{{ index + 1 }}</span>
          <span class="min-w-0 flex-1 break-all font-medium">{{ id }}</span>
          <button type="button" class="btn btn-secondary" :disabled="!index || saving" @click="move(index,-1)" :aria-label="t('videoSpecs.up')">↑</button>
          <button type="button" class="btn btn-secondary" :disabled="index === sortDraft.length - 1 || saving" @click="move(index,1)" :aria-label="t('videoSpecs.down')">↓</button>
        </div>
      </VueDraggable>
      <div class="flex justify-end gap-2">
        <button class="btn btn-secondary" :disabled="saving" @click="sorting=false">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" :disabled="saving" @click="savePresentation({order:sortDraft})">{{ t('videoSpecs.saveOrder') }}</button>
      </div>
    </div>

    <div v-else-if="visibleModels.length" class="card overflow-x-auto" data-testid="video-specs-table">
      <AdminColumnTable :layout-key="admin ? 'video-model-specs' : undefined" class="w-full min-w-[780px] border-collapse text-sm">
        <thead>
          <tr class="text-left text-xs font-semibold">
            <th scope="col" data-column-key="model" class="spec-model px-4 py-3">{{ t('videoSpecs.model') }}</th>
            <th scope="col" data-column-key="output" class="spec-output px-4 py-3">{{ t('videoSpecs.output') }}</th>
            <th scope="col" data-column-key="references" class="spec-material px-4 py-3">{{ t('videoSpecs.references') }}</th>
            <th scope="col" data-column-key="selling" class="spec-selling px-4 py-3">{{ t('videoSpecs.selling') }}</th>
            <th v-if="admin" scope="col" data-column-key="actions" data-column-locked class="px-4 py-3">{{ t('common.actions') }}</th>
          </tr>
        </thead>
        <tbody v-for="model in visibleModels" :key="model.id" class="border-t border-gray-200 dark:border-dark-700">
          <tr v-for="(combination,index) in model.combinations" :key="index" class="border-b border-gray-100 dark:border-dark-700">
            <th scope="rowgroup" :aria-hidden="index!==0 ? true : undefined" class="spec-model w-[22%] px-4 py-3 text-left align-top">
              <template v-if="index===0">
                <div class="flex items-start gap-2">
                  <span class="min-w-0 break-all font-mono text-sm font-semibold">{{ model.id }}</span>
                  <button type="button" class="shrink-0 text-xs text-primary-600" @click="copyToClipboard(model.id)">{{ t('videoSpecs.copy') }}</button>
                </div>
                <template v-if="noteId===model.id">
                  <textarea v-model="noteDraft" :disabled="saving" maxlength="600" rows="4" class="input mt-2 text-sm font-normal" :placeholder="t('videoSpecs.noteExample')" />
                  <p class="mt-1 text-xs font-normal text-gray-500">{{ t('videoSpecs.noteHint') }} · {{ [...noteDraft].length }}/300</p>
                  <div class="mt-2 flex flex-wrap gap-2">
                    <button class="btn btn-primary" :disabled="saving || [...noteDraft].length>300" @click="savePresentation({notes:{[model.id]:noteDraft}})">{{ t('common.save') }}</button>
                    <button class="btn btn-secondary" :disabled="saving" @click="noteId=''">{{ t('common.cancel') }}</button>
                  </div>
                </template>
                <p v-else-if="model.video.presentation?.note" class="mt-2 whitespace-pre-wrap break-words text-xs font-normal leading-relaxed">{{ model.video.presentation.note }}</p>
                <button v-if="admin && noteId!==model.id" type="button" class="mt-2 text-xs font-normal text-primary-600" :disabled="!canEdit" @click="editNote(model.id,model.video.presentation?.note)">{{ t('videoSpecs.editNote') }}</button>
              </template>
            </th>
            <td class="spec-output w-[17%] px-4 py-3 align-top">
              <div class="font-semibold">{{ combination.resolution }}</div>
              <div class="mt-1 text-xs">{{ duration(combination) }} s</div>
              <div class="mt-1 text-xs text-gray-500">{{ t('videoSpecs.bodyLimit', {size: formatBytes(model.video.max_create_body_bytes)}) }}</div>
            </td>
            <td class="spec-material w-[32%] px-4 py-3 align-top">
              <div class="flex flex-wrap gap-1 text-xs">
                <span class="spec-chip">{{ t('videoSpecs.images') }} {{ known(combination.references.max_images) }}</span>
                <span class="spec-chip">{{ t('videoSpecs.videos') }} {{ known(combination.references.max_videos) }}</span>
                <span class="spec-chip">{{ t('videoSpecs.audios') }} {{ known(combination.references.max_audios) }}</span>
                <span class="spec-chip">{{ t('videoSpecs.total') }} {{ known(combination.references.max_total) }}</span>
              </div>
              <div v-if="combination.references.min_videos" class="mt-1 text-xs">{{ t('videoSpecs.minVideos', {count:combination.references.min_videos}) }}</div>
              <p v-if="combination.reference_video_status" class="mt-1 text-xs">{{ t('modelPlaza.video.status.'+combination.reference_video_status) }}</p>
              <details class="mt-2 text-xs">
                <summary class="cursor-pointer font-medium">{{ t('videoSpecs.details') }}</summary>
                <ul class="mt-1 space-y-1 break-words">
                  <li v-for="detail in referenceDetails(combination)" :key="detail">{{ detail }}</li>
                </ul>
              </details>
            </td>
            <td class="spec-selling px-4 py-3 align-top">
              <div class="font-mono text-base font-semibold tabular-nums">${{ combination.price.amount }}</div>
              <span class="text-xs">{{ t(combination.price.unit==='per_item'?'modelPlaza.video.perItem':'modelPlaza.video.perOutputSecond') }}</span>
              <p v-if="combination.price.reference_billing_mode === 'reference_seconds'" class="text-xs">{{ t('modelPlaza.video.referenceAdditional',{price:combination.price.reference_price_per_second}) }}</p>
              <details v-if="admin && index===0 && cardFor(model)" class="mt-2 text-xs">
                <summary class="cursor-pointer font-medium">{{ t('videoSpecs.basePrice') }}</summary>
                <p>{{ t('videoSpecs.multiplier', {value:selected?.rate_multiplier}) }}</p>
                <ul class="mt-1 space-y-1">
                  <li v-for="line in cardLines(cardFor(model)!)" :key="line">{{ line }}</li>
                </ul>
              </details>
            </td>
            <td v-if="admin" class="w-[14%] px-3 py-3 align-top">
              <div v-if="index===0" class="flex flex-col items-start gap-2">
                <button class="btn btn-secondary text-xs" :disabled="!canEdit || !cardFor(model)" @click="openPrice(cardFor(model)!,model.id)">{{ t('videoSpecs.editPrice') }}</button>
                <button class="btn btn-secondary text-xs" :disabled="!canEdit || !model.source?.accounts.length" @click="openSpecs(model.source!.accounts)">{{ t('videoSpecs.editSpec') }}</button>
              </div>
            </td>
          </tr>
        </tbody>
      </AdminColumnTable>
    </div>

    <div v-if="admin && selected && !sorting" class="card space-y-3 p-4">
      <h3 class="font-semibold">{{ t('videoSpecs.configuredPrices') }}</h3>
      <p class="text-sm text-gray-500">{{ t('videoSpecs.configuredHint') }}</p>
      <div v-for="(card,index) in selected.price_cards" :key="index" class="flex min-w-0 flex-wrap items-start gap-3 rounded-lg border border-gray-200 p-3 dark:border-dark-700">
        <div class="min-w-0 flex-1">
          <p class="break-all font-mono text-sm">{{ cardModels(card).join(' · ') || t('videoSpecs.invalidCard') }}</p>
          <ul class="mt-1 space-y-1 text-xs text-gray-500">
            <li v-for="line in cardLines(card)" :key="line">{{ line }}</li>
          </ul>
        </div>
        <button v-if="editableCard(card)" class="btn btn-secondary" :disabled="!canEdit" @click="openPrice(card)">{{ t('videoSpecs.editPrice') }}</button>
        <p v-else class="text-xs text-gray-500">{{ t('videoSpecs.invalidCardHint') }}</p>
      </div>
      <p v-if="!selected.price_cards.length" class="text-sm text-gray-500">{{ t('videoSpecs.noPrice') }}</p>
      <div v-if="pendingNotes.length" class="space-y-2 border-t border-gray-200 pt-3 dark:border-dark-700">
        <h4 class="font-medium">{{ t('videoSpecs.pendingNotes') }}</h4>
        <div v-for="[id,info] in pendingNotes" :key="id" class="flex flex-wrap items-start gap-2 text-sm">
          <div class="min-w-0 flex-1 break-all">{{ id }}<p class="text-gray-500">{{ info.note }}</p></div>
          <button class="btn btn-secondary" :disabled="!canEdit" @click="clearPending(id)">{{ t('videoSpecs.clearNote') }}</button>
        </div>
      </div>
    </div>

    <BaseDialog :show="dialog==='price'" :title="t(newPrice?'videoSpecs.addPrice':'videoSpecs.editPrice')" width="wide" :show-close-button="!saving" @close="closeDialog">
      <form id="video-price-form" @submit.prevent="savePrice">
        <fieldset :disabled="saving" class="space-y-4">
        <p class="text-sm text-gray-500">{{ t('videoSpecs.priceHint', {value:selected?.rate_multiplier}) }}</p>
        <label v-if="newPrice" class="block text-sm">{{ t('videoSpecs.model') }}
          <input v-model.trim="newModelID" required maxlength="100" class="input mt-1" :placeholder="'video-example'" />
        </label>
        <label v-if="priceModel && originalPrice && originalPrice.models.length>1 && !originalPrice.models.some(m=>m.endsWith('*'))" class="block text-sm">
          {{ t('videoSpecs.scope') }}
          <select v-model="priceScope" class="input mt-1" @change="applyScope">
            <option value="model">{{ t('videoSpecs.oneModel',{model:priceModel}) }}</option>
            <option value="card">{{ t('videoSpecs.wholeCard') }}</option>
          </select>
        </label>
        <p v-if="originalPrice" class="break-all text-xs text-gray-500">{{ t('videoSpecs.affected') }}: {{ priceDraft?.models.join(' · ') }}</p>
        <PricingEntryCard v-if="priceDraft" :entry="priceDraft" :platform="originalPrice?.platform || 'openai'" customer-video-pricing enable-video-rules video-only @update="priceDraft=$event" />
        <p v-if="dialogError" role="alert" class="text-sm text-red-600">{{ dialogError }}</p>
        </fieldset>
      </form>
      <template #footer>
        <button class="btn btn-secondary" :disabled="saving" @click="closeDialog">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="submit" form="video-price-form" :disabled="saving">{{ t('common.save') }}</button>
      </template>
    </BaseDialog>

    <BaseDialog :show="dialog==='spec'" :title="t('videoSpecs.editSpec')" width="wide" :show-close-button="!saving" @close="closeDialog">
      <form id="video-spec-form" @submit.prevent="saveSpec">
        <fieldset :disabled="saving" class="space-y-4">
        <p class="text-sm text-gray-500">{{ t('videoSpecs.specHint') }}</p>
        <p v-if="repairLoading" class="text-sm text-gray-500">{{ t('common.loading') }}</p>
        <p v-else-if="!sources.length" class="text-sm text-gray-500">{{ t('videoSpecs.noAccounts') }}</p>
        <label v-else class="block text-sm">{{ t('videoSpecs.account') }}
          <select :value="sourceIndex" class="input mt-1" @change="selectSource">
            <option v-for="(source,index) in sources" :key="source.account_id+'-'+(source.base_model||index)" :value="index">{{ source.name }} (#{{ source.account_id }}) · {{ source.base_model || source.status }}</option>
          </select>
        </label>
        <div v-if="repairMode" class="flex gap-2">
          <button type="button" class="btn btn-secondary" :disabled="repairLoading||repairPage<=1" @click="getRepairAccounts(repairPage-1)">{{ t('myVideos.previous') }}</button>
          <button type="button" class="btn btn-secondary" :disabled="repairLoading||!repairMore" @click="getRepairAccounts(repairPage+1)">{{ t('myVideos.next') }}</button>
        </div>
        <template v-if="source">
          <p v-if="source.group_ids?.length" class="text-xs text-gray-500">{{ t('videoSpecs.group') }}: {{ source.group_ids.map(id=>source.groups?.find(g=>g.id===id)?.name||'#'+id).join(' · ') }}</p>
          <p v-if="!source.videos_configured" class="text-sm text-gray-500">{{ t('videoSpecs.enableFirst') }}</p>
          <p v-else-if="!source.has_settings_object || !source.has_valid_route" class="text-sm text-gray-500">{{ t('videoSpecs.setupFirst') }}</p>
          <template v-else>
            <p v-if="source.spec_state!=='valid'" class="text-sm text-gray-500">{{ t('videoSpecs.invalidSpec') }} {{ t(source.spec_issue==='reference_upstream_limits'?'videoSpecs.invalidDuration':source.spec_issue==='reference_limits'?'videoSpecs.invalidReference':'videoSpecs.invalidOutput') }}</p>
            <label class="block text-sm">{{ t('videoSpecs.scope') }}
              <select  :value="target" data-testid="video-spec-target" class="input mt-1" @change="changeTarget">
                <option value="override">{{ t('videoSpecs.modelSpec') }}</option>
                <option value="defaults">{{ t('videoSpecs.defaultSpec') }}</option>
              </select>
            </label>
            <template v-if="target==='override'">
              <label class="block text-sm">{{ t('videoSpecs.baseModel') }}
                <input  :value="baseModel" data-testid="video-spec-base" :readonly="!repairMode && !!source.base_model" list="video-base-model-options" class="input mt-1" maxlength="100" required @change="changeBaseModel" />
                <datalist id="video-base-model-options"><option v-for="name in source.base_models || []" :key="name" :value="name" /></datalist>
              </label>
              <VideoRelayOverrideEditor v-model="overrideSpecDraft" :defaults="sourceDefaults" spec-only />
            </template>
            <template v-else>
              <p class="text-xs text-gray-500">{{ t('videoSpecs.defaultHint') }}</p>
              <label class="block text-sm">{{ t('videoSpecs.resolution') }}
                <input :value="defaultSpecDraft.resolutions?.join(', ')" class="input mt-1" required @change="changeResolutions" />
              </label>
              <div class="grid gap-2 sm:grid-cols-3">
                <label v-for="key in secondsKeys" :key="key" class="text-sm">{{ t('admin.videoRelay.'+key) }}
                  <input v-model.number="defaultSpecDraft[key]" class="input mt-1" type="number" min="1" :max="OPENAI_VIDEO_MAX_SECONDS" required />
                </label>
              </div>
              <label class="block text-sm">{{ t('videoSpecs.referenceFormat') }}
                <select v-model="defaultSpecDraft.reference_format" class="input mt-1">
                  <option value="arrays">arrays</option>
                  <option value="frame_and_references">frame_and_references</option>
                </select>
              </label>
              <VideoRelayReferenceSettings v-model="defaultSpecDraft" />
              <VideoRelayAdvancedSettings v-model="defaultSpecDraft" spec-only />
            </template>
          </template>
        </template>
        <p v-if="dialogError" role="alert" class="text-sm text-red-600">{{ dialogError }}</p>
        </fieldset>
      </form>
      <template #footer>
        <button class="btn btn-secondary" :disabled="saving" @click="closeDialog">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="submit" form="video-spec-form" :disabled="saving || repairLoading || !source?.videos_configured || !source.has_settings_object || !source.has_valid_route">{{ t('common.save') }}</button>
      </template>
    </BaseDialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { VueDraggable } from 'vue-draggable-plus'
import BaseDialog from '@/components/common/BaseDialog.vue'
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import PricingEntryCard from '@/components/admin/channel/PricingEntryCard.vue'
import { createDefaultTimePricingForm, toNullableNumber, type PricingFormEntry } from '@/components/admin/channel/types'
import VideoRelayOverrideEditor from '@/components/account/VideoRelayOverrideEditor.vue'
import VideoRelayReferenceSettings from '@/components/account/VideoRelayReferenceSettings.vue'
import VideoRelayAdvancedSettings from '@/components/account/VideoRelayAdvancedSettings.vue'
import { normalizeVideoResolution, OPENAI_VIDEO_MAX_SECONDS, type OpenAIVideoSettings, type VideoRelayModelOverride, type VideoRelaySpecFields } from '@/components/account/openAIVideoSettings'
import type { ChannelModelPricing, PricingInterval } from '@/api/admin/channels'
import type { VideoModelCombination } from '@/api/modelPlaza'
import { videoModelsAPI, type AdminVideoCatalogGroup, type VideoCatalogGroup, type VideoCatalogModel, type VideoGroupRef, type VideoSettingsSource, type VideoSettingsSave } from '@/api/videoModels'
import { useClipboard } from '@/composables/useClipboard'
import { formatBytes } from '@/utils/format'
import { useAuthStore } from '@/stores/auth'
import { captureCanvasIdentity } from '@/features/canvas/session'
import { getAuthToken } from '@/api/auth'

const props=defineProps<{admin?:boolean}>()
const {t}=useI18n()
const {copyToClipboard}=useClipboard()
const authStore=useAuthStore()
let identity=captureCanvasIdentity(authStore)
const groups=ref<VideoGroupRef[]>([])
const userGroups=ref<VideoCatalogGroup[]>([])
const selected=ref<AdminVideoCatalogGroup|null>(null)
const groupId=ref<number>()
const loading=ref(false), saving=ref(false), stale=ref(false)
const error=ref(''), notice=ref(''), dialogError=ref('')
const search=ref(''), resolution=ref(''), material=ref('')
let controller:AbortController|undefined
let mounted=true
const catalog=computed(()=>props.admin?selected.value:userGroups.value.find(g=>g.id===groupId.value))
const canEdit=computed(()=>props.admin && !!selected.value && !loading.value && !stale.value && !saving.value)
const resolutions=computed(()=>[...new Set(catalog.value?.models.flatMap(m=>m.video.combinations.map(c=>c.resolution))||[])])
const visibleModels=computed(()=> (catalog.value?.models||[]).filter(m=>!search.value|| (m.id+' '+(m.video.presentation?.note||'')).toLowerCase().includes(search.value.toLowerCase())).map(m=>({...m,combinations:m.video.combinations.filter(c=>(!resolution.value||c.resolution===resolution.value)&&(!material.value|| (material.value==='images' ? (c.references.max_images??0)>0 : material.value==='videos' ? (c.references.max_videos??0)>0 : (c.references.max_audios??0)>0)))})).filter(m=>m.combinations.length))
const pendingNotes=computed(()=>stale.value||catalog.value?.video_catalog?[]:Object.entries(selected.value?.presentation||{}).filter(([id,info])=>!!info.note&&!selected.value?.models.some(m=>m.id===id)))
const noteId=ref(''),noteDraft=ref('')
const sorting=ref(false),sortDraft=ref<string[]>([])
const dialog=ref<'price'|'spec'|''>('')
const dirty=computed(()=>!!noteId.value||sorting.value||!!dialog.value)
function canLeave(){return !saving.value&&(!dirty.value||window.confirm(t('videoSpecs.discard')))}
defineExpose({canLeave})
function identityCurrent(){return identity.isCurrent(getAuthToken())}
function clearCatalog(key:string){
  controller?.abort();controller=undefined
  ++repairEpoch;repairLoading.value=false
  groups.value=[];userGroups.value=[];selected.value=null;groupId.value=undefined
  resetDrafts();loading.value=false;saving.value=false;stale.value=true;notice.value='';error.value=t(key)
}
function checkIdentity(){if(!identityCurrent())clearCatalog('videoSpecs.identityChanged')}
function isPermissionError(e:unknown){const status=(e as {status?:number}|null)?.status;return status===401||status===403}
function resetDrafts(){noteId.value='';sorting.value=false;dialog.value='';dialogError.value='';sources.value=[]}
async function load(group?:number, confirmation?:{groupTime?:string;account?:number;revision?:string}){
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return false}
  const guard=identity
  controller?.abort();const req=new AbortController();controller=req
  loading.value=true;error.value=''
  try{
    if(props.admin){
      const data=await videoModelsAPI.admin(group,{signal:req.signal,sessionGuard:guard.isCurrent})
      if(!mounted||req.signal.aborted||identity!==guard)return false
      if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return false}
      groups.value=data.groups;selected.value=data.selected;groupId.value=data.selected?.id
      if(confirmation?.groupTime&&data.selected?.updated_at!==confirmation.groupTime)throw new Error('stale')
      if(confirmation?.account){
        const matches=data.selected?.models.flatMap(m=>m.source?.accounts||[]).filter(a=>a.account_id===confirmation.account)||[]
        if(!matches.some(a=>a.expected_revision===confirmation.revision))throw new Error('stale')
      }
    }else{
      const data=await videoModelsAPI.user({signal:req.signal,sessionGuard:guard.isCurrent})
      if(!mounted||req.signal.aborted||identity!==guard)return false
      if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return false}
      groups.value=data.groups;userGroups.value=data.groups
      groupId.value=data.groups.some(g=>g.id===groupId.value)?groupId.value:data.groups[0]?.id
    }
    stale.value=false;return true
  }catch(e){
    if(!req.signal.aborted&&mounted){
      if(!guard.isCurrent(getAuthToken()))clearCatalog('videoSpecs.identityChanged')
      else if(isPermissionError(e))clearCatalog('videoSpecs.forbidden')
      else {stale.value=true;error.value=t(confirmation?'videoSpecs.savedUnconfirmed':'videoSpecs.loadFailed')}
    }
    return false
  }finally{if(controller===req){loading.value=false;controller=undefined}}
}
function refresh(){if(!canLeave())return;resetDrafts();notice.value='';if(!identityCurrent())identity=captureCanvasIdentity(authStore);void load(groupId.value)}
function changeGroup(event:Event){
  const el=event.target as HTMLSelectElement
  const next=Number(el.value)
  if(!canLeave()){el.value=String(groupId.value);return}
  resetDrafts();resolution.value='';material.value='';notice.value=''
  if(props.admin)void load(next);else groupId.value=next
}
function onBeforeUnload(event:BeforeUnloadEvent){if(dirty.value||saving.value){event.preventDefault();event.returnValue=''}}
watch(()=>[authStore.user?.id,authStore.logoutVersion,authStore.isLoggingOut,authStore.isAuthenticated,authStore.token],checkIdentity)
onMounted(()=>{window.addEventListener('beforeunload',onBeforeUnload);window.addEventListener('storage',checkIdentity);void load()})
onUnmounted(()=>{mounted=false;controller?.abort();window.removeEventListener('beforeunload',onBeforeUnload);window.removeEventListener('storage',checkIdentity)})

function duration(c:VideoModelCombination){return c.seconds.values?.join(' / ')??(c.seconds.min===c.seconds.max?String(c.seconds.min):c.seconds.min+'–'+c.seconds.max)}
function known(value:number|undefined){return value===undefined?t('videoSpecs.unknown'):String(value)}
function referenceDetails(c:VideoModelCombination){
  const r=c.references
  const yn=(value:boolean|undefined)=>value===undefined?t('videoSpecs.unknown'):value?t('videoSpecs.yes'):t('videoSpecs.no')
  const info=[
    t('videoSpecs.firstFrame')+': '+yn(r.allow_first_frame),t('videoSpecs.lastFrame')+': '+yn(r.allow_last_frame),
    t('videoSpecs.audioOnly')+': '+yn(r.allow_audio_only),t('videoSpecs.imageRequired')+': '+yn(r.require_image_or_video),
    'Base64: '+yn(r.allow_image_base64),t('videoSpecs.imageBytes')+': '+(r.image_base64_max_bytes===undefined?t('videoSpecs.unknown'):formatBytes(r.image_base64_max_bytes)),
    t('videoSpecs.totalBytes')+': '+(r.base64_total_max_bytes===undefined?t('videoSpecs.unknown'):formatBytes(r.base64_total_max_bytes)),
  ]
  if(r.allow_first_frame||r.allow_last_frame)info.push(t('videoSpecs.framesExclusive'))
  if(r.allow_last_frame)info.push(t('videoSpecs.lastNeedsFirst'))
  const limits=r.upstream_duration_limits
  info.push(t('videoSpecs.videoMin')+': '+known(limits?.video_min_seconds),t('videoSpecs.videoMax')+': '+known(limits?.video_max_seconds),
    t('videoSpecs.videoTotal')+': '+known(limits?.video_total_max_seconds),t('videoSpecs.withinOutput')+': '+yn(limits?.video_total_le_output),
    t('videoSpecs.audioTotal')+': '+known(limits?.audio_total_max_seconds))
  return info
}
function cardFor(m:VideoCatalogModel){return selected.value?.price_cards[m.source?.price_card_index??-1]}
function cardModels(card:ChannelModelPricing){return Array.isArray(card.models)?card.models.filter(m=>typeof m==='string'&&!!m.trim()):[]}
function editableCard(card:ChannelModelPricing){return card.billing_mode==='video'&&Array.isArray(card.models)&&card.models.length>0&&cardModels(card).length===card.models.length}
function rawPrice(value:number|null|undefined){return value==null?t('videoSpecs.notSet'):'$'+value}
function cardLines(card:ChannelModelPricing){
  if(card.video_rules?.length)return card.video_rules.map(r=>[r.resolution||t('common.all'),r.min_seconds+'–'+r.max_seconds+' s',t(r.has_reference_video?'videoSpecs.withVideo':'videoSpecs.withoutVideo'),rawPrice(r.price),t(r.unit==='per_second'?'modelPlaza.video.perOutputSecond':'modelPlaza.video.perItem'),...(r.reference_billing_mode==='reference_seconds'?[t('modelPlaza.video.referenceAdditional',{price:r.reference_price??'—'})]:[])].join(' · '))
  return [t('videoSpecs.defaultPrice')+': '+rawPrice(card.per_request_price)+' · '+t('modelPlaza.video.perOutputSecond'),...(card.intervals||[]).map(r=>r.tier_label+' · '+rawPrice(r.per_request_price)+' · '+(r.per_request_price==null||r.per_request_price<=0?t('videoSpecs.fallbackPrice'):t('modelPlaza.video.perOutputSecond')))]
}
function editNote(id:string,note?:string){if(!canLeave())return;resetDrafts();noteId.value=id;noteDraft.value=note||''}
function startSort(){if(!canLeave())return;resetDrafts();search.value='';resolution.value='';material.value='';sortDraft.value=catalog.value?.models.map(m=>m.id)||[];sorting.value=true}
function move(index:number,dir:number){const next=index+dir;if(next<0||next>=sortDraft.value.length)return;const rows=[...sortDraft.value];[rows[index],rows[next]]=[rows[next],rows[index]];sortDraft.value=rows}
function clearPending(id:string){if(!stale.value&&!catalog.value?.video_catalog&&canLeave())void savePresentation({notes:{[id]:''}})}
async function savePresentation(patch:{notes?:Record<string,string>;order?:string[]}){
  const g=selected.value;if(!g||!canEdit.value)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  const guard=identity
  saving.value=true;error.value='';notice.value=''
  try{
    const result=await videoModelsAPI.saveGroup(g.id,{expected_updated_at:g.updated_at,video_presentation_patch:patch},{sessionGuard:guard.isCurrent})
    if(!mounted||identity!==guard)return
    if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
    g.updated_at=result.updated_at;g.presentation=result.video_presentation??null
    for(const m of g.models)m.video.presentation=g.presentation?.[m.id]
    g.models.sort((a,b)=>(a.video.presentation?.rank||Number.MAX_SAFE_INTEGER)-(b.video.presentation?.rank||Number.MAX_SAFE_INTEGER)||(a.id<b.id?-1:a.id>b.id?1:0))
    noteId.value='';sorting.value=false;notice.value=t('videoSpecs.saved')
  }catch(e){handleSaveError(e,guard,false)}finally{if(identity===guard)saving.value=false}
}

const clone=<T,>(v:T):T=>JSON.parse(JSON.stringify(v)) as T
const newPrice=ref(false),newModelID=ref(''),priceModel=ref(''),priceScope=ref<'model'|'card'>('card')
const originalPrice=ref<ChannelModelPricing|null>(null),priceDraft=ref<PricingFormEntry|null>(null)
function form(card?:ChannelModelPricing):PricingFormEntry{return {
  models:card?cardModels(card).slice():[],billing_mode:'video',input_price:null,output_price:null,cache_write_price:null,cache_read_price:null,
  image_input_price:null,image_output_price:null,per_request_price:card?.per_request_price??null,intervals:(card?.intervals||[]).map(row=>({...row})),
  time_pricing:createDefaultTimePricingForm(),...(card?.video_rules!=null?{video_rules:clone(card.video_rules)}:!card?{video_rules:[{resolution:'',min_seconds:5,max_seconds:15,unit:'per_second',price:null,has_reference_video:false}]}:{})
}}
function openNewPrice(){if(!canLeave())return;resetDrafts();newPrice.value=true;newModelID.value='';originalPrice.value=null;priceDraft.value=form();priceModel.value='';dialog.value='price'}
function openPrice(card:ChannelModelPricing,model?:string){
  if(!editableCard(card)){error.value=t('videoSpecs.invalidCardHint');return}
  if(!canLeave())return;resetDrafts();newPrice.value=false;originalPrice.value=clone(card);priceDraft.value=form(card);priceModel.value=model?card.models.find(m=>m.trim().toLowerCase()===model.trim().toLowerCase())||'':''
  priceScope.value=priceModel.value&&card.models.length>1&&!card.models.some(m=>m.endsWith('*'))?'model':'card'
  applyScope();dialog.value='price'
}
function applyScope(){if(priceDraft.value&&originalPrice.value)priceDraft.value.models=priceScope.value==='model'?[priceModel.value]:originalPrice.value.models.slice()}
function stripMetadata<T extends object>(object:T):T{
  const value=clone(object) as T & Record<string,unknown>
  for(const key of ['id','channel_id','pricing_id','created_at','updated_at'])delete value[key]
  return value
}
async function savePrice(){
  const g=selected.value,draft=priceDraft.value;if(!g||!draft||!canEdit.value)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  const guard=identity
  if(newPrice.value&&(!newModelID.value||newModelID.value.includes('*')||[...newModelID.value].length>100)){dialogError.value=t('videoSpecs.invalidModel');return}
  const card=stripMetadata(originalPrice.value||{
    platform:'openai',models:[],billing_mode:'video',input_price:null,output_price:null,cache_write_price:null,cache_read_price:null,image_input_price:null,image_output_price:null,per_request_price:null,intervals:[],time_pricing:null
  } as ChannelModelPricing)
  card.models=newPrice.value?[newModelID.value]:draft.models
  card.per_request_price=draft.video_rules!=null?null:toNullableNumber(draft.per_request_price)
  if(draft.video_rules!=null){card.video_rules=draft.video_rules.map(r=>({...r,price:toNullableNumber(r.price)}));card.intervals=[]}
  else{delete card.video_rules;card.intervals=draft.intervals.map(row=>stripMetadata({...row,per_request_price:toNullableNumber(row.per_request_price)}) as PricingInterval)}
  saving.value=true;dialogError.value=''
  try{
    const result=await videoModelsAPI.saveGroup(g.id,{expected_updated_at:g.updated_at,model_pricing_patch:{...(newPrice.value?{create_only:true as const}:{}),upsert:[card]}},{sessionGuard:guard.isCurrent})
    if(!mounted||identity!==guard)return
    if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
    dialog.value='';notice.value=t('videoSpecs.saved');await load(g.id,{groupTime:result.updated_at})
  }catch(e){handleSaveError(e,guard,true)}finally{if(identity===guard)saving.value=false}
}
const sources=ref<VideoSettingsSource[]>([]),sourceIndex=ref(0)
const source=computed(()=>sources.value[sourceIndex.value])
const sourceDefaults=computed<VideoRelaySpecFields>(()=>({resolutions:[],min_seconds:0,max_seconds:0,default_seconds:0,...source.value?.defaults}))
const target=ref<'override'|'defaults'>('override'),baseModel=ref('')
const defaultSpecDraft=ref<Partial<OpenAIVideoSettings>>({})
const overrideSpecDraft=ref<VideoRelayModelOverride>({})
const repairMode=ref(false),repairPage=ref(1),repairMore=ref(false),repairLoading=ref(false)
let repairEpoch=0
const secondsKeys=['min_seconds','default_seconds','max_seconds'] as const
function openSpecs(list:VideoSettingsSource[]){
  if(!canLeave())return;resetDrafts();repairMode.value=false;sources.value=list;sourceIndex.value=0;initSource();dialog.value='spec'
}
function openRepair(){
  const map=new Map<number,VideoSettingsSource>()
  for(const m of selected.value?.models||[])for(const a of m.source?.accounts||[])if(!map.has(a.account_id))map.set(a.account_id,{...a,base_model:undefined})
  if(map.size){openSpecs([...map.values()]);return}
  if(!canLeave())return;resetDrafts();repairMode.value=true;dialog.value='spec';void getRepairAccounts(1)
}
async function getRepairAccounts(page:number){
  const g=selected.value;if(!g||repairLoading.value)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  const guard=identity
  if(sources.value.length&&!window.confirm(t('videoSpecs.discard')))return
  const req=++repairEpoch;repairLoading.value=true;dialogError.value=''
  try{
    const data=await videoModelsAPI.repairAccounts(g.id,page,{sessionGuard:guard.isCurrent})
    if(!mounted||req!==repairEpoch||dialog.value!=='spec'||selected.value?.id!==g.id||identity!==guard)return
    if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
    sources.value=data.accounts;repairPage.value=page;repairMore.value=data.has_more;sourceIndex.value=0;initSource()
  }catch(e){if(req===repairEpoch)handleSaveError(e,guard,true)}finally{if(req===repairEpoch)repairLoading.value=false}
}
function initSource(){target.value=source.value?.base_model?'override':'defaults';baseModel.value=source.value?.base_model||'';resetSpecDraft()}
function selectSource(event:Event){const el=event.target as HTMLSelectElement;if(!window.confirm(t('videoSpecs.discard'))){el.value=String(sourceIndex.value);return}
  sourceIndex.value=Number(el.value);initSource()}
function changeTarget(event:Event){const el=event.target as HTMLSelectElement;if(!window.confirm(t('videoSpecs.discard'))){el.value=target.value;return}
  target.value=el.value as 'override'|'defaults';resetSpecDraft()}
function changeBaseModel(event:Event){const el=event.target as HTMLInputElement;if(!window.confirm(t('videoSpecs.discard'))){el.value=baseModel.value;return}
  baseModel.value=el.value.trim();resetSpecDraft()}
function resetSpecDraft(){
  defaultSpecDraft.value={};overrideSpecDraft.value={}
  if(!source.value)return
  if(target.value==='defaults')defaultSpecDraft.value=clone({...source.value.defaults,reference_format:source.value.defaults.reference_format||'arrays'})
  else overrideSpecDraft.value=clone(source.value.overrides?.[baseModel.value]||{})
  const draft=target.value==='defaults'?defaultSpecDraft.value:overrideSpecDraft.value
  if(draft.reference_limits && !Array.isArray(draft.reference_limits.reference_resolutions)) draft.reference_limits.reference_resolutions=[]
}
function changeResolutions(event:Event){const el=event.target as HTMLInputElement;const values=el.value.split(/[,，\s]+/).filter(Boolean).map(normalizeVideoResolution);el.setCustomValidity(values.length&&values.every(Boolean)?'':t('admin.videoRelay.invalidResolution'));if(values.length&&values.every(Boolean))defaultSpecDraft.value.resolutions=values as string[]}
async function saveSpec(){
  const g=selected.value,a=source.value;if(!g||!a||!canEdit.value)return
  if(!identityCurrent()){clearCatalog('videoSpecs.identityChanged');return}
  const guard=identity
  const common={group_id:g.id,expected_revision:a.expected_revision}
  const patch:VideoSettingsSave=target.value==='override'
    ? {...common,target:'override',base_model:baseModel.value,spec:clone(overrideSpecDraft.value)}
    : {...common,target:'defaults',spec:clone(defaultSpecDraft.value)}
  saving.value=true;dialogError.value=''
  try{
    const result=await videoModelsAPI.saveSpec(a.account_id,patch,{sessionGuard:guard.isCurrent})
    if(!mounted||identity!==guard)return
    if(!guard.isCurrent(getAuthToken())){clearCatalog('videoSpecs.identityChanged');return}
    dialog.value='';notice.value=t('videoSpecs.saved');await load(g.id,{account:a.account_id,revision:result.expected_revision})
  }catch(e){handleSaveError(e,guard,true)}finally{if(identity===guard)saving.value=false}
}
function closeDialog(){if(!canLeave())return;dialog.value='';dialogError.value='';++repairEpoch;repairLoading.value=false}
function handleSaveError(e:unknown,guard:ReturnType<typeof captureCanvasIdentity>,modal:boolean){if(identity!==guard)return;if(!guard.isCurrent(getAuthToken()))clearCatalog('videoSpecs.identityChanged');else if(isPermissionError(e))clearCatalog('videoSpecs.forbidden');else if(modal)dialogError.value=message(e);else error.value=message(e)}
function message(e:unknown){return (e as {message?:string}|null)?.message||t('videoSpecs.saveFailed')}
</script>

<style scoped>
.spec-model { background: rgb(249 250 251); }
.spec-output { background: rgb(239 246 255); }
.spec-material { background: rgb(245 243 255); }
.spec-selling { background: rgb(236 253 245); }
:global(.dark) .spec-model { background: rgb(31 41 55); }
:global(.dark) .spec-output { background: rgba(30, 58, 138, .22); }
:global(.dark) .spec-material { background: rgba(76, 29, 149, .18); }
:global(.dark) .spec-selling { background: rgba(6, 78, 59, .20); }
.spec-chip { border: 1px solid rgb(156 163 175 / .35); border-radius: .35rem; padding: .15rem .35rem; }
th, td { overflow-wrap: anywhere; }
</style>
