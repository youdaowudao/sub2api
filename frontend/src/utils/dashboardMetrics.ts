import type { TrendDataPoint } from '@/types'

export type Granularity = 'hour' | 'day'
export interface TrendSlot extends TrendDataPoint { visible: boolean }

export function avgPerRequest(tokens: number, requests: number): number | null {
  return requests > 0 ? tokens / requests : null
}

export function findPeak(data: TrendDataPoint[]) {
  const total = data.reduce((sum, point) => sum + point.requests, 0)
  if (total <= 0) return null
  const point = data.reduce((best, next) => next.requests > best.requests ||
    (next.requests === best.requests && next.date < best.date) ? next : best)
  return { point, percentage: Math.round(point.requests / total * 100) }
}

export function localDay(date = new Date()): string {
  return [date.getFullYear(), String(date.getMonth() + 1).padStart(2, '0'), String(date.getDate()).padStart(2, '0')].join('-')
}

export function axisLabel(date: string, grain: Granularity, crossDay: boolean): string {
  return grain === 'day' ? date.slice(5, 10) : crossDay ? date.slice(5, 16) : date.slice(11, 16)
}

export function insightMessage(data: TrendDataPoint[], grain: Granularity, start: string, end: string, now = new Date()) {
  const peak = findPeak(data)
  if (!peak) return null
  const time = axisLabel(peak.point.date, grain, start !== end)
  const key = grain === 'day' ? 'day' : start === end && start === localDay(now) ? 'today' : 'hour'
  return { key, time, requests: peak.point.requests, percent: peak.percentage, date: peak.point.date }
}

/** Treat backend bucket labels as civil-time labels, not instants in the browser's timezone. */
export function completeTrend(data: TrendDataPoint[], start: string, end: string, grain: Granularity, now = new Date()): TrendSlot[] {
  const hour = grain === 'hour'
  const begin = hour ? start + ' 00:00' : start
  const finish = hour ? end + ' 23:00' : end
  const source = new Map(data.map(p => [p.date, p]))
  const labels = [begin, finish, ...source.keys()].sort()
  const first = labels[0], last = labels[labels.length - 1]
  const parse = (label: string) => Date.parse((hour ? label.replace(' ', 'T') : label + 'T00:00') + ':00Z')
  const step = hour ? 3600000 : 86400000
  const currentLabel = localDay(now) + (hour ? ' ' + String(now.getHours()).padStart(2, '0') + ':00' : '')
  const result: TrendSlot[] = []
  for (let time = parse(first); time <= parse(last); time += step) {
    const date = new Date(time).toISOString().slice(0, hour ? 16 : 10).replace('T', ' ')
    const point = source.get(date)
    result.push(point ? { ...point, visible: true } : {
      date, requests: 0, input_tokens: 0, output_tokens: 0, cache_creation_tokens: 0, cache_read_tokens: 0,
      total_tokens: 0, cost: 0, actual_cost: 0, visible: date <= currentLabel
    })
    source.delete(date)
  }
  // Preserve returned buckets even if a server returns a nonstandard label.
  return result.concat([...source.values()].map(point => ({ ...point, visible: true }))).sort((a, b) => a.date.localeCompare(b.date))
}

export function axisMaximum(values: number[]): number {
  return values.reduce((maximum, value) => Math.max(maximum, value), 0)
}
export function axisRatio(value: number, maximum: number): number {
  return maximum > 0 ? value / maximum : 0
}

export const formatBalance = (b: number) =>
  new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(b)
export const formatNumber = (n: number) => n.toLocaleString()
export const formatCost = (c: number) => c.toFixed(4)
export const formatTokens = (n: number) => n >= 1e6 ? `${(n / 1e6).toFixed(2)}M` : n >= 1000 ? `${(n / 1000).toFixed(1)}K` : Math.round(n).toString()
export const formatDuration = (ms: number) => ms >= 1000 ? `${(ms / 1000).toFixed(2)}s` : `${ms.toFixed(0)}ms`
