import { mount, flushPromises } from '@vue/test-utils'
import { beforeEach, afterEach, describe, expect, it, vi } from 'vitest'
import PartnerFinance from '@/features/partner/components/PartnerFinance.vue'

const api = vi.hoisted(() => ({ readPartnerFinance: vi.fn(), changePartnerFinance: vi.fn(), sendVerifyCode: vi.fn() }))
vi.mock('@/api/partner', () => api)
vi.mock('@/api/totp', () => api)
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key.split('.').at(-1) }) }))

const stub = {
  summary: { balance: '10.00000000', income: '12.00000000', debt: '0', version: 1, hours: 24 },
  history: [], payouts: [], payments: [], total: 0, payout_count: 0, payment_count: 0
}
const wrapper = (adminSiteId?: number) => mount(PartnerFinance, { props: { adminSiteId } })
async function click(w: ReturnType<typeof wrapper>, text: string) {
  await w.findAll('button').find(b => b.text() === text)!.trigger('click')
  await flushPromises()
}
describe('PartnerFinance', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    api.readPartnerFinance.mockResolvedValue(stub)
    api.changePartnerFinance.mockResolvedValue({})
  })
  afterEach(() => vi.restoreAllMocks())

  it('keeps a single receipt after remounting on an uncertain transfer and refreshes both balances', async () => {
    let w = wrapper()
    await flushPromises()
    expect(w.text()).toContain('¥12')
    expect(w.text()).not.toContain('adjust')
    expect(api.readPartnerFinance).toHaveBeenCalledWith(undefined, 1)
    await w.get('form input').setValue('8.00000001')
    api.changePartnerFinance.mockRejectedValueOnce(new Error('timeout'))
    await w.get('form').trigger('submit')
    await flushPromises()
    w.unmount()
    w = wrapper()
    await flushPromises()
    await w.get('form input').setValue('8.00000001')
    api.readPartnerFinance.mockResolvedValue({ ...stub, summary: { ...stub.summary, balance: '18.00000001', income: '3.99999999' } })
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(api.changePartnerFinance).toHaveBeenCalledTimes(2)
    expect(api.changePartnerFinance.mock.calls[0]).toEqual(api.changePartnerFinance.mock.calls[1])
    expect(api.changePartnerFinance).toHaveBeenCalledWith(undefined, expect.objectContaining({ action: 'transfer', amount: '8.00000001' }))
    expect(w.text()).toContain('¥3.99999999')
    expect(w.emitted('balance')?.at(-1)).toEqual([18.00000001])
    w.unmount()
  })

  it('reuses a receipt for equivalent decimal amounts after a lost response', async () => {
    const w = wrapper()
    await flushPromises()
    api.changePartnerFinance.mockRejectedValueOnce(new Error('timeout'))
    for (const value of ['8', '08.0000']) {
      await w.get('form input').setValue(value)
      await w.get('form').trigger('submit')
      await flushPromises()
    }
    const [one, two] = api.changePartnerFinance.mock.calls
    expect(one[1].request_id).toBeTruthy()
    expect(one[1].request_id).toEqual(two[1].request_id)
    w.unmount()
  })

  it('treats a new toggle as a fresh choice after a timeout', async () => {
    const w = wrapper()
    await flushPromises()
    api.changePartnerFinance.mockRejectedValueOnce(new Error('lost response'))
    await click(w,'enable')
    const first = api.changePartnerFinance.mock.calls[0][1].request_id
    api.readPartnerFinance.mockResolvedValue({ ...stub, summary: { ...stub.summary, auto: true } })
    await click(w,'refresh')
    api.readPartnerFinance.mockResolvedValue(stub)
    await click(w,'disable')
    await click(w,'enable')
    expect(api.changePartnerFinance.mock.calls[2][1].request_id).not.toBe(first)
    w.unmount()
  })

  it('uses debt only for withdrawal and keeps the automatic option opt-in', async () => {
    api.readPartnerFinance.mockResolvedValue({ ...stub, summary: { ...stub.summary, debt: '0.20' } })
    const w = wrapper()
    await flushPromises()
    expect(w.findAll('button').find(x => x.text() === 'withdraw')?.attributes('disabled')).toBeDefined()
    expect(w.findAll('button').find(x => x.text() === 'transfer')?.attributes('disabled')).toBeUndefined()
    expect(api.changePartnerFinance).not.toHaveBeenCalled()
    await click(w, 'enable')
    expect(api.changePartnerFinance).toHaveBeenCalledWith(undefined, expect.objectContaining({ action: 'auto', automatic: true }))
    w.unmount()
  })

  it('requires manual review before recording a payout for the selected site', async () => {
    const p = { id: 19, state: 'requested', amount: '8' }
    api.readPartnerFinance.mockResolvedValue({ ...stub, payouts: [p] })
    const w = wrapper(7)
    await flushPromises()
    expect(w.text()).not.toContain('withdraw')
    expect(w.text()).not.toContain('mark')
    api.readPartnerFinance.mockResolvedValue({ ...stub, payouts: [{ ...p, state: 'approved', destination: 'synthetic recipient' }] })
    await click(w,'approve')
    expect(api.changePartnerFinance).toHaveBeenCalledWith(7, expect.objectContaining({ action: 'approve', payout_id: 19 }))
    expect(w.text()).toContain('synthetic recipient')
    await w.get('article input').setValue('receipt-123')
    api.readPartnerFinance.mockResolvedValue({ ...stub, payouts: [{ ...p, state: 'paid', note: 'receipt-123' }] })
    await click(w,'mark')
    expect(api.changePartnerFinance).toHaveBeenCalledWith(7, expect.objectContaining({ action: 'paid', reason: 'receipt-123', payout_id: 19 }))
    expect(w.text()).not.toContain('synthetic recipient')
    expect(w.text()).toContain('receipt-123')
    expect(w.find('article button').exists()).toBe(false)
    w.unmount()
  })
})
