import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'

type NavigationGuard = (
  to: Record<string, any>,
  from: Record<string, any>,
  next: ReturnType<typeof vi.fn>
) => Promise<void>

const routerHarness = vi.hoisted(() => ({
  guard: null as NavigationGuard | null,
  routes: [] as Array<{ path: string; name?: string; redirect?: string; meta?: Record<string, unknown> }>,
}))

const authStore = vi.hoisted(() => ({
  checkAuth: vi.fn(),
  user: { enterprise_role: '' },
  isAuthenticated: true,
  isAdmin: false,
  isSimpleMode: false,
  hasPendingAuthSession: false,
}))

const appStore = vi.hoisted(() => ({
  siteName: 'Sub2API',
  backendModeEnabled: false,
  publicSettingsLoaded: false,
  cachedPublicSettings: null as null | {
    payment_enabled?: boolean
    payment_balance_disabled?: boolean
    risk_control_enabled?: boolean
    subscription_enabled?: boolean
    redeem_page_enabled?: boolean
    partner_customer?: boolean
    partner_enabled?: boolean
    custom_menu_items?: []
  },
  fetchPublicSettings: vi.fn(),
}))

vi.mock('vue-router', () => ({
  START_LOCATION: {},
  createWebHistory: vi.fn(() => ({})),
  createRouter: vi.fn((options: { routes: typeof routerHarness.routes }) => {
    routerHarness.routes = options.routes
    return {
      beforeEach: vi.fn((guard: NavigationGuard) => {
        routerHarness.guard = guard
      }),
      afterEach: vi.fn(),
      onError: vi.fn(),
    }
  }),
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authStore,
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => appStore,
}))

vi.mock('@/stores/adminSettings', () => ({
  useAdminSettingsStore: () => ({ customMenuItems: [] }),
}))

vi.mock('@/composables/useNavigationLoading', () => ({
  useNavigationLoadingState: () => ({
    startNavigation: vi.fn(),
    endNavigation: vi.fn(),
    isLoading: { value: false },
  }),
}))

vi.mock('@/composables/useRoutePrefetch', () => ({
  useRoutePrefetch: () => ({
    triggerPrefetch: vi.fn(),
    cancelPendingPrefetch: vi.fn(),
    resetPrefetchState: vi.fn(),
  }),
}))

function createDeferred<T>() {
  let resolve!: (value: T | PromiseLike<T>) => void
  const promise = new Promise<T>((resolvePromise) => {
    resolve = resolvePromise
  })
  return { promise, resolve }
}

function runGuard(meta: Record<string, unknown>, path: string) {
  if (!routerHarness.guard) {
    throw new Error('router guard was not registered')
  }

  const next = vi.fn()
  const navigation = routerHarness.guard(
    {
      path,
      fullPath: path,
      name: routerHarness.routes.find(route => route.path === path.replace(/\/$/, '').toLowerCase())?.name ?? 'FeatureRoute',
      params: {},
      meta: { requiresAuth: true, ...meta },
    },
    {},
    next
  )
  return { navigation, next }
}

