import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import EnterpriseControls from '../EnterpriseControls.vue'
import EnterpriseTransfer from '../EnterpriseTransfer.vue'
import MemberSettings from '../MemberSettings.vue'
import LoginPolicy from '../LoginPolicy.vue'

const api = vi.hoisted(() => ({ get: vi.fn(), put: vi.fn(), post: vi.fn() }))
const logout = vi.hoisted(() => vi.fn())
vi.mock('@/api/client', () => ({ apiClient: api }))
vi.mock('@/api', () => ({ totpAPI: {} }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }), useAuthStore: () => ({ logout }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ replace: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, args?: { count: number }) => key + (args?.count ?? '') }) }))

const global = { stubs: { BaseDialog: { template: '<div><slot /></div>' } } }
describe('enterprise controls', () => {
  it('requires an administrator step-up before retrying the confirmed account transfer', async () => {
    const quote = {
      company_id: 1, company: 'Example', email: 'staff@example.test', balance: '0.5',
      frozen: '0', amount: '0.5', forfeit: '0', personal_limit: '1',
      company_limit: '10', company_remaining: '0.5', wait_seconds: 0,
      subscription_until: null, rebate: '0', frozen_rebate: '0',
    }
    api.post.mockResolvedValueOnce({ data: quote })
    api.put.mockRejectedValueOnce({ reason: 'STEP_UP_REQUIRED' }).mockResolvedValueOnce({ data: { member_id: 21 } })
    const view = mount(EnterpriseTransfer, { props: { userId: 8, email: quote.email },
      global: { stubs: { TotpStepUpDialog: { props: ['controller'], template: '<button data-test="verify" v-if="controller.visible.value" @click="controller.onVerified()">verify</button>' } } } })
    await view.get('input').setValue('invite')
    await view.get('form').trigger('submit')
    await flushPromises()
    await view.get('input[type="checkbox"]').setValue(true)
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(view.emitted('saved')).toBeUndefined()
    await view.get('[data-test="verify"]').trigger('click')
    await flushPromises()
    expect(api.put).toHaveBeenLastCalledWith('/admin/users/8/enterprise/transfer',
      expect.objectContaining({ invitation: 'invite', confirmed: quote, confirm: true }), { passthroughUnauthorized: true })
    expect(view.emitted('saved')).toHaveLength(1)
    view.unmount()
  })

  it('displays the exact balance, requires consent and rejects a stale transfer quote', async () => {
    const quote = {
      company_id: 1, company: 'Example', email: 'owner@example.test', balance: '1.003',
      frozen: '0', amount: '0', forfeit: '1.003', personal_limit: '1',
      company_limit: '10', company_remaining: '0.35', wait_seconds: 0,
      subscription_until: null, rebate: '0', frozen_rebate: '0',
    }
    api.post.mockResolvedValueOnce({ data: quote })
    const view = mount(EnterpriseTransfer, { props: { invitation: 'invite', email: quote.email }, global })
    await flushPromises()
    expect(view.text()).toContain('¥1.003')
    expect(view.text()).toContain('enterprise.transferExcess')
    expect(view.find('input[type="checkbox"]').exists()).toBe(false)
    const updated = { ...quote, personal_limit: '1.5', amount: '0.35', forfeit: '0.653' }
    api.post.mockResolvedValueOnce({ data: updated })
    await view.get('button').trigger('click')
    await flushPromises()
    expect(view.text()).toContain('¥0.35')
    expect(view.text()).toContain('¥0.653')
    await view.get('form').trigger('submit')
    expect(api.post).toHaveBeenLastCalledWith('/enterprise/transfer', { invitation: 'invite' })
    await view.get('input[type="checkbox"]').setValue(true)
    api.post.mockResolvedValueOnce({ data: { temp_token: 'proof', email_code: true } })
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/enterprise/transfer', { invitation: 'invite', confirmed: updated, confirm: true })
    await view.get('input[maxlength="6"]').setValue('123456')
    await view.get('input[type="password"]').setValue('fixture-password')
    api.put.mockRejectedValueOnce({ reason: 'ENTERPRISE_TRANSFER_CHANGED', message: '余额有变化' })
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(view.text()).toContain('余额有变化')
    expect(api.put).toHaveBeenLastCalledWith('/enterprise/transfer', expect.objectContaining({
      temp_token: 'proof', code: '123456', new_password: 'fixture-password', confirmed: updated,
    }), { passthroughUnauthorized: true })
    expect(view.emitted('saved')).toBeUndefined()
    expect(view.find('input[type="checkbox"]').exists()).toBe(false)
    view.unmount()
  })

  it('sends only the selected restriction and displays the server shortage', async () => {
    api.put.mockClear()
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
