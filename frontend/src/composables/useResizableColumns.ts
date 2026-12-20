import { computed, getCurrentScope, nextTick, onScopeDispose, ref, watch, type Ref } from 'vue'
import { bindColumnDrag } from './useColumnLayout'

/** 拖动时列宽的下限，避免拖成看不见 */
export const MIN_COLUMN_WIDTH = 48
/** 从没拖过、也量不到宽度的列（比如后来才勾选显示的列）的默认宽度 */
export const DEFAULT_COLUMN_WIDTH = 140
const MAX_COLUMN_WIDTH = 2000

type Widths = Record<string, number>
type HeaderCells = Record<string, HTMLElement | undefined>
interface Options {
  enabled?: Ref<boolean>
  legacyKey?: Ref<string | undefined>
  adminMode?: Ref<boolean>
  contextKey?: Ref<string | undefined>
  minimumWidth?: (key: string) => number
}

function decodeWidths(raw: string | null): Widths {
  if (!raw) return {}
  const parsed: unknown = JSON.parse(raw)
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
  return Object.fromEntries(Object.entries(parsed).flatMap(([key, value]) =>
    typeof value === 'number' && Number.isFinite(value) && value >= MIN_COLUMN_WIDTH && value <= MAX_COLUMN_WIDTH
      ? [[key, Math.round(value)]] : []))
}
function readWidths(storageKey: string | undefined, legacyKey?: string): Widths {
  if (!storageKey) return {}
  try {
    const raw = localStorage.getItem(storageKey)
    if (raw !== null) return decodeWidths(raw)
    if (legacyKey && legacyKey !== storageKey) {
      const legacy = localStorage.getItem(legacyKey)
      if (legacy !== null) {
        const widths = decodeWidths(legacy)
        try { localStorage.setItem(storageKey, JSON.stringify(widths)) } catch { /* Page-level fallback. */ }
        return widths
      }
    }
  } catch { /* Invalid or unavailable preferences use the natural layout. */ }
  return {}
}

function clampWidth(width: number) {
  return Math.min(MAX_COLUMN_WIDTH, Math.max(MIN_COLUMN_WIDTH, Math.round(width)))
}

/** Shared width adjustment; legacy callers retain their original storage and reset contract. */
export function useResizableColumns(storageKey: Ref<string | undefined>, columnKeys: Ref<string[]>, options: Options = {}) {
  const widths = ref<Widths>(readWidths(storageKey.value, options.legacyKey?.value))
  const enabled = computed(() => options.enabled?.value ?? !!storageKey.value)
  const isFixed = computed(() => enabled.value && Object.keys(widths.value).length > 0)
  const resizingKey = ref<string | null>(null)
  const clampForColumn = (key: string, width: number) =>
    clampWidth(Math.max(width, options.minimumWidth?.(key) ?? MIN_COLUMN_WIDTH))
  const widthOf = (key: string) => clampForColumn(key, widths.value[key] ?? DEFAULT_COLUMN_WIDTH)
  const tableWidth = (extra = 0) => columnKeys.value.reduce((sum, key) => sum + widthOf(key), extra)
  let cancelDrag: (() => void) | undefined
  let pendingReset: Widths | null = null
  let revision = 0

  function save() {
    if (!storageKey.value) return
    try {
      if (options.adminMode?.value || Object.keys(widths.value).length) localStorage.setItem(storageKey.value, JSON.stringify(widths.value))
      else localStorage.removeItem(storageKey.value)
    } catch { /* Privacy mode: still editable during this page session. */ }
  }
  function cancelReset() {
    if (!pendingReset) return
    widths.value = pendingReset
    pendingReset = null
    revision++
  }
  function startResize(event: PointerEvent, key: string, headerCells: () => HeaderCells) {
    if (!enabled.value || event.button !== 0 || event.isPrimary === false) return
    cancelDrag?.()
    cancelReset()
    const before = widths.value
    const gestureKey = storageKey.value
    const gestureContext = options.contextKey?.value
    const cells = headerCells()
    if (!isFixed.value) {
      const snapshot: Widths = {}
      for (const k of columnKeys.value) {
        const w = cells[k]?.getBoundingClientRect().width
        if (w) snapshot[k] = clampForColumn(k, Math.ceil(w))
      }
      widths.value = snapshot
    }
    const startX = event.clientX
    const startWidth = clampForColumn(key, widths.value[key] ?? cells[key]?.getBoundingClientRect().width ?? DEFAULT_COLUMN_WIDTH)
    resizingKey.value = key
    function cleanup() { resizingKey.value = null; cancelDrag = undefined }
    cancelDrag = bindColumnDrag(event, 'col-resize', {
      move(e) { widths.value = { ...widths.value, [key]: clampForColumn(key, startWidth + e.clientX - startX) } },
      finish() {
        cleanup()
        if (storageKey.value === gestureKey && options.contextKey?.value === gestureContext) save()
      },
      cancel() { widths.value = before; cleanup() }
    })
  }
  function resetWidths() {
    cancelDrag?.()
    cancelReset()
    widths.value = {}
    save()
  }
  /** Re-measure only this column at its natural width; keep every other saved (even hidden) width. */
  async function resetColumn(key: string, headerCells: () => HeaderCells, all = false) {
    if (!options.adminMode?.value || all) { resetWidths(); return }
    cancelDrag?.()
    cancelReset()
    if (!isFixed.value) return
    const before = widths.value
    pendingReset = before
    const token = ++revision
    const resetKey = storageKey.value
    const resetContext = options.contextKey?.value
    widths.value = {}
    await nextTick()
    if (token !== revision || !pendingReset || storageKey.value !== resetKey || options.contextKey?.value !== resetContext) return
    const measured = headerCells()[key]?.getBoundingClientRect().width
    widths.value = { ...before, [key]: clampForColumn(key, measured || DEFAULT_COLUMN_WIDTH) }
    pendingReset = null
    save()
  }
  watch(() => [storageKey.value, options.legacyKey?.value, options.contextKey?.value], ([key, legacyKey]) => {
    cancelDrag?.(); cancelReset()
    widths.value = readWidths(key, legacyKey)
  })
  watch(() => JSON.stringify([enabled.value, columnKeys.value]), () => { cancelDrag?.(); cancelReset() }, { flush: 'sync' })
  if (getCurrentScope()) onScopeDispose(() => { cancelDrag?.(); cancelReset() })
  return { enabled, isFixed, widths, widthOf, tableWidth, resizingKey, startResize, resetWidths, resetColumn }
}
