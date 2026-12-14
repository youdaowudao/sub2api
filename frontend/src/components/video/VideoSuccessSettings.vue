<template>
  <div class="card mb-3 p-4">
    <button type="button" data-test="success-settings" class="btn btn-secondary btn-sm" :disabled="busy" :aria-expanded="open" @click="toggle">
      {{ t('videoSpecs.sourceTitle') }}
    </button>
    <form v-if="open && saved" data-test="success-form" class="mt-3 space-y-3 text-sm" @submit.prevent="request('save')">
      <label class="block">{{ t('videoSpecs.sourceUrl') }}
        <input v-model.trim="draft.statistics_url" type="url" class="input mt-1" placeholder="https://…" :disabled="busy" @input="message=''" />
      </label>
      <p class="text-xs text-gray-500">{{ t('videoSpecs.sourceHelp') }}</p>
      <div class="flex flex-wrap items-center gap-3">
        <label class="flex items-center gap-2">
          <input v-model="draft.enabled" type="checkbox" :disabled="busy || !draft.statistics_url" />
          {{ t('videoSpecs.schedule') }}
        </label>
        <button type="submit" class="btn btn-primary btn-sm" :disabled="busy || !changed">{{ t('common.save') }}</button>
        <button type="button" data-test="refresh-success" class="btn btn-secondary btn-sm" :disabled="busy || changed || !saved.statistics_url" @click="request('refresh')">{{ t('videoSpecs.updateNow') }}</button>
      </div>
    </form>
    <p v-if="message" role="status" class="mt-2 text-sm">{{ message }}</p>
  </div>
</template>
<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { captureCanvasIdentity } from '@/features/canvas/session'
import { useAuthStore } from '@/stores/auth'
import { getAuthToken } from '@/api/auth'
import { videoModelsAPI, type VideoSuccessSource } from '@/api/videoModels'

const { t } = useI18n()
const auth = useAuthStore()
const guard = captureCanvasIdentity(auth)
const controller = new AbortController()
const open = ref(false), busy = ref(false), message = ref('')
const saved = ref<VideoSuccessSource>()
const draft = ref<VideoSuccessSource>({ statistics_url: '', enabled: false })
const changed = computed(() => saved.value?.statistics_url !== draft.value.statistics_url || saved.value?.enabled !== draft.value.enabled)
watch(() => draft.value.statistics_url, url => { if (!url) draft.value.enabled = false })
watch(() => [auth.user?.id, auth.logoutVersion, auth.isAuthenticated], () => {
  if (!guard.isCurrent(getAuthToken())) {
    controller.abort()
    saved.value = undefined
    draft.value = { statistics_url: '', enabled: false }
    open.value = false
  }
})
onUnmounted(() => controller.abort())
function toggle() {
  open.value = !open.value
  message.value = ''
  if (open.value) void request('load')
}
async function request(action: 'load' | 'save' | 'refresh') {
  if (busy.value || !guard.isCurrent(getAuthToken())) return
  busy.value = true
  message.value = ''
  const options = { sessionGuard: guard.isCurrent, signal: controller.signal }
  try {
    const data = action === 'load' ? await videoModelsAPI.getSource(options)
      : action === 'save' ? await videoModelsAPI.saveSource({ ...draft.value }, options)
        : await videoModelsAPI.refreshSource(options)
    if (!guard.isCurrent(getAuthToken()) || controller.signal.aborted) return
    saved.value = data
    draft.value = { ...data }
    if (action !== 'load') message.value = t(action === 'save' ? 'videoSpecs.sourceSaved' : 'videoSpecs.sourceRefreshed')
  } catch (error) {
    if (action === 'load') { saved.value = undefined; open.value = false }
    const detail = error as { reason?: string; message?: string } | null
    message.value = detail?.reason?.startsWith('VIDEO_SUCCESS_') && detail.message
      ? detail.message
      : t(action === 'refresh' ? 'videoSpecs.updateFailed' : action === 'save' ? 'videoSpecs.settingsFailed' : 'videoSpecs.loadStatsFailed')
  } finally {
    busy.value = false
  }
}
</script>
