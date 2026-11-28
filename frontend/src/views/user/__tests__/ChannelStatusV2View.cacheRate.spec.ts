import { flushPromises, shallowMount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ChannelStatusV2View from '../ChannelStatusV2View.vue'
import type { MonitorCoverage, MonitorHealth, MonitorMetric, MonitorModelRow } from '@/api/channelMonitorV2'

const api = vi.hoisted(() => ({ getDimensions: vi.fn(), getSnapshot: vi.fn(), getMatrix: vi.fn(), getModels: vi.fn(), getErrors: vi.fn(), getUsers: vi.fn() }))
vi.mock('@/api/channelMonitorV2', () => api)
vi.mock('vue-router', () => ({ useRoute: () => ({ query: {} }), useRouter: () => ({ replace: vi.fn().mockResolvedValue(undefined) }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAdmin: true }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
vi.mock('@/utils/featureFlags', () => ({ isChannelMonitorThroughputHidden: () => false, isChannelMonitorUserRankingHidden: () => false }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => key + (params ? JSON.stringify(params) : ''), te: () => true, locale: {value:'en'} })
}))
const coverage = (day: string): MonitorCoverage => ({
  requested_start: day+'T00:00:00Z', requested_end: day+'T01:00:00Z', coverage_start: day+'T00:00:00Z',
  data_through: day+'T01:00:00Z', computed_at: day+'T01:00:00Z',
  aggregation_lag_seconds: 0, coverage_complete: true, bucket_seconds: 60
})
const metric: MonitorMetric = {
  success_requests: 1,error_requests:0,request_count:1,token_count:100,rpm:1,tpm:100,error_rate:0,cache_rate:0.8,cache_rate_numerator:80,cache_rate_denominator:100,
  ttft:{sample_count:1,p50_ms:50,p95_ms:50,avg_ms:50},duration:{sample_count:1,p50_ms:100,p95_ms:100,avg_ms:100}
}
const health: MonitorHealth = {overall:'healthy',error_rate:'healthy',ttft:'healthy',minimum_sample:1}
const row = (model: string): MonitorModelRow => ({platform:'openai', model, metrics:metric, health})
describe('ChannelStatusV2 cache rate scopes', () => {
  it('discards old detail replies across range changes and retains each response coverage', async () => {
    api.getDimensions.mockResolvedValue({platforms:[],groups:[],models:[]})
    api.getSnapshot.mockResolvedValue({coverage:coverage('2026-11-28'),metrics:metric,health,trend:[],config:{refresh_interval_seconds:300}})
    api.getMatrix.mockResolvedValue({coverage:coverage('2026-11-28'),items:[],group_by:'platform_group'})
    let resolveOld!: (v: unknown) => void
    api.getModels.mockImplementationOnce(() => new Promise(resolve => {resolveOld=resolve}))
    api.getModels.mockResolvedValue({coverage:coverage('2026-11-29'),items:[row('current')]})
    const wrapper = shallowMount(ChannelStatusV2View, {global:{stubs:{AppLayout:{template:'<div><slot /></div>'}}}})
    await flushPromises()
    const vm = wrapper.vm as any
    vm.setRange('24h')
    await flushPromises()
    expect(vm.modelRows.map((x: MonitorModelRow) => x.model)).toEqual(['current'])
    expect(vm.modelCoverage.data_through).toBe('2026-11-29T01:00:00Z')
    resolveOld({coverage:coverage('2026-11-27'),items:[row('stale')]})
    await flushPromises()
    expect(vm.modelRows.map((x: MonitorModelRow) => x.model)).toEqual(['current'])
    expect(vm.modelCoverage.data_through).toBe('2026-11-29T01:00:00Z')
    wrapper.unmount()
  })
})
