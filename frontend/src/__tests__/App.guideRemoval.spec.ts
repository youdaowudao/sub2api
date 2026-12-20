import { afterAll, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createMemoryHistory, createRouter } from 'vue-router'
import App from '@/App.vue'

const { oldUrl, oldStorage, fixtureUser } = vi.hoisted(() => {
  const user = { id: 42, role: 'user', status: 'active' }
  const values = {
    auth_token: 'fixture-auth',
    auth_user: JSON.stringify(user),
    's2o:configuration-preview:v1': JSON.stringify({ schemaVersion: 1, modules: [
      { id: 'keys', enabled: true },
      { id: 'quick-start', enabled: true, menuId: 'draft-target' },
    ] }),
  }
  const oldStorage = Object.keys(values).map(key => [key, localStorage.getItem(key)] as const)
  const oldUrl = location.href
  history.replaceState({}, '', '/keys?onboarding-preview=1')
  for (const [key, value] of Object.entries(values)) localStorage.setItem(key, value)
  return { oldUrl, oldStorage, fixtureUser: user }
})

const auth = { isAuthenticated: true, isAdmin: false, isSimpleMode: false, user: fixtureUser }
const app = { siteName: 'Fixture', siteLogo: '', backendModeEnabled: false, cachedPublicSettings: null, fetchPublicSettings: vi.fn() }
const announcements = { fetchAnnouncements: vi.fn(), reset: vi.fn() }
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => app }))
vi.mock('@/stores', () => ({
  useAppStore: () => app, useAuthStore: () => auth,
  useSubscriptionStore: () => ({ clear() {} }),
  useAnnouncementStore: () => announcements,
  useAdminComplianceStore: () => ({ reset() {} }),
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))
vi.mock('@/api/setup', () => ({ getSetupStatus: async () => ({ needs_setup: false }) }))
vi.mock('@/utils/featureFlags', async importOriginal => ({ ...await importOriginal<typeof import('@/utils/featureFlags')>(), isFeatureFlagEnabled: () => false }))
vi.mock('@/router/title', () => ({ resolveRouteDocumentTitle: () => 'Fixture' }))
vi.mock('@/components/plugins/PluginHost.vue', () => ({ default: { template: '<div><slot /></div>' } }))

afterAll(() => {
  history.replaceState({}, '', oldUrl)
  for (const [key, value] of oldStorage) {
    if (value === null) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
  }
})

describe('retired ordinary user guide', () => {
  it('keeps the authenticated keys page usable with a previously enabled preview draft', async () => {
    const router = createRouter({ history: createMemoryHistory(), routes: [{
      path: '/keys', meta: { requiresAuth: true },
      component: { template: '<div><aside data-tour="sidebar-my-keys" /><p>Keys page</p></div>' },
    }] })
    await router.push('/keys?onboarding-preview=1')
    const wrapper = mount(App, { attachTo: document.body, global: { plugins: [router], stubs: {
      Toast: true, NavigationProgress: true, AnnouncementPopup: true, AdminComplianceDialog: true,
    } } })
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('Keys page')
      expect(wrapper.get('[data-tour="sidebar-my-keys"]').exists()).toBe(true)
      expect(document.body.querySelector('#s2o-launcher, #s2o-continuation, #s2o-replay-picker, [data-s2o-step]')).toBeNull()
      expect(app.fetchPublicSettings).toHaveBeenCalledOnce()
    } finally {
      wrapper.unmount()
    }
  })
})