describe('feature route guard', () => {
  beforeAll(async () => {
    await import('@/router')
  })

  beforeEach(() => {
    authStore.user.enterprise_role = ''
    authStore.isAuthenticated = true
    authStore.isAdmin = false
    authStore.isSimpleMode = false
    appStore.publicSettingsLoaded = false
    appStore.cachedPublicSettings = null
    appStore.fetchPublicSettings.mockReset()
  })

  it.each([
    ['member', '/enterprise/', '/profile'],
    ['member', '/partner', '/dashboard'],
    ['admin', '/partner', '/dashboard'],
    ['', '/Enterprise', '/profile'],
    ['member', '/affiliate/', '/dashboard'],
    ['member', '/redeem/', '/dashboard'],
    ['admin', '/affiliate/', '/dashboard'],
    ['owner', '/affiliate/', '/dashboard'],
    ['owner', '/subscriptions/', '/dashboard'],
    ['admin', '/subscriptions/', '/dashboard'],
    ['member', '/subscriptions/', '/dashboard'],
  ])('redirects %s from %s by matched route', async (role, path, redirect) => {
    authStore.user.enterprise_role = role
    const { navigation, next } = runGuard({}, path)
    await navigation
    expect(next).toHaveBeenCalledWith(redirect)
  })

  it.each([
    ['member', '/purchase/'], ['member', '/orders/'],
    ['admin', '/purchase/'], ['admin', '/orders/'], ['admin', '/redeem/'],
  ])('allows %s to use %s', async (role, path) => {
    authStore.user.enterprise_role = role
    appStore.publicSettingsLoaded = true
    appStore.cachedPublicSettings = { payment_enabled: true, redeem_page_enabled: true }
    const { navigation, next } = runGuard({}, path)
    await navigation
    expect(next).toHaveBeenCalledWith()
  })

  it('resolves the customer root and rejected guest links to a reachable home page', async () => {
    authStore.isAuthenticated = false
    appStore.publicSettingsLoaded = true
    appStore.cachedPublicSettings = { partner_customer: true }
    const root = routerHarness.routes.find(route => route.path === '/')
    expect(root?.redirect).toBe('/home')
    const home = routerHarness.routes.find(route => route.path === root?.redirect)!
    const landing = runGuard(home.meta ?? {}, home.path)
    await landing.navigation
    expect(landing.next).toHaveBeenCalledWith()
    const owner = runGuard({}, '/partner')
    await owner.navigation
    expect(owner.next).toHaveBeenCalledWith({ path: home.path, replace: true })
  })

  it('lets a guest follow the registration link to the real email verification page on the same site', async () => {
    authStore.isAuthenticated = false
    appStore.publicSettingsLoaded = true
    appStore.cachedPublicSettings = { partner_customer: true }
    const { navigation, next } = runGuard({ requiresAuth: false }, '/email-verify')
    await navigation
    expect(next).toHaveBeenCalledWith()
  })

  it('keeps the signed-in route accessible when its sidebar entry is hidden', async () => {
    appStore.publicSettingsLoaded = true
    appStore.cachedPublicSettings = { redeem_page_enabled: false }
    const route = routerHarness.routes.find(route => route.path === '/redeem')
    expect(route?.meta?.requiresAuth).toBe(true)
    const { navigation, next } = runGuard(route!.meta!, '/redeem')
    await navigation
    expect(next).toHaveBeenCalledWith()
  })

  it.each(['owner', 'admin', 'member'])('keeps %s orders and pending payment recovery accessible when new balance purchases are disabled', async role => {
    authStore.user.enterprise_role = role
    appStore.publicSettingsLoaded = true
    appStore.cachedPublicSettings = { payment_enabled: true, payment_balance_disabled: true, subscription_enabled: true }
    const purchase = runGuard({ requiresPayment: true }, '/purchase')
    await purchase.navigation
    expect(purchase.next).toHaveBeenCalledWith()
    const orders = runGuard({ requiresPayment: true }, '/orders')
    await orders.navigation
    expect(orders.next).toHaveBeenCalledWith()
  })

  it('keeps the owner ledger reachable from the main site while sites are paused', async () => {
    appStore.publicSettingsLoaded = true
    appStore.cachedPublicSettings = { partner_enabled: false }
    const owner = runGuard({}, '/partner')
    await owner.navigation
    expect(owner.next).toHaveBeenCalledWith()
  })

  it('keeps customer records available without opening the owner workspace on the customer domain', async () => {
    appStore.publicSettingsLoaded = true
    appStore.cachedPublicSettings = { partner_customer: true }
    const profile = runGuard({}, '/profile')
    await profile.navigation
    expect(profile.next).toHaveBeenCalledWith()
    const owner = runGuard({}, '/partner')
    await owner.navigation
    expect(owner.next).toHaveBeenCalledWith({ path: '/dashboard', replace: true })
  })

  it('lets partner customers return to the assistant without changing checkout permissions', async () => {
    appStore.publicSettingsLoaded = true
    for (const payment_enabled of [false, true]) {
      appStore.cachedPublicSettings = { partner_customer: true, payment_enabled }
      for (const path of ['/auto-connect', '/keys', '/orders']) {
        const page = runGuard({}, path)
        await page.navigation
        expect(page.next).toHaveBeenCalledWith()
      }
      const checkout = runGuard({}, '/purchase')
      await checkout.navigation
      if (payment_enabled) expect(checkout.next).toHaveBeenCalledWith()
      else expect(checkout.next).toHaveBeenCalledWith({ path: '/dashboard', replace: true })
    }
  })

  it('waits for the first public-settings request before deciding payment access', async () => {
    const deferred = createDeferred<{ payment_enabled: boolean }>()
    appStore.fetchPublicSettings.mockImplementation(async () => {
      const settings = await deferred.promise
      appStore.cachedPublicSettings = settings
      appStore.publicSettingsLoaded = true
      return settings
    })

    const { navigation, next } = runGuard({ requiresPayment: true }, '/purchase')

    await vi.waitFor(() => expect(appStore.fetchPublicSettings).toHaveBeenCalledTimes(1))
    expect(next).not.toHaveBeenCalled()

    deferred.resolve({ payment_enabled: true })
    await navigation
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith()
  })

  it.each([
    ['payment', { requiresPayment: true }, '/purchase'],
    ['risk control', { requiresRiskControl: true }, '/admin/risk-control'],
    ['subscription', { requiresSubscription: true }, '/subscriptions'],
  ])('does not treat a failed %s settings load as explicitly disabled', async (_name, meta, path) => {
    authStore.isAdmin = meta.requiresRiskControl === true
    appStore.fetchPublicSettings.mockResolvedValue(null)

    const { navigation, next } = runGuard(meta, path)
    await navigation

    expect(appStore.publicSettingsLoaded).toBe(false)
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith()
  })

  it.each([
    ['payment', { requiresPayment: true }, { payment_enabled: false }, '/dashboard'],
    [
      'risk control',
      { requiresRiskControl: true },
      { risk_control_enabled: false },
      '/admin/settings',
    ],
    ['subscription', { requiresSubscription: true }, { subscription_enabled: false }, '/dashboard'],
  ])('redirects when loaded settings explicitly disable %s', async (_name, meta, settings, target) => {
    authStore.isAdmin = meta.requiresRiskControl === true
    appStore.cachedPublicSettings = settings
    appStore.publicSettingsLoaded = true

    const { navigation, next } = runGuard(meta, '/feature')
    await navigation

    expect(appStore.fetchPublicSettings).not.toHaveBeenCalled()
    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith(target)
  })
})

describe('subscription route guard (opt-out flag)', () => {
  beforeEach(() => {
    authStore.isAdmin = false
    authStore.isSimpleMode = false
    appStore.publicSettingsLoaded = true
    appStore.fetchPublicSettings.mockReset()
  })

  it.each([
    ['missing key', {}],
    ['explicit true', { subscription_enabled: true }],
  ])('lets /subscriptions through when the flag is %s', async (_name, settings) => {
    appStore.cachedPublicSettings = settings

    const { navigation, next } = runGuard({ requiresSubscription: true }, '/subscriptions')
    await navigation

    expect(next).toHaveBeenCalledOnce()
    expect(next).toHaveBeenCalledWith()
  })

  it('sends admins to the admin dashboard when subscriptions are disabled', async () => {
    authStore.isAdmin = true
    appStore.cachedPublicSettings = { subscription_enabled: false }

    const { navigation, next } = runGuard({ requiresSubscription: true }, '/subscriptions')
    await navigation

    expect(next).toHaveBeenCalledWith('/admin/dashboard')
  })
})
