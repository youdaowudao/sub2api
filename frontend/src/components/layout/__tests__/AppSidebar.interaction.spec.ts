import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { reactive, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { createMemoryHistory, createRouter } from 'vue-router'
import zh from '@/i18n/locales/zh'
import AppSidebar from '../AppSidebar.vue'
import { useAuthStore } from '@/stores/auth'
import { authAPI } from '@/api'

const mocks = vi.hoisted(() => ({ rate: vi.fn(), warning: vi.fn(), refreshBatchImageAccess: vi.fn() }))
const auth = reactive({ activeUnreadTickets: 0, tickets: { managed: 0, latest_event: 0, finance: 0, latest_invoice: 0 }, isAuthenticated: true, isAdmin: false, isSimpleMode: false, user: { id: 1, role: 'user', status: 'active', enterprise_role: '' } })
const app = reactive({ sidebarCollapsed: false, mobileOpen: false, sidebarScrollTop: 0, backendModeEnabled: false, publicSettingsLoaded: true,
  siteName: 'Test', siteLogo: '', siteVersion: '', cachedPublicSettings: { affiliate_enabled: true, redeem_page_enabled: true, available_channels_enabled: true, custom_menu_items: [] as { id: string; visibility: string; label: string; sort_order: number; icon_svg: string }[] },
  toggleSidebar() { app.sidebarCollapsed = !app.sidebarCollapsed }, setMobileOpen(open: boolean) { app.mobileOpen = open }, showWarning: mocks.warning,
})
const admin = { customMenuItems: [], fetch: vi.fn(), paymentEnabled: false }
const onboarding = { isCurrentStep: () => false }
let realAuth: ReturnType<typeof useAuthStore> | undefined
vi.mock('@/api', () => ({ authAPI: { getCurrentUser: vi.fn(), logout: vi.fn() } }))
vi.mock('@/stores', () => ({ useAppStore: () => app, useAuthStore: () => realAuth ?? auth, useAdminSettingsStore: () => admin, useOnboardingStore: () => onboarding }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('@/stores/pluginEntries', () => ({ usePluginEntriesStore: () => ({ forMount: () => [] }) }))
vi.mock('@/api/user', () => ({ getAffiliateRebateRate: mocks.rate }))
vi.mock('@/composables/useBatchImageAccess', () => ({ useBatchImageAccess: () => ({ canUseBatchImage: ref(false), refreshBatchImageAccess: mocks.refreshBatchImageAccess }) }))
enableAutoUnmount(afterEach)

beforeEach(() => {
  setActivePinia(createPinia()); localStorage.clear(); vi.clearAllMocks()
  auth.isAuthenticated = true; auth.isAdmin = false; auth.isSimpleMode = false; auth.user.id = 1; auth.user.role = 'user'; auth.user.enterprise_role = ''
  auth.tickets.managed = 0; auth.tickets.latest_event = 0
  auth.tickets.finance = auth.tickets.latest_invoice = 0
  auth.activeUnreadTickets = 0
  app.sidebarCollapsed = false; app.mobileOpen = false; app.backendModeEnabled = false
  app.cachedPublicSettings.affiliate_enabled = true
  app.cachedPublicSettings.custom_menu_items = []
  app.cachedPublicSettings.redeem_page_enabled = true
  mocks.rate.mockResolvedValue({ effective_rebate_rate_percent: 10 })
})
afterEach(async () => {
  vi.restoreAllMocks()
  if (realAuth) await realAuth.logout()
  realAuth = undefined
})

async function create(initialPath = '/dashboard') {
  const routes = ['/dashboard', '/admin/dashboard', '/affiliate', '/:pathMatch(.*)*'].map(path => ({
    path, component: { template: '<div />' },
  }))
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/admin/video-tasks', name: 'AdminVideoTasks', component: { template: '<div />' } },
      ...routes,
    ],
  })
  await router.push(initialPath); await router.isReady()
  const wrapper = mount(AppSidebar, { global: { plugins: [createPinia(), router, createI18n({ legacy: false, locale: 'zh', messages: { zh } })], stubs: { VersionBadge: true, BrandName: true } } })
  await flushPromises()
  return { wrapper, router }
}

