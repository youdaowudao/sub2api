import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick, reactive } from 'vue'
import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'

import HomeView from '../HomeView.vue'

enableAutoUnmount(afterEach)

const appStore = reactive({
  cachedPublicSettings: null as Record<string, unknown> | null,
  siteName: 'Fallback site',
  siteLogo: '',
  docUrl: '',
  publicSettingsLoaded: true,
  fetchPublicSettings: vi.fn(),
})
const authStore = {
  isAuthenticated: false,
  isAdmin: false,
  user: null as { email?: string } | null,
  checkAuth: vi.fn(),
}

vi.mock('@/stores', () => ({
  useAppStore: () => appStore,
  useAuthStore: () => authStore,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

function mountHome(settings: Record<string, unknown> | null = {}) {
  appStore.publicSettingsLoaded = settings !== null
  appStore.cachedPublicSettings = settings === null
    ? null
    : { site_name: 'Test site', site_subtitle: 'Test subtitle', site_brand: { kind: 'qq_group', account: '12345678', signup: 'Site signup' }, ...settings }

  return mount(HomeView, {
    global: {
      stubs: {
        RouterLink: RouterLinkStub,
        LocaleSwitcher: { template: '<div data-testid="locale-switcher" />' },
        Icon: { template: '<span data-testid="icon" />' },
        StreamsBackground: true,
      },
    },
  })
}

function compactDestination(wrapper: ReturnType<typeof mountHome>) {
  return wrapper.get('[data-testid="compact-home"]').findComponent(RouterLinkStub).props('to')
}

function modelPlazaDestination(wrapper: ReturnType<typeof mountHome>) {
  return wrapper
    .findAllComponents(RouterLinkStub)
    .find((link) => link.props('to') === '/model-plaza')
    ?.props('to')
}

describe('HomeView home selection', () => {
  beforeEach(() => {
    authStore.isAuthenticated = false
    authStore.isAdmin = false
    authStore.user = null
    authStore.checkAuth.mockClear()
    appStore.fetchPublicSettings.mockClear()
    localStorage.clear()
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: false } as MediaQueryList)
  })

  it('renders custom HTML ahead of the brand home', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      home_content: '<section id="custom-home">Custom home</section>',
    })

    expect(wrapper.get('#custom-home').text()).toBe('Custom home')
    expect(wrapper.find('[data-testid="compact-home"]').exists()).toBe(false)
  })

  it('renders custom URL content ahead of the brand home', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      home_content: ' https://example.com/home ',
    })

    expect(wrapper.get('iframe').attributes('src')).toBe('https://example.com/home')
    expect(wrapper.find('[data-testid="compact-home"]').exists()).toBe(false)
  })

  it.each([undefined, false, true])('uses the brand home when the legacy flag is %s', (enabled) => {
    const settings = enabled === undefined ? {} : { compact_home_enabled: enabled }
    const wrapper = mountHome({ ...settings, home_content: ' \n\t ' })

    expect(wrapper.get('[data-testid="brand-hero"]').text()).toContain('Test site')
    expect(wrapper.find('.terminal-container').exists()).toBe(false)
    expect(appStore.fetchPublicSettings).not.toHaveBeenCalled()
  })

  it('keeps the brand layout while settings load, fail and later recover', async () => {
    appStore.fetchPublicSettings.mockResolvedValueOnce(null)
    const wrapper = mountHome(null)
    const hero = wrapper.get('[data-testid="brand-hero"]').element
    expect(wrapper.find('.terminal-container').exists()).toBe(false)
    expect(appStore.fetchPublicSettings).toHaveBeenCalledOnce()

    await flushPromises()
    expect(wrapper.get('[data-testid="brand-hero"]').element).toBe(hero)
    expect(wrapper.find('.terminal-container').exists()).toBe(false)

    appStore.cachedPublicSettings = { site_name: 'Updated site', compact_home_enabled: true }
    await nextTick()
    expect(wrapper.get('[data-testid="brand-hero"]').element).toBe(hero)
    expect(hero.textContent).toContain('Updated site')
    expect(wrapper.find('.terminal-container').exists()).toBe(false)
  })

  it('switches to late custom content and back to the brand home when cleared', async () => {
    const wrapper = mountHome(null)
    expect(wrapper.find('[data-testid="brand-hero"]').exists()).toBe(true)

    appStore.cachedPublicSettings = { home_content: '<div id="custom-home">Custom</div>' }
    await nextTick()
    expect(wrapper.get('#custom-home').text()).toBe('Custom')
    expect(wrapper.find('[data-testid="brand-hero"]').exists()).toBe(false)

    appStore.cachedPublicSettings = { home_content: '' }
    await nextTick()
    expect(wrapper.find('#custom-home').exists()).toBe(false)
    expect(wrapper.find('[data-testid="brand-hero"]').exists()).toBe(true)
    expect(wrapper.find('.terminal-container').exists()).toBe(false)
  })

  it('links unauthenticated visitors to login', () => {
    expect(compactDestination(mountHome({ compact_home_enabled: true }))).toBe('/login')
  })

  it('links authenticated users to their dashboard', () => {
    authStore.isAuthenticated = true

    expect(compactDestination(mountHome({ compact_home_enabled: true }))).toBe('/dashboard')
  })

  it('links administrators to the admin dashboard', () => {
    authStore.isAuthenticated = true
    authStore.isAdmin = true

    const wrapper = mountHome({ compact_home_enabled: true })
    expect(compactDestination(wrapper)).toBe('/admin/dashboard')
    expect(authStore.checkAuth).toHaveBeenCalledOnce()
    expect(appStore.fetchPublicSettings).not.toHaveBeenCalled()
  })

  it('shows the model plaza link to anonymous visitors when public access is enabled', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBe('/model-plaza')
  })

  it('hides the model plaza link from anonymous visitors when sign-in is required', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: true,
    })

    expect(modelPlazaDestination(wrapper)).toBeUndefined()
  })

  it('shows the model plaza link to authenticated visitors when sign-in is required', () => {
    authStore.isAuthenticated = true

    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: true,
      model_plaza_require_auth: true,
    })

    expect(modelPlazaDestination(wrapper)).toBe('/model-plaza')
  })

  it('shows the model plaza link in the default home header', () => {
    const wrapper = mountHome({
      model_plaza_enabled: true,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBe('/model-plaza')
  })

  it('hides the model plaza link when the feature is disabled', () => {
    const wrapper = mountHome({
      compact_home_enabled: true,
      model_plaza_enabled: false,
      model_plaza_require_auth: false,
    })

    expect(modelPlazaDestination(wrapper)).toBeUndefined()
  })
})

