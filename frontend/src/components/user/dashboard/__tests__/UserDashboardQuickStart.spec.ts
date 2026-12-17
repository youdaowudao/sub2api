import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UserDashboardQuickStart from '../UserDashboardQuickStart.vue'
import en from '@/i18n/locales/en/dashboard'
import zh from '@/i18n/locales/zh/dashboard'
import { buildQuickConnectLink, canQuickImport, currentTipIndex, importAppForGroup, quickConnect, quickStartTips } from '@/features/brand/config'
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
  settings: { value: { payment_enabled: true } as { payment_enabled: boolean; redeem_page_enabled?: boolean } | null }
}))

vi.mock('@/api/keys', () => ({ keysAPI: { list, create, getById: getKeyById } }))
vi.mock('@/api/auth', () => ({ getPublicSettings }))
vi.mock('@/api/groups', () => ({ userGroupsAPI: { getAvailable } }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard }) }))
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
  const w = await panel({ totalRequests: 11 })
  await w.get('[data-testid="quick-start-collapse"]').trigger('click')
  return w
}

async function panel(props: { totalApiKeys?: number; totalRequests?: number; balance?: number; accountId?: number; statsAccountId?: number } = {}) {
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
  settings.value = { payment_enabled: true }
  list.mockResolvedValue({ items: [] })
  getPublicSettings.mockReset().mockResolvedValue({ quick_import_image_group_id: -1 })
  getKeyById.mockReset().mockImplementation(async (id: number) => {
    const result = await list.mock.results.at(-1)?.value
    return result?.items.find((item: { id: number }) => item.id === id)
  })
  getAvailable.mockResolvedValue([])
})

