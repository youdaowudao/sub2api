<template>
  <Teleport to="body">
    <section v-if="account && state?.accessible" id="account-avoidance" ref="panel" role="dialog"
      aria-labelledby="avoidance-title" tabindex="-1" :style="position"
      class="fixed z-[10000] w-[min(22rem,calc(100vw-2rem))] overflow-y-auto overscroll-contain rounded-xl border border-slate-200 bg-white p-4 text-sm text-slate-800 shadow-xl outline-none dark:border-slate-600 dark:bg-dark-800 dark:text-slate-100"
      @pointerenter="stay" @pointerleave="leave" @focusin="stay">
      <div class="flex items-start justify-between gap-2">
        <h3 id="avoidance-title" class="break-all font-semibold">{{ account.name }} · {{ label('title') }}</h3>
        <button type="button" class="px-1 text-lg" :aria-label="t('common.close')" @click="close(true)">×</button>
      </div>
      <p class="mt-1 text-xs">{{ label('sample', { time: time(collectedAt) }) }}</p>
      <p v-if="state.status === 'edited'" class="my-2">{{ label('edited') }}</p>
      <template v-else>
        <p v-if="state.status === 'unread'" class="text-amber-700 dark:text-amber-300">{{ label('missing') }}</p>
        <p v-if="state.status === 'expired'" class="my-2 font-semibold">{{ label('expired') }}</p>
        <p v-if="state.status === 'ready' && !summary" class="my-2">{{ label('empty') }}</p>
        <p class="text-xs">{{ label(!state.memory || state.status === 'unread' ? 'onlySaved' : state.proxy ? 'withProxy' : 'withModels') }}</p>
        <template v-if="summary">
          <p class="my-2 font-medium">
            {{ label('saved', { count: summary.whitelist_count }) }}
            <template v-if="state.memory && state.status === 'ready'">
              · {{ label('active', { count: summary.active_count }) }} · {{ label('observe', { count: summary.observe_count }) }}
              · {{ label('singleCount', { count: summary.total_count - summary.whitelist_count - (summary.active_count ?? 0) - (summary.observe_count ?? 0) }) }}
            </template>
          </p>
          <p v-if="summary.total_count > summary.items.length" class="font-semibold">{{ label('truncated', { total: summary.total_count, shown: summary.items.length }) }}</p>
          <article v-for="(item, i) in summary.items" :key="i" class="space-y-1 border-t border-slate-200 py-2 text-xs leading-5 dark:border-slate-600">
            <div v-if="item.state === 'paused' && i === 0">{{ label('savedTitle') }}</div>
            <strong class="break-all text-sm">{{ item.kind === 'proxy_stream' ? proxyName(item) : item.model }}</strong>
            <p v-if="item.state === 'paused'">{{ label('whitelist') }}</p>
            <template v-else>
              <p v-if="item.kind === 'proxy_stream'">
                {{ label('proxy') }}
                <span v-if="item.last_failure_at">{{ label('lastBreak', { time: time(item.last_failure_at) }) }}</span>
              </p>
              <p v-else-if="item.state === 'active'">{{ label('model', { count: item.failure_count, time: time(item.last_failure_at) }) }}</p>
              <p v-else-if="item.state === 'observe'">{{ label('observation', { count: item.failure_count, time: time(item.last_failure_at), until: time(item.observe_until) }) }}</p>
              <p v-else>{{ label('single', { time: time(item.last_failure_at) }) }}</p>
              <p v-if="item.until">{{ label('until', { time: time(item.until), remaining: remaining(item.until) }) }}</p>
            </template>
          </article>
        </template>
        <div class="space-y-1 text-xs text-slate-600 dark:text-slate-300">
          <p v-if="hasModel">{{ label('modelOrigin') }}</p>
          <p v-if="hasProxy">{{ label('proxyOrigin') }}</p>
          <p v-if="hasModel || hasProxy" data-testid="avoidance-rules-note">{{ label('rulesLocation') }}</p>
          <p v-if="state.memory">{{ label('memory') }}</p>
          <p>{{ label('limits') }}</p>
        </div>
      </template>
      <footer class="mt-3 space-y-1 border-t border-slate-200 pt-2 text-xs dark:border-slate-600">
        <button type="button" class="text-primary-600 underline dark:text-primary-300" data-testid="avoidance-history" @click="history">{{ label('history') }}</button>
        <p>{{ label('range', { start: latest ? new Date(latest - 3600000).toLocaleString() : label('day') }) }}</p>
        <p>{{ label('records') }}</p>
        <button type="button" class="text-primary-600 underline dark:text-primary-300" @click="emit('stats', account); close(false)">{{ label('stats') }}</button>
      </footer>
    </section>
  </Teleport>
</template>

<script setup lang="ts">
import { computed, nextTick, onScopeDispose, ref, watch, type CSSProperties } from 'vue'
import { useI18n } from 'vue-i18n'
import { getTooltipPosition, getFloatingPanelPosition } from '@/utils/floatingPanel'
import type { AccountListItem } from '@/types'
import type { AvoidanceItem } from '@/api/admin/accounts'
import { accountHistoryRoute, type AvoidanceRow } from '@/composables/useAccountAvoidance'

