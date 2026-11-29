import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'

import UsageStatsCards from '../UsageStatsCards.vue'

const messages: Record<string, string> = {
  'usage.totalRequests': 'Total Requests',
  'usage.inSelectedRange': 'in selected range',
  'usage.totalTokens': 'Total Tokens',
  'usage.in': 'In',
  'usage.out': 'Out',
  'usage.cacheTotal': 'Cache',
  'usage.cacheBreakdown': 'Cache Token Breakdown',
  'usage.cacheCreationTokensLabel': 'Cache Creation',
  'usage.cacheReadTokensLabel': 'Cache Read',
  'usage.totalCost': 'Total Cost',
  'usage.accountCost': 'Cost',
  'usage.standardCost': 'Standard',
  'usage.avgDuration': 'Avg Duration',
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

const stats = {
  total_requests: 1,
  total_input_tokens: 100,
  total_output_tokens: 50,
  total_cache_tokens: 34,
  total_cache_creation_tokens: 12,
  total_cache_read_tokens: 22,
  total_tokens: 184,
  total_cost: 0.001,
  total_actual_cost: 0.001,
  total_account_cost: 0.001,
  average_duration_ms: 250,
}

describe('UsageStatsCards', () => {
  it('shows cache token breakdown values', () => {
    const wrapper = mount(UsageStatsCards, {
      props: {
        stats,
      },
      global: {
        stubs: {
          Icon: true,
          Teleport: true,
        },
      },
    })

    const text = wrapper.text()
    expect(text).toContain('Cache: 34')
    expect(text).toContain('Cache Token Breakdown')
    expect(text).toContain('Cache Creation')
    expect(text).toContain('12')
    expect(text).toContain('Cache Read')
    expect(text).toContain('22')
  })

  it('keeps the cache tooltip out of the layout while it is hidden', () => {
    const wrapper = mount(UsageStatsCards, {
      props: {
        stats,
      },
      global: {
        stubs: {
          Icon: true,
          Teleport: true,
        },
      },
    })

    // 浮层挂到 body 且默认 display: none，固定宽度不会撑宽窄屏页面
    const tooltip = wrapper.get('[role="tooltip"]')
    expect(tooltip.isVisible()).toBe(false)
  })
})


describe('optional cache rate', () => {
  it('keeps the old card DOM when the option is absent', () => {
    const wrapper = mount(UsageStatsCards, { props: { stats } })
    expect(wrapper.find('[data-testid="cache-hit-rate"]').exists()).toBe(false)
    expect(wrapper.findAll('span').filter(el => el.text() === '/')).toHaveLength(2)
  })
  it('shows the optional blue rate, loading and independent failure', async () => {
    const wrapper = mount(UsageStatsCards, { props: { stats, cacheHitRate: { loading: false, error: null, rate: 90.3 } } })
    expect(wrapper.find('[data-testid="cache-hit-rate"] .text-blue-600').text()).toBe('90.3%')
    await wrapper.setProps({ cacheHitRate: { loading: true, error: null, rate: null } })
    expect(wrapper.find('[data-testid="cache-hit-rate"]').text()).toContain('…')
    await wrapper.setProps({ cacheHitRate: { loading: false, error: 'fixture offline', rate: null } })
    expect(wrapper.find('[data-testid="cache-hit-rate"] [title]').attributes('title')).toContain('usage.cacheRateLoadFailed')
    expect(wrapper.text()).toContain('Cache: 34')
  })
})

describe('usage currencies', () => {
  it('RMB actual excludes dollars', () => {
    const wrapper = mount(UsageStatsCards, { props: { stats } })
    const actual = wrapper.get('p.text-green-600').text()
    expect.soft(actual).toBe('¥0.0010')
    expect.soft(actual).not.toContain('$')
    wrapper.unmount()
  })
  it('preserves standard and account dollars', () => {
    const wrapper = mount(UsageStatsCards, { props: { stats, showAccountCost: true } })
    const account = wrapper.get('span.text-orange-500')
    expect(account.text()).toBe('Cost $0.0010')
    expect.soft(account.text()).not.toContain('¥')
    const standard = account.element.parentElement!.textContent!
    expect(standard).toContain('Standard $0.0010')
    expect.soft(standard).not.toContain('¥')
    wrapper.unmount()
  })
})

it('uses an unknown value until current admin stats exist, without replacing actual zero', async () => {
  const wrapper = mount(UsageStatsCards, { props: { stable: true, stats: null } })
  expect(wrapper.findAll('.text-xl').map(el => el.text())).toEqual(['—', '—', '—', '—'])
  expect(wrapper.text()).not.toContain('¥0.0000')
  await wrapper.setProps({ stats: { ...stats, total_requests: 0, total_tokens: 0, total_actual_cost: 0, average_duration_ms: 0 } })
  expect(wrapper.findAll('.text-xl').map(el => el.text())).toEqual(['0', '0', '¥0.0000', '0ms'])
  wrapper.unmount()
})
