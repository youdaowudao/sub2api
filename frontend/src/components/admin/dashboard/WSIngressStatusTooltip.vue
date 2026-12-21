<template>
  <span class="inline-block">
    <button
      ref="anchor" type="button" data-testid="ws-runtime-trigger"
      class="cursor-help text-left underline decoration-dotted underline-offset-2 focus-visible:outline-primary-500"
      :aria-expanded="open" :aria-label="t(key + 'trigger')"
      @pointerenter="hoverEnter" @pointerleave="hoverLeave"
      @pointerdown="lastPointer = $event.pointerType" @click="activate"
    ><slot /></button>
    <Teleport to="body">
      <div v-if="open" ref="panel" data-testid="ws-runtime-panel" role="region"
        :aria-label="t(key + 'title')"
        class="fixed z-[99999] w-64 max-w-[calc(100vw-1rem)] max-h-[calc(100vh-1rem)] overflow-y-auto rounded-lg bg-gray-900 p-3 text-xs leading-relaxed text-white shadow-xl ring-1 ring-white/10 dark:bg-gray-800"
        :style="position" @pointerenter="panelEnter" @pointerleave="hoverLeave"
      >
        <p class="mb-2 font-semibold">{{ t(key + 'title') }}</p>
        <p v-if="loading" aria-live="polite">{{ t(key + 'loading') }}</p>
        <p v-else-if="error" role="alert">{{ error }}</p>
        <template v-else-if="status">
          <dl class="space-y-1.5">
            <div class="flex justify-between gap-2"><dt>{{ t(key + 'newConnections') }}</dt><dd>{{ t(key + (status.enabled ? 'enabled' : 'paused')) }}</dd></div>
            <div v-if="status.budget_total_bytes > 0" class="flex justify-between gap-2"><dt>{{ t(key + 'totalBudget') }}</dt><dd>{{ memory(status.budget_used_bytes) }} / {{ memory(status.budget_total_bytes) }}</dd></div>
            <div v-if="status.budget_total_bytes > 0" class="flex justify-between gap-2"><dt>{{ t(key + 'wsBudget') }}</dt><dd>{{ memory(status.ws_budget_used_bytes) }} / {{ memory(status.ws_budget_limit_bytes) }}</dd></div>
            <p v-else class="text-gray-300">{{ t(key + 'budgetDisabled') }}</p>
            <div v-if="status.ws_connection_budget_limit_bytes != null" class="flex justify-between gap-2"><dt>{{ t(key + 'connectionBudget') }}</dt><dd>{{ memory(status.ws_connection_budget_limit_bytes) }}</dd></div>
            <div v-if="status.ws_user_budget_limit_bytes != null" class="flex justify-between gap-2"><dt>{{ t(key + 'userBudget') }}</dt><dd>{{ memory(status.ws_user_budget_limit_bytes) }}</dd></div>
            <p v-if="status.budget_total_bytes > 0 && (status.budget_used_bytes > status.budget_total_bytes || status.ws_budget_used_bytes > status.ws_budget_limit_bytes)" class="text-amber-300">{{ t(key + 'budgetDraining') }}</p>
            <div class="flex justify-between gap-2"><dt>{{ t(key + 'connections') }}</dt><dd>{{ formatCount(status.open_connections) }}</dd></div>
            <div class="flex justify-between gap-2"><dt>{{ t(key + 'waiting') }}</dt><dd>{{ formatCount(status.waiting_first_message) }}</dd></div>
            <div class="flex justify-between gap-2"><dt>{{ t(key + 'denied') }}</dt><dd>{{ formatCount(status.ws_budget_denied_total) }}</dd></div>
            <div v-if="status.accepted_connections_total != null" class="flex justify-between gap-2"><dt>{{ t(key + 'accepted') }}</dt><dd>{{ formatCount(status.accepted_connections_total) }}</dd></div>
            <div v-if="status.message_size_closes_total != null" class="flex justify-between gap-2"><dt>{{ t(key + 'sizeCloses') }}</dt><dd>{{ formatCount(status.message_size_closes_total) }}</dd></div>
            <div v-if="status.http_bridge_rounds_total != null" class="flex justify-between gap-2"><dt>{{ t(key + 'bridgeRounds') }}</dt><dd>{{ formatCount(status.http_bridge_rounds_total) }}</dd></div>
            <div v-if="status.retry_metrics" class="flex justify-between gap-2"><dt>{{ t(key + 'retries') }}</dt><dd>{{ formatCount(status.retry_metrics.retry_attempts_total) }}</dd></div>
            <div v-if="status.retry_metrics" class="flex justify-between gap-2"><dt>{{ t(key + 'retryExhausted') }}</dt><dd>{{ formatCount(status.retry_metrics.retry_exhausted_total) }}</dd></div>
            <div v-if="status.retry_metrics" class="flex justify-between gap-2"><dt>{{ t(key + 'retryBackoff') }}</dt><dd>{{ formatCount(status.retry_metrics.retry_backoff_ms_total) }} ms</dd></div>
            <div v-if="status.retry_metrics" class="flex justify-between gap-2"><dt>{{ t(key + 'fastFallback') }}</dt><dd>{{ formatCount(status.retry_metrics.non_retryable_fast_fallback_total) }}</dd></div>
            <p v-if="status.retry_metrics" class="text-gray-300">{{ t(key + 'retryScope') }}</p>
          </dl>
          <p v-if="status.config_state === 'degraded'" class="mt-2 text-amber-300">{{ t(key + 'degraded') }}</p>
          <p class="mt-2 border-t border-white/10 pt-2 text-gray-300">{{ t(key + 'sampledAt', { time: new Date(status.sampled_at).toLocaleString() }) }}</p>
        </template>
        <p v-else>{{ t(key + 'unavailable') }}</p>
      </div>
    </Teleport>
  </span>