describe('sidebar referral promotion integration', () => {
  it.each(['owner', 'admin', 'member'])('keeps own usage and hides personal promotions for %s', async role => {
    auth.user.enterprise_role = role
    app.cachedPublicSettings.custom_menu_items = [{ id: 'new-page', visibility: 'user', label: 'New page', sort_order: 0, icon_svg: '' }]
    const { wrapper } = await create()
    for (const path of ['/dashboard', '/keys', '/usage', '/my-videos', '/profile', '/available-channels', '/monitor', '/custom/new-page']) {
      expect(wrapper.find('a[href="' + path + '"]').exists(), path).toBe(true)
    }
    expect(wrapper.find('a[href="/enterprise"]').exists()).toBe(role !== 'member')
    if (role !== 'member') expect(wrapper.get('a[href="/enterprise"]').text()).toBe('企业管理')
    expect(wrapper.find('a[href="/redeem"]').exists()).toBe(role !== 'member')
    expect(wrapper.find('a[href="/subscriptions"]').exists()).toBe(false)
    expect(wrapper.find('a[href="/affiliate"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid=affiliate-promo-card]').exists()).toBe(false)
    expect(mocks.rate).not.toHaveBeenCalled()
  })

  it('keeps folding separate from navigation and preserves the choice through remount', async () => {
    const { wrapper, router } = await create()
    expect(wrapper.get('[data-testid=affiliate-promo-card]').text()).toContain('10%')
    app.mobileOpen = true
    await wrapper.get('[aria-label="收起推广卡片"]').trigger('click'); await flushPromises()
    expect(router.currentRoute.value.path).toBe('/dashboard')
    expect(app.mobileOpen).toBe(true); expect(app.sidebarCollapsed).toBe(false)
    expect(localStorage.getItem('sub2api:affiliate-promo:collapsed:1')).toBe('1')
    wrapper.unmount()
    const restored = await create()
    expect(restored.wrapper.find('[aria-label="展开推广卡片"]').exists()).toBe(true)
    expect(mocks.rate).toHaveBeenCalledTimes(1)
    await restored.wrapper.get('[data-testid=affiliate-promo-card] a').trigger('click'); await flushPromises()
    expect(restored.router.currentRoute.value.path).toBe('/affiliate')
  })

  it.each(['disabled', 'simple', 'backend', 'logged out'])('hides the promotion and never requests a rate when %s', async mode => {
    if (mode === 'disabled') app.cachedPublicSettings.affiliate_enabled = false
    if (mode === 'simple') auth.isSimpleMode = true
    if (mode === 'backend') app.backendModeEnabled = true
    if (mode === 'logged out') auth.isAuthenticated = false
    const { wrapper } = await create()
    expect(wrapper.find('[data-testid=affiliate-promo-card]').exists()).toBe(false)
    expect(mocks.rate).not.toHaveBeenCalled()
  })

  it('rejects late responses from the previous account and reloads for the new account', async () => {
    let finish!: (value: { effective_rebate_rate_percent: number }) => void
    mocks.rate.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const { wrapper } = await create()
    auth.user.id = 2
    mocks.rate.mockResolvedValueOnce({ effective_rebate_rate_percent: 12.5 })
    await flushPromises()
    finish({ effective_rebate_rate_percent: 99 }); await flushPromises()
    expect(mocks.rate).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid=affiliate-promo-card]').text()).toContain('12.5%')
    expect(wrapper.text()).not.toContain('99%')
  })

  it('uses the administrator personal invitation entry without changing the destination', async () => {
    auth.isAdmin = true
    app.backendModeEnabled = true
    const { wrapper, router } = await create()
    expect(wrapper.find('[data-testid=affiliate-promo-card]').exists()).toBe(true)
    await wrapper.get('[data-testid=affiliate-promo-card] a').trigger('click'); await flushPromises()
    expect(router.currentRoute.value.path).toBe('/affiliate')
  })

  it('does not fetch while compact, keeps card preference independent, and warns if saving fails', async () => {
    app.sidebarCollapsed = true
    const { wrapper } = await create()
    expect(mocks.rate).not.toHaveBeenCalled()
    app.sidebarCollapsed = false; await flushPromises()
    expect(mocks.rate).toHaveBeenCalledTimes(1)
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('denied') })
    await wrapper.get('[aria-label="收起推广卡片"]').trigger('click'); await flushPromises()
    expect(mocks.warning).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[aria-label="展开推广卡片"]').exists()).toBe(true)
  })
})


