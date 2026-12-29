import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UserDashboardQuickStart from '../UserDashboardQuickStart.vue'
import zh from '@/i18n/locales/zh/dashboard'
import { buildQuickConnectLink, canQuickImport, currentTipIndex, importAppForGroup, quickStartTips } from '@/features/brand/config'
import { nextTestKeyName, pickFirstGptGroup } from '@/features/brand/quickKey'

const { list, create, getKeyById, getPublicSettings, getAvailable, showSuccess, showError, copyToClipboard, settings, push } = vi.hoisted(() => ({
  push: vi.fn(),
  list: vi.fn(),
  create: vi.fn(),
  getKeyById: vi.fn(),
  getPublicSettings: vi.fn(),
  getAvailable: vi.fn(),
  showSuccess: vi.fn(),
  showError: vi.fn(),
  copyToClipboard: vi.fn().mockResolvedValue(true),
  settings: { value: { payment_enabled: true } as { payment_enabled: boolean; payment_balance_disabled?: boolean; doc_url?: string; helper_script?: string; partner_preview_only?: boolean; partner_customer?: boolean; tool_site_id?: string; site_brand?: import('@/types').SiteBrand; redeem_page_enabled?: boolean } | null }
}))

vi.mock('@/api/keys', () => ({ keysAPI: { list, create, getById: getKeyById } }))
vi.mock('@/api/auth', () => ({ getPublicSettings }))
vi.mock('@/api/groups', () => ({ userGroupsAPI: { getAvailable } }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 7 } }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess, showError, get cachedPublicSettings() { return settings.value } }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push }) }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => {
    if (key.startsWith('keys.import')) {
      const message = zh.keys[key.slice('keys.'.length) as keyof typeof zh.keys]
      if (typeof message === 'string') return message.replace('{app}', String(params?.app ?? ''))
    }
    return params ? `${key}:${JSON.stringify(params)}` : key
  } })
}))

enableAutoUnmount(afterEach)

const key = (id: number, name: string, platform: string, created_at: string, status = 'active') => ({
  id, name, key: `sk-${id}`, status, created_at, group: { platform, status: 'active' }
})

async function collapsedPanel() {
  return panel({ totalRequests: 11 })
}

async function panel(props: { employee?: boolean; companyOwner?: boolean; totalApiKeys?: number; totalRequests?: number; balance?: number; accountId?: number; statsAccountId?: number } = {}) {
  const w = mount(UserDashboardQuickStart, {
    props: { totalApiKeys: 0, totalRequests: 0, balance: 0, accountId: 7, statsAccountId: 7, ...props },
    global: { stubs: { Icon: true, QqGroupDialog: true, CreateKeyGuideDialog: true, RouterLink: { props: ['to'], template: '<a :data-to="typeof to === \'string\' ? to : JSON.stringify(to)"><slot /></a>' } } }
  })
  await flushPromises()
  return w
}

const done = (w: Awaited<ReturnType<typeof panel>>, step: number) =>
  w.get(`[data-testid="quick-start-step-${step}"] [data-done]`).attributes('data-done') === 'true'

beforeEach(() => {
  vi.clearAllMocks()
  localStorage.clear()
  settings.value = {
    payment_enabled: true,
    doc_url: 'https://guide.example/',
    helper_script: 'https://cdn.example/[host]/helper.ps1',
    site_brand: {
      kind: 'qq_group', account: '12345678', link: 'https://example.org/join', qr_url: '/qr.png',
      group_file_url: '/group-file.png', help: 'Site help', reward: 'Site reward'
    }
  }
  list.mockResolvedValue({ items: [] })
  getPublicSettings.mockReset().mockResolvedValue({ quick_import_image_group_id: -1 })
  getKeyById.mockReset().mockImplementation(async (id: number) => {
    const result = await list.mock.results.at(-1)?.value
    return result?.items.find((item: { id: number }) => item.id === id)
  })
  getAvailable.mockResolvedValue([])
})

