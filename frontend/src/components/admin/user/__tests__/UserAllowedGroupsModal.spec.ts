import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { AdminUser } from '@/types'
import UserAllowedGroupsModal from '../UserAllowedGroupsModal.vue'

const mocks = vi.hoisted(() => ({ list: vi.fn(), update: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: { listOptions: mocks.list }, users: { update: mocks.update } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
afterEach(() => vi.restoreAllMocks())
const response = { items: [{ id: 7, name: 'Exclusive', platform: 'openai', is_exclusive: true, subscription_type: 'standard', status: 'active', rate_multiplier: 1 }] }
beforeEach(() => {
  vi.clearAllMocks()
  vi.spyOn(console, 'error').mockImplementation(() => {})
  mocks.list.mockResolvedValue(response)
  mocks.update.mockResolvedValue(undefined)
})
async function openDialog(allowedGroups = [7]) {
  const wrapper = mount(UserAllowedGroupsModal, {
    props: { show: false, user: { id: 1, email: 'user@example.com', allowed_groups: allowedGroups, group_rates: { 7: 0.5 } } as AdminUser },
    global: { stubs: { BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' }, PlatformIcon: true } }
  })
  await wrapper.setProps({ show: true })
  return wrapper
}

describe('UserAllowedGroupsModal load readiness', () => {
  it('cannot save an empty configuration while groups are loading', async () => {
    let resolve!: (value: typeof response) => void
    mocks.list.mockReturnValueOnce(new Promise(res => { resolve = res }))
    const wrapper = await openDialog()
    const save = wrapper.get('button.btn-primary')
    expect(save.attributes('disabled')).toBeDefined()
    await save.trigger('click')
    expect(mocks.update).not.toHaveBeenCalled()
    resolve(response)
    await flushPromises()
    expect(save.attributes('disabled')).toBeUndefined()
  })

  it('cannot save after loading fails', async () => {
    mocks.list.mockRejectedValueOnce(new Error('Offline'))
    const wrapper = await openDialog()
    await flushPromises()
    const save = wrapper.get('button.btn-primary')
    expect(save.attributes('disabled')).toBeDefined()
    await save.trigger('click')
    expect(mocks.update).not.toHaveBeenCalled()
  })

  it('holds the new user scope when reopening fails, then retries without showing the prior configuration', async () => {
    const wrapper = await openDialog()
    await flushPromises()
    expect(wrapper.text()).toContain('Exclusive')
    await wrapper.setProps({ show: false })
    const nextUser={id:2,email:'second@example.com',allowed_groups:[8],group_rates:{8:0.7}} as AdminUser
    await wrapper.setProps({user:nextUser})
    mocks.list.mockRejectedValueOnce(new Error('Offline')).mockResolvedValueOnce({items:[{...response.items[0],id:8,name:'Next group'}]})
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(wrapper.get('button.btn-primary').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).not.toContain('Exclusive')
    expect(mocks.update).not.toHaveBeenCalled()
    await wrapper.findAll('button').find(b=>b.text().includes('admin.accounts.groupOptionsRetry'))!.trigger('click');await flushPromises()
    expect(wrapper.text()).toContain('Next group')
    await wrapper.get('button.btn-primary').trigger('click');await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith(2,{allowed_groups:[8],restrict_public_groups:false,group_rates:{8:0.7}})
  })

  it('preserves existing grants and rates on a successful save', async () => {
    const wrapper = await openDialog()
    await flushPromises()
    await wrapper.get('button.btn-primary').trigger('click')
    await flushPromises()
    expect(mocks.update).toHaveBeenCalledWith(1, { allowed_groups: [7], restrict_public_groups: false, group_rates: { 7: 0.5 } })
    expect(wrapper.emitted('success')).toHaveLength(1)
  })

  it('displays names missing from the permission response without changing the saved values', async () => {
    const wrapper = await openDialog([7, 99])
    await flushPromises()
    await wrapper.get('button.btn-primary').trigger('click')
    await flushPromises()
    const originalSave = mocks.update.mock.calls[0]

    await wrapper.setProps({
      listedGroups: [{ id: 7, name: 'Exclusive' }, { id: 99, name: 'Only in the user list' }],
    })
    const list = wrapper.get('section[aria-label="admin.users.otherListedGroupNames"]')
    expect(list.findAll('li').map(item => item.text())).toEqual(['Only in the user list'])
    expect(list.find('input').exists()).toBe(false)
    expect(wrapper.text().split('Only in the user list')).toHaveLength(2)
    await wrapper.get('button.btn-primary').trigger('click')
    await flushPromises()
    expect(mocks.update.mock.calls[1]).toEqual(originalSave)
    expect(mocks.list.mock.calls).toEqual([[1, 1000]])
  })
})
