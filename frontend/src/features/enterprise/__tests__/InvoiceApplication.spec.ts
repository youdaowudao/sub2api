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

  async function openHistory(admin: boolean, original = 6) {
    const invoice = {
      id: 10, company_id: 1, company: '星河科技', source: original === 6 ? 'bank' as const : 'order' as const, ids: [original], purchase_ref: '',
      title: '星河科技有限公司', tax_id: 'TEST123', email: 'company@example.test', amount: '1000',
      fee: '0', fee_percent: '0', status: admin ? 'pending' as const : 'issued' as const,
      number: admin ? '' : 'DEMO-001', note: '', created_at: '2026-12-27T00:00:00Z', has_pdf: true,
    }
    vi.spyOn(invoices, 'list').mockResolvedValue({ items: [invoice], total: 1, page: 1, page_size: 10, pages: 1 })
    const global = {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
      stubs: { BaseDialog: { template: '<div><slot /></div>' } },
    }
    const view = admin ? mount(FinanceTickets, { global, attachTo: document.body }) : mount(InvoiceHistory, { global })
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
      stubs: { Pagination: true, BaseDialog: { template: '<div><slot /></div>' } },
    } })
    await flushPromises()
    await view.get('input[type=search]').setValue('#42')
    await view.findAll('button').find(button => button.text() === zh.selectOrders)!.trigger('click')
    await flushPromises()
    expect(invoices.payments).toHaveBeenLastCalledWith(expect.objectContaining({ search: '#42', select_all: 'order' }))
    expect(view.text()).toContain('已选 1 笔')
    await view.findAll('button').find(button => button.text() === zh.batchInvoice)!.trigger('click')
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
      stubs: { Pagination: true, BaseDialog: { template: '<div><slot /></div>' } },
    } })
    await flushPromises()
    await view.findAll('button').find(button => button.text() === zh.selectOrders)!.trigger('click')
    await flushPromises()
    expect(view.text()).toContain('已选 12 笔')
    expect(view.text()).toContain('¥72.00')
    await view.findAll('button').find(button => button.text() === zh.batchInvoice)!.trigger('click')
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

  const pendingPayment = { id: 5, paid: 100, net: 100, credit: 100, refund: 0, method: 'alipay', payer: 'member@example.test',
    status: 'COMPLETED', paid_at: '2026-12-27T00:00:00Z', completed_at: '2026-12-27T00:00:00Z', created_at: '2026-12-27T00:00:00Z',
    reference: 'trade', invoice_status: 'pending' as const, invoice_id: 10, number: '' }

  it('opens a company from a direct link without fetching the ticket or company lists', async () => {
    vi.spyOn(invoices, 'list').mockResolvedValue({ items: [], total: 0, page: 1, page_size: 10, pages: 0 })
    const payments = vi.spyOn(invoices, 'payments').mockResolvedValue({ ...preview, company: '星河科技', email: 'company@example.test',
      company_id: 42, active: true, balance: 100, selected: [], items: [], total: 0 })
    const view = mount(FinanceTickets, { props: { companyId: 42 }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    await flushPromises()
    expect(invoices.list).not.toHaveBeenCalled()
    expect(payments).toHaveBeenCalledTimes(1)
    expect(payments).toHaveBeenCalledWith(expect.objectContaining({ company_id: 42 }))
    expect(view.text()).toContain('星河科技')
    await view.findAll('button').find(btn => btn.text() === zh.backToList)!.trigger('click')
    expect(view.emitted('closeCompany')).toHaveLength(1)
    view.unmount()
  })

  it('opens the matching pending request from company payments and returns to the same company', async () => {
    const invoice = { id: 10, company_id: 1, company: '星河科技', source: 'order' as const, ids: [5], purchase_ref: '',
      title: '星河科技有限公司', tax_id: 'TEST123', email: 'company@example.test', amount: '100',
      fee: '6', fee_percent: '6', status: 'pending' as const, number: '', note: '', created_at: '2026-12-27T00:00:00Z' }
    const list = vi.spyOn(invoices, 'list').mockResolvedValue({ items: [{ ...invoice, id: 5 }, invoice], total: 2, page: 1, page_size: 10, pages: 1 })
    const payments = vi.spyOn(invoices, 'payments').mockResolvedValue({ ...preview, company: '星河科技', email: 'company@example.test',
      company_id: 1, active: true, balance: 100, selected: [pendingPayment], items: [pendingPayment], total: 1 })
    const view = mount(FinanceTickets, { props: { companyId: 1 }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    await flushPromises()
    await view.get('table tbody button').trigger('click')
    await flushPromises()
    expect(list).toHaveBeenCalledWith(true, 1, 'pending', '#5')
    expect(payments).toHaveBeenLastCalledWith(expect.objectContaining({ invoice_id: 10, company_id: 1 }))
    expect(view.text()).toContain(zh.completeInvoice)
    await view.findAll('button').find(btn => btn.text() === zh.companyPayments)!.trigger('click')
    await flushPromises()
    expect(payments).toHaveBeenLastCalledWith(expect.objectContaining({ invoice_id: undefined, company_id: 1 }))
    expect(view.emitted('closeCompany')).toBeUndefined()
    view.unmount()
  })

  it('reports a stale request in an issued ticket and refreshes the completed list after handling another payment', async () => {
    const issued = { id: 12, company_id: 1, company: '星河科技', source: 'order' as const, ids: [7], purchase_ref: '',
      title: '星河科技有限公司', tax_id: 'TEST123', email: 'company@example.test', amount: '100',
      fee: '6', fee_percent: '6', status: 'issued' as const, number: '', note: '', created_at: '2026-12-27T00:00:00Z' }
    const pending = { ...issued, status: 'pending' as const, id: 10, ids: [5] }
    const result = { items: [issued], total: 1, page: 1, page_size: 10, pages: 1 }
    const list = vi.spyOn(invoices, 'list').mockResolvedValueOnce({ ...result, items: [], total: 0 })
      .mockResolvedValueOnce(result).mockResolvedValueOnce({ ...result, items: [], total: 0 })
      .mockResolvedValueOnce({ ...result, items: [pending] })
      .mockResolvedValueOnce({ ...result, items: [issued, { ...pending, status: 'issued' }], total: 2 })
    const previous = { ...pendingPayment, id: 7, invoice_id: 12, invoice_status: 'issued' as const }
    const payments = { ...preview, company: '星河科技', email: 'company@example.test',
      company_id: 1, active: true, balance: 100, selected: [previous], items: [pendingPayment, previous], total: 2 }
    vi.spyOn(invoices, 'payments').mockResolvedValueOnce(payments).mockResolvedValue({ ...payments, selected: [pendingPayment] })
    vi.spyOn(invoices, 'issue').mockResolvedValue()
    const view = mount(FinanceTickets, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    const click = async (text: string) => {
      await view.findAll('button').find(btn => btn.text().includes(text))!.trigger('click')
      await flushPromises()
    }
    await flushPromises()
    await click(zh.workStatus.issued)
    await click(zh.details)
    await click(zh.handleInvoice)
    expect(view.get('[role=alert]').text()).toContain(zh.invoiceChanged)
    await click(zh.handleInvoice)
    expect(view.find('[role=alert]').exists()).toBe(false)
    await view.get('form:has(input[type=text])').trigger('submit')
    await flushPromises()
    expect(invoices.issue).toHaveBeenCalledWith(10, '')
    await click(zh.backToList)
    expect(list).toHaveBeenLastCalledWith(true, 1, 'issued', '')
    expect(view.text()).toContain('申请 #10')
    view.unmount()
  })

  it('batches other payments inside the open ticket without including the original payment', async () => {
    const original = pendingPayment
    const other = { ...original, id: 8, invoice_status: 'unissued' as const, invoice_id: 0, paid: 120, net: 120, credit: 120 }
    const bank = { ...other, id: 9, method: 'enterprise_bank' }
    const page = { ...preview, company: '星河科技', email: 'company@example.test', company_id: 1, active: true, balance: 100,
      selected: [original], items: [other, { ...other, id: 7, net: 80, paid: 80, credit: 80 }, { ...other, id: 6, net: 500, paid: 500, credit: 500 }, original, bank], total: 5 }
    const payments = vi.spyOn(invoices, 'payments').mockResolvedValueOnce(page)
      .mockResolvedValueOnce({ ...page, balance: 58, items: page.items.map(row => row.invoice_status === 'unissued' && row.method !== 'enterprise_bank'
        ? { ...row, invoice_status: 'issued' as const, invoice_id: 11 } : row) })
    const apply = vi.spyOn(invoices, 'applyForCompany').mockResolvedValue({ id: 11 })
    const issue = vi.spyOn(invoices, 'issue').mockResolvedValue()
    const view = await openHistory(true, 5)
    try {
      await view.findAll('button').find(button => button.text().includes('办理'))!.trigger('click')
      await flushPromises()
      const tables = view.findAll('table')
      await tables[1].get('tbody button').trigger('click')
      expect(document.activeElement).toBe(view.get('form:has(input[type=text])').element)
      expect(invoices.list).toHaveBeenCalledTimes(1)
      expect(tables[0].find('input[type=checkbox]').exists()).toBe(false)
      expect(tables[1].find('input[aria-label="#5"]').exists()).toBe(false)
      for (const id of [8, 7, 6]) await tables[1].get('input[aria-label="#' + id + '"]').setValue(true)
      expect(tables[1].get('input[aria-label="#9"]').attributes('disabled')).toBeDefined()
      expect(view.text()).toContain('已选 3 笔')
      expect(view.text()).toContain('¥700.00')
      expect(view.text()).toContain('¥42.00')
      await view.findAll('button').find(button => button.text() === '批量开票')!.trigger('click')
      const form = view.get('form:has(input[type=checkbox])')
      await form.get('input[type=checkbox]').setValue(true)
      await form.get('input:not([type=checkbox])').setValue('other-invoice')
      await form.findAll('button').find(btn => btn.text() === zh.cancel)!.trigger('click')
      expect(apply).not.toHaveBeenCalled()
      await view.findAll('button').find(btn => btn.text() === zh.batchInvoice)!.trigger('click')
      const reopened = view.get('form:has(input[type=checkbox])')
      expect(reopened.get('input[type=checkbox]').element).toHaveProperty('checked', false)
      await reopened.get('input[type=checkbox]').setValue(true)
      await reopened.trigger('submit')
      await flushPromises()
      expect(apply).toHaveBeenCalledTimes(1)
      expect(apply).toHaveBeenCalledWith({ company_id: 1, source: 'order', ids: [8, 7, 6], amount: 700,
        fee_percent: '6', fee: 42, profile_id: 5, revision: 1, invoice_status: 'issued', number: '' })
      expect(issue).not.toHaveBeenCalled()
      expect(payments).toHaveBeenCalledTimes(2)
      expect(view.findAll('table')[0].text()).toContain('待开票')
      expect(view.findAll('table')[1].text()).toContain('已开票')
      expect(view.findAll('table')[1].findAll('input[type=checkbox]')).toHaveLength(1)
      expect(view.text()).not.toContain('已选 3 笔')
    } finally {
      view.unmount()
    }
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
      expect(view.findAll('table')[0].find('input[type=checkbox]').exists()).toBe(false)
      expect(view.findAll('table')[1].get('input[aria-label="#7"]').exists()).toBe(true)
      expect(view.text().indexOf(zh.completeInvoice)).toBeLessThan(view.text().indexOf(zh.companyPayments))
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
