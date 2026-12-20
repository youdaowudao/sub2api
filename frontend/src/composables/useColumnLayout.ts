import { computed, getCurrentInstance, getCurrentScope, nextTick, onScopeDispose, ref, watch, type Ref } from 'vue'
import type { Pinia } from 'pinia'

type HeaderCells = Record<string, HTMLElement | undefined>

/** Admin preferences belong to a logical table and authenticated admin, never to a shared anonymous key. */
export function useAdminColumnStorageKey(table: Ref<string | undefined>) {
  const pinia = getCurrentInstance()?.appContext.config.globalProperties.$pinia as Pinia | undefined
  return computed(() => {
    const id = pinia?.state.value.auth?.user?.id
    return table.value && Number.isSafeInteger(id) && Number(id) > 0
      ? `admin-table-layout:${id}:${table.value}`
      : undefined
  })
}

interface DragCallbacks {
  move: (event: PointerEvent) => void
  finish: (event: PointerEvent) => void
  cancel: () => void
}

/** One pointer owns the gesture until release, cancellation, Escape, blur or disposal. */
export function bindColumnDrag(event: PointerEvent, cursor: string, callbacks: DragCallbacks) {
  const pointer = event.pointerId
  const target = event.currentTarget instanceof HTMLElement ? event.currentTarget : null
  const body = document.body
  const previousCursor = body.style.cursor
  const previousSelection = body.style.userSelect
  let active = true
  const matches = (e: PointerEvent) => e.pointerId === pointer
  function cleanup() {
    if (!active) return
    active = false
    window.removeEventListener('pointermove', move)
    window.removeEventListener('pointerup', finish)
    window.removeEventListener('pointercancel', cancelPointer)
    window.removeEventListener('keydown', keydown)
    window.removeEventListener('blur', cancel)
    target?.removeEventListener('lostpointercapture', cancelPointer)
    if (target?.hasPointerCapture?.(pointer)) target.releasePointerCapture(pointer)
    body.style.cursor = previousCursor
    body.style.userSelect = previousSelection
  }
  function move(e: PointerEvent) { if (active && matches(e)) callbacks.move(e) }
  function finish(e: PointerEvent) {
    if (!active || !matches(e)) return
    cleanup()
    callbacks.finish(e)
  }
  function cancel() {
    if (!active) return
    cleanup()
    callbacks.cancel()
  }
  function cancelPointer(e: PointerEvent) { if (matches(e)) cancel() }
  function keydown(e: KeyboardEvent) { if (e.key === 'Escape') { e.preventDefault(); cancel() } }
  event.preventDefault()
  event.stopPropagation()
  body.style.cursor = cursor
  body.style.userSelect = 'none'
  window.addEventListener('pointermove', move)
  window.addEventListener('pointerup', finish)
  window.addEventListener('pointercancel', cancelPointer)
  window.addEventListener('keydown', keydown)
  window.addEventListener('blur', cancel)
  target?.addEventListener('lostpointercapture', cancelPointer)
  try { target?.setPointerCapture?.(pointer) } catch { /* Window listeners are the fallback. */ }
  return cancel
}

function readOrder(storageKey: string | undefined): string[] {
  if (!storageKey) return []
  try {
    const parsed: unknown = JSON.parse(localStorage.getItem(storageKey) || '[]')
    if (Array.isArray(parsed)) return [...new Set(parsed.filter((key): key is string => typeof key === 'string' && !!key))]
  } catch { /* Invalid or inaccessible local preferences use the source order. */ }
  return []
}

/** Locked columns occupy their source positions; hidden keys remain in the saved sequence. */
export function resolveColumnOrder(keys: string[], remembered: string[], locked: ReadonlySet<string>): string[] {
  const movable = keys.filter(key => !locked.has(key))
  const present = new Set(movable)
  const arranged = [...new Set(remembered.filter(key => present.has(key)))]
  for (const key of movable) if (!arranged.includes(key)) arranged.push(key)
  let index = 0
  return keys.map(key => locked.has(key) ? key : arranged[index++])
}

