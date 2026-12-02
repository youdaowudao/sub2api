import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import OpsConcurrencyCard from '../OpsConcurrencyCard.vue'
import { opsAPI } from '@/api/admin/ops'
enableAutoUnmount(afterEach)
const { concurrency, availability, users } = vi.hoisted(() => ({ concurrency: vi.fn(), availability: vi.fn(), users: vi.fn() }))
vi.mock('@/api/admin/ops', () => ({ opsAPI: { getConcurrencyStats: concurrency, getAccountAvailabilityStats: availability, getUserConcurrencyStats: users } }))
vi.mock('vue-i18n', async (original) => ({ ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string, params?: { count: number }) => params ? key + ' ' + params.count : key }) }))

beforeEach(() => {
  concurrency.mockReset().mockResolvedValue({ enabled: true, running_available: true, platform: { openai: { platform: 'openai', current_in_use: 9, max_capacity: 10, running_count: 3 } }, account: {}, group: {} })
  availability.mockReset().mockResolvedValue({ enabled: true, platform: {}, account: {}, group: {} })
  users.mockReset().mockResolvedValue({ enabled: true, running_available: true, user: {} })
})

describe('Ops existing refresh cadence and current-execution scope', () => {
  it('opens on users and keeps the existing details without the sorting controls or separate running count', async () => {
    users.mockResolvedValue({ enabled: true, running_available: true, user: {
      1: { user_id: 1, username: 'Alice', user_email: 'alice@example.test', current_in_use: 2, max_capacity: 50, load_percentage: 4, running_count: 1 },
      2: { user_id: 2, user_email: 'bob@example.test', current_in_use: 18, max_capacity: 20, load_percentage: 90, waiting_in_queue: 2, running_count: 7 },
    } })
    const wrapper = mount(OpsConcurrencyCard, { props: { refreshToken: 0 }, global: { stubs: { RunningRequestsDialog: true } } })
    await flushPromises()

    expect(wrapper.findAll('button[aria-pressed]').map(button => [button.text(), button.attributes('aria-pressed')])).toEqual([
      ['admin.ops.concurrency.userTab', 'true'],
      ['admin.ops.concurrency.platformTab', 'false'],
    ])
    expect(users).toHaveBeenCalledOnce()
    expect(concurrency).not.toHaveBeenCalled()
    expect(availability).not.toHaveBeenCalled()

    const rows = wrapper.get('[role="region"]').element.children
    expect(rows[0].textContent).toContain('bob@example.test')
    expect(rows[0].firstElementChild?.textContent).toContain('admin.ops.concurrency.queued 2')
    expect(rows[1].firstElementChild?.textContent).toContain('2/50')
    expect(rows[1].firstElementChild?.textContent).toContain('4%')
    expect(rows[1].firstElementChild?.textContent).not.toContain('queued')
    expect(rows[1].lastElementChild?.textContent).toBe('')
    expect(wrapper.text()).not.toContain('admin.running.current')
    expect(wrapper.find('select').exists()).toBe(false)

    await wrapper.get('[role="region"] button').trigger('click')
    const dialog = wrapper.getComponent({ name: 'RunningRequestsDialog' })
    expect(dialog.props('show')).toBe(true)
    expect(dialog.props('filters')).toMatchObject({ user_id: 2 })

    await wrapper.get('button[aria-pressed="false"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('9/10')
    expect(wrapper.text()).not.toContain('bob@example.test')
    expect(dialog.props('show')).toBe(false)
    expect(concurrency).toHaveBeenCalledOnce()
    expect(availability).toHaveBeenCalledOnce()
  })

  it('does not invent zero capacity when only availability data has a group', async () => {
    concurrency.mockResolvedValue({enabled:true,running_available:true,platform:{},account:{},group:{
      1:{group_id:1,group_name:'Known positive',current_in_use:1,max_capacity:2},
      2:{group_id:2,group_name:'Known zero',current_in_use:0,max_capacity:0}
    }})
    availability.mockResolvedValue({enabled:true,platform:{},account:{},group:{1:{group_name:'Known positive'},2:{group_name:'Known zero'},3:{group_name:'Unknown capacity'}}})
    const wrapper = mount(OpsConcurrencyCard, {props:{refreshToken:0,platformFilter:'openai'},global:{stubs:{RunningRequestsDialog:true}}})
    await flushPromises()
    await wrapper.get('button[aria-pressed="false"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Known positive')
    expect(wrapper.findAll('span[title="admin.ops.concurrency.sharedCapacityHint"]').map(span => span.text())).toEqual(['1/2', '0/0'])
    expect(wrapper.text()).toContain('Unknown capacity')
    expect(wrapper.text()).not.toContain('—/0')
    expect(wrapper.findAll('button').filter(button => button.text() === 'admin.ops.requestDetails.details')).toHaveLength(2)
    expect(concurrency).toHaveBeenCalledTimes(1)
    expect(availability).toHaveBeenCalledTimes(1)
  })
  it('clears old scope and waits for the existing parent refresh instead of double querying', async () => {
    const wrapper = mount(OpsConcurrencyCard, { props: { refreshToken: 0 }, global: { stubs: { RunningRequestsDialog: true } } })
    await flushPromises()
    await wrapper.get('button[aria-pressed="false"]').trigger('click')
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
    expect(wrapper.text()).toContain('admin.ops.requestDetails.details')
    expect(wrapper.text()).not.toContain('admin.running.current')
    expect(wrapper.text()).not.toContain('9/10')
  })
})
