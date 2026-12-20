<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { GEMINI_IMAGE_CAPABILITIES, isGeminiImageCapabilityID, type GeminiImageCapabilityConfig } from './geminiImageCapabilities'

const props = defineProps<{ models: string[] }>()
const model = defineModel<GeminiImageCapabilityConfig>({ default: () => ({}) })
const { t } = useI18n()
const selected = ref('')
const modelInput = ref('')
const customInput = ref('')
const customError = ref(false)
const manualModels = ref<string[]>([])
const pendingIDs = ref<string[]>([])

const choices = computed(() => [...new Set([...props.models, ...Object.keys(model.value), ...manualModels.value])])
watch(choices, next => {
  if (!next.includes(selected.value)) selected.value = next[0] ?? ''
}, { immediate: true })
watch(selected, () => {
  pendingIDs.value = []
  customInput.value = ''
  customError.value = false
})

const current = computed<Record<string, boolean>>(() =>
  Object.prototype.hasOwnProperty.call(model.value, selected.value) ? model.value[selected.value] : {}
)
const ids = computed(() => [...new Set([...GEMINI_IMAGE_CAPABILITIES, ...Object.keys(current.value), ...pendingIDs.value])])
const presetIDs = new Set<string>(GEMINI_IMAGE_CAPABILITIES)
const addModel = () => {
  const name = modelInput.value.trim()
  if (!name) return
  if (!choices.value.includes(name)) manualModels.value = [...manualModels.value, name]
  selected.value = name
  modelInput.value = ''
}
const addCapability = () => {
  const id = customInput.value.trim()
  customError.value = !isGeminiImageCapabilityID(id)
  if (customError.value) return
  if (!ids.value.includes(id)) pendingIDs.value = [...pendingIDs.value, id]
  customInput.value = ''
}
const state = (id: string) => current.value[id] === true ? 'allow' : current.value[id] === false ? 'deny' : 'unset'
const update = (id: string, event: Event) => {
  const value = (event.target as HTMLSelectElement).value
  const next = value === 'unset' ? { ...current.value } : { ...current.value, [id]: value === 'allow' }
  if (value === 'unset') delete next[id]
  const config = { ...model.value, [selected.value]: next }
  if (!Object.keys(next).length) delete config[selected.value]
  model.value = config
}
</script>

<template>
  <details class="space-y-3" data-testid="gemini-image-capabilities">
    <summary class="input-label cursor-pointer">{{ t('admin.accounts.geminiImageCapabilities.title') }}</summary>
    <p class="input-hint">{{ t('admin.accounts.geminiImageCapabilities.hint') }}</p>
    <label class="block text-sm">
      {{ t('admin.accounts.geminiImageCapabilities.model') }}
      <select v-model="selected" data-testid="gemini-image-capability-model" class="input mt-1">
        <option v-if="!choices.length" value="">{{ t('admin.accounts.geminiImageCapabilities.noModel') }}</option>
        <option v-for="name in choices" :key="name" :value="name">{{ name }}</option>
      </select>
    </label>
    <div class="flex gap-2">
      <input v-model="modelInput" class="input min-w-0 flex-1" :placeholder="t('admin.accounts.geminiImageCapabilities.modelPlaceholder')" data-testid="gemini-image-capability-model-input" @keydown.enter.prevent="addModel" />
      <button type="button" class="btn btn-secondary shrink-0" :disabled="!modelInput.trim()" @click="addModel">{{ t('admin.accounts.geminiImageCapabilities.add') }}</button>
    </div>
    <template v-if="selected">
      <div class="space-y-1">
        <label v-for="id in ids" :key="id" class="flex items-center justify-between gap-2 text-sm">
          <span class="min-w-0 break-words" :title="id">{{ presetIDs.has(id) ? t('admin.accounts.geminiImageCapabilities.names.' + id) : id }}</span>
          <select class="input w-auto shrink-0" :data-testid="'gemini-image-capability-' + id" :value="state(id)" @change="update(id, $event)">
            <option value="unset">{{ t('admin.accounts.geminiImageCapabilities.unset') }}</option>
            <option value="allow">{{ t('admin.accounts.geminiImageCapabilities.allow') }}</option>
            <option value="deny">{{ t('admin.accounts.geminiImageCapabilities.deny') }}</option>
          </select>
        </label>
      </div>
      <div class="flex gap-2">
        <input v-model="customInput" class="input min-w-0 flex-1" :placeholder="t('admin.accounts.geminiImageCapabilities.customPlaceholder')" data-testid="gemini-image-capability-custom-input" @keydown.enter.prevent="addCapability" />
        <button type="button" class="btn btn-secondary shrink-0" :disabled="!customInput.trim()" @click="addCapability">{{ t('admin.accounts.geminiImageCapabilities.add') }}</button>
      </div>
      <p v-if="customError" class="text-sm text-red-500">{{ t('admin.accounts.geminiImageCapabilities.customHint') }}</p>
    </template>
  </details>
</template>
