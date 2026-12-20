<script lang="ts">
import { Comment, Fragment, Text, computed, createVNode, defineComponent, h, isVNode, ref, shallowRef, toRef, type VNode } from 'vue'
import { findColumnScrollContainer, useAdminColumnStorageKey, useColumnOrder } from '@/composables/useColumnLayout'
import { useResizableColumns } from '@/composables/useResizableColumns'
import { useAdminRowSizing } from '@/composables/useAdminRowSizing'
import { isAdminTextColumn } from '@/utils/adminTableCells'
import ColumnLayoutHandles from './ColumnLayoutHandles.vue'
import './adminTableLayout.css'

function childNodes(node: VNode): VNode[] {
  return Array.isArray(node.children) ? node.children.filter(isVNode) : []
}
function structureRows(nodes: VNode[], section?: 'thead' | 'tbody' | 'tfoot'): { row: VNode; head: boolean }[] {
  return nodes.flatMap(node => {
    if (node.type === 'tr') return [{ row: node, head: section === 'thead' }]
    if (node.type === Fragment) return structureRows(childNodes(node), section)
    if (node.type === 'thead' || node.type === 'tbody' || node.type === 'tfoot') return structureRows(childNodes(node), node.type)
    return []
  })
}
function rowCells(node: VNode): VNode[] | null {
  const all: VNode[] = []
  function visit(nodes: VNode[]): boolean {
    for (const n of nodes) {
      if (n.type === Fragment) { if (!visit(childNodes(n))) return false }
      else if (n.type === 'th' || n.type === 'td') all.push(n)
      else if (n.type !== Comment && !(n.type === Text && !String(n.children ?? '').trim())) return false
    }
    return true
  }
  return visit(childNodes(node)) ? all : null
}
function keyOf(node: VNode): string | undefined {
  const key = node.props?.['data-column-key']
  return typeof key === 'string' && key ? key : undefined
}
function span(node: VNode) { return Number(node.props?.colspan ?? node.props?.colSpan ?? 1) }
function rowSpan(node: VNode) { return Number(node.props?.rowspan ?? node.props?.rowSpan ?? 1) }
function fullRow(cells: VNode[], count: number) { return cells.length === 1 && span(cells[0]) === count && rowSpan(cells[0]) === 1 }

/** Re-render transformed slots through Vue, rather than relocating DOM nodes behind its back. */
function replaceChildren(node: VNode, children: VNode[], extraProps: Record<string, unknown> | null = null): VNode {
  const result = createVNode(node, extraProps, children)
  // createVNode(VNode,...) sets the BAIL patch flag so Vue discards the old optimized block list.
  // Vue normalizes the new array by OR-ing its child flag; clear the old text/slots flags.
  result.shapeFlag = (result.shapeFlag & ~(8 | 32)) | 16
  return result
}

