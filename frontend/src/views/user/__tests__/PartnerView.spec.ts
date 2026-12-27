import { describe, it, vi, expect, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import PartnerView from '../PartnerView.vue'
import { issueBalanceCodes, listBalanceCodes, exportBalanceCodes, redeemPartnerStock, listWalletEntries, getWorkspace, saveBrand, listInvitations, issueInvitations, voidInvitations } from '@/api/partner'
import type { PartnerSite, PartnerWorkspace } from '@/api/partner'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copied: false, copyToClipboard: vi.fn() }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn(), showWarning: vi.fn() }) }))
vi.mock('@/api/partner', () => ({ getWorkspace: vi.fn(), issueBalanceCodes: vi.fn(), listBalanceCodes: vi.fn(), exportBalanceCodes: vi.fn(), listWalletEntries: vi.fn().mockResolvedValue({ items: [], pages: 1 }), redeemPartnerStock: vi.fn(), saveBrand: vi.fn(), listInvitations: vi.fn(), issueInvitations: vi.fn(), voidInvitations: vi.fn() }))
vi.mock('@/features/partner/components/PartnerRecords.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/features/partner/components/PartnerRegistrationEditor.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/utils/apiError', () => ({ extractApiErrorMessage: (err: Error) => err.message }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/features/brand/components/SiteBrandEditor.vue', () => ({
  default: { props: ['modelValue'], emits: ['update:modelValue'],
    template: `<input data-testid="contact" :value="modelValue?.account" @input="$emit('update:modelValue', {kind:'qq',account:$event.target.value})" />` }
}))

const progress: PartnerWorkspace = {
  policy: { enabled: true, min_recharge: 100, min_days: 15 },
  recharge: 99, age_days: 14, eligible: false, site: null
}
const site: PartnerSite = { id: 3, name: 'A', host: 'partner-3.localhost', logo: '', state: 'active', pause_reason: '',
  created_at: '2026-01-01T00:00:00Z', opened_by: 'recharge', site_brand: null }

beforeEach(() => { vi.clearAllMocks() })

