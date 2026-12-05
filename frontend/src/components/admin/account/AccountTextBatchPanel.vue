<template>
  <div class="space-y-3" data-testid="account-text-batch">
    <p class="text-xs text-gray-500">{{ t('admin.accounts.quickTest.costHint') }}</p>
    <p v-if="finishingPrevious" class="text-xs text-amber-600" role="status">{{ t('admin.accounts.batchTest.previousFinishing') }}</p>
    <details v-if="finishingPrevious" class="text-xs text-gray-500">
      <summary>{{ t('admin.accounts.batchTest.finishingCount', { count: Object.values(drainingResults).filter(row => row.status === 'running').length }) }}</summary>
      <p v-for="(result, model) in drainingResults" :key="model">{{ model }} · {{ t('admin.accounts.batchTest.' + result.status) }}</p>
    </details>
    <p v-else-if="stopping" class="text-xs text-gray-500" role="status">{{ t('admin.accounts.batchTest.finishingCount', { count: Object.values(results).filter(row => row.status === 'running').length }) }}</p>
    <div class="flex flex-wrap items-center justify-between gap-2">
      <label class="flex items-center gap-2 text-sm">
        <input type="checkbox" class="checkbox" :checked="allSelected" :disabled="running || !models.length" @change="toggleAll" />
        {{ t('admin.accounts.batchTest.selectAll') }}
      </label>
      <label class="flex items-center gap-2 text-sm">
        {{ t('admin.accounts.batchTest.concurrency') }}
        <input :value="concurrencyInput" data-testid="account-test-concurrency" type="number" min="1" step="1" class="input w-24 py-1 text-sm" :disabled="running" :aria-invalid="!validConcurrency" @input="concurrencyInput = ($event.target as HTMLInputElement).value" />
      </label>
      <span class="text-xs text-gray-500">{{ t('admin.accounts.batchTest.progress', { selected: selected.length, done: doneCount, total: displayModels.length }) }}</span>
    </div>
    <p v-if="!validConcurrency" class="text-xs text-red-600 dark:text-red-400" role="alert">{{ t('admin.accounts.batchTest.invalidConcurrency') }}</p>
    <div class="max-h-72 overflow-y-auto divide-y divide-gray-100 rounded-lg border border-gray-200 dark:divide-dark-600 dark:border-dark-600">
      <div v-for="model in displayModels" :key="model.id" class="px-3 py-2 min-w-0">
        <div class="flex items-center gap-2">
          <input v-model="selected" type="checkbox" class="checkbox" :value="model.id" :disabled="running || !models.some(row => row.id === model.id)" :aria-label="model.id" />
          <span class="min-w-0 flex-1 break-all text-sm">{{ model.display_name || model.id }}<span v-if="!models.some(row => row.id === model.id)" class="block text-xs text-gray-500">{{ t('admin.accounts.batchTest.notInDirectory') }}</span></span>
          <span class="shrink-0 text-xs" :class="statusClass(results[model.id]?.status || 'pending')">{{ t('admin.accounts.batchTest.' + (results[model.id]?.status || 'pending')) }} <template v-if="results[model.id]?.elapsed !== undefined">· {{ ((results[model.id]?.elapsed ?? 0) / 1000).toFixed(1) }}s</template></span>
        </div>
        <details v-if="results[model.id]?.error || results[model.id]?.text || results[model.id]?.actualModel" class="ml-6 mt-1 text-xs text-gray-500">
          <summary class="cursor-pointer">{{ t('admin.accounts.batchTest.details') }}</summary>
          <p v-if="results[model.id].actualModel" class="break-all">{{ results[model.id].actualModel }}</p>
          <p v-if="results[model.id].error" class="max-h-28 overflow-auto whitespace-pre-wrap break-all text-red-600 dark:text-red-400">{{ results[model.id].error }}</p>
          <p v-if="results[model.id].text" class="max-h-28 overflow-auto whitespace-pre-wrap break-all">{{ results[model.id].text }}</p>
        </details>
      </div>
      <p v-if="directoryReady && !models.length" class="p-3 text-sm text-gray-500">{{ t('admin.accounts.batchTest.noModels') }}</p>
    </div>
    <details v-if="skippedModels.length" class="text-xs text-gray-500">
      <summary class="cursor-pointer">{{ t('admin.accounts.batchTest.special', { count: skippedModels.length }) }}</summary>
      <ul class="mt-1 max-h-24 overflow-auto"><li v-for="model in skippedModels" :key="model" class="break-all">{{ model }} · {{ t('admin.accounts.batchTest.skipped') }}</li></ul>
    </details>
    <div class="flex flex-wrap justify-end gap-2">
      <button v-if="running" type="button" class="btn btn-secondary" @click="stop">{{ t('admin.accounts.batchTest.stop') }}</button>
      <template v-else>
        <button type="button" class="btn btn-secondary" :disabled="!canStart || !failed.length || !validConcurrency" @click="start(failed)">{{ t('admin.accounts.batchTest.retryFailed') }}</button>
        <button type="button" class="btn btn-primary" :disabled="!canStart || !selected.length || !validConcurrency" @click="start(selected)">{{ t('admin.accounts.startTest') }}</button>
      </template>
    </div>
  </div>
</template>
<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Account } from '@/types'
import { useAccountTextBatch } from '@/composables/useAccountTextBatch'
import type { TextProbeStatus } from '@/utils/accountTextProbe'
const props = withDefaults(defineProps<{ canStart?: boolean; directoryReady?: boolean; account: Account; models: {id: string; display_name?: string}[]; skippedModels: string[]; testPoolAllowed?: boolean }>(), { canStart: true, directoryReady: true })
const { t } = useI18n()
const { results, running, stopping, finishingPrevious, drainingResults, run, stop, reset } = useAccountTextBatch()
const selected = ref<string[]>([])
const concurrencyInput = ref('10')
const concurrency = computed(() => Number(concurrencyInput.value))
const validConcurrency = computed(() => /^\d+$/.test(concurrencyInput.value) && Number.isSafeInteger(concurrency.value) && concurrency.value > 0)
const allSelected = computed(() => props.models.length > 0 && selected.value.length === props.models.length)
const failed = computed(() => props.models.filter(model => results.value[model.id]?.status === 'failure').map(model => model.id))
const doneCount = computed(() => Object.values(results.value).filter(r => !['pending', 'running'].includes(r.status)).length)
const displayModels = computed(() => [...props.models, ...Object.keys(results.value).filter(id => !props.models.some(row => row.id === id)).map(id => ({ id, display_name: id }))])
let selectionInitialized = false
watch(() => props.account.id, () => { reset(); selected.value = []; selectionInitialized = false }, { immediate: true })
watch([() => props.models, () => props.directoryReady], () => {
  if (!props.directoryReady) return
  if (!selectionInitialized) { selected.value = props.models.map(m => m.id); selectionInitialized = true }
  else selected.value = selected.value.filter(id => props.models.some(model => model.id === id))
}, { immediate: true })
watch(() => props.account.id, () => { concurrencyInput.value = '10' })
function start(models: string[]) {
  if (props.canStart && validConcurrency.value) return run(props.account, models, false, concurrency.value, props.testPoolAllowed)
}
function toggleAll() { selected.value = allSelected.value ? [] : props.models.map(m => m.id) }
function statusClass(status: TextProbeStatus) { return status === 'success' ? 'text-emerald-600' : status === 'failure' ? 'text-red-600' : status === 'unknown' ? 'text-amber-600' : 'text-gray-500' }
defineExpose({ running, stop, reset })
</script>
