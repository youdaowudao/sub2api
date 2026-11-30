import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import OpsConcurrencyCard from '../OpsConcurrencyCard.vue'
import { opsAPI } from '@/api/admin/ops'
enableAutoUnmount(afterEach)
const { concurrency, availability, users } = vi.hoisted(() => ({ concurrency: vi.fn(), availability: vi.fn(), users: vi.fn() }))
vi.mock('@/api/admin/ops', () => ({ opsAPI: { getConcurrencyStats: concurrency, getAccountAvailabilityStats: availability, getUserConcurrencyStats: users } }))
vi.mock('vue-i18n', async (original) => ({ ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))

beforeEach(() => {
  concurrency.mockReset().mockResolvedValue({ enabled: true, running_available: true, platform: { openai: { platform: 'openai', current_in_use: 9, max_capacity: 10, running_count: 3 } }, account: {}, group: {} })
  availability.mockReset().mockResolvedValue({ enabled: true, platform: {}, account: {}, group: {} })
  users.mockReset().mockResolvedValue({ enabled: true, running_available: true, user: {} })
})

describe('Ops existing refresh cadence and current-execution scope', () => {
  it('clears old scope and waits for the existing parent refresh instead of double querying', async () => {
    const wrapper = mount(OpsConcurrencyCard, { props: { refreshToken: 0 }, global: { stubs: { RunningRequestsDialog: true } } })
    await flushPromises()
    expect(opsAPI.getConcurrencyStats).toHaveBeenCalledTimes(1)
    expect(opsAPI.getAccountAvailabilityStats).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('9/10')
    await wrapper.setProps({ platformFilter: 'openai', groupIdFilter: 3 })
    await flushPromises()
    expect(wrapper.text()).not.toContain('9/10')
    expect(opsAPI.getConcurrencyStats).toHaveBeenCalledTimes(1)
    concurrency.mockResolvedValue({ enabled: true, running_available: true, platform: {}, group: {}, account: {
      4: { account_id: 4, account_name: 'Moved from group', platform: 'openai', group_id: 9, current_in_use: 9, max_capacity: 10, running_count: 2, observation_only: true }
    } })
    await wrapper.setProps({ refreshToken: 1 })
    await flushPromises()
    expect(opsAPI.getConcurrencyStats).toHaveBeenCalledTimes(2)
    expect(opsAPI.getAccountAvailabilityStats).toHaveBeenCalledTimes(2)
    expect(opsAPI.getConcurrencyStats).toHaveBeenLastCalledWith('openai', 3)
    expect(wrapper.text()).toContain('Moved from group')
    expect(wrapper.text()).toContain('admin.running.current 2')
    expect(wrapper.text()).not.toContain('9/10')
  })
})
