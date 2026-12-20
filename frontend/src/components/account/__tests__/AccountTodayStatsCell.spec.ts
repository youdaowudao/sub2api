import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import AccountTodayStatsCell from '../AccountTodayStatsCell.vue'
import type { WindowStats } from '@/types'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key
    })
  }
})

const baseStats: WindowStats = {
  requests: 10,
  tokens: 1000,
  cost: 1,
  standard_cost: 1,
  user_cost: 1
}

const mountCell = (stats: WindowStats) => mount(AccountTodayStatsCell, { props: { stats } })

describe('AccountTodayStatsCell Token unit', () => {
  it.each([
    [0, '0M'],
    [8000, '<0.01M'],
    [350000, '0.35M'],
    [12345678, '12.35M'],
    [2500000000, '2,500M']
  ])('always displays %s Tokens in millions', (tokens, expected) => {
    const wrapper = mountCell({ ...baseStats, tokens })
    expect(wrapper.text()).toContain(expected)
    wrapper.unmount()
  })
})

describe('AccountTodayStatsCell upstream errors', () => {
  it('highlights a non-zero upstream error count', () => {
    const row = mountCell({ ...baseStats, upstream_errors: 12 }).get('[data-testid="today-upstream-errors"]')
    expect(row.text()).toContain('admin.accounts.stats.upstreamErrors')
    expect(row.text()).toContain('12')
    expect(row.find('.text-red-600').exists()).toBe(true)
  })

  it('shows zero without highlighting', () => {
    const row = mountCell({ ...baseStats, upstream_errors: 0 }).get('[data-testid="today-upstream-errors"]')
    expect(row.text()).toContain('0')
    expect(row.find('.text-red-600').exists()).toBe(false)
  })

  it('hides the row when the backend omits the count', () => {
    expect(mountCell(baseStats).find('[data-testid="today-upstream-errors"]').exists()).toBe(false)
    expect(
      mountCell({ ...baseStats, upstream_errors: null }).find('[data-testid="today-upstream-errors"]').exists()
    ).toBe(false)
  })
})

it('only links positive counts with a matching accepted statistics window', async () => {
  const cell = mountCell({ ...baseStats, upstream_errors: 2 })
  expect(cell.find('button').exists()).toBe(false)
  await cell.setProps({ linkEnabled: true })
  await cell.get('button').trigger('click')
  expect(cell.emitted('history')).toHaveLength(1)
  for (const props of [{ error: 'stale' }, { error: null, loading: true }, { loading: false, stats: { ...baseStats, upstream_errors: 0 } }]) {
    await cell.setProps(props)
    expect(cell.find('button').exists()).toBe(false)
  }
  cell.unmount()
})
