import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

import TokenUsageTrend from '../TokenUsageTrend.vue'

const messages: Record<string, string> = {
  'admin.dashboard.tokenUsageTrend': 'Token Usage Trend',
  'admin.dashboard.noDataAvailable': 'No data available',
}

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => messages[key] ?? key,
    }),
  }
})

vi.mock('vue-chartjs', () => ({
  Line: {
    name: 'Line',
    props: ['data', 'options'],
    template: '<div class="chart-data">{{ JSON.stringify(data) }}</div>',
  },
}))

describe('TokenUsageTrend', () => {
  it('calculates cache hit rate against all prompt tokens', () => {
    const wrapper = mount(TokenUsageTrend, {
      props: {
        trendData: [
          {
            date: '2026-05-08',
            requests: 1,
            input_tokens: 500,
            output_tokens: 100,
            cache_creation_tokens: 0,
            cache_read_tokens: 1500,
            cost: 0.01,
            actual_cost: 0.005,
          },
        ],
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    const hitRateDataset = chartData.datasets.find(
      (ds: any) => ds.label === 'Cache Hit Rate'
    )
    // Hit rate = 1500 / (500 + 1500 + 0) * 100 = 75%
    expect(hitRateDataset.data[0]).toBe(75)
  })

  it('returns 0 hit rate when all prompt tokens are zero', () => {
    const wrapper = mount(TokenUsageTrend, {
      props: {
        trendData: [
          {
            date: '2026-05-08',
            requests: 0,
            input_tokens: 0,
            output_tokens: 0,
            cache_creation_tokens: 0,
            cache_read_tokens: 0,
            cost: 0,
            actual_cost: 0,
          },
        ],
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    const hitRateDataset = chartData.datasets.find(
      (ds: any) => ds.label === 'Cache Hit Rate'
    )
    expect(hitRateDataset.data[0]).toBeNull()
  })

  it('includes cache_creation_tokens in denominator for Anthropic models', () => {
    const wrapper = mount(TokenUsageTrend, {
      props: {
        trendData: [
          {
            date: '2026-05-08',
            requests: 1,
            input_tokens: 200,
            output_tokens: 50,
            cache_creation_tokens: 300,
            cache_read_tokens: 500,
            cost: 0.02,
            actual_cost: 0.01,
          },
        ],
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    const hitRateDataset = chartData.datasets.find(
      (ds: any) => ds.label === 'Cache Hit Rate'
    )
    // Hit rate = 500 / (200 + 500 + 300) * 100 = 50%
    expect(hitRateDataset.data[0]).toBe(50)
  })

  it('RMB trend tooltip changes only actual cost', () => {
    const wrapper = mount(TokenUsageTrend, { props: { trendData: [{ date: '2026-11-09', requests: 1, input_tokens: 100, output_tokens: 50, cache_creation_tokens: 0, cache_read_tokens: 0, cost: 4.56, actual_cost: 1.23 }] } })
    const options = (wrapper.vm as any).$?.setupState.lineOptions
    const footer = options.plugins.tooltip.callbacks.footer([{ dataIndex: 0 }])
    expect.soft(footer).toBe('Actual: ¥1.23 | Standard: $4.56')
    expect.soft(footer.split(' | ')[0]).not.toContain('$')
    expect.soft(footer.split(' | ')[1]).not.toContain('¥')
    expect.soft(options.plugins.tooltip.callbacks.footer([])).toBe('')
    wrapper.unmount()
  })

  it('V9 hides both the cache-rate dataset and the percentage scale only when requested', async () => {
    const wrapper = mount(TokenUsageTrend, { props: { trendData: [{
      date: '2026-11-27', requests: 1, input_tokens: 100, output_tokens: 50,
      cache_creation_tokens: 20, cache_read_tokens: 80, total_tokens: 250,
      cost: 1, actual_cost: 0.8
    }] } })
    const line = () => wrapper.getComponent({ name: 'Line' })
    const datasets = () => line().props('data').datasets
    const scale = () => line().props('options').scales.yPercent
    expect(datasets().map((d: any) => d.label)).toContain('Cache Hit Rate')
    expect(datasets().some((d: any) => d.yAxisID === 'yPercent')).toBe(true)
    expect(scale().display).toBe(true)
    await wrapper.setProps({ showCacheHitRate: false })
    expect(datasets().map((d: any) => d.label)).toEqual(['Input', 'Output', 'Cache Creation', 'Cache Read'])
    expect(datasets().some((d: any) => d.yAxisID === 'yPercent')).toBe(false)
    expect(scale().display).toBe(false)
    wrapper.unmount()
  })

})