import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import UserBalanceModal from '../UserBalanceModal.vue'
import type { AdminUser } from '@/types'
const mocks = vi.hoisted(() => ({ updateBalance: vi.fn(), showError: vi.fn(), showSuccess: vi.fn(), get: vi.fn(), post: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { users: mocks } }))
vi.mock('@/api/client', () => ({ apiClient: { get: mocks.get, post: mocks.post } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
beforeEach(() => { vi.clearAllMocks(); vi.spyOn(console, 'error').mockImplementation(() => {}) })
afterEach(() => vi.restoreAllMocks())

describe('company recharge', () => {
  const owner = { id: 7, email: 'owner@example.test', balance: 5, enterprise_role: 'owner', enterprise_name: 'Example' } as AdminUser
  function open(user: AdminUser, operation: 'add' | 'subtract' = 'add') {
    return mount(UserBalanceModal, { props: { show: true, operation, user },
      global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } } })
  }

  it('keeps ordinary adjustment and withdrawal separate from bank transfers', async () => {
    const normal = open({ ...owner, enterprise_role: undefined })
    const member = open({ ...owner, enterprise_role: 'member' })
    const withdrawal = open(owner, 'subtract')
    for (const view of [normal, member, withdrawal]) {
      expect(view.text()).not.toContain('enterprise.transfer')
    }
    const view = open(owner)
    expect(mocks.get).not.toHaveBeenCalled()
    await view.get('input[type=number]').setValue('2')
    await view.get('form').trigger('submit')
    expect(mocks.updateBalance).toHaveBeenCalledWith(7, 2, 'add', '')
    expect(mocks.post).not.toHaveBeenCalled()
  })

  it('prefills the invoice and keeps the same request through a tab switch and retry', async () => {
    const invoice = { id: 5, revision: 8, title: 'Example Ltd', tax_id: 'TEST123', email: 'finance@example.test' }
    mocks.get.mockResolvedValueOnce({ data: { name: 'Example', bank_credit_percent: 80, profiles: [invoice] } })
    mocks.post.mockRejectedValueOnce(new Error('Connection lost')).mockResolvedValueOnce({ data: { id: 42, invoice_status: 'pending' } })
    const view = open(owner)
    const options = view.findAll('button[aria-pressed]')
    await options[1].trigger('click')
    await flushPromises()
    expect(mocks.get).toHaveBeenCalledWith('/admin/users/7/enterprise')
    const form = view.get('form:not(#balance-form)')
    const inputs = form.findAll('input')
    expect(inputs.map(input => input.element.value)).toEqual(['', '', 'unissued', 'pending', 'issued'])
    await form.get('input[value=pending]').setValue(true)
    expect(form.get('select').text()).toContain(invoice.title)
    expect(form.text()).toContain(invoice.tax_id)
    expect(form.text()).toContain(invoice.email)
    await inputs[0].setValue('12500')
    expect(inputs[1].element.value).toBe('10000')
    await inputs[1].setValue('9900')
    await form.trigger('submit')
    await flushPromises()
    expect(view.emitted('close')).toBeUndefined()
    expect(view.emitted('success')).toHaveLength(1)
    await options[0].trigger('click')
    await options[1].trigger('click')
    expect(mocks.get).toHaveBeenCalledTimes(1)
    expect(inputs[1].element.value).toBe('9900')
    await form.trigger('submit')
    await flushPromises()
    const [first, second] = mocks.post.mock.calls
    expect(first[0]).toBe('/admin/payment/enterprise/bank')
    expect(first[1]).toEqual({ company_id: 7, paid: 12500, credit: 9900, invoice_status: 'pending', profile_id: invoice.id, revision: invoice.revision })
    expect(first[2].headers['Idempotency-Key']).toBeTruthy()
    expect(second).toEqual(first)
    expect(mocks.updateBalance).not.toHaveBeenCalled()
    expect(view.emitted('success')).toHaveLength(2)
    expect(view.emitted('close')).toHaveLength(1)
  })
})

describe('balance operation error feedback', () => {
  it.each([
    [{ message: 'User balance changed; retry' }, 'User balance changed; retry'],
    [{ response: { data: { detail: 'Legacy detail' } } }, 'Legacy detail'],
    [{}, 'common.error'],
  ])('shows the available API error and keeps the dialog open', async (error, message) => {
    mocks.updateBalance.mockRejectedValueOnce(error)
    const w = mount(UserBalanceModal, { props: { show: true, operation: 'add', user: { id: 1, email: 'a@example.com', balance: 5 } as AdminUser },
      global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } } })
    await w.get('input[type="number"]').setValue('1')
    await w.get('form').trigger('submit'); await flushPromises()
    expect(mocks.showError).toHaveBeenCalledWith(message)
    expect(w.emitted('success')).toBeUndefined(); expect(w.emitted('close')).toBeUndefined()
    expect(w.get('button[type="submit"]').attributes('disabled')).toBeUndefined()
  })
})
