<template>
  <div class="card mb-3 p-4">
    <button type="button" data-test="success-settings" class="btn btn-secondary btn-sm" :disabled="busy" :aria-expanded="open" @click="toggle">
      {{ t('videoSpecs.sourceTitle') }}
    </button>
    <form v-if="open && saved" data-test="success-form" class="mt-3 space-y-3 text-sm" @submit.prevent="request('save')">
      <fieldset :disabled="busy" class="space-y-3">
        <label class="block">{{ t('videoSpecs.sourceUrl') }}
          <input v-model.trim="draft.statistics_url" type="url" class="input mt-1" placeholder="https://…" />
        </label>
        <p class="text-xs text-gray-500">{{ t('videoSpecs.sourceHelp') }}</p>
        <div v-for="(site, index) in sites" :key="index" data-test="stats-site" class="space-y-2 rounded-lg border p-3 dark:border-dark-600">
          <div class="grid gap-2 sm:grid-cols-3">
            <label>{{ t('videoSpecs.statsHost') }}
              <input :value="site.host" data-test="stats-host" class="input" required @input="changeHost(site, $event)" />
            </label>
            <label>{{ t('videoSpecs.statsKind') }}
              <select v-model="site.metric" class="input">
                <option value="output">{{ t('videoSpecs.outputRate') }}</option>
                <option value="success">{{ t('videoSpecs.statsPercentOnly') }}</option>
              </select>
            </label>
            <label>{{ t('videoSpecs.statsKey') }}
              <input v-model="site.query_secret" data-test="stats-key" type="password" autocomplete="new-password" class="input"
                :placeholder="siteInfo(site)?.secret_configured && !site.clear_secret ? t('videoSpecs.statsKeySaved') : ''"
                :disabled="site.clear_secret" />
              <span class="text-xs text-gray-500">{{ t('videoSpecs.statsKeyHelp') }}</span>
            </label>
          </div>
          <div class="flex flex-wrap items-center gap-3">
            <label v-if="siteInfo(site)?.secret_configured" class="flex items-center gap-2">
              <input v-model="site.clear_secret" type="checkbox" @change="site.query_secret = ''" />
              {{ t('videoSpecs.statsKeyClear') }}
            </label>
            <button type="button" class="btn btn-secondary btn-sm" @click="sites.splice(index, 1)">{{ t('videoSpecs.removeStats') }}</button>
          </div>
          <p data-test="stats-status" class="text-xs text-gray-500">{{ siteStatus(site) }}</p>
        </div>
        <button type="button" data-test="add-stats-site" class="btn btn-secondary btn-sm" @click="sites.push({ host: '', metric: 'success' })">
          {{ t('videoSpecs.statsAddSite') }}
        </button>
        <div class="flex flex-wrap items-center gap-3">
          <label class="flex items-center gap-2">
            <input v-model="draft.enabled" data-test="stats-enabled" type="checkbox" :disabled="!hasSource" />
            {{ t(sites.length ? 'videoSpecs.statsSchedule' : 'videoSpecs.schedule') }}
          </label>
          <label v-if="sites.length" class="flex items-center gap-2">
            {{ t('videoSpecs.statsDailyRuns') }}
            <select v-model.number="draft.daily_runs" data-test="stats-daily-runs" class="input">
              <option v-for="runs in [1, 2, 3]" :key="runs" :value="runs">{{ runs }}</option>
            </select>
          </label>
          <label class="flex items-center gap-2">
            <input v-model="draft.show_counts_to_users" data-test="stats-counts" type="checkbox" />
            {{ t('videoSpecs.statsShowCounts') }}
          </label>
        </div>
        <p v-if="sites.length" class="text-xs text-gray-500">{{ t('videoSpecs.statsScheduleHelp') }}</p>
        <p class="text-xs text-gray-500">{{ t('videoSpecs.statsShowCountsHelp') }}</p>
        <div class="flex flex-wrap gap-3">
          <button type="submit" class="btn btn-primary btn-sm" :disabled="!changed">{{ t('common.save') }}</button>
          <button v-if="!sites.length" type="button" data-test="refresh-success" class="btn btn-secondary btn-sm"
            :disabled="changed || !saved.statistics_url" @click="request('refresh')">{{ t('videoSpecs.updateNow') }}</button>
        </div>
      </fieldset>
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
import { videoModelsAPI, type VideoStatsSiteInput, type VideoSuccessSource, type VideoSuccessSourceInput } from '@/api/videoModels'

