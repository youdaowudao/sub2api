import type { CheckinMonth, CheckinRecord } from '@/api/checkin'
import { shiftCheckinMonth } from './checkinCalendar'

export function previousDay(day: string): string {
  const date = new Date(day + 'T00:00:00Z')
  date.setUTCDate(date.getUTCDate() - 1)
  return date.toISOString().slice(0, 10)
}

export function withCheckinRuns(records: CheckinRecord[]) {
  const sorted = [...records].sort((a, b) => a.date.localeCompare(b.date))
  let count = 0, last = ''
  return sorted.map(record => {
    count = last === previousDay(record.date) ? count + 1 : 1
    last = record.date
    return { ...record, streak: count }
  }).reverse()
}

/** Use only contiguous months, not unrelated calendar navigation results. */
export function planCheckinPage(months: Readonly<Record<string, CheckinMonth>>, current: string, registered: string, total: number, page: number) {
  const records: CheckinRecord[] = []
  const need = Math.min(total, page * 8)
  if (need === 0) return { records: [], next: null }
  let month = current
  let earliest = current
  while (month >= registered && months[month]) {
    records.push(...months[month].records)
    earliest = month
    month = shiftCheckinMonth(month, -1)
  }
  const rows = withCheckinRuns(records)
  const oldest = rows[need - 1]
  let runStart = oldest?.date
  if (oldest) for (let i = 1; i < oldest.streak; i++) runStart = previousDay(runStart!)
  const complete = records.length >= total || month < registered ||
    (records.length >= need && !!runStart && runStart > earliest + '-01')
  return { records: rows.slice((page - 1) * 8, page * 8), next: complete ? null : month }
}
