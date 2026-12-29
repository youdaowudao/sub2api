import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/enterprise'
import InvoiceApplication from '../InvoiceApplication.vue'
import InvoiceHistory from '../InvoiceHistory.vue'
import FinancePanel from '../FinancePanel.vue'
import { enterprise } from '../api'
import FinanceTickets from '../FinanceTickets.vue'
import FinancePayments from '../FinancePayments.vue'
import BankReceipt from '../BankReceipt.vue'
import { invoices, invoiceFee, bankCredit, feeShare, type InvoiceSource } from '../invoice'
import { apiClient } from '@/api/client'
import type { AdminUser } from '@/types'

vi.mock('vue-router', async importOriginal => ({
  ...await importOriginal<typeof import('vue-router')>(),
  useRoute: () => ({ query: {} }), useRouter: () => ({ replace: vi.fn() }),
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
const ticketStore = vi.hoisted(() => ({
  tickets: { finance: 1 },
  updateFinance: vi.fn((count: number) => { ticketStore.tickets.finance = count }),
}))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ showSuccess: vi.fn() }),
  useAuthStore: () => ({ user: { email: 'company@example.test' }, ...ticketStore }),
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
    expect(feeShare('0.01', '0.02', 1)).toBe(0.01)
    expect(feeShare('0.19', '3.03', 101)).toBe(0.07)
    expect(feeShare('0.19', '3.03', 202)).toBe(0.13)
    expect(feeShare('11520.02160001', '160000.01', 15558369)).toBe(11202.04598369)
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
    expect(view.text()).toContain('免开票费 ¥0.00')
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
      expect(view.text()).toContain('实收 ¥12500.00 · 到账 ¥10000.00 · 免开票费 ¥0.00')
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
    const input = view.get('input[type=text]')
    expect(input.attributes('required')).toBeUndefined()
    if (number) await input.setValue(number)
    const btn = (label: string) => view.findAll('button').find(button => button.text() === label)!
    expect(btn(zh.queueInvoice).attributes('disabled') !== undefined).toBe(!!number)
    expect(view.text()).toContain('提交时从公司余额扣 ¥6.00')
    await btn(issued ? zh.directInvoice : zh.queueInvoice).trigger('click')
    expect(input.attributes('disabled')).toBeDefined()
    expect(btn(zh.directInvoice).attributes('disabled')).toBeDefined()
    expect(btn(zh.queueInvoice).attributes('disabled')).toBeDefined()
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
    await view.findAll('button').find(button => button.text() === zh.queueInvoice)!.trigger('click')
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

  it('finds an issued payment from the default finance search and keeps the query when filtering by status', async () => {
    const item = { id: 6, company_id: 1, company: '星河科技', source: 'order' as const, ids: [4, 6, 7, 8], purchase_ref: '',
      title: '星河科技有限公司', tax_id: 'TEST123', email: 'company@example.test', amount: '900',
      fee: '54', fee_percent: '6', status: 'issued' as const, number: 'INV-6', note: '', created_at: '2026-12-27T00:00:00Z' }
    const result = { items: [item], total: 1, page: 1, page_size: 10, pages: 1 }
    const list = vi.spyOn(invoices, 'list').mockResolvedValueOnce({ ...result, items: [], total: 0 }).mockResolvedValue(result)
    const view = mount(FinanceTickets, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    await flushPromises()
    await view.get('input[type=search]').setValue('#4')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(true, 1, 'all', '#4')
    expect(view.text()).toContain('已开票')
    expect(view.text()).toContain('查看详情')
    expect(view.text()).toContain('#4')
    await view.findAll('button').find(button => button.text() === zh.workStatus.issued)!.trigger('click')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(true, 1, 'issued', '#4')
    expect(view.get('input[type=search]').element).toHaveProperty('value', '#4')
    await view.get('input[type=search]').setValue('INV-6')
    await view.get('form').trigger('submit')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(true, 1, 'issued', 'INV-6')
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
    await view.get('input[type=search]').setValue('#5')
    await view.get('select').setValue('pending')
    await flushPromises()
    await view.get('table tbody button').trigger('click')
    await flushPromises()
    expect(list).toHaveBeenCalledWith(true, 1, 'all', '申请 #10')
    expect(payments).toHaveBeenLastCalledWith(expect.objectContaining({ invoice_id: 10, company_id: 1 }))
    expect(view.text()).toContain('完成全部开票')
    expect(view.findAll('button').filter(btn => btn.text() === zh.companyPayments)).toHaveLength(1)
    await view.findAll('button').find(btn => btn.text() === zh.companyPayments)!.trigger('click')
    expect(view.text()).toContain('申请 #10')
    expect(payments).toHaveBeenCalledTimes(3)
    await view.findAll('button').find(btn => btn.text() === zh.backToPayments)!.trigger('click')
    await flushPromises()
    expect(payments).toHaveBeenLastCalledWith(expect.objectContaining({ invoice_id: undefined, company_id: 1, status: 'pending', search: '#5' }))
    expect(view.get('input[type=search]').element).toHaveProperty('value', '#5')
    expect(view.emitted('closeCompany')).toBeUndefined()
    view.unmount()
  })

  it('can still find the remaining payments after processing the only pending payment on the last page', async () => {
    const other = Array.from({ length: 10 }, (_, index) => ({ ...pendingPayment, id: index + 11, invoice_id: index + 20 }))
    const result = { ...preview, company: '星河科技', email: 'company@example.test',
      company_id: 1, active: true, balance: 100, selected: [pendingPayment], items: other, total: 11 }
    const payments = vi.spyOn(invoices, 'payments')
      .mockResolvedValue(result)
      .mockResolvedValueOnce(result).mockResolvedValueOnce(result)
      .mockResolvedValueOnce({ ...result, items: [pendingPayment] })
      .mockResolvedValueOnce({ ...result, items: [pendingPayment] })
      .mockResolvedValueOnce({ ...result, selected: [{ ...pendingPayment, invoice_status: 'issued' }], total: 10 })
      .mockResolvedValueOnce({ ...result, items: [], total: 10 })
      .mockResolvedValueOnce({ ...result, total: 10 })
    vi.spyOn(invoices, 'list').mockResolvedValue({ items: [{ id: 10, company_id: 1, company: result.company, source: 'order', ids: [5],
      purchase_ref: '', title: '星河科技有限公司', tax_id: 'TEST123', email: result.email, amount: '100', fee: '6', fee_percent: '6',
      status: 'pending', number: '', note: '', created_at: pendingPayment.created_at }], total: 1, page: 1, page_size: 10, pages: 1 })
    vi.spyOn(invoices, 'issue').mockResolvedValue()
    const view = mount(FinanceTickets, { props: { companyId: 1 }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    const click = async (label: string) => {
      await view.findAll('button').find(btn => btn.text().includes(label))!.trigger('click')
      await flushPromises()
    }
    await flushPromises()
    await view.get('select').setValue('pending')
    await flushPromises()
    await click('2')
    expect(payments).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2, status: 'pending' }))
    await click(zh.handleInvoice)
    await click('完成全部开票')
    await click(zh.backToPayments)
    expect(view.text()).not.toContain(zh.noMatchingPayments)
    expect(view.text()).toContain('仍有 10 笔匹配的付款')
    await click('返回第一页')
    expect(payments).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, status: 'pending' }))
    expect(view.findAll('table tbody tr')).toHaveLength(10)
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
    const previous = { ...pendingPayment, id: 7, invoice_id: 12, invoice_status: 'issued' as const,
      charge: { fee: '6', rate: '6', count: 1, refunded: '0' } }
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
    await click(zh.viewInvoice)
    await click(zh.companyPayments)
    expect(view.text()).toContain('开票费已扣 ¥6.00（6%）')
    expect(view.text()).toContain('已开票 · 查看详情')
    await click(zh.handleInvoice)
    expect(view.get('[role=alert]').text()).toContain(zh.invoiceChanged)
    await click(zh.handleInvoice)
    expect(view.find('[role=alert]').exists()).toBe(false)
    await click('完成全部开票')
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
      expect(view.get('table input[aria-label="#5"]').element).toHaveProperty('checked', true)
      const click = async (label: string) => {
        await view.findAll('button').find(btn => btn.text() === label)!.trigger('click')
        await flushPromises()
      }
      await click(zh.companyPayments)
      await view.get('tbody button').trigger('click')
      await flushPromises()
      expect(document.activeElement).toBe(view.get('section[tabindex="-1"]').element)
      expect(invoices.list).toHaveBeenCalledTimes(1)
      await click(zh.companyPayments)
      const table = view.get('table')
      expect(table.find('input[aria-label="#5"]').exists()).toBe(false)
      for (const id of [8, 7, 6]) await table.get('input[aria-label="#' + id + '"]').setValue(true)
      expect(table.get('input[aria-label="#9"]').attributes('disabled')).toBeDefined()
      expect(view.text()).toContain('已选 3 笔')
      expect(view.text()).toContain('¥700.00')
      expect(view.text()).toContain('¥42.00')
      await click(zh.batchInvoice)
      await view.get('input[type=text]').setValue('other-invoice')
      await click(zh.cancel)
      expect(apply).not.toHaveBeenCalled()
      await click(zh.batchInvoice)
      expect(view.get('input[type=text]').element).toHaveProperty('value', '')
      await click(zh.directInvoice)
      expect(apply).toHaveBeenCalledTimes(1)
      expect(apply).toHaveBeenCalledWith({ company_id: 1, source: 'order', ids: [8, 7, 6], amount: 700,
        fee_percent: '6', fee: 42, profile_id: 5, revision: 1, invoice_status: 'issued', number: '' })
      expect(issue).not.toHaveBeenCalled()
      expect(payments).toHaveBeenCalledTimes(2)
      expect(view.get('table').text()).toContain('已开票')
      expect(view.get('table').findAll('input[type=checkbox]')).toHaveLength(1)
      await click(zh.requestPayments + ' · 待开 1 笔')
      expect(view.get('table').text()).toContain('待开票')
      expect(view.text()).not.toContain('已选 3 笔')
    } finally {
      view.unmount()
    }
  })

  it('shows the actual wallet precision and application number for both invoice ledger entries', async () => {
    vi.spyOn(enterprise, 'finance').mockResolvedValue({
      name: '星河科技', balance: 10, frozen: 0, cost: 0, income: 0, refunds: 0, invoice_fees: 0.488, unknown: 0,
      cutoff: pendingPayment.created_at, total: 2,
      items: [['invoiceCharge', -0.976], ['invoiceReturn', 0.488]].map(([kind, amount]) => ({
        id: 6, time: pendingPayment.created_at, kind, amount, paid: null, bonus: null, fee: null, currency: 'CNY', operator: null,
      })),
    } as Awaited<ReturnType<typeof enterprise.finance>>)
    const view = mount(FinancePanel, { props: { period: 'month' }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
      stubs: { RouterLink: true, DataTable: { props: ['data', 'columns'], template: '<div v-for="row in data"><slot name="cell-kind" :row="row" />{{ columns[4].formatter(row.amount, row) }}</div>' } },
    } })
    await flushPromises()
    expect(view.text()).toContain('开票扣费 · 申请 #6-¥0.976')
    expect(view.text()).toContain('开票退费 · 申请 #6¥0.488')
    expect(view.text()).toContain('开票费净扣¥0.488')
    view.unmount()
  })

  it.each(['issue', 'reject', 'issue-offline', 'reject-offline', 'return-to-list', 'parallel', 'filtered', 'new-application', 'filtered-parallel'])('keeps one request when issuing selected payments, then handles the remainder (%s)', async action => {
    const invoice = {
      id: 6, company_id: 1, company: '星河科技', source: 'order' as const, ids: [4, 6, 7, 8], purchase_ref: '',
      title: '星河科技有限公司', tax_id: 'TEST123', email: 'company@example.test', amount: '900',
      fee: '54', fee_percent: '6', status: 'pending' as const, number: '', note: '', created_at: '2026-12-27T00:00:00Z',
    }
    const original = invoice.ids.map((id, i) => {
      const amount = [200, 500, 80, 120][i]
      return { ...pendingPayment, id, invoice_id: 6, paid: amount, credit: amount, net: amount }
    })
    const payment = { ...preview, progress: { status: 'pending' as const, number: '', note: '', remaining_ids: invoice.ids,
      issued_amount: '0', refundable_fee: '54', refunded_fee: '0', batches: [] }, company: '星河科技', email: 'company@example.test', company_id: 1,
      active: true, balance: 100, selected: original, items: original, total: 4 }
    const batch = { ids: [4, 6], number: 'B1', amount: '700', time: invoice.created_at }
    const progress = { status: 'pending' as const, number: '', note: '', remaining_ids: [7, 8],
      issued_amount: '700', refundable_fee: '12', refunded_fee: '0', batches: [batch] }
    const issued = original.map(row => batch.ids.includes(row.id) ? { ...row, invoice_status: 'issued' as const, number: 'B1' } : row)
    const rejected = action.startsWith('reject')
    const offline = action.endsWith('offline')
    const returned = '12'
    const end = rejected ? { ...progress, status: 'issued' as const, refunded_fee: returned, note: '取消' } :
      { ...progress, status: 'issued' as const, remaining_ids: [], issued_amount: '900',
        batches: [batch, { ...batch, amount: '200', number: '', ids: [7, 8] }] }
    const last = issued.map(row => batch.ids.includes(row.id) ? row : { ...row, invoice_status: rejected ? 'rejected' as const : 'issued' as const })
    const concurrent = action === 'parallel' || action === 'filtered-parallel'
    const filtered = action.startsWith('filtered')
    const items = concurrent || filtered ? [invoice, { ...invoice, id: 9 }] : [invoice]
    const listing = vi.spyOn(invoices, 'list').mockResolvedValue({ items, total: items.length, page: 1, page_size: 10, pages: 1 })
    if (filtered) listing.mockResolvedValueOnce({ items, total: 2, page: 1, page_size: 10, pages: 1 })
      .mockResolvedValueOnce({ items: [invoice], total: 1, page: 1, page_size: 10, pages: 1 })
    vi.spyOn(invoices, 'payments').mockResolvedValueOnce(payment)
      .mockResolvedValueOnce(concurrent ? { ...payment, selected: last, items: last, progress: end } : { ...payment, selected: issued, items: issued, progress })
      .mockResolvedValue({ ...payment, selected: last, items: last, progress: end })
    if (offline) vi.mocked(invoices.payments).mockRejectedValueOnce(new Error('网络中断'))
    const issue = vi.spyOn(invoices, 'issue').mockResolvedValue()
    const reject = vi.spyOn(invoices, 'reject').mockResolvedValue()
    const view = mount(FinanceTickets, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    const click = async (label: string) => {
      await view.findAll('button').find(btn => btn.text().includes(label))!.trigger('click')
      await flushPromises()
    }
    await flushPromises()
    expect(view.text()).toContain('开票费已从公司余额扣除 ¥54.00')
    if (filtered) {
      await view.get('input[type=search]').setValue('#6')
      await view.get('form').trigger('submit')
      await flushPromises()
      await view.get('input[type=search]').setValue('')
    }
    await click(zh.handleInvoice)
    expect(view.findAll('input:checked')).toHaveLength(0)
    const columns = view.get('table').findAll('th').map(th => th.text())
    const firstRow = view.get('table tbody tr').findAll('td').map(td => td.text())
    expect(firstRow[columns.indexOf(zh.paid)]).toContain('¥200.00')
    expect(firstRow[columns.indexOf(zh.credit)]).toContain('¥200.00')
    expect(firstRow[columns.indexOf(zh.refunded)]).toContain('¥0.00')
    expect(firstRow[columns.indexOf(zh.paymentDetails)]).toContain('已收款')
    expect(firstRow[columns.indexOf(zh.invoice)]).toContain('单次已扣 ¥54.00')
    expect(firstRow[columns.indexOf(zh.paymentTime)]).toContain('2026')
    await view.get('input[aria-label="#4"]').setValue(true)
    await view.get('input[aria-label="#6"]').setValue(true)
    await view.get('input[type=text]').setValue('B1')
    expect(view.text()).toContain('本次再扣 ¥0')
    expect(view.text()).toContain('本次对应 ¥42.00')
    expect(view.text()).toContain('余单可退 ¥12.00')
    expect(view.get('table tbody tr').text()).toContain('对应开票费 ¥12.00')
    expect(view.text()).toContain('剩余 2 笔 · ¥200.00')
    await click(zh.companyPayments)
    expect(view.findAll('table')).toHaveLength(1)
    await click(zh.requestPayments + ' · 待开 4 笔')
    expect(view.get('input[type=text]').element).toHaveProperty('value', 'B1')
    if (concurrent) ticketStore.tickets.finance = 1
    if (action === 'new-application') ticketStore.tickets.finance = 2
    await click('标记 2 笔已开票 · ¥700.00')
    expect(issue).toHaveBeenCalledWith(6, 'B1', [4, 6], [4, 6, 7, 8])
    if (concurrent) {
      expect(view.text()).toContain('第 2 批')
      await click(zh.backToList)
      expect(invoices.list).toHaveBeenCalledTimes(filtered ? 2 : 1)
      if (filtered) {
        expect(view.text()).toContain('申请 #6')
        expect(view.text()).toContain('已开票')
      } else {
        expect(view.text()).not.toContain('申请 #6')
        expect(view.text()).toContain('申请 #9')
      }
      expect(ticketStore.tickets.finance).toBe(1)
      view.unmount()
      return
    }
    expect(view.text()).toContain('部分开票')
    expect(view.text()).toContain('已开对应 ¥42.00 · 余单可退 ¥12.00')
    expect(view.text()).toContain('本批对应开票费 ¥42.00')
    expect(view.text()).toContain('待开 2 笔 · ¥200.00')
    expect(view.findAll('input:checked')).toHaveLength(0)
    expect(view.findAll('input[type=checkbox]')).toHaveLength(2)
    expect(view.get('input[type=text]').element).toHaveProperty('value', '')
    if (action === 'return-to-list') {
      await click(zh.backToList)
      expect(invoices.list).toHaveBeenCalledTimes(1)
      expect(view.text()).toContain('待开 2 笔 · ¥200.00')
      expect(view.text()).toContain('开票费已从公司余额扣除 ¥54.00')
      view.unmount()
      return
    }
    await view.get('input[aria-label="#7"]').setValue(true)
    if (rejected) {
      await click('驳回全部余单')
      expect(view.text()).toContain('#7, #8')
      expect(view.text()).toContain('退回公司余额 ¥' + returned + '.00')
      expect(view.get('input[aria-label="#7"]').attributes('disabled')).toBeDefined()
      await view.get('input[type=text]').setValue('取消')
      await click('确认驳回这 2 笔')
      expect(reject).toHaveBeenCalledWith(6, '取消', [7, 8])
      if (!offline) expect(view.text()).not.toContain('可重新申请')
      if (!offline) expect(view.text()).toContain('实收开票费 ¥42.00 · 已退 ¥12.00')
    } else {
      await click('全选待开')
      await click('完成全部开票 · 2 笔 · ¥200.00')
      expect(issue).toHaveBeenLastCalledWith(6, '', [7, 8], [7, 8])
      if (!offline) expect(view.text()).toContain('第 2 批')
    }
    expect(view.findAll('input[type=checkbox]')).toHaveLength(0)
    if (offline) {
      expect(view.text()).toContain('网络中断')
      expect(view.text()).not.toContain('部分已开，余单已驳回')
      expect(view.text()).not.toContain('已退 ¥0.00')
      await click(zh.refresh)
      expect(view.text()).toContain(rejected ? '实收开票费 ¥42.00 · 已退 ¥12.00' : '第 2 批')
    }
    expect(view.text()).toContain('第 1 批')
    await click(zh.backToList)
    expect(invoices.list).toHaveBeenCalledTimes(filtered ? 2 : 1)
    if (filtered || action === 'new-application') expect(ticketStore.tickets.finance).toBe(1)
    if (filtered) {
      expect(view.text()).toContain('申请 #6')
      expect(view.text()).toContain('已开票')
    } else expect(view.text()).not.toContain('申请 #6')
    view.unmount()
  })

  it('keeps the one-cent charge when only one of two one-cent payments is issued', async () => {
    const invoice = { id: 6, company_id: 1, company: '星河科技', source: 'order' as const, ids: [4, 6], purchase_ref: '',
      title: '星河科技有限公司', tax_id: 'TEST123', email: 'company@example.test', amount: '0.02',
      fee: '0.01', fee_percent: '6', status: 'pending' as const, number: '', note: '', created_at: pendingPayment.created_at }
    const rows = invoice.ids.map(id => ({ ...pendingPayment, id, invoice_id: 6, net: 0.01, paid: 0.01, credit: 0.01 }))
    const progress = { status: 'pending' as const, number: '', note: '', remaining_ids: [6],
      issued_amount: '0.01', refundable_fee: '0', refunded_fee: '0',
      batches: [{ ids: [4], number: '', time: invoice.created_at, amount: '0.01' }] }
    const payment = { ...preview, company: invoice.company, email: invoice.email, company_id: 1, active: true, balance: 100,
      selected: [{ ...rows[0], invoice_status: 'issued' as const }, rows[1]], items: rows, total: 2, progress }
    vi.spyOn(invoices, 'list').mockResolvedValue({ items: [invoice], total: 1, page: 1, page_size: 10, pages: 1 })
    vi.spyOn(invoices, 'payments').mockResolvedValueOnce(payment).mockResolvedValue({
      ...payment, selected: [payment.selected[0], { ...rows[1], invoice_status: 'rejected' as const }],
      progress: { ...progress, status: 'issued', note: '取消' },
    })
    const reject = vi.spyOn(invoices, 'reject').mockResolvedValue()
    const view = mount(FinanceTickets, { global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
    } })
    const click = async (label: string) => {
      await view.findAll('button').find(btn => btn.text().includes(label))!.trigger('click')
      await flushPromises()
    }
    await flushPromises()
    await click(zh.handleInvoice)
    expect(view.text()).toContain('已开对应 ¥0.01 · 余单可退 ¥0.00')
    expect(view.text()).toContain('本批对应开票费 ¥0.01')
    await click('驳回全部余单')
    await view.get('input[type=text]').setValue('取消')
    await click('确认驳回这 1 笔')
    expect(reject).toHaveBeenCalledWith(6, '取消', [6])
    expect(view.text()).not.toContain('已退费')
    expect(view.text()).toContain('退费 ¥0.00')
    view.unmount()
  })

  it.each(['partial', 'last', 'whole', 'direct', 'bank', 'rejected', 'filtered', 'reopen', 'reissue', 'early-return'])('undoes only the confirmed issue and updates both payment views (%s)', async kind => {
    ticketStore.tickets.finance = 1
    const direct = kind === 'direct' || kind === 'bank' || kind === 'filtered'
    const split = ['partial', 'last', 'rejected'].includes(kind)
    const partial = kind === 'partial'
    const rejected = kind === 'rejected'
    const bank = kind === 'bank'
    const time = '2026-12-29T18:05:45.123456Z'
    const ids = split ? [4, 6, 7, 8] : [4]
    const amount = split ? '900' : '200'
    const fee = bank ? '0' : split ? '54' : '12'
    const first = { id: 20, ids: [4], amount: '200', time, number: 'A' }
    const second = { id: 21, ids: partial || rejected ? [6] : [6, 7, 8], amount: partial || rejected ? '500' : '700', time, number: 'B' }
    const progress = {
      status: partial ? 'pending' as const : 'issued' as const, number: split ? '' : 'A', note: rejected ? '退回' : '',
      remaining_ids: partial || rejected ? [7, 8] : [], issued_amount: partial || rejected ? '700' : amount,
      refundable_fee: partial ? '12' : '0', refunded_fee: rejected ? '12' : '0', batches: split ? [first, second] : [],
      reviewed_at: partial ? null : time, direct, can_undo: !rejected,
    }
    const invoice = { id: 6, company_id: 1, company: '星河科技', source: bank ? 'bank' as const : 'order' as const, ids,
      purchase_ref: '', title: '星河科技有限公司', tax_id: 'TEST123', email: 'company@example.test', amount, fee,
      fee_percent: bank ? '0' : '6', status: progress.status, number: progress.number, note: progress.note, created_at: time, progress }
    const rows = ids.map((id, i) => {
      const paid = [200, 500, 80, 120][i]
      const pending = progress.remaining_ids.includes(id)
      return { ...pendingPayment, invoice_id: 6, id, paid, credit: bank ? 160 : paid, net: paid,
        method: bank ? 'enterprise_bank' : 'alipay', number: pending ? '' : i ? 'B' : 'A',
        invoice_status: pending ? (rejected ? 'rejected' as const : 'pending' as const) : 'issued' as const }
    })
    const pendingProgress = { ...progress, status: 'pending' as const, number: '', can_undo: false, reviewed_at: null,
      remaining_ids: ids, issued_amount: '0', refundable_fee: fee }
    const pendingInvoice = { ...invoice, status: 'pending' as const, number: '', progress: pendingProgress }
    const reissue = kind === 'reissue' || kind === 'early-return'
    const inQueue = partial || kind === 'reopen' || reissue
    const listing = { items: [inQueue && !partial ? pendingInvoice : invoice], total: 1, page: 1, page_size: 10, pages: 1 }
    const list = vi.spyOn(invoices, 'list').mockResolvedValue(listing)
    if (reissue) {
      const firstPage = { ...listing, items: Array.from({ length: 10 }, (_, i) => ({ ...pendingInvoice, id: i + 7 })), total: 11, pages: 2 }
      list.mockImplementation(async (admin, page) => {
        if (!admin) return listing
        const afterReissue = list.mock.calls.length >= 3
        if (page === 1) return { ...firstPage, total: afterReissue ? 10 : 11 }
        if (afterReissue) return { ...listing, items: [], total: 0 }
        return { ...listing, total: 11, page: 2, pages: 2 }
      })
    }
    const payments = vi.spyOn(invoices, 'payments').mockImplementation(async () => ({
      ...preview, company: invoice.company, email: invoice.email, company_id: 1, active: true, balance: 100,
      selected: rows.map(row => ({ ...row })), items: rows.map(row => ({ ...row })), total: rows.length, progress: { ...progress },
    }))
    if (kind === 'reopen' || reissue) {
      payments.mockResolvedValueOnce({ ...preview, company: invoice.company, email: invoice.email, company_id: 1, active: true,
        balance: 100, selected: [{ ...rows[0], invoice_status: 'pending', number: '' }], items: [], total: 1, progress: pendingProgress })
      vi.spyOn(invoices, 'issue').mockResolvedValue()
    }
    const undo = vi.spyOn(invoices, 'undo').mockResolvedValue({
      progress: { ...progress, status: direct ? 'rejected' : 'pending', reviewed_at: direct ? time : null,
        can_undo: split, direct: false, cancelled: direct, number: '', note: direct ? '管理员撤销直接开票' : '',
        remaining_ids: split ? [6, 7, 8] : ids, issued_amount: split ? '200' : '0',
        refundable_fee: direct ? '0' : split ? '42' : fee, refunded_fee: direct ? fee : '0', batches: split ? [first] : [] },
      balance: direct && !bank ? 112 : undefined,
    })
    const global = {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh, common: { cancel: '取消' } } } })],
      stubs: { BaseDialog: { props: ['show', 'title'], template: '<div v-if="show" role="dialog">{{ title }}<slot /><slot name="footer" /></div>' } },
    }
    const history = mount(InvoiceHistory, { global })
    await flushPromises()
    expect(history.text()).not.toContain('撤销第')
    expect(history.text()).not.toContain(zh.undoIssue)
    expect(history.text()).not.toContain(zh.undoDirect)
    history.unmount()
    list.mockClear()
    const view = mount(FinanceTickets, { global })
    const click = async (label: string) => {
      const button = view.findAll('button').find(btn => btn.text() === label)
      expect(button, label).toBeDefined()
      await button!.trigger('click')
      await flushPromises()
    }
    await flushPromises()
    if (reissue) await click('2')
    if (!inQueue) await click(zh.workStatus.issued)
    await view.findAll('button').find(btn => btn.text().includes(inQueue ? zh.handleInvoice : zh.viewInvoice))!.trigger('click')
    await flushPromises()
    if (kind === 'reopen' || reissue) {
      await view.get('input[type=text]').setValue('A')
      await click('完成全部开票 · 1 笔 · ¥200.00')
      expect(invoices.issue).toHaveBeenCalledWith(6, 'A')
      expect(ticketStore.tickets.finance).toBe(reissue ? 10 : 0)
    }
    if (kind === 'filtered') {
      await click(zh.companyPayments)
      let finish!: () => void
      const same = await payments.mock.results[0].value
      payments.mockImplementationOnce(() => new Promise(resolve => { finish = () => resolve(same) }))
      await view.get('select').setValue('issued')
      expect(view.text()).not.toContain(zh.undoDirect)
      finish()
      await flushPromises()
      payments.mockResolvedValueOnce({ ...same, items: [], total: 0, progress: { ...progress, status: 'rejected',
        cancelled: true, direct: false, can_undo: false, number: '', refunded_fee: fee, remaining_ids: ids, issued_amount: '0' } })
    }
    if (rejected) {
      expect(view.text()).not.toContain('撤销第')
      view.unmount()
      return
    }
    const label = split ? '撤销第 2 批' : direct ? zh.undoDirect : zh.undoIssue
    expect(view.text()).not.toContain('撤销第 1 批')
    await click(label)
    const dialog = view.get('[role=dialog]')
    expect(dialog.text()).toContain(split ? '#6' : '#4')
    expect(dialog.text()).toContain(split ? 'B' : 'A')
    expect(dialog.text()).toContain(direct ? (bank ? '已到账的充值保留' : '退回公司余额') : '原开票费保留')
    await click('取消')
    expect(undo).not.toHaveBeenCalled()
    await click(label)
    await click(direct && !bank ? '确认撤销并退费 ¥12.00' : '确认撤销')
    expect(undo).toHaveBeenCalledTimes(1)
    expect(undo).toHaveBeenCalledWith(6, split ? { batch_id: 21, remaining_ids: progress.remaining_ids, direct: false }
      : { reviewed_at: time, direct })
    expect(payments).toHaveBeenCalledTimes(reissue || kind === 'reopen' || kind === 'filtered' ? 2 : 1)
    expect(ticketStore.tickets.finance).toBe(reissue ? 11 : inQueue || direct ? 1 : 2)
    expect(view.findAll('table tbody input[type=checkbox]')).toHaveLength(direct ? 0 : split ? 3 : 1)
    expect(view.findAll('table tbody input:checked')).toHaveLength(kind === 'whole' || kind === 'reopen' || reissue ? 1 : 0)
    if (kind === 'whole' || kind === 'reopen') expect(view.text()).toContain('完成全部开票 · 1 笔 · ¥200.00')
    if (split) {
      expect(view.text()).toContain('已开对应 ¥12.00 · 余单可退 ¥42.00')
      expect(view.text()).toContain('撤销第 1 批')
      expect(view.text()).not.toContain('撤销第 2 批')
    }
    if (direct) {
      expect(view.text()).toContain('已撤销')
      await click(zh.companyPayments)
      if (kind === 'filtered') {
        expect(payments).toHaveBeenLastCalledWith(expect.objectContaining({ status: 'issued' }))
        expect(view.findAll('table tbody tr')).toHaveLength(0)
      } else {
        expect(view.get('table tbody tr').text()).toContain('未开票')
        expect(view.get('table tbody tr input[type=checkbox]').exists()).toBe(true)
      }
    }
    if (reissue) {
      if (kind === 'early-return') payments.mockImplementationOnce(() => new Promise(() => {}))
      await view.get('input[type=text]').setValue('A')
      await click('完成全部开票 · 1 笔 · ¥200.00')
      expect(invoices.issue).toHaveBeenCalledTimes(2)
      expect(view.text()).toContain(kind === 'early-return' ? zh.refreshingInvoice : '已开票')
      await click(zh.backToList)
      expect(list).toHaveBeenLastCalledWith(true, 1, 'pending', '')
      expect(view.text()).toContain('申请 #7')
      expect(view.text()).not.toContain('申请 #6')
      expect(ticketStore.tickets.finance).toBe(10)
      view.unmount()
      return
    }
    await click(zh.backToList)
    expect(list).toHaveBeenCalledTimes(inQueue ? 1 : 2)
    if (inQueue) expect(view.text()).toContain('申请 #6')
    else expect(view.text()).not.toContain('申请 #6')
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
      expect(view.get('table input[aria-label="#6"]').element).toHaveProperty('checked', true)
      expect(view.text()).toContain('免开票费')
      expect(view.find('input[type=file]').exists()).toBe(false)
      expect(view.text()).not.toContain('PDF')
      const input = view.get('input[type=text]')
      expect(input.attributes('required')).toBeUndefined()
      if (number) await input.setValue(number)
      const issue = view.findAll('button').find(btn => btn.text().includes('完成全部开票'))!
      expect(issue.attributes('disabled')).toBeUndefined()
      await issue.trigger('click')
      await flushPromises()
      expect(view.findAll('button').find(btn => btn.text() === zh.companyPayments)!.attributes('disabled')).toBeDefined()
      expect(fetchPayments).toHaveBeenCalledTimes(1)
      finish()
      await flushPromises()
      expect(fetchPayments).toHaveBeenCalledTimes(2)
      const [config] = send.mock.calls[0]
      expect(config.url).toBe('/admin/payment/enterprise/invoices/10/issue')
      expect(config.headers.get('Content-Type')).toContain('application/json')
      expect(JSON.parse(config.data)).toEqual({ number })
      expect(view.text()).toContain('已开票')
      await view.findAll('button').find(btn => btn.text() === zh.companyPayments)!.trigger('click')
      expect(view.text()).toContain('未开票')
      expect(view.get('table input[aria-label="#7"]').exists()).toBe(true)
      if (number) expect(view.text()).toContain(number)
      else expect(view.text()).not.toContain(zh.invoiceNumber)
    } finally {
      view.unmount()
      apiClient.defaults.adapter = previous
    }
  })
})