const props = defineProps<{
  account?: AccountListItem
  state?: AvoidanceRow
  collectedAt?: string
}>()
const emit = defineEmits<{
  select: [id?: number]
  stats: [account: AccountListItem]
  navigate: [route: ReturnType<typeof accountHistoryRoute>]
}>()
const { t } = useI18n()
const label = (key: string, values: Record<string, unknown> = {}) => t('admin.accounts.avoidance.' + key, values)
const time = (s?: string) => s ? new Date(s).toLocaleTimeString() : '—'
const summary = computed(() => props.state?.summary)
const hasModel = computed(() => summary.value?.items.some(item => item.kind === 'model_transient'))
const hasProxy = computed(() => summary.value?.items.some(item => item.kind === 'proxy_stream'))
const latest = computed(() => Math.max(0, ...((summary.value?.items ?? []).map(i => Date.parse(i.last_failure_at ?? '') || 0))))
function history() {
  if (!props.account) return
  const end = Date.now()
  const start = latest.value && latest.value <= end ? latest.value - 3600000 : end - 86400000
  emit('navigate', accountHistoryRoute(props.account.id, new Date(start).toISOString(), new Date(end).toISOString()))
  close(false)
}
function proxyName(item: AvoidanceItem) {
  const proxy = props.account?.proxy
  return label('line', { name: proxy && proxy.id === item.proxy_id ? proxy.name : '#' + item.proxy_id })
}
function remaining(until: string) {
  const seconds = Math.max(0, Math.ceil((Date.parse(until) - Date.parse(props.collectedAt ?? '')) / 1000))
  return seconds < 60 ? label('seconds', { count: seconds }) : label('minutes', { count: Math.ceil(seconds / 60) })
}

const panel = ref<HTMLElement>()
const position = ref<CSSProperties>({})
let anchor: HTMLElement | undefined
let activeID: number | undefined
let pinned = false
let timer: ReturnType<typeof setTimeout> | undefined
let observer: MutationObserver | undefined

function reposition() {
  const el = panel.value
  if (!el || !activeID) return
  if (!anchor?.isConnected) {
    if (!pinned) return close(false)
    anchor = document.querySelector<HTMLElement>('[data-account-more="' + activeID + '"]') ?? undefined
    if (!anchor) return close(false)
  }
  const rect = anchor.getBoundingClientRect()
  const w = window.innerWidth
  const h = window.innerHeight
  const box = getFloatingPanelPosition(rect, w, h, { maxWidth: 352 })
  // Keep the trigger clickable even when a long preview fits on neither side.
  const left = w < 768 ? box.left : getTooltipPosition(rect, { width: el.offsetWidth, height: box.maxHeight }, w, h).left
  position.value = { left: left + 'px', maxHeight: box.maxHeight + 'px',
    top: box.top == null ? undefined : Math.max(16, box.top) + 'px',
    bottom: box.bottom == null ? undefined : Math.max(16, box.bottom) + 'px' }
}
function outside(e: Event) {
  if (!panel.value?.contains(e.target as Node) && !anchor?.contains(e.target as Node)) close(false)
}
function keyboard(e: KeyboardEvent) {
  if (e.key === 'Escape') close(true)
}
function cleanup() {
  clearTimeout(timer)
  observer?.disconnect()
  window.removeEventListener('scroll', reposition, true)
  window.removeEventListener('resize', reposition)
  document.removeEventListener('pointerdown', outside, true)
  document.removeEventListener('keydown', keyboard)
}
function close(focus = false) {
  cleanup()
  if (focus && anchor?.isConnected) anchor.focus({ preventScroll: true })
  anchor = undefined
  activeID = undefined
  pinned = false
  emit('select')
}
function stay() { clearTimeout(timer) }
function leave() {
  stay()
  if (!pinned) timer = setTimeout(() => close(false), 180)
}
function open(id: number, target: HTMLElement, pin: boolean) {
  if (pinned && !pin) return
  stay()
  if (pinned && id === activeID) return close(true)
  const show = async () => {
    if (!target.isConnected) return
    cleanup()
    activeID = id
    anchor = target
    pinned = pin
    emit('select', id)
    await nextTick()
    if (activeID !== id) return
    if (!panel.value) return close(false)
    reposition()
    if (pin) panel.value?.focus({ preventScroll: true })
    window.addEventListener('scroll', reposition, true)
    window.addEventListener('resize', reposition)
    document.addEventListener('pointerdown', outside, true)
    document.addEventListener('keydown', keyboard)
    observer = new MutationObserver(() => { if (!anchor?.isConnected) reposition() })
    observer.observe(document.body, { subtree: true, childList: true })
  }
  if (pin) void show()
  else timer = setTimeout(show, 200)
}
watch(() => [props.account, props.state], () => {
  if (!props.account || !props.state?.accessible) close(false)
  else reposition()
}, { flush: 'post' })
onScopeDispose(cleanup)
defineExpose({ open, leave, close })
</script>
