import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/enterprise'
import InvoiceApplication from '../InvoiceApplication.vue'
import InvoiceHistory from '../InvoiceHistory.vue'
import FinanceTickets from '../FinanceTickets.vue'
import FinancePayments from '../FinancePayments.vue'
import BankReceipt from '../BankReceipt.vue'
import { invoices, invoiceFee, bankCredit, type InvoiceSource } from '../invoice'
import { apiClient } from '@/api/client'
import type { AdminUser } from '@/types'

vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ showSuccess: vi.fn() }),
  useAuthStore: () => ({ user: { email: 'company@example.test' }, updateFinance: vi.fn(), tickets: { finance: 1 } }),
}))

const preview = {
  balance: '20', fee_percent: '6', multiplier: '1',
  profiles: [{ id: 5, revision: 1, title: '星河科技', tax_id: 'TEST123', email: 'company@example.test' }],
  items: [{ id: 1, reference: 'order-1', method: 'alipay', source: 'order' as const, amount: '1000', time: '2026-12-27T00:00:00Z' }],
}

describe('Invoice application', () => {
  beforeEach(() => {
    vi.restoreAllMocks()
    vi.spyOn(invoices, 'submit').mockResolvedValue({ id: 1 })
  })

  async function open(balance: string, items: InvoiceSource[] = preview.items) {
    vi.spyOn(invoices, 'preview').mockResolvedValue({ ...preview, balance, items })
    const view = mount(InvoiceApplication, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
      stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' }, RouterLink: true },
    } })
    await flushPromises()
    await view.get('input[type=checkbox]').setValue(true)
    return view
  }

  it('shows the missing balance before submission', async () => {
    const view = await open('20')
    expect(view.text()).toContain('还差 ¥40.00')
    expect(view.get('button[type=submit]').attributes('disabled')).toBeDefined()
    await view.get('form').trigger('submit')
    expect(invoices.submit).not.toHaveBeenCalled()
    view.unmount()
  })

  it('submits the selected order and exact charge only once', async () => {
    const view = await open('60')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(invoices.submit).toHaveBeenCalledWith(expect.objectContaining({ ids: [1], amount: 1000, fee: 60, fee_percent: '6', profile_id: 5, revision: 1 }))
    expect(view.emitted('submitted')).toHaveLength(1)
    view.unmount()
  })

  it('selects only the matching payments even when an order and a code have the same ID', async () => {
    const view = await open('20000', [
      ...Array.from({ length: 120 }, (_, index) => ({
        ...preview.items[0], id: index + 1, amount: '10', reference: index < 65 ? 'first' : 'second',
      })),
      { ...preview.items[0], source: 'redeem', reference: 'second', method: '' },
    ])
    await view.get('input[placeholder]').setValue('second')
    expect(view.findAll('input[type=checkbox]')).toHaveLength(56)
    await view.findAll('button').find(button => button.text() === zh.selectOrders)!.trigger('click')
    expect(view.findAll('input[type=checkbox]:checked')).toHaveLength(55)
    expect(view.text()).toContain('已选 55 笔')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(invoices.submit).toHaveBeenCalledWith(expect.objectContaining({
      source: 'order', ids: Array.from({ length: 55 }, (_, i) => 66 + i), amount: 550, fee: 33,
    }))
    view.unmount()
  })

  it('does not round exact fee cents up due to floating point noise', () => {
    expect(invoiceFee(100, { ...preview, fee_percent: '7' })).toBe(7)
    expect(invoiceFee(1.01, preview)).toBe(0.07)
    expect(invoiceFee(1000, { ...preview, multiplier: '0.8' })).toBe(48)
  })

  it('records the amount confirmed by customer service and reuses the same request on retry', async () => {
    const previous = apiClient.defaults.adapter
    const send = vi.fn()
      .mockResolvedValueOnce({ data: { name: 'Test company', bank_credit_percent: 80 }, status: 200, headers: {} })
      .mockRejectedValueOnce(new Error('Connection lost'))
      .mockResolvedValueOnce({ data: { id: 12, invoice_status: 'unissued' }, status: 200, headers: {} })
    apiClient.defaults.adapter = send
    const user = { id: 3, enterprise_role: 'owner', email: 'company@example.test' } as AdminUser
    const view = mount(BankReceipt, { props: { user }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    try {
      await flushPromises()
      const inputs = view.findAll('input')
      expect(send.mock.calls[0][0].url).toBe('/admin/users/3/enterprise')
      expect(inputs).toHaveLength(5)
      expect(view.find('input[type=email]').exists()).toBe(false)
      expect(view.find('input[type=text]').exists()).toBe(false)
      expect(view.get('input[value=unissued]').element).toHaveProperty('checked', true)
      await inputs[0].setValue('12500')
      expect(inputs[1].element.value).toBe('10000')
      await inputs[0].setValue('')
      expect(inputs[1].element.value).toBe('')
      await inputs[0].setValue('12500')
      await view.get('form').trigger('submit')
      await flushPromises()
      await view.get('form').trigger('submit')
      await flushPromises()
      const first = send.mock.calls[1][0]
      const retry = send.mock.calls[2][0]
      expect(JSON.parse(first.data)).toEqual({
        company_id: 3, paid: 12500, credit: 10000,
      })
      expect(first.headers.get('Idempotency-Key')).toBeTruthy()
      expect(retry.headers.get('Idempotency-Key')).toBe(first.headers.get('Idempotency-Key'))
      expect(view.emitted('saved')).toHaveLength(1)
    } finally {
      view.unmount()
      apiClient.defaults.adapter = previous
    }
  })

  it('lets the company apply later without deducting a fee when the balance is negative', async () => {
    const view = await open('-3.20', [{ ...preview.items[0], source: 'bank', id: 42, amount: '12500', method: 'enterprise_bank' }])
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(invoices.submit).toHaveBeenCalledWith(expect.objectContaining({
      source: 'bank', ids: [42], amount: 12500, fee: 0, fee_percent: '0', profile_id: 5,
    }))
    expect(view.text()).not.toContain('还差')
    view.unmount()
  })

  it.each(['', 'INV-042'])('uses the saved profile for an issued receipt with optional number "%s"', async number => {
    const previous = apiClient.defaults.adapter
    const send = vi.fn().mockResolvedValueOnce({ data: { name: '星河科技', bank_credit_percent: 80, profiles: preview.profiles }, status: 200, headers: {} })
      .mockResolvedValueOnce({ data: { id: 42, invoice_status: 'issued', ...(number ? { number } : {}) }, status: 200, headers: {} })
    apiClient.defaults.adapter = send
    const user = { id: 3, enterprise_role: 'owner', email: 'company@example.test' } as AdminUser
    const view = mount(BankReceipt, { props: { user }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    try {
      await flushPromises()
      await view.get('input[type=number]').setValue('12500')
      await view.get('input[value=issued]').setValue(true)
      expect(view.get('select').text()).toContain('星河科技')
      expect(view.text()).toContain('TEST123')
      const input = view.get('input:not([type=number]):not([type=radio])')
      expect(input.attributes('required')).toBeUndefined()
      expect(view.get('button[type=submit]').attributes('disabled')).toBeUndefined()
      if (number) await input.setValue(number)
      await view.get('form').trigger('submit')
      await flushPromises()
      expect(JSON.parse(send.mock.calls[1][0].data)).toEqual({
        company_id: 3, paid: 12500, credit: 10000, invoice_status: 'issued', profile_id: 5, revision: 1, number,
      })
      expect(view.emitted('saved')).toHaveLength(1)
      expect(view.find('[role=alert]').exists()).toBe(false)
    } finally {
      view.unmount()
      apiClient.defaults.adapter = previous
    }
  })

  it('rounds the bank credit to cents', () => {
    expect(bankCredit(1024.35, 90)).toBe(921.92)
    expect(bankCredit(12500, 80)).toBe(10000)
  })

  async function openHistory(admin: boolean) {
    const invoice = {
      id: 10, company_id: 1, company: '星河科技', source: 'bank' as const, ids: [6], purchase_ref: '',
      title: '星河科技有限公司', tax_id: 'TEST123', email: 'company@example.test', amount: '1000',
      fee: '0', fee_percent: '0', status: admin ? 'pending' as const : 'issued' as const,
      number: admin ? '' : 'DEMO-001', note: '', created_at: '2026-12-27T00:00:00Z', has_pdf: true,
    }
    vi.spyOn(invoices, 'list').mockResolvedValue({ items: [invoice], total: 1, page: 1, page_size: 10, pages: 1 })
    const global = {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
      stubs: { BaseDialog: { template: '<div><slot /></div>' } },
    }
    const view = admin ? mount(FinanceTickets, { global }) : mount(InvoiceHistory, { global })
    await flushPromises()
    return view
  }

  it('shows the number and delivery details even for an old invoice with an attachment', async () => {
    const view = await openHistory(false)
    expect(view.text()).toContain('DEMO-001')
    expect(view.text()).toContain('company@example.test')
    expect(view.text()).toContain('客服')
    expect(view.text()).not.toMatch(/PDF|下载/)
    view.unmount()
  })

  it.each([
    { issued: false, number: '' },
    { issued: true, number: '' },
    { issued: true, number: 'INV-42' },
  ])('uses the visible payment filter and locks the issue choice while saving ($issued, "$number")', async ({ issued, number }) => {
    const row = { id: 42, paid: 100, net: 100, credit: 100, refund: 0, method: 'alipay', payer: 'owner@example.test',
      status: 'COMPLETED', paid_at: '2026-12-27T00:00:00Z', completed_at: '2026-12-27T00:00:00Z', created_at: '2026-12-27T00:00:00Z',
      reference: 'trade', invoice_status: 'unissued' as const, invoice_id: 0, number: '' }
    const page = { ...preview, company: '星河科技', email: 'company@example.test', company_id: 3, active: true, balance: 100,
      selected: [], items: [row, { ...row, id: 43 }], total: 2 }
    vi.spyOn(invoices, 'payments').mockResolvedValueOnce(page).mockResolvedValueOnce({ ...page, items: [row], matches: [row], total: 1 })
      .mockResolvedValueOnce({ ...page, items: [], total: 0 })
    let finish!: (result: { id: number }) => void
    vi.spyOn(invoices, 'applyForCompany').mockReturnValue(new Promise(resolve => { finish = resolve }))
    const view = mount(FinancePayments, { props: { companyId: 3, reload: 0, saving: false }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
      stubs: { Pagination: true },
    } })
    await flushPromises()
    await view.get('input[type=search]').setValue('#42')
    await view.findAll('button').find(button => button.text() === zh.selectOrders)!.trigger('click')
    await flushPromises()
    expect(invoices.payments).toHaveBeenLastCalledWith(expect.objectContaining({ search: '#42', select_all: 'order' }))
    expect(view.text()).toContain('已选 1 笔')
    const form = view.get('form:has(input[type=checkbox])')
    if (issued) {
      await form.get('input[type=checkbox]').setValue(true)
      const input = form.get('input:not([type=checkbox])')
      expect(input.attributes('required')).toBeUndefined()
      if (number) await input.setValue(number)
      expect(form.get('button[type=submit]').attributes('disabled')).toBeUndefined()
    }
    await form.trigger('submit')
    expect(form.get('input[type=checkbox]').attributes('disabled')).toBeDefined()
    expect(invoices.applyForCompany).toHaveBeenCalledWith(expect.objectContaining({ ids: [42], fee: 6, invoice_status: issued ? 'issued' : 'pending', number }))
    finish({ id: 46 })
    await flushPromises()
    expect(view.emitted('submitted')).toEqual([[issued]])
    view.unmount()
  })

  it('selects matching payments across pages and submits one combined invoice', async () => {
    const row = { id: 20, paid: 100, net: 100, credit: 100, refund: 0, method: 'alipay', payer: 'owner@example.test',
      status: 'COMPLETED', paid_at: '2026-12-27T00:00:00Z', completed_at: '2026-12-27T00:00:00Z', created_at: '2026-12-27T00:00:00Z',
      reference: 'trade', invoice_status: 'unissued' as const, invoice_id: 0, number: '' }
    const page = { ...preview, company: '星河科技', email: 'company@example.test', company_id: 3, active: true, balance: 100,
      selected: [], items: [row], total: 12 }
    const matches = Array.from({ length: 12 }, (_, i) => ({ id: 20 + i, method: 'alipay', net: 100 }))
    vi.spyOn(invoices, 'payments').mockResolvedValueOnce(page).mockResolvedValueOnce({ ...page, matches })
      .mockResolvedValueOnce({ ...page, items: [], total: 0 })
    vi.spyOn(invoices, 'applyForCompany').mockResolvedValue({ id: 32 })
    const view = mount(FinancePayments, { props: { companyId: 3, reload: 0, saving: false }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
      stubs: { Pagination: true },
    } })
    await flushPromises()
    await view.findAll('button').find(button => button.text() === zh.selectOrders)!.trigger('click')
    await flushPromises()
    expect(view.text()).toContain('已选 12 笔')
    expect(view.text()).toContain('¥72.00')
    await view.get('form:has(input[type=checkbox])').trigger('submit')
    await flushPromises()
    expect(invoices.applyForCompany).toHaveBeenCalledWith({
      company_id: 3, source: 'order', ids: matches.map(item => item.id), amount: 1200, fee_percent: '6', fee: 72,
      profile_id: 5, revision: 1, invoice_status: 'pending', number: '',
    })
    expect(view.emitted('submitted')).toEqual([[false]])
    expect(view.text()).not.toContain('已选 12 笔')
    view.unmount()
  })

  it.each(['', '123'])('completes a finance ticket with optional invoice number "%s"', async number => {
    let finish!: () => void
    const send = vi.fn().mockImplementation(() => new Promise(resolve => {
      finish = () => resolve({ data: null, status: 200, headers: {} })
    }))
    const previous = apiClient.defaults.adapter
    apiClient.defaults.adapter = send
    const view = await openHistory(true)
    try {
      const row = { id: 6, paid: 1000, net: 1000, credit: 800, refund: 0, method: 'enterprise_bank', payer: '',
        status: 'COMPLETED', paid_at: '2026-12-27T00:00:00Z', completed_at: '2026-12-27T00:00:00Z', created_at: '2026-12-27T00:00:00Z',
        reference: '', invoice_status: 'pending' as const, invoice_id: 10, number: '' }
      const payments = { ...preview, company: '星河科技', email: 'company@example.test', company_id: 1, active: true, balance: 50,
        selected: [row], items: [{ ...row, id: 7, invoice_status: 'unissued' as const, invoice_id: 0 }], total: 11 }
      const fetchPayments = vi.spyOn(invoices, 'payments').mockResolvedValueOnce(payments).mockResolvedValueOnce({
        ...payments, selected: [{ ...row, invoice_status: 'issued', number }],
      })
      await view.findAll('button').find(button => button.text().includes('办理'))!.trigger('click')
      await flushPromises()
      expect(view.text()).toContain('本次申请的付款')
      expect(view.text()).toContain('公司付款记录')
      expect(view.text()).toContain('未开票')
      expect(view.find('input[type=checkbox]').exists()).toBe(false)
      expect(view.find('input[type=file]').exists()).toBe(false)
      expect(view.text()).not.toContain('PDF')
      const form = view.get('form:has(input[type=text])')
      expect(form.get('input').attributes('required')).toBeUndefined()
      expect(form.get('button[type=submit]').attributes('disabled')).toBeUndefined()
      if (number) await form.get('input').setValue(number)
      await form.trigger('submit')
      await flushPromises()
      const next = view.get('nav[aria-label="Pagination"] button:last-child')
      await next.trigger('click')
      expect(fetchPayments).toHaveBeenCalledTimes(1)
      finish()
      await flushPromises()
      expect(fetchPayments).toHaveBeenCalledTimes(2)
      const [config] = send.mock.calls[0]
      expect(config.url).toBe('/admin/payment/enterprise/invoices/10/issue')
      expect(config.headers.get('Content-Type')).toContain('application/json')
      expect(JSON.parse(config.data)).toEqual({ number })
      expect(view.text()).toContain('已开票')
      expect(view.text()).toContain('未开票')
      if (number) expect(view.text()).toContain(number)
      else expect(view.text()).not.toContain(zh.invoiceNumber)
    } finally {
      view.unmount()
      apiClient.defaults.adapter = previous
    }
  })
})
