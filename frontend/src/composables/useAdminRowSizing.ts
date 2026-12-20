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
  virtualized?: Ref<boolean>
) {
  let bodyObserver: MutationObserver | undefined
  let containerObserver: ResizeObserver | undefined
  let scheduled = false
  let disposed = false
  let measureAll = false
  const changedRows = new Set<HTMLTableRowElement>()
  type CellPadding = { left: string; right: string; horizontal: number }
  const columnPadding = new Map<string, CellPadding>()
  let paddingTable: HTMLTableElement | null = null

  function cellPadding(cell: HTMLTableCellElement): CellPadding {
    const key = cell.dataset.colKey || ''
    const cached = independentRows && key ? columnPadding.get(key) : undefined
    if (cached) return cached
    const style = getComputedStyle(cell)
    const pixels = (value: string) => parseFloat(value) || 0
    const padding = {
      left: style.paddingLeft || '0px',
      right: style.paddingRight || '0px',
      horizontal: pixels(style.paddingLeft) + pixels(style.paddingRight) + pixels(style.borderLeftWidth) + pixels(style.borderRightWidth)
    }
    if (independentRows && key) columnPadding.set(key, padding)
    return padding
  }

  function lockRow(row: HTMLTableRowElement, height: number, cells: { cell: HTMLTableCellElement; padding: CellPadding }[]) {
    row.style.setProperty('--admin-row-height', `${height}px`)
    for (const { cell, padding } of cells) {
      cell.style.setProperty('--admin-cell-padding-left', padding.left)
      cell.style.setProperty('--admin-cell-padding-right', padding.right)
    }
    row.setAttribute('data-admin-row-size', '')
  }

  // During scrolling TanStack deliberately reads row size in its existing
  // ResizeObserver/rAF callback. Use that same natural size for new rows
  // instead of forcing an extra layout in a MutationObserver microtask.
  function captureVirtualRow(row: HTMLTableRowElement, entry?: ResizeObserverEntry): number | undefined {
    if (disposed || !enabled.value || !fixed.value || !virtualized?.value ||
      row.closest('table') !== table.value || table.value?.hasAttribute('data-admin-measuring') ||
      row.hasAttribute('data-admin-measuring-row')) return
    if (row.hasAttribute('data-admin-row-size')) {
      // An entry sampled before a real content update may arrive after the
      // natural-height batch has locked the newer size.
      const height = parseFloat(row.style.getPropertyValue('--admin-row-height'))
      return height > 0 ? Math.round(height) : undefined
    }
    if (!columnPadding.size || paddingTable !== table.value) return
    const height = entry?.borderBoxSize?.[0]?.blockSize ?? row.getBoundingClientRect().height
    if (height <= 0) return
    const cells = Array.from(row.cells).map(cell => ({ cell, padding: cellPadding(cell) }))
    const actions = cells.find(({ cell }) => cell.dataset.colKey === 'actions')
    const actionWidth = actions?.cell.querySelector('.admin-cell-frame')?.getBoundingClientRect().width
    if (actions && actionWidth) {
      actionMinimum.value = Math.min(2000, Math.max(actionMinimum.value, Math.ceil(actionWidth + actions.padding.horizontal)))
    }
    lockRow(row, height, cells)
    return Math.round(height)
  }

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
      ? selected.filter(row => row.isConnected && row.closest('table') === element)
      : rowsOf(element)
    if (!rows.length) return
    const scroller = findColumnScrollContainer(element)
    const left = scroller?.scrollLeft ?? 0
    const top = scroller?.scrollTop ?? 0
    bodyObserver?.disconnect()
    // New DataTable rows already render with their intrinsic content width.
    // Only an existing locked row has to temporarily release its frame.
    const lockedRows = individual ? rows.filter(row => row.hasAttribute('data-admin-row-size')) : []
    if (individual) lockedRows.forEach(row => row.setAttribute('data-admin-measuring-row', ''))
    else element.setAttribute('data-admin-measuring', '')
    let minimum = 0
    const measured: HTMLTableRowElement[] = []
    columnPadding.clear()
    paddingTable = element
    try {
      // Read all geometry before writing it; the temporary natural-layout
      // attribute also disables our clipping/height styles.
      const sizes = rows.map(row => {
        if (getComputedStyle(row).display !== 'table-row') {
          return { row, height: 0, cells: [] }
        }
        const height = row.getBoundingClientRect().height
        const cells = Array.from(row.cells).map(cell => {
          const padding = cellPadding(cell)
          if (cell.dataset.colKey === 'actions') {
            const buttons = Array.from(cell.querySelectorAll('button, a, [role="button"]'))
              .map(button => button.getBoundingClientRect()).filter(r => r.width > 0 && r.height > 0)
            if (buttons.length) {
              const width = Math.max(...buttons.map(r => r.right)) - Math.min(...buttons.map(r => r.left))
              minimum = Math.max(minimum, Math.ceil(width + padding.horizontal))
            }
          }
          return { cell, padding }
        })
        return { row, height, cells }
      })
      for (const { row, height, cells } of sizes) {
        if (height <= 0) {
          row.removeAttribute('data-admin-row-size')
          continue
        }
        lockRow(row, height, cells)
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
        const refreshAddedRow = (row: HTMLTableRowElement) => {
          // A virtual row can already have been captured by the ref callback
          // before its insertion record is delivered. Otherwise the existing
          // observer will supply its first size; real row-content mutations
          // below still require a fresh natural-height measurement.
          if (virtualized?.value &&
            (row.hasAttribute('data-admin-row-size') || (columnPadding.size && paddingTable === table.value && typeof ResizeObserver !== 'undefined'))) return
          refresh(row)
        }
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
            if (node instanceof HTMLTableRowElement && node.hasAttribute('data-admin-data-row')) refreshAddedRow(node)
            else node.querySelectorAll<HTMLTableRowElement>('tr[data-admin-data-row]').forEach(refreshAddedRow)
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

  onScopeDispose(() => {
    disposed = true
    disconnect()
  })

  return { prepare: measure, refresh, captureVirtualRow }
}
