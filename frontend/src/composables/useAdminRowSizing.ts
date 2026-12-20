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
  onSized?: (rows: HTMLTableRowElement[]) => void
) {
  let bodyObserver: MutationObserver | undefined
  let containerObserver: ResizeObserver | undefined
  let scheduled = false
  let disposed = false

  const rowsOf = (element: HTMLTableElement) =>
    Array.from(element.tBodies).flatMap(body => Array.from(body.rows))
      .filter(row => row.hasAttribute('data-admin-data-row'))

  const observeBody = (element: HTMLTableElement) => {
    if (!bodyObserver || !fixed.value || !enabled.value) return
    bodyObserver.observe(element, { childList: true })
    for (const body of element.tBodies) {
      bodyObserver.observe(body, {
        subtree: true, childList: true, characterData: true,
        attributes: true, attributeFilter: ['class', 'open', 'hidden']
      })
    }
  }

  function measure() {
    const element = table.value
    if (disposed || !element || !enabled.value) return
    const rows = rowsOf(element)
    const scroller = findColumnScrollContainer(element)
    const left = scroller?.scrollLeft ?? 0
    const top = scroller?.scrollTop ?? 0
    bodyObserver?.disconnect()
    element.setAttribute('data-admin-measuring', '')
    let minimum = 0
    const measured: HTMLTableRowElement[] = []
    try {
      // Read all geometry before writing it; the temporary natural-layout
      // attribute also disables our clipping/height styles.
      const sizes = rows.map(row => {
        if (getComputedStyle(row).display !== 'table-row') {
          return { row, height: 0, cells: [] }
        }
        const height = row.getBoundingClientRect().height
        const cells = Array.from(row.cells).map(cell => {
          const style = getComputedStyle(cell)
          if (cell.dataset.colKey === 'actions') {
            const buttons = Array.from(cell.querySelectorAll('button, a, [role="button"]'))
              .map(button => button.getBoundingClientRect()).filter(r => r.width > 0 && r.height > 0)
            if (buttons.length) {
              const width = Math.max(...buttons.map(r => r.right)) - Math.min(...buttons.map(r => r.left))
              const horizontalSpace = ['paddingLeft', 'paddingRight', 'borderLeftWidth', 'borderRightWidth'] as const
              minimum = Math.max(minimum, Math.ceil(width + horizontalSpace.reduce((sum, key) => sum + (parseFloat(style[key]) || 0), 0)))
            }
          }
          return { cell, left: style.paddingLeft || '0px', right: style.paddingRight || '0px' }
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
      element.removeAttribute('data-admin-measuring')
      if (scroller) {
        scroller.scrollLeft = left
        scroller.scrollTop = top
      }
      observeBody(element)
    }
    if (fixed.value) onSized?.(measured)
  }

  function refresh() {
    if (scheduled || disposed || !fixed.value || !enabled.value) return
    scheduled = true
    queueMicrotask(() => {
      scheduled = false
      if (fixed.value && enabled.value) measure()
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
      // A width drag updates table/header styles, outside the observed body.
      // Body class changes can change the natural height too.
      bodyObserver = new MutationObserver(refresh)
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

  return { prepare: measure, refresh }
}
