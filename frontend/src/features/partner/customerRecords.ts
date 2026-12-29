import type { CustomerBook } from '@/api/partner'

export function customerPath(id: number, adminSiteId?: number) {
  return (adminSiteId === undefined ? '/partner' : '/admin/partners/' + adminSiteId) + '/customers/' + id
}

export const recordColumns = {
  usage: ['model', 'input', 'output', 'cache_write', 'cache_read', 'images', 'duration', 'originalCost', 'cost', 'key_id', 'request_id'],
  orders: ['status', 'pay', 'credit', 'refunded'],
  balance: ['kind', 'change', 'balance', 'order_id', 'code_id', 'source_id'],
  errors: ['model', 'category', 'http', 'key_id', 'request_id'],
  keys: ['mask', 'status']
} as const satisfies Record<CustomerBook, readonly string[]>

// Reuse the usage export's quoted fields, including protection against spreadsheet formulas.
export function csvForRecords(input: string[][]) {
  return '\ufeff' + input.map(row => row.map(value => {
    const safe = /^[=\t\r\n+\-＠@]/u.test(value.trimStart()) && !/^-?\d+(\.\d+)?$/.test(value) ? "'" + value : value
    return '"' + safe.replace(/"/g, '""') + '"'
  }).join(',')).join('\r\n')
}