export function useColumnOrder(
  storageKey: Ref<string | undefined>,
  enabled: Ref<boolean>,
  keys: Ref<string[]>,
  locked: Ref<ReadonlySet<string>>,
  headers: () => HeaderCells,
  scrollContainer: () => HTMLElement | null,
  contextKey?: Ref<string | undefined>
) {
  const remembered = ref<string[]>(readOrder(storageKey.value))
  const orderedKeys = computed(() => enabled.value ? resolveColumnOrder(keys.value, remembered.value, locked.value) : keys.value)
  const draggingKey = ref<string | null>(null)
  const dropTarget = ref<{ key: string; after: boolean } | null>(null)
  let cancelDrag: (() => void) | undefined
  function isMovable(key: string) { return enabled.value && keys.value.includes(key) && !locked.value.has(key) }
  function save() {
    if (!storageKey.value) return
    try { localStorage.setItem(storageKey.value, JSON.stringify(remembered.value)) } catch { /* Keep the current page usable. */ }
  }
  function reset() {
    cancelDrag?.()
    remembered.value = []
    save()
  }
  function move(key: string, target: string, after: boolean) {
    if (key === target || !isMovable(key) || !isMovable(target)) return
    const visible = orderedKeys.value.filter(isMovable)
    const next = visible.filter(item => item !== key)
    next.splice(next.indexOf(target) + (after ? 1 : 0), 0, key)
    if (next.every((item, index) => item === visible[index])) return
    // Keep hidden/dynamic keys in their remembered slots; only replace currently movable slots.
    const all = [...remembered.value]
    for (const item of keys.value) if (!all.includes(item)) all.push(item)
    const visibleSet = new Set(visible)
    let index = 0
    remembered.value = all.map(item => visibleSet.has(item) ? next[index++] : item)
    save()
  }
  function moveRelative(key: string, delta: -1 | 1) {
    if (!isMovable(key)) return
    const visible = orderedKeys.value.filter(isMovable)
    const target = visible[visible.indexOf(key) + delta]
    if (target) {
      const focused = headers()[key]?.contains(document.activeElement)
      move(key, target, delta > 0)
      if (focused) void nextTick(() => headers()[key]?.querySelector<HTMLElement>('[data-test="col-reorder"]')?.focus({ preventScroll: true }))
    }
  }
  function start(event: PointerEvent, key: string) {
    if (event.button !== 0 || event.isPrimary === false || !isMovable(key)) return
    cancelDrag?.()
    const startX = event.clientX
    const gestureKey = storageKey.value
    const gestureContext = contextKey?.value
    let x = startX
    let moved = false
    let frame = 0
    draggingKey.value = key
    function updateTarget() {
      if (!moved) return
      const scroll = scrollContainer()
      const bounds = scroll?.getBoundingClientRect()
      const candidates = orderedKeys.value.flatMap(item => {
        if (!isMovable(item)) return []
        const rect = headers()[item]?.getBoundingClientRect()
        if (!rect || !rect.width || (bounds && (rect.right <= bounds.left || rect.left >= bounds.right))) return []
        return [{ key: item, rect }]
      })
      let closest: typeof candidates[number] | undefined
      let distance = Infinity
      for (const candidate of candidates) {
        const rect = candidate.rect
        const d = Math.abs(x - (rect.left + rect.width / 2))
        if (d < distance) { closest = candidate; distance = d }
      }
      const next = closest && closest.key !== key
        ? { key: closest.key, after: x >= closest.rect.left + closest.rect.width / 2 }
        : null
      if (next?.key !== dropTarget.value?.key || next?.after !== dropTarget.value?.after) dropTarget.value = next
    }
    function scrollFrame() {
      if (!draggingKey.value) return
      const scroll = scrollContainer()
      if (moved && scroll && scroll.scrollWidth > scroll.clientWidth) {
        const rect = scroll.getBoundingClientRect()
        const delta = x < rect.left + 28 ? -12 : x > rect.right - 28 ? 12 : 0
        if (delta) {
          const before = scroll.scrollLeft
          scroll.scrollLeft += delta
          if (before !== scroll.scrollLeft) updateTarget()
        }
      }
      frame = window.requestAnimationFrame(scrollFrame)
    }
    function cleanup() {
      if (frame) window.cancelAnimationFrame(frame)
      frame = 0
      draggingKey.value = null
      dropTarget.value = null
      cancelDrag = undefined
    }
    function track(e: PointerEvent) {
      x = e.clientX
      if (Math.abs(x - startX) >= 4) moved = true
      updateTarget()
    }
    cancelDrag = bindColumnDrag(event, 'grabbing', {
      move: track,
      finish(e) {
        track(e)
        const target = dropTarget.value
        cleanup()
        if (target && storageKey.value === gestureKey && contextKey?.value === gestureContext) move(key, target.key, target.after)
      },
      cancel: cleanup
    })
    if (window.requestAnimationFrame) frame = window.requestAnimationFrame(scrollFrame)
  }
  watch(() => [storageKey.value, contextKey?.value], ([key]) => { cancelDrag?.(); remembered.value = readOrder(key) })
  watch(() => JSON.stringify([enabled.value, keys.value, [...locked.value]]), () => cancelDrag?.(), { flush: 'sync' })
  if (getCurrentScope()) onScopeDispose(() => cancelDrag?.())
  return { orderedKeys, isMovable, draggingKey, dropTarget, start, moveRelative, reset }
}

/** Find the table's existing horizontal scroller, not the page or a nested cell. */
export function findColumnScrollContainer(table: HTMLElement | null): HTMLElement | null {
  for (let parent = table?.parentElement; parent; parent = parent.parentElement) {
    if (/^(auto|scroll)$/.test(getComputedStyle(parent).overflowX)) return parent
  }
  return null
}
