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
  it('sorts returned group counts in either direction without another refresh', async () => {
    concurrency.mockResolvedValue({enabled:true,running_available:true,platform:{},account:{},group:{
      1:{group_id:1,group_name:'A group',current_in_use:1,max_capacity:2},
      2:{group_id:2,group_name:'B group',current_in_use:3,max_capacity:20}
    }})
    availability.mockResolvedValue({enabled:true,platform:{},account:{},group:{1:{group_name:'A group'},2:{group_name:'B group'}}})
    const wrapper = mount(OpsConcurrencyCard, { props: { refreshToken: 0, platformFilter: 'openai' }, global: { stubs: { RunningRequestsDialog: true } } })
    await flushPromises()
    await wrapper.get('select[aria-label="admin.sort.pickMetric"]').setValue('running')
    expect(wrapper.text().indexOf('B group')).toBeLessThan(wrapper.text().indexOf('A group'))
    await wrapper.get('button[aria-label="admin.sort.reverse"]').trigger('click')
    expect(wrapper.text().indexOf('A group')).toBeLessThan(wrapper.text().indexOf('B group'))
    expect(concurrency).toHaveBeenCalledTimes(1)
    expect(availability).toHaveBeenCalledTimes(1)
  })
  it('does not invent zero capacity when only availability data has a group', async () => {
    concurrency.mockResolvedValue({enabled:true,running_available:true,platform:{},account:{},group:{
      1:{group_id:1,group_name:'Known positive',current_in_use:1,max_capacity:2},
      2:{group_id:2,group_name:'Known zero',current_in_use:0,max_capacity:0}
    }})
    availability.mockResolvedValue({enabled:true,platform:{},account:{},group:{1:{group_name:'Known positive'},2:{group_name:'Known zero'},3:{group_name:'Unknown capacity'}}})
    const wrapper = mount(OpsConcurrencyCard, {props:{refreshToken:0,platformFilter:'openai'},global:{stubs:{RunningRequestsDialog:true}}})
    await flushPromises()
    expect(wrapper.get('button[aria-label="admin.running.current —"]').text().replace(/\s/g,'')).not.toContain('/0')
    expect(wrapper.get('button[aria-label="admin.running.current 0"]').text().replace(/\s/g,'')).toBe('0/0')
    await wrapper.get('select[aria-label="admin.sort.pickMetric"]').setValue('capacity')
    await wrapper.get('button[aria-label="admin.sort.reverse"]').trigger('click')
    const text = wrapper.text()
    expect(text.indexOf('Known zero')).toBeLessThan(text.indexOf('Known positive'))
    expect(text.indexOf('Known positive')).toBeLessThan(text.indexOf('Unknown capacity'))
    expect(concurrency).toHaveBeenCalledTimes(1)
    expect(availability).toHaveBeenCalledTimes(1)
  })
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