describe('quick start panel', () => {
  it('starts with personal keys for employees and hides personal promotions for all company accounts', async () => {
    const employee = await panel({ employee: true })
    expect(employee.get('[data-testid="quick-start-step-1"] a').attributes('data-to')).toBe('/keys')
    expect(employee.get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/purchase')
    expect(employee.find('[data-testid="quick-start-balance"]').exists()).toBe(false)
    const owner = await panel({ companyOwner: true })
    expect(owner.get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/purchase')
    expect(owner.text()).toContain('enterprise.balance')
    for (const account of [employee, owner]) {
      expect(account.find('[data-testid="quick-start-reward"]').exists()).toBe(false)
      expect(account.text()).not.toContain('community.newcomerReward')
      await account.get('[data-testid="quick-start-collapse"]').trigger('click')
      expect(account.get('[data-testid="quick-start-tip"]').attributes('data-tip')).not.toBe('invite')
    }
  })

  it('does not direct employees to subscription-only payments or redemption', async () => {
    settings.value = { payment_enabled: true, payment_balance_disabled: true, redeem_page_enabled: true }
    expect((await panel({ employee: true })).find('[data-testid="quick-start-recharge"]').exists()).toBe(false)
    expect((await panel({ companyOwner: true })).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/redeem')
  })

  it.each(['', '12'])('never distributes the backup address via assistant or helper scripts (site %s)', async (scope) => {
    settings.value = { ...settings.value!, partner_preview_only: true, tool_site_id: scope }
    const w = await panel()
    expect(w.find('[data-testid="auto-connect-entry"]').exists()).toBe(false)
    expect(w.find('[data-testid="quick-start-helper-help"]').exists()).toBe(false)
    expect(w.text()).not.toContain(window.location.origin)
    w.unmount()
  })

  it('shows three steps for newcomers and retains the manual collapse control', async () => {
    const w = await panel()
    expect([1, 2, 3].map(step => done(w, step))).toEqual([false, false, false])
    expect(w.findAll('.qs-steps > li')).toHaveLength(3)
    await w.get('[data-testid="quick-start-collapse"]').trigger('click')
    expect(w.find('[data-testid="quick-start-collapsed"]').exists()).toBe(true)
    await w.get('[data-testid="quick-start-expand"]').trigger('click')
    expect(w.find('[data-testid="quick-start"]').exists()).toBe(true)
    expect((await panel()).find('[data-testid="quick-start"]').exists()).toBe(true)
  })

  it('collapses as soon as the first usage arrives, even after manually expanding the guide', async () => {
    const newcomer = await panel()
    await newcomer.get('[data-testid="quick-start-collapse"]').trigger('click')
    await newcomer.get('[data-testid="quick-start-expand"]').trigger('click')
    expect(newcomer.find('[data-testid="quick-start"]').exists()).toBe(true)
    await newcomer.setProps({ totalRequests: 1 })
    expect(newcomer.find('[data-testid="quick-start-collapsed"]').exists()).toBe(true)
    expect(newcomer.find('[data-testid="quick-start-expand"]').exists()).toBe(false)
    expect(newcomer.find('[data-testid="quick-start"]').exists()).toBe(false)
    expect((await panel()).find('[data-testid="quick-start-collapsed"]').exists()).toBe(true)
    expect((await panel({ accountId: 8, statsAccountId: 8 })).find('[data-testid="quick-start"]').exists()).toBe(true)
    expect(list).not.toHaveBeenCalled()
  })

  it('starts collapsed for a used account without relying on registration time', async () => {
    const w = await panel({ totalRequests: 1 })
    expect(w.find('[data-testid="quick-start-collapsed"]').exists()).toBe(true)
    expect(w.find('[data-testid="quick-start-expand"]').exists()).toBe(false)
    await w.setProps({ accountId: 8, statsAccountId: 8, totalRequests: 0 })
    expect(w.find('[data-testid="quick-start"]').exists()).toBe(true)
  })

  it('does not collapse a different account based on stale dashboard stats', async () => {
    const w = await panel({ accountId: 8, statsAccountId: 7, totalRequests: 1 })
    expect(w.find('[data-testid="quick-start"]').exists()).toBe(true)
    expect(localStorage.getItem('quick-import-key-used:8')).toBeNull()
  })

  it('continues recognizing a used key from the existing list even with zero recorded requests', async () => {
    list.mockResolvedValue({ items: [{ ...key(8, 'Used', 'openai', '2026-12-01'), user_id: 7, last_used_at: '2026-12-12T00:00:00Z' }] })
    const w = await panel({ totalApiKeys: 1, balance: 3 })
    expect(w.find('[data-testid="quick-start-collapsed"]').exists()).toBe(true)
    expect(list).toHaveBeenCalledTimes(1)
    expect(getPublicSettings).not.toHaveBeenCalled()
  })

  it('keeps the guide expanded when the key list fails or shows no evidence', async () => {
    list.mockRejectedValueOnce(new Error('offline'))
    expect((await panel({ totalApiKeys: 1 })).find('[data-testid="quick-start"]').exists()).toBe(true)
    list.mockResolvedValue({ items: [{ ...key(2, 'Other', 'openai', '2026-12-01'), user_id: 8, last_used_at: '2026-12-12T00:00:00Z' }] })
    expect((await panel({ totalApiKeys: 1 })).find('[data-testid="quick-start"]').exists()).toBe(true)
  })

  it('links recharge to purchase, or redeem when payment is off', async () => {
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/purchase')
    settings.value = { payment_enabled: false }
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/redeem')
  })

  it('keeps quick recharge available when the sidebar link is hidden', async () => {
    settings.value = { payment_enabled: false, redeem_page_enabled: false }
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/redeem')
    settings.value = { payment_enabled: true, redeem_page_enabled: false }
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/purchase')
    settings.value = { payment_enabled: false, redeem_page_enabled: true }
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/redeem')
  })

  it('keeps the main shop shortcut out of partner customer dashboards', async () => {
    settings.value = { payment_enabled: false, redeem_page_enabled: true, partner_customer: true }
    const w = await panel()
    expect(w.find('[data-testid="quick-start-recharge"]').exists()).toBe(false)
  })

  it('keeps top-up and connection usable when optional settings are blank', async () => {
    settings.value = { payment_enabled: true }
    const w = await panel()
    for (const id of ['header-help', 'reward', 'group-lead', 'qq-copy', 'qq-scan']) {
      expect(w.find('[data-testid="quick-start-' + id + '"]').exists()).toBe(false)
    }
    for (const id of ['tutorial', 'helper-help', 'install']) {
      expect(w.find('[data-testid="quick-start-' + id + '"]').exists()).toBe(false)
    }
    expect(w.find('[data-testid="auto-connect-entry"]').exists()).toBe(true)
    expect(w.text()).not.toMatch(/\{[^}]+\}|undefined|null|usegoodai\.com/i)
    expect(w.get('[data-testid="quick-start-recharge"]').exists()).toBe(true)
    expect(w.get('[data-testid="quick-start-import-lead"]').text()).toContain('helperIntro')
    await w.get('[data-testid="quick-start-collapse"]').trigger('click')
    expect(w.find('[data-testid="quick-start-copy-qq"]').exists()).toBe(false)
    expect(w.get('[data-testid="quick-start-expand"]').exists()).toBe(true)
  })

  it('copies the QQ number on desktop and links to the group on mobile', async () => {
    const w = await panel()
    await w.get('[data-testid="quick-start-qq-copy"]').trigger('click')
    expect(copyToClipboard).toHaveBeenCalledWith('12345678', 'community.copied')
    expect(w.get('[data-testid="quick-start-qq-mobile"]').attributes('href')).toBe('https://example.org/join')
  })

  it('retains the QQ link, tutorial destinations and four non-interactive screenshots', async () => {
    const w = await panel({ balance: 3 })
    const connect = w.get('[data-testid="quick-start-step-2"]')
    expect(connect.get('[data-testid="quick-start-step-badge"]').text()).toBe('dashboard.quickStart.step3Badge')
    expect(connect.get('[data-testid="quick-start-group-join"]').text()).toContain('12345678')
    expect(connect.get('[data-testid="quick-start-group-join"] img').attributes('src')).toBe('/brand/qq-penguin.png')
    const links = connect.get('[data-testid="quick-start-install"]').findAll('a')
    expect(links.map(link => link.attributes('href'))).toEqual([
      'https://guide.example/codex/', 'https://guide.example/claude/desktop', 'https://guide.example/clients/antigravity'
    ])
    expect(links.every(link => link.attributes('target') === '_blank')).toBe(true)
    const toggle = connect.get('[data-testid="quick-start-connect-pictures-toggle"]')
    expect(toggle.attributes('aria-expanded')).toBe('false')
    expect(w.findAll('.qs-steps img.tutorial-image')).toHaveLength(2)
    await toggle.trigger('click')
    expect(toggle.attributes('aria-expanded')).toBe('true')
    const images = w.findAll('.qs-steps img.tutorial-image')
    expect(images).toHaveLength(4)
    expect(images.every(image => !image.element.closest('a, button, [role="button"]'))).toBe(true)
    expect(images.every(image => image.attributes('title') === undefined)).toBe(true)
    await toggle.trigger('click')
    expect(w.find('[data-testid="quick-start-connect-pictures"]').exists()).toBe(false)
    expect(w.find('[data-testid="quick-start-key-select"]').exists()).toBe(false)
    expect(w.find('[data-testid="quick-start-import"]').exists()).toBe(false)
    expect(w.find('[data-testid="quick-start-create"]').exists()).toBe(false)
    const dialog = w.findAllComponents({ name: 'QqGroupDialog' }).at(-1)!
    await connect.get('[data-testid="quick-start-group-join"]').trigger('click')
    expect(dialog.props('show')).toBe(true)
    expect(create).not.toHaveBeenCalled()
    expect(getPublicSettings).not.toHaveBeenCalled()
  })

  it('closes only the picture guide when the quick-start panel leaves the viewport', async () => {
    const callbacks: IntersectionObserverCallback[] = []
    const observe = vi.fn()
    const disconnect = vi.fn()
    vi.stubGlobal('IntersectionObserver', class {
      constructor(callback: IntersectionObserverCallback) { callbacks.push(callback) }
      observe = observe
      disconnect = disconnect
    })
    try {
      const w = await panel({ balance: 3 })
      const toggle = w.get('[data-testid="quick-start-connect-pictures-toggle"]')
      expect(toggle.attributes('aria-expanded')).toBe('false')
      await toggle.trigger('click')
      expect(observe).toHaveBeenCalledWith(w.get('[data-testid="quick-start"]').element)

      const report = (index: number, isIntersecting: boolean) => callbacks[index](
        [{ isIntersecting } as IntersectionObserverEntry],
        {} as IntersectionObserver
      )
      report(0, true)
      await flushPromises()
      expect(toggle.attributes('aria-expanded')).toBe('true')
      report(0, false)
      await flushPromises()
      expect(w.find('[data-testid="quick-start"]').exists()).toBe(true)
      expect(toggle.attributes('aria-expanded')).toBe('false')
      expect(disconnect).toHaveBeenCalledTimes(1)

      await toggle.trigger('click')
      report(0, false)
      await flushPromises()
      expect(toggle.attributes('aria-expanded')).toBe('true')
      window.dispatchEvent(new Event('pagehide'))
      await flushPromises()
      expect(toggle.attributes('aria-expanded')).toBe('false')
      expect(disconnect).toHaveBeenCalledTimes(2)
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('preserves the original recharge guidance and highlights the connection step after top-up', async () => {
    const w = await panel()
    expect(w.get('[data-testid="quick-start-step-1"]').classes()).toContain('step-guide')
    expect(w.get('[data-testid="quick-start-reward"]').element.parentElement?.querySelector('[data-testid="guide-bubble"]')?.textContent).toContain('Site reward')
    await w.setProps({ balance: 1 })
    expect(w.get('[data-testid="quick-start-step-2"]').classes()).toContain('step-guide')
    expect(w.find('[data-testid="guide-bubble"]').exists()).toBe(false)
  })
})

describe('PowerShell helper instructions', () => {
  const command = "irm 'https://cdn.example/" + window.location.hostname + "/helper.ps1' | iex"

  it.each(['quick-start-helper-command', 'quick-start-helper-copy'])('copies the exact command and toast message when clicking %s', async (testId) => {
    const w = await panel()
    const help = w.get('[data-testid="quick-start-helper-help"]')
    expect((help.element as HTMLDetailsElement).open).toBe(false)
    expect(help.findAll('ol > li')).toHaveLength(3)
    await w.get(`[data-testid="${testId}"]`).trigger('click')
    await flushPromises()
    expect(copyToClipboard).toHaveBeenCalledWith(command, 'dashboard.quickStart.step3HelperCopied')
  })

  it('hides PowerShell on Mac and preserves the QQ entry and system hint', async () => {
    const ua = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)')
    try {
      const w = await panel()
      expect(w.find('[data-testid="quick-start-helper-help"]').exists()).toBe(false)
      expect(w.get('[data-testid="quick-start-group-join"]').text()).toContain('12345678')
      expect(w.get('[data-testid="quick-start-trust"]').text()).toBe('dashboard.quickStart.step3TrustMac')
    } finally {
      ua.mockRestore()
    }
  })
})

describe('help to keep newcomers', () => {
  it('asks for help from the header and the QQ bar, with the scan button left of the tutorial', async () => {
    const w = await panel()
    const dialog = w.findAllComponents({ name: 'QqGroupDialog' }).at(-1)!
    await w.get('[data-testid="quick-start-header-help"]').trigger('click')
    expect(dialog.props('show')).toBe(true)
    expect(w.get('[data-testid="quick-start-header-help"]').text()).toBe('Site help')
    expect(w.get('[data-testid="quick-start-qq-help"]').text()).toBe('Site help')
    const html = w.html()
    expect(html.indexOf('quick-start-qq-scan')).toBeLessThan(html.indexOf('quick-start-tutorial'))
    expect(w.get('[data-testid="quick-start-qq-scan"]').classes()).not.toContain('btn-sm')
  })
})

describe('rotating tips on the collapsed bar', () => {
  const H = 3600_000
  it('switches every 5 hours by absolute time, so everyone sees the same tip', () => {
    expect(quickStartTips.map((x) => x.id)).toEqual(['invite', 'newChat', 'oneAccount', 'keySafe', 'error'])
    expect(currentTipIndex(0)).toBe(0)
    expect(currentTipIndex(5 * H - 1)).toBe(0)
    expect(currentTipIndex(5 * H)).toBe(1)
    expect(currentTipIndex(4 * 5 * H)).toBe(4)
    expect(currentTipIndex(5 * 5 * H)).toBe(0)
  })

  it('shows the current tip with its action on the collapsed bar only', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    try {
      vi.setSystemTime(0)
      const invite = await collapsedPanel()
      expect(invite.get('[data-testid="quick-start-tip"]').attributes('data-tip')).toBe('invite')
      expect(invite.get('[data-testid="quick-start-tip"]').text()).toContain('dashboard.quickStart.tips.invite')
      expect(invite.get('[data-testid="quick-start-tip-action"]').attributes('data-to')).toBe('/affiliate')
      expect((await panel({ accountId: 8, statsAccountId: 8 })).find('[data-testid="quick-start-tip"]').exists()).toBe(false)

      vi.setSystemTime(5 * H)
      expect((await collapsedPanel()).find('[data-testid="quick-start-tip-action"]').exists()).toBe(false)

      vi.setSystemTime(4 * 5 * H)
      const error = await collapsedPanel()
      const dialog = error.findAllComponents({ name: 'QqGroupDialog' }).at(0)!
      await error.get('[data-testid="quick-start-tip-action"]').trigger('click')
      expect(dialog.props('show')).toBe(true)
    } finally {
      vi.useRealTimers()
    }
  })
})

describe('shared quick key utilities', () => {
  it('picks names and the default group the same way everywhere', () => {
    const groups = [
      { id: 2, name: 'Gemini', platform: 'gemini', sort_order: 0 },
      { id: 1, name: 'Claude', platform: 'anthropic', sort_order: 1 },
      { id: 7, name: 'GPT 备用', platform: 'openai', sort_order: 5 },
      { id: 3, name: 'GPT 满血', platform: 'openai', sort_order: 2 }
    ]
    expect(nextTestKeyName([], '测试')).toBe('测试')
    expect(nextTestKeyName(['测试', '测试1', ' 测试3 '], '测试')).toBe('测试2')
    expect(pickFirstGptGroup(groups as never, -1)?.id).toBe(3)
    expect(pickFirstGptGroup([groups[0]] as never, -1)).toBeNull()
  })
})

describe('buildQuickConnectLink', () => {
  it('only changes app between Codex and Claude links', () => {
    expect(buildQuickConnectLink('sk-a+b', '测试', 'claude')).toBe('usegoodai://import?v=1&app=claude&key=sk-a%2Bb&name=%E6%B5%8B%E8%AF%95')
    expect(buildQuickConnectLink('sk-x', undefined, 'claude')).toBe('usegoodai://import?v=1&app=claude&key=sk-x')
  })

  it('preserves platform visibility and skips OpenAI when no rollout choice is saved', () => {
    expect(importAppForGroup({ platform: 'anthropic' })).toBe('claude')
    expect(importAppForGroup({ platform: 'openai' }, -1)).toBe('codex')
    for (const group of [{ platform: 'openai' }, { platform: 'antigravity' }, { platform: 'composite' }, {}, null, undefined]) {
      expect(importAppForGroup(group)).toBeNull()
    }
    expect(canQuickImport({ platform: 'openai' }, -1)).toBe(true)
    expect(canQuickImport({ platform: 'openai' })).toBe(false)
    expect(importAppForGroup({ id: 4, platform: 'openai', status: 'active' }, 4)).toBe('image')
    expect(canQuickImport({ id: 4, platform: 'openai', status: 'disabled' }, 4)).toBe(false)
    expect(canQuickImport({ id: 4, platform: 'anthropic', status: 'active' }, 4)).toBe(false)
    expect(canQuickImport({ platform: 'anthropic' })).toBe(true)
    expect(importAppForGroup({ platform: 'gemini' })).toBe('antigravity')
    expect(canQuickImport({ platform: 'gemini' })).toBe(true)
    expect(importAppForGroup({ id: 4, platform: 'gemini', status: 'active' }, 4)).toBe('antigravity')
    expect(canQuickImport(null)).toBe(false)
  })

  it('only imports the designated active composite drawing group', () => {
    const group = { id: 47, platform: 'composite', status: 'active' }
    expect(importAppForGroup(group, 47)).toBe('image')
    expect(importAppForGroup(group, 48)).toBeNull()
    expect(importAppForGroup({ ...group, status: 'disabled' }, 47)).toBeNull()
    expect(buildQuickConnectLink('synthetic', undefined, importAppForGroup(group, 47)!)).toContain('app=image')
  })

  it('matches the helper link format', () => {
    expect(buildQuickConnectLink('sk-a+b', '测试')).toBe('usegoodai://import?v=2&app=codex&key=sk-a%2Bb&name=%E6%B5%8B%E8%AF%95')
    expect(buildQuickConnectLink('sk-x')).toBe('usegoodai://import?v=2&app=codex&key=sk-x')
    expect(buildQuickConnectLink('sk-a+b&c=1', '测试 & +', 'antigravity')).toBe('usegoodai://import?v=2&app=antigravity&key=sk-a%2Bb%26c%3D1&name=%E6%B5%8B%E8%AF%95+%26+%2B')
    expect(buildQuickConnectLink('sk-x', undefined, 'image')).toBe('usegoodai://import?v=2&app=image&key=sk-x')
  })

  it('RMB quick start balance excludes dollars', async () => {
    const wrapper = await panel({ balance: 12.34 })
    const balance = wrapper.get('[data-testid="quick-start-balance"]').text()
    expect.soft(balance).toBe('¥12.34')
    expect.soft(balance).not.toContain('$')
  })

})