describe('quick start panel', () => {
  it('never collapses on its own, however many usage records there are', async () => {
    for (const totalRequests of [0, 10, 11, 5000]) {
      const w = await panel({ totalRequests })
      expect(w.find('[data-testid="quick-start"]').exists()).toBe(true)
      expect(w.find('[data-testid="quick-start-collapsed"]').exists()).toBe(false)
    }
  })

  it('collapses on click for this visit only', async () => {
    const w = await panel()
    await w.get('[data-testid="quick-start-collapse"]').trigger('click')
    expect(w.find('[data-testid="quick-start-collapsed"]').exists()).toBe(true)
    await w.get('[data-testid="quick-start-expand"]').trigger('click')
    expect(w.find('[data-testid="quick-start"]').exists()).toBe(true)
    expect((await panel()).find('[data-testid="quick-start"]').exists()).toBe(true)
  })

  it('ticks steps from keys, balance and usage; step 3 ticks with the first usage record', async () => {
    const fresh = await panel()
    expect([1, 2, 3, 4].map((s) => done(fresh, s))).toEqual([false, false, false, false])
    expect(list).not.toHaveBeenCalled()
    const w = await panel({ totalApiKeys: 1, balance: 2, totalRequests: 1 })
    expect([1, 2, 3, 4].map((s) => done(w, s))).toEqual([true, true, true, true])
    const noUsage = await panel({ totalApiKeys: 1, balance: 2 })
    expect(done(noUsage, 3)).toBe(false)
  })

  it('links recharge to purchase, or redeem when payment is off', async () => {
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/purchase')
    settings.value = { payment_enabled: false }
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/redeem')
  })

  it('hides the recharge link only when both purchase and redemption are disabled', async () => {
    settings.value = { payment_enabled: false, redeem_page_enabled: false }
    const w = await panel()
    expect(w.find('[data-testid="quick-start-recharge"]').exists()).toBe(false)
    expect(w.find('[data-testid="quick-start-reward"]').exists()).toBe(true)
    settings.value = { payment_enabled: true, redeem_page_enabled: false }
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/purchase')
    settings.value = { payment_enabled: false, redeem_page_enabled: true }
    expect((await panel()).get('[data-testid="quick-start-recharge"]').attributes('data-to')).toBe('/redeem')
  })

  it('imports the newest active eligible key and switches between Antigravity, Claude and Codex', async () => {
    list.mockResolvedValue({ items: [
      key(1, '旧', 'openai', '2026-10-01'),
      key(2, '测试', 'openai', '2026-10-30'),
      key(3, 'claude', 'anthropic', '2026-10-31'),
      key(4, '停用', 'openai', '2026-10-29', 'inactive'),
      key(5, 'gemini', 'gemini', '2026-11-01')
    ] })
    const w = await panel({ totalApiKeys: 5 })
    expect(w.get('[data-testid="quick-start-step-1"]').text()).toContain('step1Tip')
    expect(w.get('[data-testid="quick-start-step-1"]').text()).not.toContain('测试')
    const select = w.get('[data-testid="quick-start-key-select"]')
    expect(select.findAll('option').map((o) => o.text())).toEqual(['gemini', 'claude', '测试', '旧'])
    // 页面上只有示意用的 sk-••••，不出现真实密钥
    expect(w.text()).not.toMatch(/sk-[0-9a-z]/i)

    const step3 = () => w.get('[data-testid="quick-start-step-3"]').text()
    const location = { href: '' }
    vi.stubGlobal('location', location)
    // 默认是最新的 Gemini 密钥：同一个按钮变成导入 Antigravity
    expect(w.get('[data-testid="quick-start-import"]').attributes('data-app')).toBe('antigravity')
    expect(w.get('.import-row').classes()).toContain('import-row-antigravity')
    expect(step3()).toContain('{"app":"Antigravity"}')
    expect(w.get('[data-testid="quick-start-step-4"]').text()).toContain('step4HintAntigravity')
    expect(w.get('[data-testid="quick-start-step3-hint"]').text()).toContain('step3AntigravityHint')
    await w.get('[data-testid="quick-start-import"]').trigger('click')
    await flushPromises()
    expect(location.href).toBe('usegoodai://import?v=2&app=antigravity&key=sk-5&name=gemini')
    expect(create).not.toHaveBeenCalled()

    await select.setValue(3)
    expect(w.get('[data-testid="quick-start-import"]').attributes('data-app')).toBe('claude')
    expect(w.get('.import-row').classes()).not.toContain('import-row-antigravity')
    expect(step3()).toContain('{"app":"Claude"}')
    expect(w.get('[data-testid="quick-start-step-4"]').text()).toContain('step4HintClaude')
    await w.get('[data-testid="quick-start-import"]').trigger('click')
    await flushPromises()
    expect(location.href).toBe(buildQuickConnectLink('sk-3', 'claude', 'claude'))

    // 切到 OpenAI 密钥：按钮文字和链接立刻变回 Codex
    await select.setValue(2)
    expect(w.findAll('[data-testid="quick-start-import"]')).toHaveLength(1)
    expect(w.get('[data-testid="quick-start-import"]').attributes('data-app')).toBe('codex')
    expect(step3()).toContain('{"app":"Codex"}')
    expect(w.get('[data-testid="quick-start-step-4"]').text()).not.toContain('step4HintClaude')
    await w.get('[data-testid="quick-start-import"]').trigger('click')
    await flushPromises()
    expect(location.href).toBe(buildQuickConnectLink('sk-2', '测试'))
    await select.setValue(1)
    await w.get('[data-testid="quick-start-import"]').trigger('click')
    await flushPromises()
    expect(location.href).toBe(buildQuickConnectLink('sk-1', '旧'))
    vi.unstubAllGlobals()
  })

  it('switches label and actual link for image, both OpenAI types, Claude and Antigravity', async () => {
    getPublicSettings.mockResolvedValue({ quick_import_image_group_id: 10 })
    const groups = [
      { id: 10, platform: 'openai', allow_image_generation: true, app: 'image', label: '一键导入生图工具' },
      { id: 11, platform: 'openai', allow_image_generation: false, app: 'codex', label: '一键导入 Codex' },
      { id: 12, platform: 'openai', allow_image_generation: true, app: 'codex', label: '一键导入 Codex' },
      { id: 13, platform: 'anthropic', allow_image_generation: false, app: 'claude', label: '一键导入 Claude' },
      { id: 14, platform: 'gemini', allow_image_generation: false, app: 'antigravity', label: '一键导入 Antigravity' },
    ]
    list.mockResolvedValue({ items: groups.map(group => ({
      ...key(group.id, `k${group.id}`, group.platform, '2026-11-18'),
      group_id: group.id,
      group: { ...group, status: 'active' },
    })) })
    const wrapper = await panel({ totalApiKeys: groups.length })
    const select = wrapper.get('[data-testid="quick-start-key-select"]')
    const location = { href: '' }
    vi.stubGlobal('location', location)
    try {
      for (const group of groups) {
        await select.setValue(group.id)
        const button = wrapper.get('[data-testid="quick-start-import"]')
        expect(button.text()).toBe(group.label)
        expect(button.attributes('data-app')).toBe(group.app)
        await button.trigger('click')
        await flushPromises()
        expect(location.href).toBe(`usegoodai://import?v=${group.app === 'claude' ? 1 : 2}&app=${group.app}&key=sk-${group.id}&name=k${group.id}`)
      }
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it.each(['active', 'quota_exhausted'])('hands the selected %s key to the helper offline, but respects a simultaneous deletion', async status => {
    const selected = { ...key(5, 'Gemini', 'gemini', '2026-11-01', status), group_id: 5,
      group: { id: 5, platform: 'gemini', status: 'active' }, key: 'synthetic_offline_key' }
    list.mockResolvedValue({ items: [selected] })
    const wrapper = await panel({ totalApiKeys: 1 })
    const location = { href: '' }
    vi.stubGlobal('location', location)
    try {
      const button = wrapper.get('[data-testid="quick-start-import"]')
      const offline = { status: 0, code: 'ERR_NETWORK' }
      getPublicSettings.mockRejectedValue(offline)
      getKeyById.mockRejectedValueOnce(offline)
      await button.trigger('click')
      await flushPromises()
      expect(location.href).toBe(buildQuickConnectLink(selected.key, selected.name, 'antigravity'))
      location.href = ''
      getKeyById.mockRejectedValueOnce({ status: 404 })
      await button.trigger('click')
      await flushPromises()
      expect(location.href).toBe('')
      expect(create).not.toHaveBeenCalled()
    } finally { vi.unstubAllGlobals() }
  })

  it.each(['inactive key', 'disabled group', 'changed platform', 'changed group', 'rotated key', 'failed check'])(
    'does not launch Antigravity or create another key after %s',
    async (failure) => {
      const selected = { ...key(5, 'Gemini', 'gemini', '2026-11-01'), group_id: 5, group: { id: 5, platform: 'gemini', status: 'active' } }
      list.mockResolvedValue({ items: [selected] })
      const wrapper = await panel({ totalApiKeys: 1 })
      expect(wrapper.get('[data-testid="quick-start-import"]').attributes('data-app')).toBe('antigravity')
      if (failure === 'failed check') {
        getKeyById.mockRejectedValueOnce(new Error('check failed'))
      } else {
        const latest = { ...selected, group: { ...selected.group } }
        if (failure === 'inactive key') latest.status = 'inactive'
        if (failure === 'disabled group') latest.group.status = 'disabled'
        if (failure === 'changed platform') latest.group.platform = 'openai'
        if (failure === 'changed group') latest.group_id = latest.group.id = 6
        if (failure === 'rotated key') latest.key = 'sk-rotated'
        getKeyById.mockResolvedValueOnce(latest)
      }
      const location = { href: '' }
      vi.stubGlobal('location', location)
      try {
        await wrapper.get('[data-testid="quick-start-import"]').trigger('click')
        await flushPromises()
        expect(getKeyById).toHaveBeenCalledTimes(1)
        expect(getKeyById).toHaveBeenCalledWith(5)
        expect(getPublicSettings).toHaveBeenCalledTimes(2)
        expect(location.href).toBe('')
        expect(showError).toHaveBeenCalledWith(failure === 'failed check' ? zh.keys.importCheckFailed : zh.keys.importChanged)
        expect(create).not.toHaveBeenCalled()
      } finally {
        vi.unstubAllGlobals()
      }
    }
  )

  it('does not create a key when refreshed settings restore an existing import choice', async () => {
    const previousGroup = { id: 3, platform: 'anthropic', status: 'active' }
    list.mockResolvedValue({ items: [{
      ...key(8, 'Claude', previousGroup.platform, '2026-11-18'),
      group: previousGroup,
      group_id: previousGroup.id,
    }] })
    getAvailable.mockResolvedValue([{ id: 5, platform: 'openai' }, { id: 6, platform: 'openai' }])
    getPublicSettings.mockResolvedValueOnce({ quick_import_image_group_id: previousGroup.id })
      .mockResolvedValue({ quick_import_image_group_id: 5 })
    const wrapper = await panel({ totalApiKeys: 1 })
    const button = wrapper.get('[data-testid="quick-start-import"]')
    expect(button.attributes('data-app')).toBe('codex')
    await button.trigger('click')
    await flushPromises()
    expect(create).not.toHaveBeenCalled()
    expect(button.attributes('data-app')).toBe('claude')
  })

  it('blocks automatic creation while existing keys load or the list request fails', async () => {
    let rejectList!: (error: Error) => void
    list.mockReturnValue(new Promise((_, reject) => { rejectList = reject }))
    const wrapper = await panel({ totalApiKeys: 1 })
    const button = wrapper.get<HTMLButtonElement>('[data-testid="quick-start-import"]')
    expect(button.element.disabled).toBe(true)
    await button.trigger('click')
    rejectList(new Error('list unavailable'))
    await flushPromises()
    expect(button.element.disabled).toBe(true)
    expect(wrapper.text()).toContain('keys.failedToLoad')
    expect(create).not.toHaveBeenCalled()
  })

  it('always shows the key picker and import button, even with one key or none', async () => {
    list.mockResolvedValue({ items: [key(2, '测试', 'openai', '2026-10-30')] })
    const one = await panel({ totalApiKeys: 1 })
    expect(one.get('[data-testid="quick-start-key-select"]').findAll('option').map((o) => o.text())).toEqual(['测试'])
    expect(one.find('[data-testid="quick-start-import"]').exists()).toBe(true)

    list.mockResolvedValue({ items: [key(3, 'unsupported', 'antigravity', '2026-10-31')] })
    const none = await panel({ totalApiKeys: 1 })
    expect(none.find('[data-testid="quick-start-import"]').exists()).toBe(true)
    expect(none.get('[data-testid="quick-start-step-3"]').text()).not.toContain('step3Need')
    const location = { href: '' }
    vi.stubGlobal('location', location)
    await none.get('[data-testid="quick-start-import"]').trigger('click')
    expect(push).toHaveBeenCalledWith('/keys')
    expect(location.href).toBe('')
    vi.unstubAllGlobals()

    const fresh = await panel()
    expect(fresh.find('[data-testid="quick-start-import"]').exists()).toBe(true)
    expect(fresh.get('[data-testid="quick-start-key-select"]').text()).toContain('step3NoKey')
    expect(none.find('[data-testid="quick-start-fallback"]').exists()).toBe(false)
  })

  it('copies the QQ number on desktop and links to the group on mobile', async () => {
    const w = await panel()
    await w.get('[data-testid="quick-start-qq-copy"]').trigger('click')
    expect(copyToClipboard).toHaveBeenCalledWith('1020015031', 'community.copied')
    expect(w.get('[data-testid="quick-start-qq-mobile"]').attributes('href')).toBe('https://qm.qq.com/q/o80PFAbey4')
  })

  it('shows the import guidance and QQ group entry while preserving the existing support actions', async () => {
    const w = await panel()
    expect(w.get('[data-testid="quick-start-tagline"]').text()).toContain('dashboard.quickStart.tagline')
    const step3 = w.get('[data-testid="quick-start-step-3"]')
    expect(step3.get('[data-testid="quick-start-step-badge"]').text()).toBe('dashboard.quickStart.step3Badge')
    expect(w.findAll('[data-testid="quick-start-step-badge"]')).toHaveLength(1)
    expect(step3.get('[data-testid="quick-start-step3-hint"]').text()).toBe('dashboard.quickStart.step3Hint:{"app":"Codex"}')
    expect(step3.get('[data-testid="quick-start-group-lead"]').text()).toContain('dashboard.quickStart.step3GroupLead')
    expect(step3.get('[data-testid="quick-start-group-lead"]').text()).toContain('dashboard.quickStart.step3GroupTail')
    expect(step3.get('[data-testid="quick-start-group-join"]').text()).toContain('dashboard.quickStart.step3GroupLabel')
    expect(step3.get('[data-testid="quick-start-group-join"]').text()).toContain('1020015031')
    expect(step3.get('[data-testid="quick-start-group-join"] img').attributes('src')).toBe('/brand/qq-penguin.png')
    expect(step3.get('[data-testid="quick-start-import-lead"]').text()).toBe('dashboard.quickStart.step3ImportLead:{"app":"Codex"}')
    expect(step3.get('[data-testid="quick-start-trust"]').text()).toBe('dashboard.quickStart.step3Trust')

    // 原求助入口保留，群文件说明复用同一二维码弹窗。
    expect(step3.find('[data-testid="quick-start-support"]').exists()).toBe(false)
    expect(w.get('[data-testid="quick-start-qq-help-mobile"]').attributes('href')).toBe('https://qm.qq.com/q/o80PFAbey4')
    const dialog = w.findAllComponents({ name: 'QqGroupDialog' }).at(-1)!
    expect(dialog.props('show')).toBe(false)
    await w.get('[data-testid="quick-start-qq-help"]').trigger('click')
    expect(dialog.props('show')).toBe(true)
  })
})

describe('help to keep newcomers', () => {
  it('asks for help from the header and the QQ bar, with the scan button left of the tutorial', async () => {
    const w = await panel()
    const dialog = w.findAllComponents({ name: 'QqGroupDialog' }).at(-1)!
    await w.get('[data-testid="quick-start-header-help"]').trigger('click')
    expect(dialog.props('show')).toBe(true)
    expect(w.get('[data-testid="quick-start-header-help"]').text()).toBe('dashboard.quickStart.headerHelp')
    expect(w.get('[data-testid="quick-start-qq-help"]').text()).toBe('dashboard.quickStart.qqHelp')
    expect(w.get('[data-testid="quick-start-qq-help-mobile"]').text()).toBe('dashboard.quickStart.qqHelp')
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
      expect((await panel()).find('[data-testid="quick-start-tip"]').exists()).toBe(false)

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

describe('newcomer guidance', () => {
  const guided = (w: Awaited<ReturnType<typeof panel>>) =>
    [1, 2, 3, 4].filter((n) => w.get(`[data-testid="quick-start-step-${n}"]`).classes().includes('step-guide'))
  const bubbleIn = (w: Awaited<ReturnType<typeof panel>>, selector: string) =>
    w.get(selector).element.parentElement!.querySelector('[data-testid="guide-bubble"]')

  it('lights up the next unfinished step and points a bubble at what to click', async () => {
    const fresh = await panel()
    expect(guided(fresh)).toEqual([1])
    expect(bubbleIn(fresh, '[data-testid="quick-start-create"]')?.textContent).toContain('dashboard.quickStart.guide.step1')
    expect(bubbleIn(fresh, '[data-testid="quick-start-import"]')?.textContent).toContain(zh.keys.importDesktopOnly)

    const noBalance = await panel({ totalApiKeys: 1 })
    expect(guided(noBalance)).toEqual([2])
    expect(bubbleIn(noBalance, '[data-testid="quick-start-reward"]')?.textContent).toContain('dashboard.quickStart.guide.step2')
    // 第一、二步的气泡允许折行，收在卡片内；指引第二步时底部按钮行带上窄卡片重排用的标记
    expect(bubbleIn(fresh, '[data-testid="quick-start-create"]')?.classList.contains('gb-wrap')).toBe(true)
    expect(bubbleIn(noBalance, '[data-testid="quick-start-reward"]')?.classList.contains('gb-wrap')).toBe(true)
    expect(noBalance.get('[data-testid="quick-start-recharge"]').element.parentElement!.classList.contains('step2-foot-guided')).toBe(true)
    expect(fresh.get('[data-testid="quick-start-recharge"]').element.parentElement!.classList.contains('step2-foot-guided')).toBe(false)

    const done = await panel({ totalApiKeys: 1, balance: 3, totalRequests: 2 })
    expect(guided(done)).toEqual([])
    expect(done.find('[data-testid="guide-bubble"]').exists()).toBe(false)
  })

  it('points at one-click import 10 seconds after copying the helper command and restores the existing record', async () => {
    vi.useFakeTimers()
    try {
      const w = await panel({ totalApiKeys: 1, balance: 3 })
      expect(guided(w)).toEqual([3])
      expect(bubbleIn(w, '[data-testid="quick-start-import"]')?.textContent).toContain(zh.keys.importOpenAssistantFirst)
      await w.get('[data-testid="quick-start-helper-command"]').trigger('click')
      await flushPromises()
      vi.advanceTimersByTime(9_000)
      await flushPromises()
      expect(bubbleIn(w, '[data-testid="quick-start-import"]')?.textContent).toContain(zh.keys.importOpenAssistantFirst)
      vi.advanceTimersByTime(1_000)
      await flushPromises()
      expect(bubbleIn(w, '[data-testid="quick-start-import"]')?.textContent).toContain('guide.import')
      expect(w.findAll('[data-testid="guide-bubble"]')).toHaveLength(1)

      // 刷新后直接指一键导入
      const again = await panel({ totalApiKeys: 1, balance: 3 })
      expect(bubbleIn(again, '[data-testid="quick-start-import"]')).not.toBeNull()
    } finally {
      vi.useRealTimers()
    }
  })

  it('recognizes a used key from the existing list even with zero recorded requests', async () => {
    list.mockResolvedValue({ items: [{ ...key(8, 'Used', 'openai'), user_id: 7, last_used_at: '2026-06-28T00:00:00Z' }] })
    const used = await panel({ totalApiKeys: 1, balance: 3 })
    expect(bubbleIn(used, '[data-testid="quick-start-import"]')).toBeNull()
    expect(list).toHaveBeenCalledTimes(1)

    list.mockResolvedValue({ items: [{ ...key(9, 'Unused', 'openai'), user_id: 7, last_used_at: null }] })
    const reopened = await panel({ totalApiKeys: 1, balance: 3 })
    expect(bubbleIn(reopened, '[data-testid="quick-start-import"]')).toBeNull()

    list.mockResolvedValue({ items: [{ ...key(9, 'Unused', 'openai'), user_id: 10, last_used_at: null }] })
    const other = await panel({ accountId: 10, statsAccountId: 10, totalApiKeys: 1, balance: 3 })
    expect(bubbleIn(other, '[data-testid="quick-start-import"]')?.textContent).toContain(zh.keys.importDesktopOnly)
  })

  it('step 1 opens the keys page with the create dialog', async () => {
    const w = await panel()
    expect(JSON.parse(w.get('[data-testid="quick-start-create"]').attributes('data-to')!)).toEqual({ path: '/keys', query: { create: 'quick' } })
  })
})

describe('PowerShell helper instructions', () => {
  const command = 'irm https://docs.usegoodai.com/install/helper.ps1 | iex'

  it('names the one-click import button and the Windows Run anyway action', () => {
    expect(zh.dashboard.quickStart.step3Hint).toBe('打开助手后，点击按钮导入{app}。浏览器询问时点「打开」。')
    expect(zh.dashboard.quickStart.step3Trust).toBe('Windows 保护阻止运行时，点「更多信息」→「仍要运行」。')
    expect(en.dashboard.quickStart.step3Trust).toBe('If Windows Security blocks the helper, click "More info" → "Run anyway".')
  })

  it('opens the existing QQ group QR dialog from the inline mascot and colored group number', async () => {
    const w = await panel()
    const dialog = w.findAllComponents({ name: 'QqGroupDialog' }).at(-1)!
    expect(dialog.props('show')).toBe(false)
    await w.get('[data-testid="quick-start-group-join"]').trigger('click')
    expect(dialog.props('show')).toBe(true)
  })

  it('replaces download links with the QQ note and a closed three-step disclosure below the import controls', async () => {
    const w = await panel()
    const step = w.get('[data-testid="quick-start-step-3"]')
    expect(quickConnect).not.toHaveProperty('downloads')
    expect(quickConnect.helperCommand).toBe(command)
    expect(step.find('[data-testid="quick-start-download"]').exists()).toBe(false)
    expect(step.find('[data-testid="quick-start-download-other"]').exists()).toBe(false)
    expect(step.find('[data-testid="quick-start-fallback"]').exists()).toBe(false)
    const help = step.get<HTMLDetailsElement>('[data-testid="quick-start-helper-help"]')
    expect(help.element.open).toBe(false)
    expect(help.findAll('ol > li')).toHaveLength(3)
    expect(help.get('summary').text()).toBe('dashboard.quickStart.step3HelperTitle')
    expect(help.text()).not.toContain('1020015031')
    expect(step.html().indexOf('quick-start-import')).toBeLessThan(step.html().indexOf('quick-start-helper-help'))
    expect(help.element.parentElement?.lastElementChild).toBe(help.element)
    expect(step.get('[data-testid="quick-start-step3-hint"]').element.compareDocumentPosition(help.element) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0)
    expect(step.get('[data-testid="quick-start-trust"]').element.compareDocumentPosition(help.element) & Node.DOCUMENT_POSITION_FOLLOWING).not.toBe(0)
    expect(help.get('[data-testid="quick-start-helper-command"] code').text()).toBe(command)
  })

  it.each(['quick-start-helper-command', 'quick-start-helper-copy'])('copies the exact command and toast message when clicking %s', async (testId) => {
    const w = await panel()
    await w.get(`[data-testid="${testId}"]`).trigger('click')
    await flushPromises()
    expect(copyToClipboard).toHaveBeenCalledTimes(1)
    expect(copyToClipboard).toHaveBeenCalledWith(command, 'dashboard.quickStart.step3HelperCopied')
    expect(localStorage.getItem('quick-start-helper-downloaded-at')).not.toBeNull()
  })

  it('does not advance the helper guidance after a failed copy and allows retrying', async () => {
    copyToClipboard.mockResolvedValueOnce(false)
    const w = await panel()
    await w.get('[data-testid="quick-start-helper-copy"]').trigger('click')
    await flushPromises()
    expect(localStorage.getItem('quick-start-helper-downloaded-at')).toBeNull()
    await w.get('[data-testid="quick-start-helper-command"]').trigger('click')
    await flushPromises()
    expect(copyToClipboard).toHaveBeenCalledTimes(2)
    expect(localStorage.getItem('quick-start-helper-downloaded-at')).not.toBeNull()
  })

  it('hides PowerShell on Mac while preserving the QQ note, key picker, import and system hint', async () => {
    const userAgent = vi.spyOn(navigator, 'userAgent', 'get').mockReturnValue('Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7)')
    try {
      const w = await panel()
      expect(w.find('[data-testid="quick-start-helper-help"]').exists()).toBe(false)
      expect(w.find('[data-testid="quick-start-group-lead"]').exists()).toBe(true)
      expect(w.get('[data-testid="quick-start-group-join"]').text()).toContain('1020015031')
      expect(w.find('[data-testid="quick-start-key-select"]').exists()).toBe(true)
      expect(w.find('[data-testid="quick-start-import"]').exists()).toBe(true)
      expect(w.get('[data-testid="quick-start-trust"]').text()).toBe('dashboard.quickStart.step3TrustMac')
      expect(w.find('[data-testid="quick-start-fallback"]').exists()).toBe(false)
    } finally {
      userAgent.mockRestore()
    }
  })
})

describe('one-click import without a key', () => {
  const groups = [
    { id: 2, name: 'Gemini', platform: 'gemini', sort_order: 0 },
    { id: 1, name: 'Claude', platform: 'anthropic', sort_order: 1 },
    { id: 7, name: 'GPT 备用', platform: 'openai', sort_order: 5 },
    { id: 3, name: 'GPT 满血', platform: 'openai', sort_order: 2 }
  ]

  it('creates a test key in the first GPT group, shows it in the picker and continues importing', async () => {
    getPublicSettings.mockResolvedValue({ quick_import_image_group_id: 10 })
    getAvailable.mockResolvedValue([{ id: 10, platform: 'openai', sort_order: 0 }, ...groups])
    const created = { id: 99, name: 'keys.namePlaceholder', key: 'sk-new', status: 'active', created_at: '2026-11-03', group_id: 3 }
    create.mockResolvedValue(created)
    getKeyById.mockResolvedValue({ ...created, group: { id: 3, platform: 'openai', status: 'active' } })
    const location = { href: '' }
    vi.stubGlobal('location', location)
    try {
      const w = await panel()
      await w.get('[data-testid="quick-start-import"]').trigger('click')
      await flushPromises()
      expect(create).toHaveBeenCalledWith('keys.namePlaceholder', 3)
      expect(push).not.toHaveBeenCalled()
      expect(location.href).toBe(buildQuickConnectLink('sk-new', 'keys.namePlaceholder', 'codex'))
      expect(w.get('[data-testid="quick-start-key-select"]').findAll('option').map((o) => o.text())).toEqual(['keys.namePlaceholder'])
      // 建好密钥后第一步也算完成
      expect(done(w, 1)).toBe(true)
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it.each([
    { changedImageGroupId: 3, status: 'active' },
    { changedImageGroupId: -1, status: 'disabled' },
  ])('keeps the created key and skips import when config becomes $changedImageGroupId and group is $status', async ({ changedImageGroupId, status }) => {
    getAvailable.mockResolvedValue(groups)
    getPublicSettings.mockResolvedValue({ quick_import_image_group_id: -1 })
    const created = { id: 97, name: 'test', key: 'sk-fake-created', group_id: 3, status: 'active' }
    create.mockImplementationOnce(async () => {
      getPublicSettings.mockResolvedValue({ quick_import_image_group_id: changedImageGroupId })
      return created
    })
    getKeyById.mockResolvedValueOnce({ ...created, group: { id: 3, platform: 'openai', status } })
    const location = { href: '' }
    vi.stubGlobal('location', location)
    try {
      const wrapper = await panel()
      await wrapper.get('[data-testid="quick-start-import"]').trigger('click')
      await flushPromises()
      expect(getKeyById).toHaveBeenCalledWith(97)
      expect(done(wrapper, 1)).toBe(true)
      expect(showError).toHaveBeenCalledWith(expect.stringContaining('autoKeyCreatedNotImported'))
      expect(location.href).toBe('')
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('names the new key after existing test keys and falls back to the keys page without a GPT group', async () => {
    list.mockResolvedValue({ items: [key(5, 'inactive Gemini', 'gemini', '2026-10-31', 'inactive'), key(6, 'keys.namePlaceholder', 'antigravity', '2026-10-30')] })
    getAvailable.mockResolvedValue(groups)
    create.mockResolvedValue({ id: 100, name: 'x', key: 'sk-x', status: 'active', created_at: '2026-11-03', group: { platform: 'openai' } })
    const location = { href: '' }
    vi.stubGlobal('location', location)
    try {
      const w = await panel({ totalApiKeys: 2 })
      await w.get('[data-testid="quick-start-import"]').trigger('click')
      await flushPromises()
      expect(create).toHaveBeenCalledWith('keys.namePlaceholder1', 3)

      getAvailable.mockResolvedValue(groups.filter(group => group.platform !== 'openai'))
      create.mockClear()
      const none = await panel()
      await none.get('[data-testid="quick-start-import"]').trigger('click')
      await flushPromises()
      expect(create).not.toHaveBeenCalled()
      expect(push).toHaveBeenCalledWith('/keys')
    } finally {
      vi.unstubAllGlobals()
    }
  })

  it('picks names and the default group the same way everywhere', () => {
    expect(nextTestKeyName([], '测试')).toBe('测试')
    expect(nextTestKeyName(['测试', '测试1', ' 测试3 '], '测试')).toBe('测试2')
    expect(pickFirstGptGroup(groups as never, -1)?.id).toBe(3)
    expect(pickFirstGptGroup([groups[0]] as never, -1)).toBeNull()
  })
})

describe('create key picture guide', () => {
  it('opens the picture guide from step 1 whether or not a key exists', async () => {
    for (const totalApiKeys of [0, 1]) {
      const w = await panel({ totalApiKeys })
      const dialog = w.getComponent({ name: 'CreateKeyGuideDialog' })
      expect(dialog.props('show')).toBe(false)
      await w.get('[data-testid="quick-start-step-1"] [data-testid="quick-start-key-guide"]').trigger('click')
      expect(dialog.props('show')).toBe(true)
    }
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