describe('partner workspace', () => {
  it('refreshes eligibility and prevents duplicate submissions', async () => {
    let finish!: (value: PartnerWorkspace) => void
    vi.mocked(getWorkspace)
      .mockResolvedValueOnce(progress)
      .mockResolvedValueOnce({ ...progress, recharge: 100, eligible: true })
      .mockReturnValueOnce(new Promise<PartnerWorkspace>(resolve => { finish = resolve }))
    const wrapper = mount(PartnerView)
    await flushPromises()
    const create = () => wrapper.findAll('button').find(b => b.text() === 'partner.create')!
    expect(create().attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('99 / 100')
    expect(wrapper.text()).toContain('14 / 15')
    await wrapper.findAll('button').find(b => b.text() === 'partner.refresh')!.trigger('click')
    await flushPromises()
    expect(create().attributes('disabled')).toBeUndefined()
    await create().trigger('click')
    await create().trigger('click')
    expect(getWorkspace).toHaveBeenCalledTimes(3)
    expect(getWorkspace).toHaveBeenLastCalledWith(true)
    finish({ ...progress, site })
    await flushPromises()
    expect(wrapper.get('a[target="_blank"]').attributes('href')).toContain('partner-3.localhost')
    expect(wrapper.findAll('nav button').map(b => b.text())).toEqual(['partner.home', 'partner.settings', 'partner.wallet', 'partner.admin.codes', 'partner.admin.groups', 'partner.admin.registration', 'partner.admin.invitations', 'partner.admin.customers', 'partner.admin.events'])
    expect(wrapper.find('a[href="/purchase"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('distributes configured tools to the owner and hides cleared addresses', async () => {
    const tools = { windows: 'https://cdn.example/[host]/setup.exe', mac: '', image_mac: 'javascript:alert(1)' }
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site, policy: { ...progress.policy, tools } })
    const w = mount(PartnerView)
    await flushPromises()
    const links = w.get('[data-testid="owner-tools"]').findAll('a')
    expect(links.map(link => link.attributes('href'))).toEqual(['https://cdn.example/partner-3.localhost/setup.exe'])
    expect(w.text()).not.toContain('[host]')
    w.unmount()
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    const empty = mount(PartnerView)
    await flushPromises()
    expect(empty.find('[data-testid="owner-tools"]').exists()).toBe(false)
    empty.unmount()
  })

  it('preserves the draft after failure and shows the saved owner settings after retry', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    vi.mocked(saveBrand).mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({
      ...site, name: 'B', site_brand: { kind: 'qq', account: '0002' }
    })
    const w = mount(PartnerView)
    await flushPromises()
    await w.get('nav button:nth-child(2)').trigger('click')
    await w.get('form input').setValue(' B ')
    await w.get('[data-testid="contact"]').setValue('0002')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect(saveBrand).toHaveBeenCalledWith({ name: ' B ', logo: '', site_brand: { kind: 'qq', account: '0002' } })
    expect((w.get('form input').element as HTMLInputElement).value).toBe(' B ')
    await w.get('form').trigger('submit')
    await flushPromises()
    expect((w.get('form input').element as HTMLInputElement).value).toBe('B')
    expect(w.get('h2').text()).toBe('B')
    w.unmount()
  })

  it('issues registration invitations from the site tab and only voids an unused selection', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    const fresh = { id: 42, code: 'EXAMPLE', status: 'unused', created_at: '', used_by: null, used_at: null }
    const used = { ...fresh, id: 43, code: 'USED', status: 'used', used_by: 7 }
    vi.mocked(listInvitations)
      .mockResolvedValueOnce({ items: [used], pages: 1 })
      .mockResolvedValueOnce({ items: [fresh, used], pages: 1 })
      .mockResolvedValueOnce({ items: [{ ...fresh, status: 'expired' }, used], pages: 1 })
    vi.mocked(issueInvitations).mockResolvedValueOnce([fresh])
    vi.mocked(voidInvitations).mockResolvedValueOnce({ count: 1 })
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const w = mount(PartnerView)
    try {
      await flushPromises()
      await w.findAll('nav button').find(b => b.text() === 'partner.admin.invitations')!.trigger('click')
      await flushPromises()
      expect(w.find('input[type="checkbox"]').exists()).toBe(false)
      await w.get('section form').trigger('submit')
      await flushPromises()
      expect(issueInvitations).toHaveBeenCalledWith(1)
      expect((w.get('textarea[readonly]').element as HTMLTextAreaElement).value).toBe('EXAMPLE')
      expect(w.findAll('input[type="checkbox"]')).toHaveLength(1)
      await w.get('input[type="checkbox"]').setValue(true)
      await w.findAll('button').find(b => b.text() === 'partner.invitations.cancel')!.trigger('click')
      await flushPromises()
      expect(voidInvitations).toHaveBeenCalledWith([42])
      expect(w.find('textarea[readonly]').exists()).toBe(false)
      expect(w.find('input[type="checkbox"]').exists()).toBe(false)
    } finally {
      confirm.mockRestore()
      w.unmount()
    }
  })

  it('opens the same operating wallet from both entries without navigating to personal redemption', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    const page = mount(PartnerView)
    await flushPromises()
    await page.get('[data-testid="wallet-shortcut"]').trigger('click')
    const tab = page.findAll('nav button').find(b => b.text() === 'partner.wallet')!
    expect(tab.attributes('aria-pressed')).toBe('true')
    const preview = page.get('[data-testid="site-wallet"]')
    await flushPromises()
    expect(preview.find('form input').exists()).toBe(true)
    expect(preview.find('a[href="/redeem"]').exists()).toBe(false)
    const result = preview.html()
    await page.get('nav button').trigger('click')
    expect(page.find('[data-testid="site-wallet"]').exists()).toBe(false)
    await tab.trigger('click')
    await flushPromises()
    expect(page.get('[data-testid="site-wallet"]').html()).toEqual(result)
    expect(getWorkspace).toHaveBeenCalledTimes(1)
    page.unmount()
  })

  it('issues a batch with the selected amount and exports just that batch from its row', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site: { ...site } })
    const code = {
      id: 31, batch_id: 17, code: 'test-batch-credit', value: 25, status: 'unused',
      created_at: '2026-12-27T01:00:00Z', used_by: null, used_at: null
    }
    vi.mocked(listBalanceCodes).mockResolvedValueOnce({ items: [], pages: 1 })
      .mockResolvedValueOnce({ items: [code], pages: 1 })
    vi.mocked(issueBalanceCodes).mockResolvedValueOnce([code])
    vi.mocked(exportBalanceCodes).mockResolvedValueOnce([])
    const w = mount(PartnerView)
    await flushPromises()
    await w.findAll('nav button').find(btn => btn.text() === 'partner.admin.codes')!.trigger('click')
    await flushPromises()
    const inputs = w.findAll('input[type=number]')
    await inputs[0].setValue('25')
    await inputs[1].setValue('1')
    await w.get('section form').trigger('submit')
    await flushPromises()
    expect(issueBalanceCodes).toHaveBeenCalledWith(1, 25)
    expect(w.get('textarea').element.value).toBe('test-batch-credit')
    await w.get('li button').trigger('click')
    await flushPromises()
    expect(exportBalanceCodes).toHaveBeenCalledWith(17)
    w.unmount()
  })

  it('credits the site wallet and reads back the transaction while keeping the personal user untouched', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site: { ...site, wallet_balance: 5 } })
    const w = mount(PartnerView)
    await flushPromises()
    await w.get('[data-testid="wallet-shortcut"]').trigger('click')
    await flushPromises()
    vi.mocked(redeemPartnerStock).mockRejectedValueOnce(new Error('Wrong wallet'))
    await w.get('[data-testid="site-wallet"] input').setValue('synthetic-personal-code')
    await w.get('[data-testid="site-wallet"] form').trigger('submit')
    await flushPromises()
    expect(w.get('[role="alert"]').text()).toContain('Wrong wallet')
    expect(w.get('[data-testid="site-wallet"]').text()).toContain('¥5')
    vi.mocked(redeemPartnerStock).mockResolvedValueOnce({ amount: 100, balance: 105 })
    vi.mocked(listWalletEntries).mockResolvedValueOnce({ items: [{
      id: 1, code_id: 92, kind: 'partner_stock', created_at: '2026-12-27T02:00:00Z', amount: 100, balance_after: 105
    }], pages: 1 })
    await w.get('[data-testid="site-wallet"] input').setValue('synthetic-stock-code')
    await w.get('[data-testid="site-wallet"] form').trigger('submit')
    await flushPromises()
    expect(redeemPartnerStock).toHaveBeenLastCalledWith('synthetic-stock-code')
    expect(w.get('tbody tr').text()).toContain('#92')
    expect(w.get('tbody tr').text()).toContain('+100')
    expect(w.get('tbody tr').text()).toContain('105')
    await w.get('nav button').trigger('click')
    expect(w.text()).toContain('¥105')
    w.unmount()
  })

  it('keeps site creation off when the switch is disabled', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, policy: { ...progress.policy, enabled: false } })
    const w = mount(PartnerView)
    await flushPromises()
    expect(w.text()).toContain('partner.closed')
    expect(w.text()).not.toContain('partner.create')
    expect(getWorkspace).toHaveBeenCalledTimes(1)
    expect(getWorkspace).toHaveBeenCalledWith(false)
    w.unmount()
  })
  it('skips group editing when the global switch is off or the site is paused', async () => {
    for (const candidate of [
      { ...progress, site: { ...site, state: 'paused' } },
      { ...progress, site, policy: { ...progress.policy, enabled: false } }
    ]) {
      vi.mocked(getWorkspace).mockResolvedValueOnce(candidate as PartnerWorkspace)
      const wrapper = mount(PartnerView)
      try {
        await flushPromises()
        expect(wrapper.findAll('nav button').map(b => b.text())).not.toContain('partner.admin.groups')
      } finally {
        wrapper.unmount()
      }
    }
  })

})
