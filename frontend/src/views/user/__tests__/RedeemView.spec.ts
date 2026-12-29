import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { authAPI } from '@/api'
import RedeemView from '../RedeemView.vue'

const { redeem, getHistory, refreshUser, fetchActiveSubscriptions, showError, showWarning, showSuccess, account } = vi.hoisted(() => ({
  account: { balance: 10, concurrency: 2 } as { balance: number; concurrency: number; enterprise_role?: 'admin' | 'owner'; enterprise_id?: number },
  redeem: vi.fn(),
  getHistory: vi.fn(),
  refreshUser: vi.fn(),
  fetchActiveSubscriptions: vi.fn(),
  showError: vi.fn(),
  showWarning: vi.fn(),
  showSuccess: vi.fn(),
}))

vi.mock('@/api', () => ({
  redeemAPI: { redeem, getHistory },
  authAPI: { getPublicSettings: vi.fn().mockResolvedValue({}) },
}))
vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({ user: account, refreshUser }),
}))
vi.mock('@/stores/subscriptions', () => ({
  useSubscriptionStore: () => ({ fetchActiveSubscriptions }),
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError, showWarning, showSuccess,
    cachedPublicSettings: { redeem_shop_url: 'https://inactive.example.org/old' },
  }),
}))
vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

async function submitCode() {
  const wrapper = mount(RedeemView, {
    global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } },
  })
  await flushPromises()
  await wrapper.get('input#code').setValue(' REDEEM-CODE ')
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  return wrapper
}

