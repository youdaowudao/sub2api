import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

import ModelDistributionChart from '../ModelDistributionChart.vue'

const messages: Record<string, string> = {
  'admin.dashboard.modelDistribution': 'Model Distribution',
  'admin.dashboard.spendingRankingTitle': 'User Spending Ranking',
  'admin.dashboard.viewModelDistribution': 'Model Distribution',
  'admin.dashboard.viewSpendingRanking': 'User Spending Ranking',
  'admin.dashboard.spendingRankingUser': 'User',
  'admin.dashboard.spendingRankingRequests': 'Requests',
  'admin.dashboard.spendingRankingTokens': 'Tokens',
  'admin.dashboard.spendingRankingSpend': 'Spend',
  'admin.dashboard.spendingRankingOther': 'Others',
  'admin.dashboard.model': 'Model',
  'admin.dashboard.requests': 'Requests',
  'admin.dashboard.tokens': 'Tokens',
  'admin.dashboard.actual': 'Actual',
  'admin.dashboard.accountCost': 'Account Cost',
  'admin.dashboard.standard': 'Standard',
  'admin.dashboard.metricTokens': 'By Tokens',
  'admin.dashboard.metricActualCost': 'By Actual Cost',
  'admin.dashboard.noDataAvailable': 'No data available',
  'admin.redeem.userPrefix': 'User #{id}',
}

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => {
        const message = messages[key] ?? key
        return params
          ? message.replace(/\{(\w+)\}/g, (_, name: string) => String(params[name]))
          : message
      },
    }),
  }
})

vi.mock('vue-chartjs', () => ({
  Doughnut: {
    props: ['data'],
    template: '<div class="chart-data">{{ JSON.stringify(data) }}</div>',
  },
}))

