<template>
  <form id="video-success-form" class="space-y-3 text-sm" @submit.prevent="save">
    <fieldset :disabled="saving" class="space-y-3">
      <p class="vm-hint">{{ t('videoSpecs.manualHint') }}</p>
      <p v-if="mismatch" class="text-amber-600">{{ t('videoSpecs.changedSupply') }}</p>
      <label class="block">{{ t('videoSpecs.supply') }}
        <input class="input mt-1 font-mono text-xs" readonly :value="model.supply" @focus="select" />
      </label>
      <details>
        <summary class="cursor-pointer">{{ t('videoSpecs.feedFormat') }}</summary>
        <p class="my-2">{{ t('videoSpecs.feedHelp') }}</p>
        <pre class="overflow-auto text-xs">{{ example }}</pre>
        <p class="break-all">{{ scopes.join(' · ') }}</p>
      </details>
      <div v-for="(row, i) in rows" :key="i" class="space-y-3 rounded-lg border p-3 dark:border-dark-600">
        <div class="grid gap-3 sm:grid-cols-2">
          <label>{{ t('videoSpecs.statsScope') }}
            <select v-model="row.scope" class="input">
              <option value="model">{{ t('videoSpecs.modelRate') }}</option>
              <option v-for="scope in scopes" :key="scope" :value="scope">{{ scopeLabel(scope) }}</option>
            </select>
          </label>
          <label>{{ t('videoSpecs.statsKind') }}
            <select v-model="row.kind" class="input">
              <option value="output">{{ t('videoSpecs.outputRate') }}</option>
              <option value="accepted">{{ t('videoSpecs.acceptedRate') }}</option>
            </select>
          </label>
          <label v-for="key in times" :key="key" class="min-w-0">{{ t('videoSpecs.statsTime.' + key) }}
            <input type="datetime-local" step="1" required class="input" :value="local(row[key])" @change="setTime(row,key,$event)" />
          </label>
        </div>
        <label class="flex gap-2"><input type="checkbox" :checked="hasCounts(row)" @change="switchCounts(row)" />{{ t('videoSpecs.withSamples') }}</label>
        <div v-if="hasCounts(row)" class="grid grid-cols-2 gap-3">
          <label>{{ t('videoSpecs.successes') }}<input v-model.number="row.successes" type="number" min="0" :max="row.requests" required class="input" /></label>
          <label>{{ t('videoSpecs.requests') }}<input v-model.number="row.requests" type="number" min="1" required class="input" /></label>
        </div>
        <label v-else class="block">{{ t('videoSpecs.percent') }}<input v-model.number="row.percent" data-test="percent" type="number" min="0" max="100" step="any" required class="input" /></label>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <label class="flex gap-2"><input v-model="row.real_only" data-test="real-only" type="checkbox" required />{{ t('videoSpecs.realOnly') }}</label>
          <button type="button" class="btn btn-secondary btn-sm" @click="rows.splice(i,1)">{{ t('videoSpecs.removeStats') }}</button>
        </div>
      </div>
      <button type="button" class="btn btn-secondary" @click="rows.push(newRow())">{{ t('videoSpecs.addStats') }}</button>
      <p v-if="invalid" role="alert" class="text-red-600">{{ t('videoSpecs.statsInvalid') }}</p>
    </fieldset>
  </form>
</template>
<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VideoCatalogModel, VideoSuccessRecord } from '@/api/videoModels'
const { t } = useI18n()
const props = defineProps<{ model: VideoCatalogModel; saving: boolean; mismatch: boolean }>()
const rows = defineModel<VideoSuccessRecord[]>({ required: true })
const emit = defineEmits<{ save: [] }>()
const times = ['start', 'end', 'updated_at', 'expires_at'] as const
const scopes = computed(() => [...new Set([...props.model.video.combinations.map(c => c.resolution), ...(props.model.success_scopes ?? [])])])
const invalid = ref(false)
function scopeLabel(scope: string) {
  const [res, seconds, refVideo] = scope.split('/')
  return seconds ? [res, seconds + 's', t(refVideo === 'true' ? 'videoSpecs.withVideo' : 'videoSpecs.withoutVideo')].join(' · ') : res
}
function select(event: Event) { (event.target as HTMLInputElement).select() }
function local(value: string) {
  const date = new Date(value)
  return new Date(date.getTime() - date.getTimezoneOffset() * 60000).toISOString().slice(0,19)
}
function setTime(row: VideoSuccessRecord, key: typeof times[number], event: Event) {
  const value = (event.target as HTMLInputElement).value
  if (value) row[key] = new Date(value).toISOString()
}
function hasCounts(row: VideoSuccessRecord) {
  return row.successes != null || row.requests != null
}
function switchCounts(row: VideoSuccessRecord) {
  if (hasCounts(row)) { delete row.successes; delete row.requests }
  else { delete row.percent; row.successes = 0 }
}
function newRow(): VideoSuccessRecord {
  const now = Math.floor(Date.now() / 1000) * 1000
  const time = (hours: number) => new Date(now + hours * 3600000).toISOString()
  return {scope:'model',kind:'output',real_only:false,start:time(-168),end:time(0),updated_at:time(0),expires_at:time(3)}
}
const example = computed(() => {
  const sample = newRow()
  delete sample.percent
  return JSON.stringify({[props.model.supply!]: [{...sample,real_only:true,successes:90,requests:100}]}, null, 2)
})
function save() {
  invalid.value = rows.value.some(row => {
    const [start, end, updated, expires] = times.map(key => Date.parse(row[key]))
    return !row.real_only || !(start < end && end <= updated && updated <= Date.now() && expires > Date.now()) ||
      (row.scope === 'model' && end - start !== 604800000)
  })
  if (!invalid.value) emit('save')
}
</script>
