import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh/enterprise'
import InvoiceApplication from '../InvoiceApplication.vue'
import InvoiceHistory from '../InvoiceHistory.vue'
import BankReceipt from '../BankReceipt.vue'
import { invoices, invoiceFee, bankCredit, type InvoiceSource } from '../invoice'
import { apiClient } from '@/api/client'
import type { AdminUser } from '@/types'

vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('@/stores', () => ({
  useAppStore: () => ({ showSuccess: vi.fn() }),
  useAuthStore: () => ({ user: { email: 'company@example.test' } }),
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
      .mockResolvedValueOnce({ data: { id: 12 }, status: 200, headers: {} })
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
      expect(inputs[2].element.value).toBe('')
      expect(inputs[3].element.value).toBe('')
      expect(inputs[4].element.value).toBe('company@example.test')
      await inputs[0].setValue('12500')
      expect(inputs[1].element.value).toBe('10000')
      await inputs[0].setValue('')
      expect(inputs[1].element.value).toBe('')
      await inputs[0].setValue('12500')
      await inputs[2].setValue('Test company')
      await inputs[3].setValue('TEST123')
      await view.get('form').trigger('submit')
      await flushPromises()
      await view.get('form').trigger('submit')
      await flushPromises()
      const first = send.mock.calls[1][0]
      const retry = send.mock.calls[2][0]
      expect(JSON.parse(first.data)).toEqual({
        company_id: 3, paid: 12500, credit: 10000, title: 'Test company', tax_id: 'TEST123', email: 'company@example.test',
      })
      expect(first.headers.get('Idempotency-Key')).toBeTruthy()
      expect(retry.headers.get('Idempotency-Key')).toBe(first.headers.get('Idempotency-Key'))
      expect(view.emitted('saved')).toHaveLength(1)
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
    const view = mount(InvoiceHistory, { props: { admin }, global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh: { enterprise: zh } } })],
      stubs: { BaseDialog: { template: '<div><slot /></div>' }, Pagination: true },
    } })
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

  it('records the invoice number without a file upload', async () => {
    const send = vi.fn().mockResolvedValue({ data: null, status: 200, headers: {} })
    const previous = apiClient.defaults.adapter
    apiClient.defaults.adapter = send
    const view = await openHistory(true)
    try {
      await view.findAll('button').find(button => button.text() === '登记发票')!.trigger('click')
      expect(view.find('input[type=file]').exists()).toBe(false)
      expect(view.text()).not.toContain('PDF')
      await view.get('form input').setValue('123')
      await view.get('form').trigger('submit')
      await flushPromises()
      const [config] = send.mock.calls[0]
      expect(config.url).toBe('/admin/payment/enterprise/invoices/10/issue')
      expect(config.headers.get('Content-Type')).toContain('application/json')
      expect(JSON.parse(config.data)).toEqual({ number: '123' })
    } finally {
      view.unmount()
      apiClient.defaults.adapter = previous
    }
  })
})