describe('RedeemView refresh after redemption', () => {
  it('opens the public shop without forwarding the login, fills once, and waits for confirmation', async () => {
    const url = 'https://example.org/shop/demo?product=42'
    const code = '12345678abcdef0012345678abcdef00'
    const board = Object.assign(new EventTarget(), { readText: vi.fn().mockResolvedValue('previous') })
    vi.stubGlobal('navigator', { clipboard: board, permissions: { query: async () => ({ state: 'granted' }) } })
    const focus = vi.spyOn(document, 'hasFocus').mockReturnValue(true)
    vi.mocked(authAPI.getPublicSettings).mockResolvedValueOnce({
      redeem_page_enabled: false, redeem_shop_url: url
    } as Awaited<ReturnType<typeof authAPI.getPublicSettings>>)
    const wrapper = mount(RedeemView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } }
    })
    try {
      await flushPromises()
      expect(authAPI.getPublicSettings).toHaveBeenCalledTimes(1)
      const frame = wrapper.get('iframe').element
      expect(wrapper.get('a[target="_blank"]').attributes('href')).toBe(url)
      expect(frame.getAttribute('src')).toBe(url)
      expect(frame.getAttribute('referrerpolicy')).toBe('no-referrer')
      expect(frame.getAttribute('allow')).toContain("clipboard-read 'none'")
      expect(wrapper.get('aside').text()).toContain('redeem.records')
      const field = wrapper.get<HTMLInputElement>('#code')
      await wrapper.get('[aria-pressed]').trigger('click')
      await flushPromises()
      expect(field.element.value).toBe('')
      const copy = async (text: string) => {
        board.readText.mockResolvedValue(text)
        board.dispatchEvent(new Event('clipboardchange'))
        await flushPromises()
      }
      const nextCode = 'd'.repeat(32)
      let resolveClipboard!: (value: string) => void
      board.readText.mockReturnValueOnce(new Promise<string>((resolve) => { resolveClipboard = resolve }))
      board.dispatchEvent(new Event('clipboardchange'))
      await field.setValue('still typing')
      resolveClipboard(nextCode)
      await flushPromises()
      expect(field.element.value).toBe('still typing')
      await field.setValue('')
      await copy('sk-' + code)
      expect(field.element.value).toBe('')
      await copy(code + '\n' + 'a'.repeat(32))
      expect(field.element.value).toBe('')
      expect(wrapper.text()).toContain('redeem.multiple')
      await copy('卡密：' + code)
      expect(field.element.value).toBe(code)
      expect(wrapper.find('.code-ready').exists()).toBe(true)
      expect(redeem).not.toHaveBeenCalled()
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(redeem).toHaveBeenCalledTimes(1)
      expect(redeem).toHaveBeenCalledWith(code)
      expect(wrapper.get('iframe').element).toBe(frame)
      await copy(code)
      expect(field.element.value).toBe('')
      await field.setValue('custom-code')
      await copy('a'.repeat(32))
      expect(field.element.value).toBe('custom-code')
      await wrapper.get('[aria-pressed]').trigger('click')
      await field.setValue('')
      await copy('a'.repeat(32))
      expect(field.element.value).toBe('')
    } finally {
      wrapper.unmount()
      focus.mockRestore()
      vi.unstubAllGlobals()
    }
  })

  it('uses exactly the current shop on each visit, and still redeems an existing code after both shops are cleared', async () => {
    for (const url of [
      'https://shop.example.org/store/A',
      'https://shop.example.org/store/B',
      'https://other.example.org/store/C',
      ''
    ]) {
      vi.mocked(authAPI.getPublicSettings).mockResolvedValueOnce({
        redeem_page_enabled: false, redeem_shop_url: url
      } as Awaited<ReturnType<typeof authAPI.getPublicSettings>>)
      const wrapper = mount(RedeemView, {
        global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } }
      })
      try {
        await flushPromises()
        if (url) {
          expect(wrapper.findAll('iframe').map(frame => frame.attributes('src'))).toEqual([url])
          expect(wrapper.get('a[target="_blank"]').attributes('href')).toBe(url)
        } else {
          expect(wrapper.find('iframe').exists()).toBe(false)
          expect(wrapper.find('a[target="_blank"]').exists()).toBe(false)
          await wrapper.get('#code').setValue('LOCAL-CUSTOM-CODE')
          await wrapper.get('form').trigger('submit')
          await flushPromises()
          expect(redeem).toHaveBeenCalledWith('LOCAL-CUSTOM-CODE')
          expect(wrapper.text()).toContain('Code applied')
        }
      } finally {
        wrapper.unmount()
      }
    }
    expect(authAPI.getPublicSettings).toHaveBeenCalledTimes(4)
    expect(redeem).toHaveBeenCalledTimes(1)
  })

  it('moves focus to the code on mobile without a route change or shop reload', async () => {
    vi.mocked(authAPI.getPublicSettings).mockResolvedValueOnce({
      redeem_shop_url: 'https://example.org/new'
    } as Awaited<ReturnType<typeof authAPI.getPublicSettings>>)
    const wrapper = mount(RedeemView, {
      attachTo: document.body,
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } }
    })
    try {
      await flushPromises()
      const frame = wrapper.get('iframe').element
      const jump = wrapper.findAll('button').find(button => button.text() === 'redeem.skipToRedeem')!
      await jump.trigger('click')
      expect(document.activeElement).toBe(wrapper.get('input#code').element)
      expect(wrapper.get('iframe').element).toBe(frame)
    } finally {
      wrapper.unmount()
    }
  })

  it('leaves the form usable when the shop is empty and clipboard access fails', async () => {
    vi.stubGlobal('navigator', { clipboard: { readText: vi.fn().mockRejectedValue(new Error('denied')) } })
    const wrapper = mount(RedeemView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } }
    })
    try {
      await flushPromises()
      expect(wrapper.find('iframe').exists()).toBe(false)
      await wrapper.get('form button[type="button"]').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('redeem.manualPaste')
      const field = wrapper.get<HTMLInputElement>('#code')
      await field.trigger('paste', { clipboardData: { getData: () => '卡密：12345678-ABCDEF00-12345678-ABCDEF00' } })
      expect(field.element.value).toBe('12345678-ABCDEF00-12345678-ABCDEF00')
      expect(redeem).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      vi.unstubAllGlobals()
    }
  })

  beforeEach(() => {
    vi.clearAllMocks()
    redeem.mockResolvedValue({ type: 'balance', value: 20, message: 'Code applied' })
    getHistory.mockResolvedValue({ items: [], total: 0 })
    refreshUser.mockResolvedValue({ balance: 30, concurrency: 2 })
    fetchActiveSubscriptions.mockResolvedValue([])
    vi.spyOn(console, 'error').mockImplementation(() => {})
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it.each(['admin', 'owner'] as const)('keeps the shop and the correct company wallet for %s', async role => {
    account.enterprise_role = role
    account.enterprise_id = 12
    vi.mocked(authAPI.getPublicSettings).mockResolvedValueOnce({
      redeem_shop_url: 'https://example.org/shop'
    } as Awaited<ReturnType<typeof authAPI.getPublicSettings>>)
    const wrapper = mount(RedeemView, {
      global: { stubs: {
        AppLayout: { template: '<div><slot /></div>' }, Icon: true,
        RouterLink: { props: ['to'], template: '<a :href="to"><slot /></a>' },
      } },
    })
    try {
      await flushPromises()
      expect(wrapper.get('iframe').attributes('src')).toBe('https://example.org/shop')
      expect(wrapper.text()).not.toContain('redeem.concurrency')
      await wrapper.get('#code').setValue('COMPANY-CODE')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(redeem).toHaveBeenCalledWith('COMPANY-CODE')
      if (role === 'admin') {
        expect(wrapper.text()).toContain('enterprise.companyRedeem')
        expect(wrapper.text()).not.toContain('¥10.00')
        expect(wrapper.get('a[href="/enterprise?tab=finance"]').text()).toContain('enterprise.ledger')
        expect(getHistory).not.toHaveBeenCalled()
        expect(wrapper.find('.history').exists()).toBe(false)
      } else {
        expect(wrapper.text()).toContain('enterprise.balance')
        expect(wrapper.text()).toContain('¥10.00')
        expect(wrapper.find('.history').exists()).toBe(true)
        expect(getHistory).toHaveBeenCalledTimes(2)
      }
    } finally {
      wrapper.unmount()
      delete account.enterprise_id
      delete account.enterprise_role
    }
  })

  it.each(['balance', 'concurrency', 'subscription'])(
    'keeps a successful %s redemption when profile refresh fails', async (type) => {
      redeem.mockResolvedValue({ type, value: 20, message: 'Code applied' })
      refreshUser.mockRejectedValue({ status: 503, message: 'Service unavailable' })
      getHistory.mockResolvedValueOnce({ items: [], total: 0 }).mockResolvedValueOnce({ total: 1, items: [{
        id: 1, code: 'REDEEM-CODE', type, value: 20, used_at: '2026-03-08T00:00:00Z',
      }] })

      const wrapper = await submitCode()

      expect(redeem).toHaveBeenCalledWith('REDEEM-CODE')
      expect(showError).not.toHaveBeenCalled()
      expect(showWarning).toHaveBeenCalledWith('redeem.userRefreshFailed')
      expect(showSuccess).toHaveBeenCalledWith('redeem.codeRedeemSuccess')
      expect(wrapper.text()).toContain('Code applied')
      expect(wrapper.text()).not.toContain('redeem.failedToRedeem')
      expect((wrapper.get('input#code').element as HTMLInputElement).value).toBe('')
      expect((wrapper.get('input#code').element as HTMLInputElement).disabled).toBe(false)
      expect(getHistory).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).toContain('REDEEM-C...')
      if (type === 'subscription') {
        expect(fetchActiveSubscriptions).toHaveBeenCalledWith(true)
      } else {
        expect(fetchActiveSubscriptions).not.toHaveBeenCalled()
      }
      wrapper.unmount()
    }
  )

  it('shows the reason returned by the API client and keeps the input for correction', async () => {
    redeem.mockRejectedValue({ message: 'Expired demo code' })
    const wrapper = await submitCode()
    expect(wrapper.text()).toContain('Expired demo code')
    expect(wrapper.get<HTMLInputElement>('#code').element.value.trim()).toBe('REDEEM-CODE')
    wrapper.unmount()
  })

  it('pages on the server, changes size, and resets page and total after redeeming', async () => {
    getHistory.mockResolvedValue({ items: [], total: 101 })
    const wrapper = mount(RedeemView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } },
    })
    await flushPromises()
    const button = (text: string) => wrapper.findAll('button').find(b => b.text() === text)!
    expect(getHistory).toHaveBeenLastCalledWith(1, 20)
    expect(button('pagination.previous').attributes('disabled')).toBeDefined()
    await button('pagination.next').trigger('click')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(2, 20)
    await button('pagination.previous').trigger('click')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(1, 20)
    expect(wrapper.findAll('select option').map(o => o.text())).toEqual(['20', '50', '100'])
    await wrapper.get('select').setValue('50')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(1, 50)
    await wrapper.get('select').setValue('100')
    await flushPromises()
    await button('pagination.next').trigger('click')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(2, 100)
    expect(button('pagination.next').attributes('disabled')).toBeDefined()
    getHistory.mockResolvedValue({ items: [], total: 102 })
    await wrapper.get('input#code').setValue('NEW-CODE')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(1, 100)
    expect(wrapper.text()).toContain('102')
    expect(button('pagination.previous').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it('restores the loaded size and keeps rows and navigation usable after a size request fails', async () => {
    const item = { id: 1, code: 'OLD-ROWS', type: 'balance', value: 20, used_at: '2026-03-08T00:00:00Z' }
    getHistory.mockResolvedValue({ items: [item], total: 61 })
    const wrapper = mount(RedeemView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } },
    })
    await flushPromises()
    const button = (text: string) => wrapper.findAll('button').find(b => b.text() === text)!
    await button('pagination.next').trigger('click')
    await flushPromises()
    let rejectRequest!: (error: Error) => void
    getHistory.mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectRequest = reject }))
    await wrapper.get('select').setValue('50')
    expect(getHistory).toHaveBeenLastCalledWith(1, 50)
    expect(button('pagination.next').attributes('disabled')).toBeDefined()
    rejectRequest(new Error('Network error'))
    await flushPromises()
    expect(wrapper.get('select').element.value).toBe('20')
    expect(wrapper.text()).toContain('OLD-ROWS')
    expect(wrapper.text()).toContain('61')
    expect(button('pagination.previous').attributes('disabled')).toBeUndefined()
    expect(button('pagination.next').attributes('disabled')).toBeUndefined()
    expect(showError).toHaveBeenCalledWith('redeem.historyLoadFailed')
    await button('pagination.next').trigger('click')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(3, 20)
    await wrapper.get('select').setValue('50')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(1, 50)
    expect(wrapper.get('select').element.value).toBe('50')
    expect(button('pagination.previous').attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })

  it.each(['success', 'failure'])('ignores a stale history %s after a newer size request succeeds', async (outcome) => {
    let resolveOld!: (value: unknown) => void
    let rejectOld!: (error: Error) => void
    getHistory.mockImplementationOnce(() => new Promise((resolve, reject) => {
      resolveOld = resolve
      rejectOld = reject
    }))
    const wrapper = mount(RedeemView, {
      global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true } },
    })
    getHistory.mockResolvedValue({ items: [{
      id: 2, code: 'NEW-ROWS', type: 'balance', value: 30, used_at: '2026-03-08T00:00:00Z',
    }], total: 61 })
    // Force overlapping requests to exercise responses arriving out of order.
    await wrapper.get('select').setValue('50')
    await flushPromises()
    const button = (text: string) => wrapper.findAll('button').find(b => b.text() === text)!
    await button('pagination.next').trigger('click')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(2, 50)
    if (outcome === 'success') {
      resolveOld({ items: [], total: 0 })
    } else {
      rejectOld(new Error('Stale network error'))
    }
    await flushPromises()
    expect(wrapper.get('select').element.value).toBe('50')
    expect(wrapper.text()).toContain('NEW-ROWS')
    expect(wrapper.text()).toContain('61')
    expect(button('pagination.previous').attributes('disabled')).toBeUndefined()
    expect(button('pagination.next').attributes('disabled')).toBeDefined()
    expect(wrapper.get('select').attributes('disabled')).toBeUndefined()
    expect(showError).not.toHaveBeenCalled()
    await button('pagination.previous').trigger('click')
    await flushPromises()
    expect(getHistory).toHaveBeenLastCalledWith(1, 50)
    wrapper.unmount()
  })

  it('disables both paging buttons for empty history', async () => {
    const wrapper = await submitCode()
    for (const button of wrapper.findAll('button').filter(b => b.text().startsWith('pagination.'))) {
      expect(button.attributes('disabled')).toBeDefined()
    }
    wrapper.unmount()
  })

  it('finishes normally without a warning when profile refresh succeeds', async () => {
    const wrapper = await submitCode()

    expect(refreshUser).toHaveBeenCalledOnce()
    expect(showWarning).not.toHaveBeenCalled()
    expect(showError).not.toHaveBeenCalled()
    expect(showSuccess).toHaveBeenCalledWith('redeem.codeRedeemSuccess')
    expect((wrapper.get('input#code').element as HTMLInputElement).value).toBe('')
    wrapper.unmount()
  })

  it('preserves the existing subscription refresh warning after successful redemption', async () => {
    redeem.mockResolvedValue({ type: 'subscription', value: 20, message: 'Code applied' })
    fetchActiveSubscriptions.mockRejectedValue(new Error('Network Error'))
    const wrapper = await submitCode()

    expect(showWarning).toHaveBeenCalledWith('redeem.subscriptionRefreshFailed')
    expect(showError).not.toHaveBeenCalled()
    expect(showSuccess).toHaveBeenCalledWith('redeem.codeRedeemSuccess')
    expect(getHistory).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it('shows the retry instruction from the normalized wallet conflict and keeps the original code', async () => {
    const message = '分站钱包余额不足，请联系站长补货后重试，兑换码仍可使用'
    redeem.mockRejectedValueOnce({ status: 409, reason: 'PARTNER_WALLET_SHORT', message })
    const wrapper = await submitCode()
    expect(wrapper.text()).toContain(message)
    expect((wrapper.get('input#code').element as HTMLInputElement).value).toBe(' REDEEM-CODE ')
    expect(refreshUser).not.toHaveBeenCalled()
    expect(showSuccess).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('keeps the code and reports failure when the redemption request itself fails', async () => {
    redeem.mockRejectedValue({ response: { data: { detail: 'Invalid code' } } })
    const wrapper = await submitCode()

    expect(showError).toHaveBeenCalledWith('redeem.redeemFailed')
    expect(wrapper.text()).toContain('Invalid code')
    expect(wrapper.text()).not.toContain('Code applied')
    expect((wrapper.get('input#code').element as HTMLInputElement).value).toBe(' REDEEM-CODE ')
    expect(refreshUser).not.toHaveBeenCalled()
    expect(fetchActiveSubscriptions).not.toHaveBeenCalled()
    expect(getHistory).toHaveBeenCalledOnce()
    expect(showSuccess).not.toHaveBeenCalled()
    expect(showWarning).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('RMB current, credited, new and history balances exclude dollars', async () => {
    redeem.mockResolvedValue({ type: 'balance', value: 20, new_balance: 30, message: 'Code applied' })
    getHistory.mockResolvedValue({ total: 2, items: [
      { id: 1, code: 'RMB-CREDIT', type: 'balance', value: 20, used_at: '2026-11-09T00:00:00Z' },
      { id: 2, code: 'RMB-DEBIT', type: 'admin_balance', value: -5, used_at: '2026-11-09T00:00:00Z' },
    ] })
    const wrapper = await submitCode()
    for (const value of ['¥10.00', '¥20.00', '¥30.00', '+¥20.00', '¥-5.00']) expect.soft(wrapper.text()).toContain(value)
    const credited = wrapper.findAll('p').find(row => row.text().startsWith('redeem.added:'))!.text()
    expect.soft(credited).toBe('redeem.added: ¥20.00')
    expect.soft(credited).not.toContain('$')
    const newBalance = wrapper.findAll('p').find(row => row.text().startsWith('redeem.newBalance:'))!.text()
    expect.soft(newBalance).toBe('redeem.newBalance: ¥30.00')
    expect.soft(newBalance).not.toContain('$')
    expect.soft(wrapper.text()).not.toContain('$')
    wrapper.unmount()
  })

  it.each(['concurrency', 'subscription'])('preserves %s result and history without currency', async (type) => {
    redeem.mockResolvedValue({ type, value: 20, group_name: 'Fixture plan', validity_days: 30, message: 'Code applied' })
    getHistory.mockResolvedValue({ total: 1, items: [{ id: 1, code: 'NON-MONEY', type, value: 20, validity_days: 30, used_at: '2026-11-09T00:00:00Z' }] })
    const wrapper = await submitCode()
    const result = wrapper.findAll('h3').find(el => el.text() === 'redeem.redeemSuccess')!.element.parentElement!.textContent!
    expect(result).not.toMatch(/[$¥]/)
    const history = wrapper.get('.text-right').text()
    expect(history).not.toMatch(/[$¥]/)
    expect(history).toContain(type === 'concurrency' ? '+20' : '30')
    wrapper.unmount()
  })

})