describe('ModelDistributionChart', () => {
  const modelStats = [
    {
      model: 'model-a',
      requests: 8,
      input_tokens: 100,
      output_tokens: 50,
      cache_creation_tokens: 0,
      cache_read_tokens: 0,
      total_tokens: 1000,
      cost: 1.5,
      actual_cost: 0.2,
    },
    {
      model: 'model-b',
      requests: 3,
      input_tokens: 40,
      output_tokens: 20,
      cache_creation_tokens: 0,
      cache_read_tokens: 0,
      total_tokens: 500,
      cost: 0.5,
      actual_cost: 1.4,
    },
  ]

  it('adds table sorting only to admin charts, keeping the chart and customer table unchanged', async () => {
    const admin = mount(ModelDistributionChart, { props: { modelStats, adminLayoutKey: 'test-admin-model' } })
    const originalChart = admin.get('.chart-data').text()
    await admin.get('th[data-column-key="actual"] button').trigger('click')
    expect(admin.findAll('tbody tr')[0].text()).toContain('model-b')
    await admin.get('th[data-column-key="actual"] button').trigger('click')
    expect(admin.findAll('tbody tr')[0].text()).toContain('model-a')
    expect(admin.get('.chart-data').text()).toBe(originalChart)
    const customer = mount(ModelDistributionChart, { props: { modelStats } })
    expect(customer.find('thead button').exists()).toBe(false)
    expect(customer.findAll('tbody tr')[0].text()).toContain('model-a')
    admin.unmount(); customer.unmount()
  })

  it('uses total_tokens and token ordering by default', () => {
    const wrapper = mount(ModelDistributionChart, {
      props: {
        modelStats,
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    expect(chartData.labels).toEqual(['model-a', 'model-b'])
    expect(chartData.datasets[0].data).toEqual([1000, 500])

    const rows = wrapper.findAll('tbody tr')
    expect(rows[0].text()).toContain('model-a')
    expect(rows[1].text()).toContain('model-b')

    const options = (wrapper.vm as any).$?.setupState.doughnutOptions
    const label = options.plugins.tooltip.callbacks.label({
      label: 'model-a',
      raw: 1000,
      dataset: { data: [1000, 500] },
    })
    expect(label).toBe('model-a: 1.00K (66.7%)')
    expect(label).not.toMatch(/[$¥]/)
  })

  it('uses actual_cost and reorders rows in actual cost mode', () => {
    const wrapper = mount(ModelDistributionChart, {
      props: {
        modelStats,
        metric: 'actual_cost',
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    expect(chartData.labels).toEqual(['model-b', 'model-a'])
    expect(chartData.datasets[0].data).toEqual([1.4, 0.2])

    const rows = wrapper.findAll('tbody tr')
    expect(rows[0].text()).toContain('model-b')
    expect(rows[1].text()).toContain('model-a')

    const options = (wrapper.vm as any).$?.setupState.doughnutOptions
    const label = options.plugins.tooltip.callbacks.label({
      label: 'model-b',
      raw: 1.4,
      dataset: { data: [1.4, 0.2] },
    })
    expect.soft(label).toBe('model-b: ¥1.40 (87.5%)')
    expect(label).not.toContain('$')
  })

  it('can hide account cost for user usage stats without account_cost', () => {
    const wrapper = mount(ModelDistributionChart, {
      props: {
        modelStats,
        showAccountCost: false,
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    expect(wrapper.text()).not.toContain('Account Cost')
    expect(wrapper.findAll('thead th')).toHaveLength(5)
    expect(wrapper.findAll('tbody tr')[0].findAll('td')).toHaveLength(5)
  })

  it('uses the dashboard user label policy and renders Others with a dedicated chart color', async () => {
    const wrapper = mount(ModelDistributionChart, {
      props: {
        modelStats: [],
        enableRankingView: true,
        rankingItems: [
          { user_id: 1, email: 'alpha@example.com', username: 'alpha', actual_cost: 12, requests: 10, tokens: 1000 },
          { user_id: 2, email: 'beta@example.com', username: '   ', actual_cost: 8, requests: 6, tokens: 600 },
          { user_id: 3, email: '   ', username: '', actual_cost: 0, requests: 0, tokens: 0 },
        ],
        rankingTotalActualCost: 30,
        rankingTotalRequests: 20,
        rankingTotalTokens: 2000,
      },
      global: {
        stubs: {
          LoadingSpinner: true,
        },
      },
    })

    const rankingButton = wrapper.findAll('button').find((button) => button.text() === 'User Spending Ranking')
    expect.soft(rankingButton).toBeTruthy()
    await rankingButton!.trigger('click')

    const chartData = JSON.parse(wrapper.find('.chart-data').text())
    expect.soft(chartData.labels).toEqual([
      '#1 alpha',
      '#2 beta@example.com',
      '#3 User #3',
      'Others',
    ])
    expect.soft(chartData.datasets[0].data).toEqual([12, 8, 0, 10])
    expect.soft(chartData.datasets[0].backgroundColor[0]).toBe('#3b82f6')
    expect.soft(chartData.datasets[0].backgroundColor[3]).toBe('#94a3b8')
    expect.soft(chartData.datasets[0].backgroundColor[3]).not.toBe(chartData.datasets[0].backgroundColor[0])

    const rows = wrapper.findAll('tbody tr')
    expect.soft(rows).toHaveLength(4)
    expect.soft(rows[0].text()).toContain('alpha')
    expect.soft(rows[0].text()).not.toContain('alpha@example.com')
    expect.soft(rows[1].text()).toContain('beta@example.com')
    expect.soft(rows[2].text()).toContain('User #3')
    expect.soft(rows[3].text()).toContain('Others')
    expect.soft(rows[3].text()).toContain('4')
    expect.soft(rows[3].text()).toContain('400')
    expect.soft(rows[3].text()).toContain('¥10.00')
    for (const row of rows) {
      expect.soft(row.findAll('td')[3].text()).toMatch(/^¥[0-9]/)
      expect.soft(row.findAll('td')[3].text()).not.toContain('$')
    }
    const options = (wrapper.vm as any).$?.setupState.rankingDoughnutOptions
    const label = options.plugins.tooltip.callbacks.label({ label: 'alpha', raw: 12, dataset: { data: [12, 8, 0, 10] } })
    expect.soft(label).toBe('alpha: ¥12.00 (40.0%)')
    expect.soft(label).not.toContain('$')
  })

  it('RMB actual table cells exclude dollars', () => {
    const wrapper = mount(ModelDistributionChart, { props: { modelStats } })
    for (const row of wrapper.findAll('tbody tr')) {
      const actual = row.findAll('td')[3].text()
      expect.soft(actual).toMatch(/^¥[0-9]/)
      expect.soft(actual).not.toContain('$')
    }
    wrapper.unmount()
  })

  it('preserves dollar account and standard table cells', () => {
    const wrapper = mount(ModelDistributionChart, { props: { modelStats } })
    for (const row of wrapper.findAll('tbody tr')) {
      for (const cell of row.findAll('td').slice(4, 6)) {
        expect(cell.text()).toMatch(/^\$[0-9]/)
        expect.soft(cell.text()).not.toContain('¥')
      }
    }
    wrapper.unmount()
  })

})
