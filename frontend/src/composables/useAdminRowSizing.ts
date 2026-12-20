import { onScopeDispose, watch, type Ref } from 'vue'
import { findColumnScrollContainer } from './useColumnLayout'

/**
 * Read the old natural layout of the mounted rows in one synchronous batch.
 * The same nodes are then constrained inside fixed-height cells. No extra
 * component instances, off-screen rows, or per-pointer measurements.
 */
export function useAdminRowSizing(
  table: Ref<HTMLTableElement | null>,
  enabled: Ref<boolean>,
  fixed: Ref<boolean>,
  actionMinimum: Ref<number>,
  onSized?: (rows: HTMLTableRowElement[]) => void,
  independentRows = false,
  scrolling?: Ref<boolean>
) {
  let bodyObserver: MutationObserver | undefined
  let containerObserver: ResizeObserver | undefined
  let scheduled = false
  let disposed = false
  let measureAll = false
  const changedRows = new Set<HTMLTableRowElement>()

  const rowsOf = (element: HTMLTableElement) =>
    Array.from(element.tBodies).flatMap(body => Array.from(body.rows))
      .filter(row => row.hasAttribute('data-admin-data-row'))

  const observeBody = (element: HTMLTableElement) => {
    if (!bodyObserver || !fixed.value || !enabled.value) return
    bodyObserver.observe(element, { childList: true })
    for (const body of element.tBodies) {
      bodyObserver.observe(body, {
        subtree: true, childList: true, characterData: true,
        characterDataOldValue: true,
        attributes: true, attributeOldValue: true, attributeFilter: ['class', 'open', 'hidden']
      })
    }
  }

  function measure(selected?: readonly HTMLTableRowElement[]) {
    const element = table.value
    if (disposed || !element || !enabled.value) return
    const individual = independentRows && !!selected
    const rows = individual
      ? selected.filter(row => row.isConnected && row.closest('table') === element &&
        (!scrolling?.value || row.hasAttribute('data-admin-row-size')))
      : rowsOf(element)
    if (!rows.length) return
    const scroller = findColumnScrollContainer(element)
    const left = scroller?.scrollLeft ?? 0
    const top = scroller?.scrollTop ?? 0
    bodyObserver?.disconnect()
    const lockedRows = individual ? rows.filter(row => row.hasAttribute('data-admin-row-size')) : []
    if (individual) lockedRows.forEach(row => row.setAttribute('data-admin-measuring-row', ''))
    else element.setAttribute('data-admin-measuring', '')
    let minimum = 0
    const measured: HTMLTableRowElement[] = []
    const columnPadding = new Map<string, { left: string; right: string }>()
    try {
      // Read all geometry before writing it; the temporary natural-layout
      // attribute also disables our clipping/height styles.
      const sizes = rows.map(row => {
        if (getComputedStyle(row).display !== 'table-row') {
          return { row, height: 0, cells: [] }
        }
        const height = row.getBoundingClientRect().height
        const cells = Array.from(row.cells).map(cell => {
          const key = cell.dataset.colKey || ''
          const cached = independentRows && key ? columnPadding.get(key) : undefined
          const style = !cached || key === 'actions' ? getComputedStyle(cell) : undefined
          const padding = cached ?? { left: style?.paddingLeft || '0px', right: style?.paddingRight || '0px' }
          if (independentRows && key && !cached) columnPadding.set(key, padding)
          if (cell.dataset.colKey === 'actions') {
            const buttons = Array.from(cell.querySelectorAll('button, a, [role="button"]'))
              .map(button => button.getBoundingClientRect()).filter(r => r.width > 0 && r.height > 0)
            if (buttons.length) {
              const width = Math.max(...buttons.map(r => r.right)) - Math.min(...buttons.map(r => r.left))
              const horizontalSpace = ['paddingLeft', 'paddingRight', 'borderLeftWidth', 'borderRightWidth'] as const
              minimum = Math.max(minimum, Math.ceil(width + horizontalSpace.reduce((sum, key) => sum + (parseFloat(style?.[key] || '0') || 0), 0)))
            }
          }
          return { cell, ...padding }
        })
        return { row, height, cells }
      })
      for (const { row, height, cells } of sizes) {
        if (height <= 0) {
          row.removeAttribute('data-admin-row-size')
          continue
        }
        row.style.setProperty('--admin-row-height', `${height}px`)
        row.setAttribute('data-admin-row-size', '')
        for (const { cell, left, right } of cells) {
          cell.style.setProperty('--admin-cell-padding-left', left)
          cell.style.setProperty('--admin-cell-padding-right', right)
        }
        measured.push(row)
      }
      // Virtual rows may contain different action sets. Keep the largest
      // discovered minimum while a fixed layout is in use.
      actionMinimum.value = Math.min(2000, fixed.value ? Math.max(actionMinimum.value, minimum) : minimum)
    } finally {
      if (individual) lockedRows.forEach(row => row.removeAttribute('data-admin-measuring-row'))
      else element.removeAttribute('data-admin-measuring')
      if (scroller) {
        if (scroller.scrollLeft !== left) scroller.scrollLeft = left
        if (scroller.scrollTop !== top) scroller.scrollTop = top
      }
      observeBody(element)
    }
    if (fixed.value) onSized?.(measured)
  }

  function refresh(row?: HTMLTableRowElement) {
    if (disposed || !fixed.value || !enabled.value) return
    // Newly mounted virtual rows already have their natural height and a
    // clipped intrinsic-width frame. Lock them together when scrolling stops.
    if (row && scrolling?.value && !row.hasAttribute('data-admin-row-size')) return
    if (independentRows && row) changedRows.add(row)
    else measureAll = true
    if (scheduled) return
    scheduled = true
    queueMicrotask(() => {
      scheduled = false
      const selected = measureAll ? undefined : [...changedRows]
      measureAll = false
      changedRows.clear()
      if (fixed.value && enabled.value) measure(selected)
    })
  }

  function disconnect() {
    bodyObserver?.disconnect()
    containerObserver?.disconnect()
    bodyObserver = undefined
    containerObserver = undefined
  }

  watch([table, enabled, fixed], ([element, active, sized]) => {
    disconnect()
    if (!element || !active || !sized) return
    if (typeof MutationObserver !== 'undefined') {
      bodyObserver = new MutationObserver(records => {
        if (!independentRows) {
          refresh()
          return
        }
        // DataTable's natural layout uses min-w-max and nowrap. A new virtual
        // row must be measured, but it cannot change the height of other rows.
        // Keep their fixed geometry and only read the rows whose DOM changed.
        for (const record of records) {
          if (record.type === 'attributes' && record.target instanceof Element &&
            record.oldValue === record.target.getAttribute(record.attributeName!)) continue
          if (record.type === 'characterData' && record.oldValue === record.target.nodeValue) continue
          const target = record.target instanceof Element ? record.target : record.target.parentElement
          const row = target?.closest<HTMLTableRowElement>('tr[data-admin-data-row]')
          if (row) {
            refresh(row)
            continue
          }
          for (const node of record.addedNodes) {
            if (!(node instanceof Element)) continue
            if (node instanceof HTMLTableRowElement && node.hasAttribute('data-admin-data-row')) refresh(node)
            else node.querySelectorAll<HTMLTableRowElement>('tr[data-admin-data-row]').forEach(refresh)
          }
        }
      })
      observeBody(element)
    }
    const container = findColumnScrollContainer(element) ?? element.parentElement
    if (container && typeof ResizeObserver !== 'undefined') {
      let width = container.clientWidth
      containerObserver = new ResizeObserver(() => {
        if (container.clientWidth === width) return
        width = container.clientWidth
        refresh()
      })
      containerObserver.observe(container)
    }
    if (rowsOf(element).some(row => !row.hasAttribute('data-admin-row-size'))) refresh()
    else if (onSized) onSized(rowsOf(element).filter(row => row.hasAttribute('data-admin-row-size')))
  }, { immediate: true, flush: 'post' })

  if (scrolling) {
    watch(scrolling, (active, wasActive) => {
      if (!wasActive || active || !table.value || !enabled.value || !fixed.value) return
      // Vue has rendered the final virtual window at post-flush. Rows that
      // have already scrolled out need no measurement or cached height.
      for (const row of rowsOf(table.value)) {
        if (!row.hasAttribute('data-admin-row-size')) refresh(row)
      }
    }, { flush: 'post' })
  }

  onScopeDispose(() => {
    disposed = true
    disconnect()
  })

  return { prepare: measure, refresh }
}