</template>

<script setup lang="ts">
import { nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { WSIngressRuntimeStatus } from '@/api/admin/dashboard'
import { getTooltipPosition } from '@/utils/floatingPanel'

const { t } = useI18n()
const key = 'admin.dashboard.wsRuntime.'
const anchor = ref<HTMLElement | null>(null)
const panel = ref<HTMLElement | null>(null)
const open = ref(false)
const loading = ref(false)
const status = ref<WSIngressRuntimeStatus | null>(null)
const error = ref('')
const position = ref({ top: '0px', left: '0px' })
const lastPointer = ref('')
let openTimer: ReturnType<typeof setTimeout> | undefined
let closeTimer: ReturnType<typeof setTimeout> | undefined
let request: Promise<void> | null = null
let controller: AbortController | null = null
let successAt = 0
let cacheToken: string | null = null
let cacheIdentity: string | null = null
let disposed = false

function readStorage(key: string) { try { return localStorage.getItem(key) } catch { return null } }
function token() { return readStorage('auth_token') }
function identity(raw = readStorage('auth_user')) {
  try {
    const user = raw ? JSON.parse(raw) : null
    return user && (typeof user.id === 'string' || typeof user.id === 'number') && typeof user.role === 'string'
      ? JSON.stringify([user.id, user.role]) : null
  } catch { return null }
}
function resetPosition() {
  if (!open.value || !anchor.value || !panel.value) return
  const { width, height } = panel.value.getBoundingClientRect()
  const p = getTooltipPosition(anchor.value.getBoundingClientRect(), { width, height }, document.documentElement.clientWidth || window.innerWidth, window.innerHeight)
  position.value = { top: `${p.top}px`, left: `${p.left}px` }
}
function updatePosition() { void nextTick(resetPosition) }
function formatCount(n: number) { return n.toLocaleString() }
function memory(n: number) {
  return n >= 1024 ** 3 ? `${(n / 1024 ** 3).toFixed(2)} GiB` : `${(n / 1024 ** 2).toFixed(1)} MiB`
}
function valid(v: WSIngressRuntimeStatus): boolean {
  return !!v && typeof v.enabled === 'boolean' && ['ready','degraded'].includes(v.config_state) &&
    Number.isFinite(Date.parse(v.sampled_at)) && [v.budget_total_bytes, v.budget_used_bytes, v.ws_budget_limit_bytes,
      v.ws_budget_used_bytes, v.open_connections, v.waiting_first_message, v.ws_budget_denied_total].every(n => Number.isSafeInteger(n) && n >= 0)
}
function load() {
  if (request) return
  const auth = token()
  const user = identity()
  const currentSession = (currentToken: string | null) => user === identity() && (currentToken === auth || (!!user && !!auth && !!currentToken))
  if (status.value && cacheToken === auth && cacheIdentity === user && Date.now() - successAt < 10_000) return
  status.value = null
  error.value = ''
  loading.value = true
  const active = new AbortController()
  controller = active
  request = Promise.resolve().then(() => {
    if (active.signal.aborted) throw new Error("request canceled")
    return adminAPI.dashboard.getWSIngressRuntime({ signal: active.signal, sessionGuard: currentSession })
  }).then(value => {
    if (disposed || !currentSession(token())) return
    if (!valid(value)) { error.value = t(key + 'unavailable'); return }
    status.value = value
    cacheToken = token()
    cacheIdentity = user
    successAt = Date.now()
  }).catch((e: unknown) => {
    if (disposed || !currentSession(token())) return
    const code = (e as { status?: number })?.status
    error.value = t(key + (code === 403 ? 'forbidden' : (code === 404 || code === 503) ? 'unavailable' : 'failed'))
  }).finally(() => {
    request = null
    controller = null
    if (!disposed) { loading.value = false; updatePosition() }
  })
}
function clearTimers() {
  clearTimeout(openTimer)
  clearTimeout(closeTimer)
  openTimer = undefined
  closeTimer = undefined
}
function show() {
  clearTimers()
  if (open.value) return
  open.value = true
  load()
  updatePosition()
}
function hide() { clearTimers(); open.value = false }
function hoverEnter(e: PointerEvent) {
  if (e.pointerType !== 'mouse') return
  clearTimeout(closeTimer)
  if (!open.value) {
    clearTimeout(openTimer)
    openTimer = setTimeout(show, 150)
  }
}
function panelEnter(e: PointerEvent) {
  if (e.pointerType === 'mouse') clearTimeout(closeTimer)
}
function hoverLeave(e: PointerEvent) {
  if (e.pointerType !== 'mouse') return
  clearTimeout(openTimer)
  const target = e.relatedTarget
  if (target instanceof Node && (anchor.value?.contains(target) || panel.value?.contains(target))) return
  clearTimeout(closeTimer)
  // Preserve a continuous move through the small tooltip positioning gap.
  closeTimer = setTimeout(hide, 100)
}
function activate(e: MouseEvent) {
  if (e.detail !== 0 && lastPointer.value === 'mouse') return
  if (open.value) hide(); else show()
}
function outside(e: MouseEvent) {
  if (open.value && e.target instanceof Node && !anchor.value?.contains(e.target) && !panel.value?.contains(e.target)) hide()
}
function escape(e: KeyboardEvent) { if (e.key === 'Escape') hide() }
function storageChanged(e: StorageEvent) {
  if (e.key === 'auth_user' && identity(e.oldValue) === identity(e.newValue)) return
  if (e.key === 'auth_user' || e.key === 'auth_token' || e.key === null) { hide(); status.value = null; successAt = 0 }
}
onMounted(() => {
  document.addEventListener('click', outside)
  document.addEventListener('keydown', escape)
  window.addEventListener('resize', resetPosition)
  window.addEventListener('scroll', resetPosition, true)
  window.addEventListener('storage', storageChanged)
})
onBeforeUnmount(() => {
  disposed = true
  clearTimers()
  controller?.abort()
  document.removeEventListener('click', outside)
  document.removeEventListener('keydown', escape)
  window.removeEventListener('resize', resetPosition)
  window.removeEventListener('scroll', resetPosition, true)
  window.removeEventListener('storage', storageChanged)
})
</script>
