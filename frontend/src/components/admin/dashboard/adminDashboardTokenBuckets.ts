import type { AdminTrendPoint } from '@/types'
import { formatDateLocalInput } from '@/utils/format'

export type AdminDashboardDateRange = { start_date: string; end_date: string }
export type AdminDashboardRecentRange = { start_time: string; end_time: string }
export type AdminDashboardTrendRange = AdminDashboardDateRange | AdminDashboardRecentRange
export type AdminDashboardGranularity = 'day' | 'hour' | 'minute'

export const dashboardMedia = ['other', 'image', 'video'] as const
export type DashboardMedia = typeof dashboardMedia[number]

export interface AdminDashboardTokenBucket {
  key: string
  start: Date
  end: Date
  total: number | null
  requests: number
  actualCost: number
  standardCost: number
  image: { tokens: number | null; requests: number | null }
  video: { tokens: number | null; requests: number | null }
  future: boolean
  incomplete: boolean
}

const minute = 60_000
const hour = 60 * minute

export function formatDashboardTokens(value: number, decimals = 2): string {
  if (value >= 1_000_000_000) return (value / 1_000_000_000).toFixed(decimals) + 'B'
  if (value >= 1_000_000) return (value / 1_000_000).toFixed(decimals) + 'M'
  if (value >= 1_000) return (value / 1_000).toFixed(decimals) + 'K'
  return value.toLocaleString()
}

function periodKey(value: string, granularity: AdminDashboardGranularity, step: number): string {
  if (granularity === 'day') return value.slice(0, 10)
  const timestamp = Date.parse(value.replace(' ', 'T'))
  // Only minute views are grouped; hour keys retain the actual offset of the bucket.
  return String(granularity === 'minute' ? Math.floor(timestamp / step) * step : timestamp)
}

function mediaField(points: AdminTrendPoint[], field: 'image_tokens' | 'video_tokens' | 'image_requests' | 'video_requests'): number | null {
  if (points.some(point => point[field] == null)) return null
  return points.reduce((sum, point) => sum + (point[field] ?? 0), 0)
}

export function buildAdminDashboardTokenBuckets(
  points: AdminTrendPoint[],
  range: AdminDashboardTrendRange,
  granularity: AdminDashboardGranularity,
  asOf: Date,
): AdminDashboardTokenBucket[] {
  const recent = 'start_time' in range
  const windowStart = recent ? new Date(range.start_time) : new Date(range.start_date + 'T00:00:00')
  const windowEnd = recent ? new Date(range.end_time) : new Date(range.end_date + 'T00:00:00')
  if (!recent) windowEnd.setDate(windowEnd.getDate() + 1)
  const step = granularity === 'hour' ? hour : recent && +windowEnd - +windowStart > hour ? 5 * minute : minute
  const byPeriod = new Map<string, AdminTrendPoint[]>()
  for (const point of points) {
    const key = periodKey(point.date, granularity, step)
    const group = byPeriod.get(key)
    if (group) group.push(point)
    else byPeriod.set(key, [point])
  }
  const buckets: AdminDashboardTokenBucket[] = []
  const first = granularity === 'minute' ? new Date(Math.floor(+windowStart / step) * step) : windowStart

  for (let cursor = first; cursor < windowEnd;) {
    const next = new Date(+cursor + step)
    if (granularity === 'day') {
      next.setTime(+cursor)
      next.setDate(next.getDate() + 1)
    }
    const key = granularity === 'day' ? formatDateLocalInput(cursor) : String(+cursor)
    const rows = byPeriod.get(key) ?? []
    const start = new Date(Math.max(+cursor, +windowStart))
    const end = new Date(Math.min(+next, +windowEnd))
    const future = rows.length === 0 && start >= asOf
    buckets.push({
      key,
      start,
      end,
      total: future ? null : rows.reduce((sum, row) => sum + row.total_tokens, 0),
      requests: rows.reduce((sum, row) => sum + row.requests, 0),
      actualCost: rows.reduce((sum, row) => sum + row.actual_cost, 0),
      standardCost: rows.reduce((sum, row) => sum + row.cost, 0),
      image: {
        tokens: future ? null : mediaField(rows, 'image_tokens'),
        requests: future ? null : mediaField(rows, 'image_requests'),
      },
      video: {
        tokens: future ? null : mediaField(rows, 'video_tokens'),
        requests: future ? null : mediaField(rows, 'video_requests'),
      },
      future,
      incomplete: !future && next > asOf,
    })
    cursor = next
  }
  return buckets
}

export function dashboardMediaTokens(bucket: AdminDashboardTokenBucket, media: DashboardMedia): number | null {
  if (bucket.total == null) return null
  if (media === 'other') return Math.max(0, bucket.total - (bucket.image.tokens ?? 0) - (bucket.video.tokens ?? 0))
  return bucket[media].tokens
}
