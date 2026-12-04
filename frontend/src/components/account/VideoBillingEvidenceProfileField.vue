<template>
  <div class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600" data-testid="video-billing-profile">
    <div>
      <p class="font-medium">{{ t('admin.videoTasks.profile.title') }}</p>
      <p class="input-hint">{{ t('admin.videoTasks.profile.hint') }}</p>
      <p class="text-sm" :class="verified ? 'text-green-600' : 'text-amber-700'">{{ t(verified ? 'admin.videoTasks.profile.verified' : 'admin.videoTasks.profile.unverified') }}<span v-if="verifiedAt"> · {{ formatDateTime(verifiedAt) }}</span></p>
    </div>
    <div class="grid gap-3 sm:grid-cols-2">
      <label><span class="input-label">{{ t('admin.videoTasks.profile.version') }}</span><input v-model="expectedVersion" class="input" maxlength="128" /></label>
      <label><span class="input-label">{{ t('admin.videoTasks.profile.qpuSource') }}</span><select v-model="quotaSource" class="input"><option value="fixed">{{ t('admin.videoTasks.profile.fixedQPU') }}</option><option value="status">{{ t('admin.videoTasks.profile.statusQPU') }}</option></select></label>
      <label><span class="input-label">{{ t('admin.videoTasks.profile.qpu') }}</span><input v-model="expectedQPU" class="input" inputmode="numeric" /></label>
      <label><span class="input-label">{{ t('admin.videoTasks.profile.unitFactor') }}</span><input v-model="unitFactor" class="input" inputmode="decimal" maxlength="64" /></label>
      <label><span class="input-label">{{ t('admin.videoTasks.profile.models') }}</span><textarea v-model="dynamicModels" class="input min-h-24 font-mono text-xs" placeholder="provider-model=720p,1080p" /></label>
      <label><span class="input-label">{{ t('admin.videoTasks.profile.fixedModels') }}</span><textarea v-model="fixedModels" class="input min-h-24 font-mono text-xs" placeholder="provider-model=480p,720p" /></label>
    </div>
    <p class="input-hint">{{ t('admin.videoTasks.profile.modelHint') }}</p>
    <label class="flex items-center gap-2 text-sm"><input v-model="initialFinal" type="checkbox" />{{ t('admin.videoTasks.profile.initialFinal') }}</label>
    <label><span class="input-label">{{ t('admin.videoTasks.profile.proofNote') }}</span><textarea v-model="note" class="input" maxlength="256" /></label>
    <label class="flex items-start gap-2 text-sm"><input v-model="confirm" type="checkbox" class="mt-1" data-testid="video-profile-confirm" />{{ t('admin.videoTasks.profile.confirm') }}</label>
    <p v-if="invalid" class="text-sm text-red-600" role="alert">{{ t('admin.videoTasks.profile.invalid') }}</p>
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-secondary" :disabled="busy" data-testid="save-video-profile" @click="save">{{ t('admin.videoTasks.profile.save') }}</button>
      <button v-if="modelValue" type="button" class="btn btn-secondary text-red-600" :disabled="busy" @click="remove">{{ t('admin.videoTasks.profile.remove') }}</button>
    </div>
  </div>
</template>
<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatDateTime } from '@/utils/format'
const props = defineProps<{modelValue: unknown; busy: boolean}>()
const emit = defineEmits<{save: [profile: Record<string,unknown> | null]}>()
const { t } = useI18n()
const expectedVersion=ref(''), quotaSource=ref('status'), expectedQPU=ref(''), unitFactor=ref('')
const dynamicModels=ref(''), fixedModels=ref(''), note=ref(''), initialFinal=ref(false), confirm=ref(false)
const verified=ref(false), verifiedAt=ref(''), invalid=ref(false)
function lines(value:unknown):string {
  if(!value||typeof value!=='object'||Array.isArray(value))return ''
  return Object.entries(value).filter(([,v])=>Array.isArray(v)).map(([k,v])=>k+'='+v.join(',')).join('\n')
}
watch(()=>props.modelValue, value=>{
  const raw=(value && typeof value==='object'&&!Array.isArray(value)?value:{}) as Record<string,unknown>
  expectedVersion.value=typeof raw.expected_version==='string'?raw.expected_version:''
  quotaSource.value=raw.quota_source==='fixed'?'fixed':'status'
  expectedQPU.value=typeof raw.expected_qpu==='string'?raw.expected_qpu:''
  unitFactor.value=typeof raw.unit_factor==='string'?raw.unit_factor:''
  dynamicModels.value=lines(raw.models);fixedModels.value=lines(raw.fixed_net_models)
  initialFinal.value=raw.initial_reference_seconds_final===true
  note.value=typeof raw.proof_note==='string'?raw.proof_note:''
  verified.value=raw.verified===true
  verifiedAt.value=typeof raw.verified_at==='string'?raw.verified_at:''
  confirm.value=false;invalid.value=false
},{immediate:true})
function parse(value:string):Record<string,string[]> {
  const models:Record<string,string[]> = Object.create(null)
  for(const line of value.split(/\r?\n/).map(x=>x.trim()).filter(Boolean)){
    const at=line.indexOf('=')
    if(at<=0)throw new Error('model')
    const model=line.slice(0,at).trim(),res=line.slice(at+1).split(',').map(x=>x.trim()).filter(Boolean)
    if(!model||models[model]||!res.length||new Set(res).size!==res.length||/[*?]/.test(model))throw new Error('model')
    models[model]=res
  }
  return models
}
function save(){
  invalid.value=false
  try{
    const models=parse(dynamicModels.value),fixed=parse(fixedModels.value)
    if(!Object.keys(models).length&&!Object.keys(fixed).length||!expectedVersion.value.trim()||!/^\d+$/.test(expectedQPU.value)||BigInt(expectedQPU.value)<=0n||!/^[0-9]+(?:\.[0-9]+)?$/.test(unitFactor.value)||!/[1-9]/.test(unitFactor.value)||confirm.value&&!note.value.trim())throw new Error('profile')
    emit('save',{id:'newapi_token_log_v1',expected_version:expectedVersion.value.trim(),finality:'completed_bill_final',initial_reference_seconds_final:initialFinal.value,
      models,fixed_net_models:fixed,quota_source:quotaSource.value,expected_qpu:expectedQPU.value,unit_factor:unitFactor.value,proof_note:note.value,confirm_verified:confirm.value})
  }catch{invalid.value=true}
}
function remove(){ if(window.confirm(t('admin.videoTasks.profile.removePrompt')))emit('save',null) }
</script>
