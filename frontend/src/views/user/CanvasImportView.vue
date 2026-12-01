<template>
  <main class="mx-auto max-w-lg p-4 sm:py-12">
    <section class="card space-y-4 p-6" :aria-busy="busy">
      <h1 class="text-xl font-semibold">{{ t('canvas.importTitle') }}</h1>
      <p v-if="status" role="status">{{ statusText }}</p>
      <template v-if="status?.stage === 'waiting' && !busy">
        <fieldset v-if="choices.length" class="space-y-2">
          <legend class="mb-2 font-medium">{{ t('canvas.choose') }}</legend>
          <label v-for="key in choices" :key="key.id" class="flex items-center gap-3 rounded-lg border p-3">
            <input v-model="selected" type="radio" name="canvas-key" :value="key.id">
            <span class="min-w-0 break-words">{{ key.name }} · {{ formatDateTimeToMinute(key.created_at) }}</span>
          </label>
        </fieldset>
        <button v-if="nextPage" type="button" class="btn btn-secondary" @click="loadMore">
          {{ t('canvas.more') }}
        </button>
      </template>
      <div class="flex flex-wrap gap-2">
        <button v-if="status?.stage === 'waiting' && (empty || choices.length)" type="button"
          class="btn btn-primary" :disabled="busy || (!empty && !selected)" @click="confirm">
          {{ t(empty ? 'canvas.createAndImport' : 'canvas.confirm') }}
        </button>
        <button v-if="status?.stage === 'waiting'" type="button" class="btn btn-secondary" @click="cancel">
          {{ t('common.cancel') }}
        </button>
        <button v-else type="button" class="btn btn-secondary" @click="close">
          {{ t('common.close') }}
        </button>
      </div>
    </section>
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { getAuthToken } from '@/api/auth'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { CANVAS_IMPORT_ORIGIN } from '@/features/canvas/menu'
import { captureCanvasSession } from '@/features/canvas/session'
import { canvasFailure, startManualCanvasConnection, type CanvasStatus } from '@/features/canvas/connection'
import { confirmCanvasCreation, confirmCanvasKey, readCanvasKeys, type CanvasKeyContext, type KeyPage } from '@/features/canvas/key'
import { formatDateTimeToMinute } from '@/utils/format'

const { t } = useI18n()
const app = useAppStore()
const auth = useAuthStore()
const status = ref<CanvasStatus>({ stage: 'waiting' })
const busy = ref(true)
const choices = ref<Array<{ id: number; name: string; created_at: string }>>([])
const selected = ref<number>()
const empty = ref(false)
const nextPage = ref<number | null>(null)
let previousPage: Pick<KeyPage, 'total' | 'ids'> | undefined
let session: CanvasKeyContext | undefined
let connection: ReturnType<typeof startManualCanvasConnection> | undefined

const statusText = computed(() => {
  const state = status.value
  if (state.stage === 'done') return t('canvas.done')
  if (state.stage === 'error') {
    const message = errorText(state.reason ?? 'connectionFailed')
    return state.retryAfterSeconds ? message + ' ' + t('canvas.retryAfter', { seconds: state.retryAfterSeconds }) : message
  }
  return busy.value ? t('canvas.waiting') : empty.value ? t('canvas.emptyGroup') : ''
})

function errorText(reason: string) {
  const key = 'canvas.error.' + reason
  const message = t(key)
  return message === key ? t('canvas.error.connectionFailed') : message
}

function finish(next: CanvasStatus) {
  status.value = next
  busy.value = false
  choices.value = []
  selected.value = undefined
  empty.value = false
  nextPage.value = null
  session = undefined
}

function fail(error: unknown, fallback: string) {
  connection?.dispose()
  finish(window.opener?.closed ? canvasFailure(null, 'manualReopen') : canvasFailure(error, fallback))
}

function applyPage(page: KeyPage, append = false) {
  const items = page.keys.map(({ id, name, created_at }) => ({ id, name, created_at }))
  choices.value = append ? [...choices.value, ...items] : items
  selected.value = choices.value.length === 1 && page.next === null ? choices.value[0].id : undefined
  nextPage.value = page.next
  previousPage = { total: page.total, ids: page.ids }
  empty.value = page.empty
  if (!page.empty && !page.next && !choices.value.length) fail(null, 'noUsableKeys')
}

async function loadMore() {
  if (busy.value || !nextPage.value || !session) return
  const ctx = session
  busy.value = true
  try {
    const page = await readCanvasKeys(ctx, nextPage.value, previousPage)
    if (ctx.signal.aborted) return
    applyPage(page, true)
    busy.value = false
  } catch (error) {
    if (!ctx.signal.aborted) fail(error, 'keyListFailed')
  }
}

async function confirm() {
  if (busy.value || !session || !connection) return
  const ctx = session
  busy.value = true
  try {
    let key: string
    if (empty.value) {
      const result = await confirmCanvasCreation(ctx)
      if (ctx.signal.aborted) return
      if ('page' in result) {
        applyPage(result.page)
        busy.value = false
        return
      }
      key = result.created.key
    } else if (selected.value !== undefined) {
      key = await confirmCanvasKey(ctx, selected.value)
    } else {
      busy.value = false
      return
    }
    if (!ctx.signal.aborted && !connection.connect(ctx, key)) fail(null, 'manualReopen')
  } catch (error) {
    if (!ctx.signal.aborted) fail(error, empty.value ? 'creationUncertain' : 'keyDetailFailed')
  }
}

function cancel() {
  if (status.value.stage !== 'waiting') return
  busy.value = true
  connection?.cancel()
}

function close() {
  connection?.dispose()
  window.close()
}

function checkSession() {
  if (session && !session.isCurrent(getAuthToken())) {
    connection?.cancel()
    busy.value = true
  }
}

onMounted(() => {
  const opener: Window | null = window.opener
  if (!opener || opener.closed || window.location.origin !== CANVAS_IMPORT_ORIGIN) {
    finish({ stage: 'error', reason: 'manualReopen' })
    return
  }
  if (typeof crypto.randomUUID !== 'function') {
    finish({ stage: 'error', reason: 'unsupportedBrowser' })
    return
  }
  const captured = captureCanvasSession(app, auth)
  if (!captured.isCurrent(getAuthToken())) {
    finish({ stage: 'error', reason: 'sessionChanged' })
    return
  }
  window.addEventListener('storage', checkSession)
  const isCurrent = (token: string | null) => !opener.closed && (session ?? captured).isCurrent(token)
  connection = startManualCanvasConnection(opener, isCurrent, async (signal) => {
    try {
      const scope = await captured.resolve(signal)
      session = { ...scope, isCurrent: (token) => !opener.closed && scope.isCurrent(token) }
      const page = await readCanvasKeys(session)
      if (signal.aborted) return
      applyPage(page)
      busy.value = false
    } catch (error) {
      if (!signal.aborted) fail(error, 'keyListFailed')
    }
  }, finish)
})
watch(() => [auth.user?.id, auth.isLoggingOut, app.cachedPublicSettings?.quick_import_image_group_id], checkSession, { flush: 'sync' })
onBeforeUnmount(() => {
  connection?.dispose()
  window.removeEventListener('storage', checkSession)
})
</script>
