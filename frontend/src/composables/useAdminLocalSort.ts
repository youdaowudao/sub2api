import { ref } from 'vue'
import { adminFirstSortOrder } from '@/utils/adminSort'

export type AdminSortOrder = 'asc' | 'desc'
export type AdminSortValue = string | number | boolean | null | undefined

// Only reorder the data that has already been loaded. Never fetch a wider range.
export function useAdminLocalSort(firstOrders: Record<string, AdminSortOrder> = {}) {
  const key = ref('')
  const order = ref<AdminSortOrder>('desc')
  function select(next: string, direction?: AdminSortOrder) {
    order.value = direction ?? (
      key.value === next
        ? (order.value === 'desc' ? 'asc' : 'desc')
        : firstOrders[next] ?? adminFirstSortOrder(next, 'desc')
    )
    key.value = next
  }
  function clear() { key.value = '' }
  function rows<T>(source: T[], value: (row: T, key: string) => AdminSortValue): T[] {
    if (!key.value) return source
    const activeKey = key.value
    const direction = order.value === 'asc' ? 1 : -1
    return source.map((row, index) => ({ row, index, value: value(row, activeKey) })).sort((a, b) => {
      const av = a.value, bv = b.value
      const missing = (v: AdminSortValue) => v == null || v === '' || typeof v === 'number' && !Number.isFinite(v)
      if (missing(av) || missing(bv)) return Number(missing(av)) - Number(missing(bv)) || a.index - b.index
      const cmp = typeof av === 'number' && typeof bv === 'number' ? av - bv : typeof av === 'boolean' && typeof bv === 'boolean' ? Number(av) - Number(bv) : String(av).localeCompare(String(bv))
      return cmp * direction || a.index - b.index
    }).map(item => item.row)
  }
  return { key, order, select, clear, rows }
}