export default defineComponent({
  name: 'AdminColumnTable',
  inheritAttrs: false,
  props: { layoutKey: { type: String, default: undefined } },
  setup(props, { attrs, slots }) {
    const table = ref<HTMLTableElement | null>(null)
    const keys = shallowRef<string[]>([])
    const locked = shallowRef<ReadonlySet<string>>(new Set())
    const actionMinimum = ref(0)
    const headers: Record<string, HTMLElement | undefined> = {}
    const enabled = computed(() => !!props.layoutKey)
    const prefix = useAdminColumnStorageKey(toRef(props, 'layoutKey'))
    const order = useColumnOrder(computed(() => prefix.value && prefix.value + ':order'), enabled, keys, locked, () => headers, () => findColumnScrollContainer(table.value), toRef(props, 'layoutKey'))
    const width = useResizableColumns(computed(() => prefix.value && prefix.value + ':widths'), keys, {
      enabled, adminMode: enabled, contextKey: toRef(props, 'layoutKey'),
      minimumWidth: key => key === 'actions' ? actionMinimum.value : 0
    })
    const sizing = useAdminRowSizing(table, enabled, width.isFixed, actionMinimum)

    function renderTable(nodes: VNode[]) {
      const rootProps = { ...attrs, ref: table }
      if (!enabled.value) return h('table', rootProps, nodes)
      const rows = structureRows(nodes)
      const headRows = rows.filter(item => item.head)
      const headCells = headRows.length === 1 ? rowCells(headRows[0].row) : null
      const sourceKeys = headCells?.map(keyOf)
      const sourceValid = sourceKeys && sourceKeys.length && sourceKeys.every((key): key is string => !!key) && new Set(sourceKeys).size === sourceKeys.length
      // All audited tables have a single row of semantic headers and rectangular/full-span rows.
      // An unsupported shape must retain its original layout instead of mismatching records.
      if (!sourceValid || !headCells || !sourceKeys || headCells.some(cell => span(cell) !== 1 || rowSpan(cell) !== 1)
          || rows.some(item => {
            const cells = rowCells(item.row)
            return !cells || (!item.head && !fullRow(cells, sourceKeys.length)
              && (cells.length !== sourceKeys.length || cells.some(cell => span(cell) !== 1 || rowSpan(cell) !== 1)))
          })) return h('table', rootProps, nodes)
      const validKeys = sourceKeys.filter((key): key is string => !!key)
      const lockedKeys = new Set(validKeys.filter((_, index) => headCells[index].props?.['data-column-locked'] != null))
      // Only update when the schema changes (render writes of new equivalent arrays would cause a render loop).
      if (validKeys.join('\0') !== keys.value.join('\0')) keys.value = validKeys
      if ([...lockedKeys].join('\0') !== [...locked.value].join('\0')) locked.value = lockedKeys
      const arranged = order.orderedKeys.value
      const fixed = width.isFixed.value
      function header(cell: VNode, key: string): VNode {
        const target = order.dropTarget.value
        const children = Array.isArray(cell.children) ? cell.children as VNode[] : (typeof cell.children === 'string' ? [h(Text, cell.children)] : [])
        const handle = h(ColumnLayoutHandles, {
          movable: order.isMovable(key), resizable: true, resizing: width.resizingKey.value === key, adminMode: true,
          onResize: (event: PointerEvent) => {
            if (!fixed) sizing.prepare()
            width.startResize(event, key, () => headers)
          },
          onReset: (event: MouseEvent) => width.resetColumn(key, () => headers, event.shiftKey),
          onReorder: (event: PointerEvent) => order.start(event, key),
          onMove: (delta: -1 | 1) => order.moveRelative(key, delta),
        })
        return replaceChildren(cell, [...children, handle], {
          key,
          'data-col-key': key,
          ref: (value: unknown) => { headers[key] = value instanceof HTMLElement ? value : undefined },
          class: {
            'admin-native-column-header': true,
            'col-layout-movable': order.isMovable(key),
            'col-layout-dragging': order.draggingKey.value === key,
            'col-layout-before': target?.key === key && !target.after,
            'col-layout-after': target?.key === key && target.after,
          },
          style: fixed ? { '--admin-column-width': width.widthOf(key) + 'px' } : undefined,
        })
      }
      const head = headRows[0].row
      function transform(node: VNode): VNode {
        if (node.type === 'tr') {
          const cells = rowCells(node)!
          if (node !== head && fullRow(cells, validKeys.length)) return node
          const byKey = new Map(validKeys.map((key, index) => [key, cells[index]]))
          const children = arranged.map(key => {
            const cell = byKey.get(key)!
            if (node === head) return header(cell, key)
            const content = typeof cell.children === 'string' ? cell.children : childNodes(cell)
            const frame = h('div', { class: 'admin-cell-frame' }, [
              h('div', { class: 'admin-cell-inner' }, content)
            ])
            return replaceChildren(cell, [frame], {
              key, 'data-col-key': key,
              ...(typeof content === 'string' && cell.props?.title == null ? { title: content } : {}),
              class: { 'admin-sized-cell': true, 'admin-text-cell': isAdminTextColumn(key) }
            })
          })
          return replaceChildren(node, children, node === head ? null : { 'data-admin-data-row': '' })
        }
        if (node.type === Fragment || node.type === 'thead' || node.type === 'tbody' || node.type === 'tfoot') {
          return replaceChildren(node, childNodes(node).map(transform))
        }
        return node
      }
      return h('table', {
        ...rootProps,
        class: [attrs.class, 'admin-table-layout'],
        'data-admin-fixed': fixed ? '' : undefined,
        style: [attrs.style, fixed ? { '--admin-table-width': width.tableWidth() + 'px' } : undefined],
      }, nodes.map(transform))
    }
    return () => renderTable(slots.default?.() ?? [])
  },
})
</script>

<style>
.admin-native-column-header:not(.sticky) { position: relative; }
</style>
