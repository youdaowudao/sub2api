import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { CANVAS_URL } from '@/features/canvas/menu'
import AppHeader from '../AppHeader.vue'

const { oldUrl, oldDraft, replay } = vi.hoisted(() => {
  const oldUrl = location.href
  const oldDraft = localStorage.getItem('s2o:configuration-preview:v1')
  history.replaceState({}, '', '/keys?onboarding-preview=1')
  localStorage.setItem('s2o:configuration-preview:v1', JSON.stringify({ schemaVersion: 1, modules: [
    { id: 'keys', enabled: true },
    { id: 'quick-start', enabled: true, menuId: 'draft-target' },
  ] }))
  return { oldUrl, oldDraft, replay: vi.fn() }
})

const auth = reactive({
  isAuthenticated: true, isAdmin: false, isSimpleMode: false,
  user: {
    id: 7, role: 'user', name: 'Fixture', enterprise_role: '', enterprise_id: 0, enterprise_name: '', enterprise_short_name: '',
    enterprise_daily: undefined as { daily_limit: number | null; daily_used: number; held: number } | undefined,
  },
})
const app = reactive({ contactInfo: '', docUrl: '', cachedPublicSettings: { custom_menu_items: [] as { id: string; label: string; url: string; visibility: string }[] } })
vi.mock('@/stores', () => ({ useAppStore: () => app, useAuthStore: () => auth, useOnboardingStore: () => ({ replay }) }))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => ({ customMenuItems: [] }) }))
vi.mock('@/utils/defaultAvatar', () => ({ resolveAvatar: () => '' }))
vi.mock('@/utils/featureFlags', async importOriginal => ({ ...await importOriginal<typeof import('@/utils/featureFlags')>(), isFeatureFlagEnabled: () => false }))
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)
beforeEach(() => {
  auth.user.role = 'user'
  auth.user.enterprise_role = ''
  auth.user.enterprise_id = 0
  auth.user.enterprise_name = ''
  auth.user.enterprise_short_name = ''
  auth.user.enterprise_daily = undefined
  auth.isAdmin = false
  auth.isSimpleMode = false
  app.cachedPublicSettings.custom_menu_items = []
  replay.mockReset()
})
afterAll(() => {
  history.replaceState({}, '', oldUrl)
  if (oldDraft === null) localStorage.removeItem('s2o:configuration-preview:v1')
  else localStorage.setItem('s2o:configuration-preview:v1', oldDraft)
})

async function mountHeader(path = '/keys') {
  const router = createRouter({ history: createMemoryHistory(), routes: ['/keys', '/profile', '/login', '/enterprise'].map(path => ({
    path, name: path === '/enterprise' ? 'Enterprise' : undefined, component: { template: '<div />' },
  })) })
  await router.push(path)
  return mount(AppHeader, { global: { plugins: [router], mocks: { $t: (key: string) => key }, stubs: {
    Icon: true, LocaleSwitcher: true, AnnouncementBell: true, SubscriptionProgressMini: true,
  } } })
}

describe('Header balance for enterprise accounts', () => {
  it.each(['owner', 'admin', 'member', ''])('uses the short name and limits company management to managers (%s)', async role => {
    Object.assign(auth.user, { enterprise_id: role ? 4 : 0, enterprise_role: role, enterprise_name: '星河科技有限公司', enterprise_short_name: '星河' })
    const wrapper = await mountHeader()
    await wrapper.get('[data-tour="header-user-menu"]').trigger('click')
    const menu = wrapper.get('.dropdown')
    expect(menu.find('a[href="/enterprise"]').exists()).toBe(role === 'owner' || role === 'admin')
    if (role) expect(menu.get('.enterprise-name').text()).toBe('星河')
    else expect(menu.text()).not.toContain('星河')
  })

  it.each(['admin', 'member'])('shows only the daily allowance for %s in both header layouts', async role => {
    Object.assign(auth.user, {
      enterprise_id: 1, enterprise_role: role, enterprise_name: '星河科技',
      enterprise_daily: { daily_limit: 15, daily_used: 2.125, held: 1.5 },
    })
    const wrapper = await mountHeader()
    expect(wrapper.get('[data-tour="header-user-menu"]').text()).not.toContain('星河科技')
    await wrapper.get('[data-tour="header-user-menu"]').trigger('click')
    expect(wrapper.get('.dropdown').text()).toContain('星河科技')
    expect(wrapper.get('.dropdown .enterprise-name').text()).toBe('星河科技')
    for (const selector of ['header-quota', 'header-quota-mobile']) {
      const quota = wrapper.get(`[data-tour="${selector}"]`)
      expect(quota.text()).toContain('¥2.125')
      expect(quota.text()).toContain('¥11.375')
    }
    expect(wrapper.find('[data-tour="header-balance"]').exists()).toBe(false)
    auth.user.enterprise_daily = { daily_limit: 0, daily_used: 1, held: 0 }
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-tour="header-quota"]').text()).toContain('¥0.00')
    auth.user.enterprise_daily = { daily_limit: null, daily_used: 0, held: 0 }
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-tour="header-quota"]').text()).toContain('enterprise.unlimited')
    expect(wrapper.get('[data-tour="header-quota"]').text()).not.toContain('¥0.00')
  })

  it.each([
    { role: 'owner', path: '/enterprise', visible: true },
    { role: 'admin', path: '/enterprise', visible: false },
    { role: 'admin', path: '/enterprise/?tab=members', visible: false },
    { role: 'admin', path: '/Enterprise', visible: false },
    { role: 'admin', path: '/profile', visible: false },
    { role: 'member', path: '/profile', visible: false },
    { role: '', path: '/profile', visible: true },
  ])('shows a wallet for $role on $path: $visible', async ({ role, path, visible }) => {
    auth.user.enterprise_role = role
    const wrapper = await mountHeader(path)
    expect(wrapper.find('[data-tour="header-balance"]').exists()).toBe(visible)
    if (role === 'owner') expect(wrapper.get('[data-tour="header-balance"]').text()).toContain('enterprise.companyBalance')
    await wrapper.get('[data-tour="header-user-menu"]').trigger('click')
    expect(wrapper.find('[data-tour="header-balance-mobile"]').exists()).toBe(visible)
  })
})

describe('Header canvas and administrator guide', () => {
  it.each([
    { id: 'onboarding-quick-start', visible: false },
    { id: 'draft-target', visible: true },
  ])('keeps the Canvas shortcut for the correct menu despite an old preview draft: $id', async ({ id, visible }) => {
    app.cachedPublicSettings.custom_menu_items = [{ id, label: 'Fixture', url: CANVAS_URL, visibility: 'user' }]
    const wrapper = await mountHeader()
    expect(wrapper.find('.header-canvas-link').exists()).toBe(visible)
  })

  it.each([
    { role: 'admin', simple: false, visible: true },
    { role: 'admin', simple: true, visible: false },
    { role: 'user', simple: false, visible: false },
  ])('retains the existing administrator replay action: $role/$simple', async ({ role, simple, visible }) => {
    auth.user.role = role
    auth.isAdmin = role === 'admin'
    auth.isSimpleMode = simple
    const wrapper = await mountHeader()
    await wrapper.get('[data-tour="header-user-menu"]').trigger('click')
    const button = wrapper.findAll('button').find(item => item.text() === 'onboarding.restartTour')
    expect(!!button).toBe(visible)
    if (button) {
      await button.trigger('click')
      expect(replay).toHaveBeenCalledOnce()
    } else {
      expect(replay).not.toHaveBeenCalled()
    }
  })
})