const { t, te } = useI18n()
const errorMessages: Record<string, string> = {
  VIDEO_SUCCESS_BUSY: 'statsBusy',
  VIDEO_SUCCESS_CHANGED: 'statsChanged',
  VIDEO_SUCCESS_FREQUENCY: 'statsFrequencyInvalid',
  VIDEO_SUCCESS_MIXED: 'statsMixedSources',
  VIDEO_SUCCESS_NO_URL: 'statsMissingURL',
  VIDEO_SUCCESS_READ: 'updateFailed',
  VIDEO_SUCCESS_SAVE: 'settingsFailed',
  VIDEO_SUCCESS_UNAVAILABLE: 'loadStatsFailed',
  VIDEO_SUCCESS_URL: 'statsInvalidURL',
}
const auth = useAuthStore()
const guard = captureCanvasIdentity(auth)
const controller = new AbortController()
const open = ref(false), busy = ref(false), message = ref('')
const saved = ref<VideoSuccessSource>()
const draft = ref({ statistics_url: '', enabled: false, daily_runs: 2, show_counts_to_users: false })
const sites = ref<VideoStatsSiteInput[]>([])
const hasSource = computed(() => !!draft.value.statistics_url || sites.value.length > 0)
function reset(data?: VideoSuccessSource) {
  draft.value = {
    statistics_url: data?.statistics_url ?? '', enabled: data?.enabled ?? false,
    daily_runs: data?.daily_runs || 2, show_counts_to_users: !!data?.show_counts_to_users,
  }
  sites.value = (data?.video_stats_sources ?? []).map(({ host, metric }) => ({ host, metric }))
}
const changed = computed(() => {
  const original = saved.value
  return !!original && (
    original.statistics_url !== draft.value.statistics_url || original.enabled !== draft.value.enabled ||
    !!original.show_counts_to_users !== draft.value.show_counts_to_users ||
    (sites.value.length > 0 && (original.daily_runs || 2) !== draft.value.daily_runs) ||
    (original.video_stats_sources?.length ?? 0) !== sites.value.length ||
    sites.value.some((site, index) => {
      const old = original.video_stats_sources?.[index]
      return old?.host !== site.host.trim().toLowerCase() || old?.metric !== site.metric || !!site.query_secret?.trim() || !!site.clear_secret
    })
  )
})
watch(hasSource, value => { if (!value) draft.value.enabled = false })
watch(() => [auth.user?.id, auth.logoutVersion, auth.isAuthenticated], () => {
  if (!guard.isCurrent(getAuthToken())) {
    controller.abort()
    saved.value = undefined
    reset()
    open.value = false
  }
})
onUnmounted(() => controller.abort())
function toggle() {
  open.value = !open.value
  message.value = ''
  if (open.value) void request('load')
  else reset()
}
function changeHost(site: VideoStatsSiteInput, event: Event) {
  site.host = (event.target as HTMLInputElement).value
  site.query_secret = ''
  site.clear_secret = false
}
function siteInfo(site: VideoStatsSiteInput) {
  return saved.value?.video_stats_sources?.find(row => row.host === site.host.trim().toLowerCase())
}
function siteStatus(site: VideoStatsSiteInput) {
  const info = siteInfo(site)
  if (!saved.value?.enabled) return t('videoSpecs.statsDisabled')
  if (!info?.last_at) return t('videoSpecs.statsNotChecked')
  const reason = 'videoSpecs.statsFailure.' + info.last_reason
  const outcome = info.last_result === 'success' ? t('videoSpecs.statsChecked')
    : t(te(reason) ? reason : 'videoSpecs.statsFailure.request', { status: info.http_status })
  return new Date(info.last_at).toLocaleString() + ' · ' + outcome
}
function payload(): VideoSuccessSourceInput {
  const value: VideoSuccessSourceInput = { statistics_url: draft.value.statistics_url, enabled: draft.value.enabled }
  if (draft.value.show_counts_to_users) value.show_counts_to_users = true
  if (sites.value.length) {
    value.daily_runs = draft.value.daily_runs
    value.video_stats_sources = sites.value.map(({ host, metric, query_secret, clear_secret }) => ({
      host: host.trim(), metric,
      ...(query_secret?.trim() ? { query_secret: query_secret.trim() } : {}),
      ...(clear_secret ? { clear_secret: true } : {}),
    }))
  }
  return value
}
async function request(action: 'load' | 'save' | 'refresh') {
  if (busy.value || !guard.isCurrent(getAuthToken())) return
  busy.value = true
  message.value = ''
  const options = { sessionGuard: guard.isCurrent, signal: controller.signal }
  try {
    const data = action === 'load' ? await videoModelsAPI.getSource(options)
      : action === 'save' ? await videoModelsAPI.saveSource(payload(), options)
        : await videoModelsAPI.refreshSource(options)
    if (!guard.isCurrent(getAuthToken()) || controller.signal.aborted) return
    saved.value = data
    reset(data)
    if (action !== 'load') message.value = t(action === 'save' ? 'videoSpecs.sourceSaved' : 'videoSpecs.sourceRefreshed')
  } catch (error) {
    if (!guard.isCurrent(getAuthToken()) || controller.signal.aborted) return
    if (action === 'load') { saved.value = undefined; open.value = false; reset() }
    const detail = error as { reason?: string; metadata?: { row?: string; field?: string } } | null
    const field = 'videoSpecs.statsInput.' + detail?.metadata?.field
    if (detail?.reason === 'VIDEO_SUCCESS_SITE' && te(field)) {
      message.value = t(field, { row: detail.metadata?.row })
    } else {
      const key = detail?.reason && errorMessages[detail.reason]
      message.value = t('videoSpecs.' + (key || (action === 'refresh' ? 'updateFailed' : action === 'save' ? 'settingsFailed' : 'loadStatsFailed')))
    }
  } finally {
    if (action === 'save') for (const site of sites.value) site.query_secret = ''
    busy.value = false
  }
}
</script>
