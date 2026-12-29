import { describe, it, vi, expect, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import PartnerView from '../PartnerView.vue'
import { setOwnerState, enableDomains, getOwnerTransfer, postOwnerTransfer, issueBalanceCodes, listBalanceCodes, exportBalanceCodes, redeemPartnerStock, listWalletEntries, getWorkspace, saveBrand, listInvitations, exportInvitations, issueInvitations, voidInvitations } from '@/api/partner'
import type { PartnerSite, PartnerWorkspace } from '@/api/partner'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copied: false, copyToClipboard: vi.fn() }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn(), showWarning: vi.fn() }) }))
const applyBalance = vi.fn()
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ applyBalance }) }))
vi.mock('@/api/totp', () => ({ sendVerifyCode: vi.fn() }))
vi.mock('@/api/partner', () => ({ setOwnerState: vi.fn(), enableDomains: vi.fn(), postOwnerTransfer: vi.fn(), getOwnerTransfer: vi.fn().mockResolvedValue({ site_id: 3, available: 0, enabled: true }), getWorkspace: vi.fn(), issueBalanceCodes: vi.fn(), listBalanceCodes: vi.fn(), exportBalanceCodes: vi.fn(), listWalletEntries: vi.fn().mockResolvedValue({ items: [], pages: 1 }), redeemPartnerStock: vi.fn(), saveBrand: vi.fn(), listInvitations: vi.fn(), exportInvitations: vi.fn(), issueInvitations: vi.fn(), voidInvitations: vi.fn() }))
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
  it('can pause its own site and never promises to override a platform pause', async () => {
    vi.spyOn(window, 'confirm').mockReturnValue(true)
    const state = { state: 'paused', owner_paused: true, admin_paused: true, pause_reason: 'platform' }
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site: { ...site, state: 'paused', admin_paused: true } })
    vi.mocked(setOwnerState).mockResolvedValueOnce(state).mockResolvedValueOnce({ ...state, owner_paused: false })
    const wrapper = mount(PartnerView)
    try {
      await flushPromises()
      const toggle = () => wrapper.get('[data-testid="owner-state"]')
      await toggle().trigger('click')
      await flushPromises()
      expect(setOwnerState).toHaveBeenCalledWith(false)
      expect(toggle().text()).toContain('partner.ownerResume')
      await toggle().trigger('click')
      await flushPromises()
      expect(setOwnerState).toHaveBeenLastCalledWith(true)
      expect(wrapper.text()).toContain('partner.adminPaused')
      expect(wrapper.find('[data-testid="open-site"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
      vi.restoreAllMocks()
    }
  })

  it('counts down real replacements after reload and unlocks locally at expiry', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    const active = { web: ['https://a.example'], api: [] }
    const requested = { web: ['https://b.example'], api: [] }
    const draft = { ...site, addresses: active, published: active, requested_addresses: requested, domain_proof: 'draft-b', domain_wait_seconds: 61 }
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, ready: true, site: draft })
    const wrapper = mount(PartnerView)
    try {
      await flushPromises()
      await wrapper.findAll('nav button').find(b => b.text() === 'partner.settings')!.trigger('click')
      const button = () => wrapper.findAll('button').find(b => b.text() === 'partner.checkAndEnable')!
      expect(button().attributes('disabled')).toBeDefined()
      expect(wrapper.get('time').text()).toContain('01:01')
      await vi.advanceTimersByTimeAsync(61000)
      expect(wrapper.find('time').exists()).toBe(false)
      expect(button().attributes('disabled')).toBeUndefined()
      expect(getWorkspace).toHaveBeenCalledTimes(1)
    } finally {
      wrapper.unmount()
      vi.useRealTimers()
    }
  })

  it('keeps the backup available across failed verification, activation and refresh', async () => {
    const backup = 'https://ming.shops.example'
    const requested = { web: ['https://store.example:443/'], api: [] }
    const draft = { ...site, temporary: backup, host: 'ming.shops.example', published: { web: [], api: [] },
      addresses: { web: [], api: [] }, requested_addresses: requested, domain_proof: 'draft-a' }
    const active = { web: ['https://store.example'], api: [] }
    const live = { ...draft, published: active, addresses: active, host: 'store.example' }
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, ready: true, site: draft })
      .mockResolvedValueOnce({ ...progress, ready: true, site: live })
    vi.mocked(enableDomains).mockRejectedValueOnce(new Error('TXT pending')).mockResolvedValueOnce(live)
    const wrapper = mount(PartnerView, { attachTo: document.body })
    await flushPromises()
    expect(wrapper.findAll('a').filter(a => a.attributes('href') === backup)).toHaveLength(1)
    const tab = (key: string) => wrapper.findAll('nav button').find(b => b.text() === 'partner.' + key)!.trigger('click')
    await tab('guide')
    expect(wrapper.find('a[href="' + backup + '"]').isVisible()).toBe(false)
    await tab('settings')
    expect(wrapper.text()).toContain('_sub2api.store.example')
    expect(wrapper.text()).not.toContain('_sub2api.store.example:443')
    expect(wrapper.text()).toContain('sub2api=draft-a')
    const verify = () => wrapper.findAll('button').find(b => b.text() === 'partner.checkAndEnable')!.trigger('click')
    await verify()
    await flushPromises()
    expect(wrapper.get('[role="status"]').text()).toContain('TXT pending')
    expect(wrapper.find('a[href="https://store.example"]').exists()).toBe(false)
    await verify()
    await flushPromises()
    expect(enableDomains).toHaveBeenCalledWith('draft-a')
    await tab('home')
    expect(wrapper.get('a[href="' + backup + '"]').isVisible()).toBe(true)
    expect(wrapper.get('a[href="https://store.example"]').isVisible()).toBe(true)
    wrapper.unmount()
    const restored = mount(PartnerView, { attachTo: document.body })
    await flushPromises()
    expect(restored.get('a[href="' + backup + '"]').isVisible()).toBe(true)
    expect(restored.get('a[href="https://store.example"]').isVisible()).toBe(true)
    restored.unmount()
  })

  it('keeps the temporary site in the owner workspace after binding and out of sharing', async () => {
    const backup = 'https://ming2.shops.example'
    const custom = 'https://www.example.org'
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, ready: true,
      site: { ...site, temporary: backup, host: 'www.example.org', addresses: { web: [custom], api: [] } } })
    const wrapper = mount(PartnerView)
    await flushPromises()
    expect(wrapper.get('a[href="' + backup + '"]').text()).toBe('partner.inspect')
    expect(wrapper.text()).toContain('partner.backupHint')
    expect(wrapper.get('a[href="' + custom + '"]').text()).toBe('partner.openSite')
    await wrapper.findAll('button').find(button => button.text() === 'partner.guide')!.trigger('click')
    expect(wrapper.find('a[href="' + backup + '"]').isVisible()).toBe(false)
    expect(wrapper.text()).toContain('partner.guide')
    wrapper.unmount()
  })

  it('keeps the progress visible and waits for the main domain before opening', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, eligible: true, ready: false })
    const wrapper = mount(PartnerView)
    await flushPromises()
    const open = wrapper.findAll('button').find(button => button.text() === 'partner.create')!
    expect(wrapper.text()).toContain('partner.entryPending')
    expect(open.attributes('disabled')).toBeDefined()
    await open.trigger('click')
    expect(getWorkspace).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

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
    expect(wrapper.findAll('nav button').map(b => b.text())).toEqual(['partner.home', 'partner.settings', 'partner.wallet', 'partner.admin.finance', 'partner.admin.codes', 'partner.admin.groups', 'partner.admin.registration', 'partner.admin.invitations', 'partner.admin.customers', 'partner.admin.events', 'tickets.management', 'partner.guide'])
    expect(wrapper.find('a[href="/purchase"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it('shows a surviving API address without linking to the removed website', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({
      ...progress,
      site: { ...site, host: 'partner-3.localhost', addresses: { web: [], api: ['https://api.a.example'] } }
    })
    const panel = mount(PartnerView)
    await flushPromises()
    expect(panel.text()).toContain('https://api.a.example')
    expect(panel.find('a[href*="partner-3.localhost"]').exists()).toBe(false)
    panel.unmount()
  })

  it('shares only approved addresses and stops showing tools on pause', async () => {
    const tools = { windows: 'https://cdn.example/[host]/helper.exe' }
    const data = { ...progress, site: { ...site, host: 'www.a.example',
      requested_addresses: { web: ['https://pending.a.example'], api: [] },
      addresses: { web: ['https://www.a.example', 'https://a.example'], api: ['https://gateway.example.net'] }
    }, policy: { ...progress.policy, tools } }
    for (const state of ['active', 'paused'] as const) {
      vi.mocked(getWorkspace).mockResolvedValueOnce({ ...data, site: { ...data.site, state } })
      const view = mount(PartnerView)
      try {
        await flushPromises()
        await view.get('nav button:last-child').trigger('click')
        await flushPromises()
        const guide = view.get('[data-testid="site-guide"]')
        expect(guide.text()).not.toContain('pending.a.example')
        expect(guide.text()).not.toContain('partner-3.localhost')
        expect(guide.find('[data-testid="owner-tools"]').exists()).toBe(state === 'active')
        if (state === 'active') {
          expect(guide.text()).toContain('https://a.example')
          expect(guide.text()).toContain('https://gateway.example.net')
          expect(guide.get('a').attributes('href')).toBe('https://cdn.example/www.a.example/helper.exe')
        } else {
          expect(guide.find('a').exists()).toBe(false)
        }
      } finally {
        view.unmount()
      }
    }
  })

  it('distributes configured tools to the owner and hides cleared addresses', async () => {
    const tools = { windows: 'https://cdn.example/[host]/setup.exe', mac: '', helper_unix: 'https://cdn.example/[host]/install.sh', image_mac: 'javascript:alert(1)' }
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site, policy: { ...progress.policy, tools } })
    const w = mount(PartnerView)
    await flushPromises()
    expect(w.find('[data-testid="owner-tools"]').exists()).toBe(false)
    await w.get('nav button:last-child').trigger('click')
    expect(w.get('[data-testid="site-guide"]').text()).toContain('partner.guideOnce')
    expect(w.get('[data-testid="site-guide"]').text()).toContain('partner.guideIncome')
    expect(w.get('[data-testid="site-guide"]').text()).toContain('partner.apiAddresses')
    const links = w.get('[data-testid="owner-tools"]').findAll('a')
    expect(links.map(link => link.attributes('href'))).toEqual(['https://cdn.example/partner-3.localhost/setup.exe'])
    expect(w.text()).not.toContain('[host]')
    expect(w.text()).toContain("curl -fsS 'https://cdn.example/partner-3.localhost/install.sh' | bash")
    expect(w.find('[data-testid="copy-image_script"]').exists()).toBe(false)
    w.unmount()
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    const empty = mount(PartnerView)
    await flushPromises()
    await empty.get('nav button:last-child').trigger('click')
    expect(empty.find('[data-testid="site-guide"]').exists()).toBe(true)
    expect(empty.find('[data-testid="owner-tools"]').exists()).toBe(false)
    empty.unmount()
  })

  it('submits address changes with online collection and shares only approved origins after saving', async () => {
    const active = { web: ['https://active.example'], api: ['https://api.active.example'] }
    const requested = { web: ['https://pending.example'], api: active.api }
    vi.mocked(getWorkspace).mockResolvedValueOnce({
      ...progress, policy: { ...progress.policy, collection_enabled: true, collection_rate: 1.6 },
      site: { ...site, addresses: active, online_payment: true },
    })
    vi.mocked(saveBrand).mockResolvedValueOnce({ ...site, requested_addresses: requested, online_payment: false })
    const w = mount(PartnerView)
    try {
      await flushPromises()
      await w.get('nav button:nth-child(2)').trigger('click')
      const payment = w.get('form input[type="checkbox"]')
      expect((payment.element as HTMLInputElement).checked).toBe(true)
      await payment.setValue(false)
      await w.get('form textarea').setValue(requested.web[0])
      await w.get('form').trigger('submit')
      await flushPromises()
      expect(saveBrand).toHaveBeenCalledWith(expect.objectContaining({ requested_addresses: requested, online_payment: false }))
      expect((w.get('form textarea').element as HTMLTextAreaElement).value).toBe(requested.web[0])
      await w.get('nav button:last-child').trigger('click')
      const guide = w.get('[data-testid="site-guide"]')
      expect(guide.text()).toContain(active.web[0])
      expect(guide.text()).not.toContain(requested.web[0])
    } finally {
      w.unmount()
    }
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

  it('allows a paused owner to view previous codes without issuing more', async () => {
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site: { ...site, state: 'paused' } })
    vi.mocked(listBalanceCodes).mockResolvedValueOnce({ items: [], pages: 1 })
    const w = mount(PartnerView)
    await flushPromises()
    await w.findAll('nav button').find(btn => btn.text() === 'partner.admin.codes')!.trigger('click')
    await flushPromises()
    expect(w.text()).toContain('partner.transfer.paused')
    expect(w.get('section form button').attributes('disabled')).toBeDefined()
    await w.get('section form').trigger('submit')
    expect(issueBalanceCodes).not.toHaveBeenCalled()
    w.unmount()
  })

  it.each([false, true])('exports the right columns for code type %s', async (balanceCodes) => {
    const item = { id: 1, code: 'sample-code', status: 'unused', created_at: '', used_at: null, used_by: null }
    const stock = { ...item, value: 25, batch_id: 77 }
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    if (balanceCodes) {
      vi.mocked(listBalanceCodes).mockResolvedValueOnce({ items: [], pages: 1 })
      vi.mocked(exportBalanceCodes).mockResolvedValueOnce([stock])
    } else {
      vi.mocked(listInvitations).mockResolvedValueOnce({ items: [], pages: 1 })
      vi.mocked(exportInvitations).mockResolvedValueOnce([item])
    }
    const capture = vi.fn<(value: Blob) => string>(() => 'blob:synthetic')
    const stop = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
    vi.stubGlobal('URL', class extends URL {
      static createObjectURL = (value: Blob | MediaSource) => capture(value as Blob)
      static revokeObjectURL = vi.fn()
    })
    const page = mount(PartnerView)
    try {
      await flushPromises()
      const label = balanceCodes ? 'partner.admin.codes' : 'partner.admin.invitations'
      await page.findAll('nav button').find(b => b.text() === label)!.trigger('click')
      await flushPromises()
      const button = page.findAll('button').find(b => b.text() === 'partner.invitations.export')!
      await button.trigger('click')
      await flushPromises()
      expect(capture).toHaveBeenCalledOnce()
      const reader = new FileReader()
      const file = new Promise(resolve => { reader.onload = () => resolve(reader.result) })
      reader.readAsText(capture.mock.calls[0][0])
      expect(await file).toBe(balanceCodes ? 'sample-code\t25\tunused\t77\t\t' : 'sample-code\tunused')
    } finally {
      page.unmount()
      stop.mockRestore()
      vi.unstubAllGlobals()
    }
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


  it('confirms the one-off amount and keeps the stock form available after settlement', async () => {
    const info = { site_id: site.id, available: 60, pending: 20, personal: 80, entry_id: 0, enabled: true, wallet: 0, amount: 0, replayed: false }
    vi.mocked(getOwnerTransfer).mockResolvedValueOnce(info)
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    const w = mount(PartnerView)
    await flushPromises()
    await w.get('[data-testid="wallet-shortcut"]').trigger('click')
    await flushPromises()
    const box = w.get('[data-testid="owner-transfer"]')
    expect(box.get('input').element.value).toBe('60')
    expect(box.text()).toContain('partner.ownerTransfer.pending')
    await box.get('input').setValue('60.01')
    await box.get('form').trigger('submit')
    expect(postOwnerTransfer).not.toHaveBeenCalled()
    await box.get('input').setValue('25')
    const confirm = vi.spyOn(window, 'confirm').mockReturnValueOnce(false).mockReturnValueOnce(true)
    await box.get('form').trigger('submit')
    expect(postOwnerTransfer).not.toHaveBeenCalled()
    vi.mocked(postOwnerTransfer).mockResolvedValueOnce({ ...info, amount: 25, personal: 55, entry_id: 78, wallet: 25, available: 0 })
    await box.get('form').trigger('submit')
    await flushPromises()
    expect(postOwnerTransfer).toHaveBeenCalledTimes(1)
    expect(postOwnerTransfer).toHaveBeenCalledWith(site.id, 25)
    expect(applyBalance).toHaveBeenCalledWith(55)
    expect(box.get('[role="status"]').text()).toContain('partner.ownerTransfer.done')
    expect(box.find('input').exists()).toBe(false)
    expect(w.get('[data-testid="site-wallet"]').text()).toContain('¥25')
    expect(w.get('[data-testid="site-wallet"] input[type="text"]').exists()).toBe(true)
    confirm.mockRestore()
    w.unmount()
  })

  it('reads the receipt after a lost response without posting a second debit', async () => {
    const info = { site_id: site.id, available: 1, pending: 0, personal: 1, entry_id: 0, enabled: true, wallet: 0, amount: 0, replayed: false }
    vi.mocked(getOwnerTransfer).mockResolvedValueOnce(info).mockResolvedValueOnce({ ...info, entry_id: 4, amount: 1, available: 0, personal: 0, enabled: false })
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    vi.mocked(postOwnerTransfer).mockRejectedValueOnce(new Error('Lost response'))
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    const w = mount(PartnerView)
    await flushPromises()
    await w.get('[data-testid="wallet-shortcut"]').trigger('click')
    await flushPromises()
    const box = w.get('[data-testid="owner-transfer"]')
    await box.get('form').trigger('submit')
    await flushPromises()
    expect(box.get('[role="alert"]').text()).toContain('Lost response')
    await box.get('button').trigger('click')
    await flushPromises()
    expect(box.get('[role="status"]').text()).toContain('partner.ownerTransfer.done')
    expect(postOwnerTransfer).toHaveBeenCalledTimes(1)
    expect(box.find('form').exists()).toBe(false)
    confirm.mockRestore()
    w.unmount()
  })

  it('keeps the original history request on mount and rejects a quote for another site', async () => {
    vi.mocked(listWalletEntries).mockClear()
    vi.mocked(postOwnerTransfer).mockClear()
    const info = { site_id: site.id, available: 0, pending: 0, personal: 15, entry_id: 123, enabled: true, wallet: 30, amount: 30, replayed: false }
    vi.mocked(getOwnerTransfer).mockResolvedValueOnce(info).mockResolvedValueOnce({ ...info, site_id: site.id + 1, entry_id: 0, available: 15 })
    vi.mocked(getWorkspace).mockResolvedValueOnce({ ...progress, site })
    const w = mount(PartnerView)
    await flushPromises()
    await w.get('[data-testid="wallet-shortcut"]').trigger('click')
    await flushPromises()
    expect(listWalletEntries).toHaveBeenCalledTimes(1)
    expect(w.get('[data-testid="owner-transfer"] [role="status"]').exists()).toBe(true)
    await w.get('nav button').trigger('click')
    await w.get('[data-testid="wallet-shortcut"]').trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="owner-transfer"] [role="alert"]').text()).toContain('partner.ownerTransfer.changed')
    expect(w.find('[data-testid="owner-transfer"] form').exists()).toBe(false)
    expect(postOwnerTransfer).not.toHaveBeenCalled()
    w.unmount()
  })
})