describe('personal home navigation', () => {
  it('restarts the staff badge animation for a new event but not when the newest ticket closes', async () => {
    auth.isAdmin = true
    auth.user.role = 'admin'
    auth.tickets.managed = 2
    auth.tickets.latest_event = 12
    const { wrapper } = await create()
    const badge = () => wrapper.get('a[href="/admin/tickets"] .ticket-count')
    const initial = badge().element
    auth.tickets.managed = 1
    auth.tickets.latest_event = 8
    await flushPromises()
    expect(badge().text()).toBe('1')
    expect(badge().element).toBe(initial)
    auth.tickets.latest_event = 13
    await flushPromises()
    expect(badge().element).not.toBe(initial)
    expect(badge().text()).toBe('1')
  })

  it.each(['second ticket', 'same unread count', 'list before summary', 'already read'])(
    'keeps a static personal unread bubble with %s', async scenario => {
      const store = useAuthStore()
      realAuth = store
      const user = { id: 32, role: 'user', status: 'active' }
      const tickets = { open: { 8: 10, 9: 13 }, managed: 0, latest_event: 0, unread: { 9: 13 } }
      vi.mocked(authAPI.getCurrentUser).mockResolvedValue({ data: { ...user, tickets } } as never)
      await store.setToken('synthetic-login')
      const first = await create()
      const badge = () => first.wrapper.get('a[href="/tickets"] .ticket-count')
      expect(badge().text()).toBe('1')
      expect(badge().classes()).not.toContain('ticket-flash')
      const initial = badge().element
      const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
      if (scenario === 'same unread count') {
        store.syncTicket({ id: 9, answer_id: 13, unread: false })
        await flushPromises()
        expect(first.wrapper.find('a[href="/tickets"] .ticket-count').exists()).toBe(false)
      }
      if (scenario === 'list before summary') {
        store.syncTicket({ id: 8, answer_id: 15, unread: true })
        await flushPromises()
        expect(badge().text()).toBe('2')
        expect(badge().element).toBe(initial)
      }
      if (scenario === 'already read') store.syncTicket({ id: 8, answer_id: 15, unread: false })
      const unread = scenario === 'same unread count' ? { 8: 12 }
        : scenario === 'already read' ? { 9: 13 }
        : { 8: scenario === 'list before summary' ? 15 : 12, 9: 13 }
      vi.mocked(authAPI.getCurrentUser).mockResolvedValue({ data: { ...user, tickets: { ...tickets, unread } } } as never)
      await store.refreshUser()
      await flushPromises()
      expect(badge().text()).toBe(String(Object.keys(unread).length))
      if (scenario !== 'same unread count') expect(badge().element).toBe(initial)
      expect(badge().classes()).not.toContain('ticket-flash')

      const next = badge().element
      clock.mockReturnValue(Date.now() + 60000)
      await store.refreshUser()
      await flushPromises()
      expect(badge().element).toBe(next)
      first.wrapper.unmount()
      const { wrapper } = await create('/tickets')
      const restored = () => wrapper.get('a[href="/tickets"] .ticket-count')
      expect(restored().classes()).not.toContain('ticket-flash')
      if (scenario === 'second ticket') {
        store.syncTicket({ id: 8, answer_id: 12, unread: false })
        await flushPromises()
        expect(restored().text()).toBe('1')
        expect(restored().classes()).not.toContain('ticket-flash')
        store.syncTicket({ id: 9, answer_id: 15, unread: true })
        await flushPromises()
        expect(restored().text()).toBe('1')
        expect(restored().classes()).not.toContain('ticket-flash')
      }
    }
  )

  it('does not flash the same ticket indicators again when another page mounts the sidebar', async () => {
    auth.isAdmin = true
    auth.user.role = 'admin'
    auth.tickets.managed = 2
    auth.tickets.latest_event = 12
    auth.user.id = 21
    auth.activeUnreadTickets = 1
    const first = await create('/admin/dashboard')
    expect(first.wrapper.findAll('.ticket-flash')).toHaveLength(1)
    first.wrapper.unmount()
    const { wrapper } = await create('/admin/tickets')
    expect(wrapper.findAll('.ticket-count')).toHaveLength(2)
    expect(wrapper.findAll('.ticket-flash')).toHaveLength(0)
    auth.tickets.finance = 2
    auth.tickets.latest_invoice = 4
    await flushPromises()
    expect(wrapper.get('a[href="/admin/tickets?tab=finance"]').classes()).toContain('ticket-flash')
    expect(wrapper.get('a[href="/admin/tickets"] .ticket-count').classes()).not.toContain('ticket-flash')
    auth.tickets.finance = 0
    auth.tickets.latest_event = 8
    await flushPromises()
    expect(wrapper.findAll('.ticket-flash')).toHaveLength(0)
    auth.tickets.latest_event = 13
    await flushPromises()
    expect(wrapper.get('a[href="/admin/tickets"] .ticket-count').classes()).toContain('ticket-flash')
    expect(wrapper.get('a[href="/tickets"] .ticket-count').classes()).not.toContain('ticket-flash')
    auth.user.id = 2
    auth.tickets.latest_event = 3
    await flushPromises()
    expect(wrapper.findAll('.ticket-flash')).toHaveLength(1)
    auth.tickets.managed = 0
    auth.activeUnreadTickets = 0
    await flushPromises()
  })

  it('keeps the staff queue separate from personal unread replies and shows dots when collapsed', async () => {
    auth.isAdmin = true
    auth.user.role = 'admin'
    auth.tickets.managed = 4
    auth.activeUnreadTickets = 1
    const { wrapper } = await create()
    expect(wrapper.get('a[href="/admin/tickets"] .ticket-count').text()).toBe('4')
    expect(wrapper.get('a[href="/tickets"] .ticket-count').text()).toBe('1')
    app.sidebarCollapsed = true
    await flushPromises()
    expect(wrapper.findAll('.ticket-dot')).toHaveLength(2)
    auth.tickets.managed = 0
    auth.activeUnreadTickets = 0
    await flushPromises()
    expect(wrapper.findAll('.ticket-count')).toHaveLength(0)
  })
  it('shows 首页 first for regular users, with the existing personal dashboard destination', async () => {
    const { wrapper } = await create()
    const links = wrapper.findAll('nav .sidebar-section a')
    expect(links[0].text()).toBe('首页')
    expect(links[0].attributes('href')).toBe('/dashboard')
    expect(links[0].classes()).toContain('sidebar-link-active')
    expect(wrapper.find('nav a[href="/admin/dashboard"]').exists()).toBe(false)
    expect(zh.dashboard.title).toBe('首页')
  })

  it('keeps the management console separate and opens the same personal home for administrators', async () => {
    auth.isAdmin = true; auth.user.role = 'admin'
    const { wrapper, router } = await create('/admin/dashboard')
    const sections = wrapper.findAll('nav .sidebar-section')
    expect(sections).toHaveLength(2)
    const management = sections[0].get('a[href="/admin/dashboard"]')
    expect(management.text()).toBe('管理控制台')
    expect(management.text()).toBe(zh.admin.dashboard.title)
    expect(management.classes()).toContain('sidebar-link-active')
    expect(sections[0].find('a[href="/dashboard"]').exists()).toBe(false)
    expect(sections[1].get('.sidebar-section-title').text()).toBe('我的账户')
    const links = sections[1].findAll('a')
    const home = links[0]
    expect(home.attributes('href')).toBe('/dashboard')
    expect(home.text()).toBe('首页')
    expect(links[1].attributes('href')).toBe('/keys')
    expect(home.classes()).not.toContain('sidebar-link-active')
    await home.trigger('click'); await flushPromises()
    expect(router.currentRoute.value.path).toBe('/dashboard')
    expect(home.classes()).toContain('sidebar-link-active')
    expect(management.classes()).not.toContain('sidebar-link-active')
    await management.trigger('click'); await flushPromises()
    expect(router.currentRoute.value.path).toBe('/admin/dashboard')
    expect(management.classes()).toContain('sidebar-link-active')
    expect(home.classes()).not.toContain('sidebar-link-active')
  })

  it('retains the hidden administrator personal section in simple mode', async () => {
    auth.isAdmin = true; auth.user.role = 'admin'; auth.isSimpleMode = true
    const { wrapper } = await create('/admin/dashboard')
    expect(wrapper.findAll('nav .sidebar-section')).toHaveLength(1)
    expect(wrapper.find('nav a[href="/dashboard"]').exists()).toBe(false)
    expect(wrapper.get('nav a[href="/admin/dashboard"]').text()).toBe('管理控制台')
  })
})