function linkTargets(wrapper: ReturnType<typeof mountHome>) {
  return wrapper
    .get('[data-testid="brand-hero"]')
    .findAllComponents(RouterLinkStub)
    .map((link) => link.props('to'))
}

describe('HomeView brand hero', () => {
  beforeEach(() => {
    authStore.isAuthenticated = false
    authStore.isAdmin = false
    localStorage.clear()
    vi.spyOn(window, 'matchMedia').mockReturnValue({ matches: false } as MediaQueryList)
  })

  it('offers register and login with the signup bonus when registration is open', () => {
    const wrapper = mountHome({ compact_home_enabled: true, registration_enabled: true })

    expect(linkTargets(wrapper)).toEqual(['/register', '/login'])
    expect(wrapper.find('[data-testid="hero-signup-bonus"]').text()).toContain('Site signup')
  })

  it.each([
    ['registration is closed', { registration_enabled: false }],
    ['backend mode is on', { registration_enabled: true, backend_mode_enabled: true }],
  ])('offers only login when %s', (_label, settings) => {
    const wrapper = mountHome({ compact_home_enabled: true, ...settings })

    expect(linkTargets(wrapper)).toEqual(['/login'])
    expect(wrapper.find('[data-testid="hero-signup-bonus"]').exists()).toBe(false)
  })

  it('shows only the dashboard entry to signed-in users', () => {
    authStore.isAuthenticated = true
    const wrapper = mountHome({ compact_home_enabled: true, registration_enabled: true })

    expect(linkTargets(wrapper)).toEqual(['/dashboard'])
    expect(wrapper.find('[data-testid="hero-signup-bonus"]').exists()).toBe(false)
  })

  it('hides the contact and signup copy when no brand was published', () => {
    const wrapper = mountHome({ compact_home_enabled: true, registration_enabled: true, site_brand: null })
    expect(wrapper.find('[data-testid="hero-signup-bonus"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="qq-card"]').exists()).toBe(false)
    expect(linkTargets(wrapper)).toEqual(['/register', '/login'])
  })

  it('keeps the QQ group card in every state and drops the footer copyright', () => {
    const wrapper = mountHome({ compact_home_enabled: true, registration_enabled: true })
    const compact = wrapper.get('[data-testid="compact-home"]')

    expect(compact.find('[data-testid="qq-card"]').text()).toContain('12345678')
    expect(compact.find('footer').exists()).toBe(false)
    expect(compact.text()).not.toContain('©')
  })

  it('highlights Good in the site name in the header and the hero title', () => {
    const wrapper = mountHome({ compact_home_enabled: true, site_name: 'UseGoodAI' })
    const highlights = wrapper.findAll('[data-testid="brand-highlight"]')

    expect(highlights).toHaveLength(2)
    expect(highlights.every((h) => h.text() === 'Good')).toBe(true)
  })
})
