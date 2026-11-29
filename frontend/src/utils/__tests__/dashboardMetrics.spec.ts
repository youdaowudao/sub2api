import { describe, expect, it } from 'vitest'
import { avgPerRequest, axisMaximum, axisRatio, completeTrend, findPeak, insightMessage, axisLabel } from '../dashboardMetrics'
import type { TrendDataPoint } from '@/types'
const point = (date: string, requests = 1, total_tokens = 2): TrendDataPoint => ({ date, requests, total_tokens, input_tokens: 0, output_tokens: 0, cache_creation_tokens: 0, cache_read_tokens: 0, cost: 0, actual_cost: 0 })
describe('dashboard display metrics', () => {
  it('averages loaded totals and has no average for zero requests', () => {
    expect(avgPerRequest(260, 10)).toBe(26)
    expect(avgPerRequest(260, 0)).toBeNull()
  })
  it('chooses the earliest equal peak and reports the selected range', () => {
    const data = [point('2026-11-28 18:00', 5), point('2026-11-28 08:00', 5), point('2026-11-28 09:00', 2)]
    expect(findPeak(data)).toMatchObject({ point: data[1], percentage: 42 })
    expect(insightMessage(data, 'hour', '2026-11-28','2026-11-28', new Date(2026,10,28))).toMatchObject({ key: 'today', time:'08:00' })
    expect(insightMessage(data, 'hour', '2026-11-27','2026-11-28')).toMatchObject({ key: 'hour', time:'11-28 08:00' })
    expect(insightMessage([point('2026-11-28', 3)], 'day','2026-11-27','2026-11-28')).toMatchObject({ key:'day', time:'11-28' })
    expect(findPeak([point('2026-11-28',0)])).toBeNull()
  })
  it('preserves complete and out-of-range civil buckets including returned future buckets', () => {
    const slots = completeTrend([point('2026-11-27 23:00'),point('2026-11-28 08:00'),point('2026-11-28 18:00'),point('2026-11-29 00:00')], '2026-11-28','2026-11-28','hour',new Date(2026,10,28,16))
    expect(slots.length).toBe(26)
    expect(slots[19]).toMatchObject({ date:'2026-11-28 18:00', visible:true, requests:1 })
    expect(slots[18]).toMatchObject({ date:'2026-11-28 17:00', visible:false, requests:0 })
    expect(slots.findIndex(p=>p.date.endsWith('18:00')) - slots.findIndex(p=>p.date.endsWith('08:00'))).toBe(10)
    expect(axisLabel(slots[0].date,'hour',true)).toBe('11-27 23:00')
  })
  it('completes days, including empty data, and treats zero axes independently', () => {
    const slots = completeTrend([], '2026-11-27','2026-11-29','day',new Date(2026,10,28))
    expect(slots.map(s=>s.date)).toEqual(['2026-11-27','2026-11-28','2026-11-29'])
    expect(slots.at(-1)?.visible).toBe(false)
    expect(axisMaximum([0,0])).toBe(0)
    expect(axisRatio(0,0)).toBe(0)
    expect(axisRatio(2,4)).toBe(.5)
  })
})