describe('redemption page navigation', () => {
  it.each(['user', 'admin'])('reactively hides and restores only the personal entry for %s', async role => {
    auth.isAdmin = role === 'admin'; auth.user.role = role
    const { wrapper } = await create(role === 'admin' ? '/admin/dashboard' : '/dashboard')
    const personal = () => wrapper.find('nav a[href="/redeem"]').exists()
    const management = () => wrapper.find('nav a[href="/admin/redeem"]').exists()
    expect(personal()).toBe(true)
    expect(management()).toBe(role === 'admin')
    app.cachedPublicSettings.redeem_page_enabled = false
    await flushPromises()
    expect(personal()).toBe(false)
    expect(management()).toBe(role === 'admin')
    app.cachedPublicSettings.redeem_page_enabled = true
    await flushPromises()
    expect(personal()).toBe(true)
    expect(management()).toBe(role === 'admin')
  })
})


describe('sidebar route-specific preloading', () => {
  it('skips admin settings and batch image access on the video task route and restores them on exit', async () => {
    auth.isAdmin = true
    auth.user.role = 'admin'
    const { router } = await create('/admin/video-tasks')

    expect(admin.fetch).not.toHaveBeenCalled()
    expect(mocks.refreshBatchImageAccess).not.toHaveBeenCalled()

    await router.push('/admin/dashboard')
    await flushPromises()

    expect(admin.fetch).toHaveBeenCalledTimes(1)
    expect(mocks.refreshBatchImageAccess).toHaveBeenCalledTimes(1)

    await router.push('/admin/video-tasks')
    await flushPromises()

    expect(admin.fetch).toHaveBeenCalledTimes(1)
    expect(mocks.refreshBatchImageAccess).toHaveBeenCalledTimes(1)
  })
})
