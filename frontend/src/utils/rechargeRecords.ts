import type { RedeemHistoryItem } from '@/api/redeem'
import { localDay } from './dashboardMetrics'
export function filterRechargeRecords(items: RedeemHistoryItem[]): RedeemHistoryItem[] {
  return items.filter(item => item.type === 'balance' || item.type === 'admin_balance')
    .sort((a, b) => Date.parse(b.used_at) - Date.parse(a.used_at) || b.id - a.id)
}
export function groupRechargeRecords(items: RedeemHistoryItem[], page: number, pageSize = 10) {
  const groups = new Map<string, RedeemHistoryItem[]>()
  for (const item of items.slice((page - 1) * pageSize, page * pageSize)) {
    const date = new Date(item.used_at)
    const month = Number.isFinite(date.getTime()) ? localDay(date).slice(0, 7) : '—'
    const group = groups.get(month) || []
    group.push(item)
    groups.set(month, group)
  }
  return [...groups.entries()].map(([month, records]) => ({ month, records }))
}
export function rechargeAmount(value: number): string {
  return (value < 0 ? '−' : '+') + '¥' + Math.abs(value).toFixed(2)
}
