import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import MonitorTrendChart from '../MonitorTrendChart.vue'
import type { MonitorHealth, MonitorMetric } from '@/api/channelMonitorV2'

vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } })
}))
vi.mock('vue-chartjs', () => ({ Line: { name: 'Line', props: ['data', 'options'], template: '<div />' } }))
const metric = (rate: number, denom: number): MonitorMetric => ({
  success_requests: 1, error_requests: 0, request_count: 1, token_count: 100, rpm: 1, tpm: 100, error_rate: 0,
  cache_rate: rate, cache_rate_numerator: rate * denom, cache_rate_denominator: denom,
  ttft: { sample_count: 1, p50_ms: 10, p95_ms: 10, avg_ms: 10 }, duration: { sample_count: 1, p50_ms: 100, p95_ms: 100, avg_ms: 100 }
})
const health: MonitorHealth = { overall: 'healthy', error_rate: 'healthy', ttft: 'healthy', minimum_sample: 1 }
describe('MonitorTrendChart', () => {
  it('keeps real zero, does not invent admin no-sample zeros, and presents raw bucket values', async () => {
    const wrapper = mount(MonitorTrendChart, { props: { admin: true, coverage: null, trend: [
      { bucket_start: '2026-11-28T00:00:00Z', metrics: metric(0.8,100), health },
      { bucket_start: '2026-11-28T00:01:00Z', metrics: metric(0,100), health },
      { bucket_start: '2026-11-28T00:02:00Z', metrics: metric(0,0), health }
    ] } })
    const line = wrapper.findComponent({ name: 'Line' })
    const cache = line.props('data').datasets[1]
    expect(cache.data).toEqual([40,40,null])
    const label = line.props('options').plugins.tooltip.callbacks.label
    expect(label({ dataset: { label: cache.label }, parsed: { y: 40 }, dataIndex: 0 })).toContain('80.0%')
    expect(label({ dataset: { label: cache.label }, parsed: { y: 40 }, dataIndex: 1 })).toContain('0.00%')
    expect(label({ dataset: { label: cache.label }, parsed: { y: null }, dataIndex: 2 })).toContain('—')
    await wrapper.setProps({ admin: false })
    expect(line.props('data').datasets[1].data[2]).toBe(0)
    wrapper.unmount()
  })
})
