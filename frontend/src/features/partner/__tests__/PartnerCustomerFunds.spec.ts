import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { partnerCustomerReceipts, transferPartnerBalance, type PartnerCustomer } from '@/api/partner'
import PartnerCustomerFunds from '../components/PartnerCustomerFunds.vue'

vi.mock('@/api/partner', () => ({ partnerCustomerReceipts: vi.fn(), transferPartnerBalance: vi.fn() }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const customer: PartnerCustomer = {
  id: 9, site_id: 1, email: 'customer@example.invalid', username: 'local',
  status: 'active', reason: '', balance: 100, concurrency: 2, rpm: 33, created_at: '2026-12-27T00:00:00Z'
}

function openDialog(paused = false) {
  return mount(PartnerCustomerFunds, {
    props: { customer, paused },
    global: { stubs: { BaseDialog: { template: '<section><slot /></section>' } } }
  })
}

it('sends one credit and reuses its business ID when the response was lost', async () => {
  const w = openDialog()
  expect(partnerCustomerReceipts).not.toHaveBeenCalled()
  vi.mocked(transferPartnerBalance).mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({
    // The first attempt moved 5. Another purchase spent 7 from the site
    // wallet after that, so the returned balance must reflect 18, not 25.
    id: 82, customer_balance: 105, balance: 18, replayed: true
  })
  await w.get('input[type=number]').setValue('0')
  await w.get('input:not([type])').setValue('cash received')
  await w.get('form').trigger('submit')
  expect(transferPartnerBalance).not.toHaveBeenCalled()
  await w.get('input:not([type])').setValue('  ')
  await w.get('input[type=number]').setValue('5')
  expect(w.get('input:not([type])').attributes('required')).toBeUndefined()
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(w.get('[role=alert]').text()).toContain('offline')
  expect(w.emitted('settled')).toBeUndefined()
  await w.get('form').trigger('submit')
  await flushPromises()
  const calls = vi.mocked(transferPartnerBalance).mock.calls
  expect(calls[0][1].request_id).toBeTruthy()
  expect(calls[1]).toEqual(calls[0])
  expect(calls[1]).toEqual([9, expect.objectContaining({ amount: 5, action: 'customer_fund', source_id: 0, reason: '' })])
  expect(w.emitted('settled')).toEqual([[18]])
  w.unmount()
})

it('ties a return to the selected self-collected receipt and checks its unused remainder', async () => {
  vi.mocked(transferPartnerBalance).mockClear()
  vi.mocked(partnerCustomerReceipts).mockResolvedValueOnce({ items: [
    { id: 27, original: 30, available: 10, recovered: 20, code_id: 7, created_at: '2026-12-27T00:00:00Z' }
  ], pages: 1 })
  const w = openDialog()
  await w.get('button[aria-pressed=false]').trigger('click')
  await flushPromises()
  expect(partnerCustomerReceipts).toHaveBeenCalledWith(9, 1)
  expect(w.get('fieldset').text()).toContain('#27')
  await w.get('input[type=radio]').setValue()
  await w.get('input[type=number]').setValue('11')
  await w.get('form').trigger('submit')
  expect(transferPartnerBalance).not.toHaveBeenCalled()
  vi.mocked(transferPartnerBalance).mockResolvedValueOnce({ id: 83, balance: 10, customer_balance: 90, replayed: false })
  await w.get('input[type=number]').setValue('10')
  await w.get('input:not([type])').setValue('  reverse the remaining 10  ')
  await w.get('form').trigger('submit')
  await flushPromises()
  expect(transferPartnerBalance).toHaveBeenCalledWith(9, expect.objectContaining({
    amount: 10, source_id: 27, action: 'customer_return', reason: 'reverse the remaining 10'
  }))
  expect(w.emitted('settled')).toEqual([[10]])
  w.unmount()
})

it('opens on receipts when paused and blocks new customer credits', async () => {
  vi.clearAllMocks()
  vi.mocked(partnerCustomerReceipts).mockResolvedValueOnce({ items: [], pages: 1 })
  const w = openDialog(true)
  await flushPromises()
  expect(partnerCustomerReceipts).toHaveBeenCalledWith(9, 1)
  expect(w.get('button[aria-pressed=false]').attributes('disabled')).toBeDefined()
  await w.get('form').trigger('submit')
  expect(transferPartnerBalance).not.toHaveBeenCalled()
  w.unmount()
})
