import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import EnterpriseControls from '../EnterpriseControls.vue'
import MemberSettings from '../MemberSettings.vue'
import LoginPolicy from '../LoginPolicy.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
const logout = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: api }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }), useAuthStore: () => ({ logout }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, args?: { count: number }) => key + (args?.count ?? '') }) }))

const global = { stubs: { BaseDialog: { template: '<div><slot /></div>' } } }
describe('enterprise controls', () => {
  it('sends only the selected restriction and displays the server shortage', async () => {
    api.get.mockResolvedValue({ data: {
      name: 'Example', company_disabled: false, owner_api_disabled: true, concurrency_limit: 500, member_default: 50, remaining: 50,
    } })
    api.put.mockResolvedValueOnce({}).mockRejectedValueOnce({ message: '还差 40 个' })
    const view = mount(EnterpriseControls, { props: { userId: 7 }, global })
    await flushPromises()
    await view.findAll('input[type="checkbox"]')[0]!.setValue(true)
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/admin/users/7/enterprise', { company_disabled: true })
    expect(view.emitted('close')).toHaveLength(1)
    await view.findAll('input[type="checkbox"]')[0]!.setValue(false)
    await view.findAll('input[type="number"]')[1]!.setValue('60')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/admin/users/7/enterprise', { member_default: 60 })
    expect(view.get('[role="alert"]').text()).toContain('还差 40 个')
    view.unmount()
  })

  it('keeps a platform ban outside the company recovery action', () => {
    const member = {
      id: 12, email: 'member@example.com', role: 'member' as const, status: 'disabled',
      daily_limit: null, total_limit: null, daily_used: 0, total_used: 0, monthly_reset: true,
      concurrency: 0, effective: 50, group_ids: null,
    }
    const view = mount(MemberSettings, { props: { member, remaining: 0, memberDefault: 50 }, global })
    expect(view.text()).toContain('enterprise.siteSuspended')
    expect(view.text()).toContain('enterprise.suspend')
    expect(view.text()).not.toContain('enterprise.resume')
    expect(view.text()).not.toContain('enterprise.leave')
    view.unmount()
  })

  it('requires the confirmation code before changing the policy and signing out', async () => {
    api.post.mockResolvedValue({ data: { temp_token: 'fixture', user_email_masked: 'a***@example.com', email_code: true } })
    api.put.mockResolvedValue({})
    const view = mount(LoginPolicy, { props: { enabled: false }, global })
    await view.get('input[type="password"]').setValue('example-password')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(logout).not.toHaveBeenCalled()
    await view.get('input[autocomplete="one-time-code"]').setValue('123456')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/enterprise/verification', { purpose: 'enable', temp_token: 'fixture', code: '123456' })
    expect(logout).toHaveBeenCalledOnce()
    view.unmount()
  })
})
