import { webcrypto } from 'node:crypto'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

const auth = vi.hoisted(() => ({ checkAuth: vi.fn(), isAuthenticated: false, isAdmin: false, isSimpleMode: false }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ backendModeEnabled: false }) }))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => ({}) }))
vi.mock('@/stores/adminCompliance', () => ({ useAdminComplianceStore: () => ({}) }))
vi.mock('@/composables/useNavigationLoading', () => ({
  useNavigationLoadingState: () => ({ startNavigation: vi.fn(), endNavigation: vi.fn() })
}))
vi.mock('@/composables/useRoutePrefetch', () => ({ useRoutePrefetch: () => ({ triggerPrefetch: vi.fn() }) }))
vi.mock('@/router/title', () => ({ resolveRouteDocumentTitle: () => 'Assistant' }))
vi.mock('@/views/auth/LoginView.vue', () => ({ default: { template: '<div />' } }))
vi.mock('@/views/user/AutoConnectView.vue', () => ({ default: { template: '<div />' } }))

beforeEach(() => {
  vi.resetModules()
  auth.checkAuth.mockReset()
})

afterEach(() => {
  sessionStorage.clear()
  localStorage.clear()
  auth.isAuthenticated = false
  vi.unstubAllGlobals()
  history.replaceState(null, '', '/')
  vi.restoreAllMocks()
})

async function saveBridgeLaunch() {
  const pair = await webcrypto.subtle.generateKey({ name: 'ECDH', namedCurve: 'P-256' }, false, ['deriveBits'])
  const req = {
    v: 1 as const, port: 44551, id: Buffer.alloc(32, 4).toString('base64url'), expires: Date.now() + 60000,
    public: Buffer.from(await webcrypto.subtle.exportKey('raw', pair.publicKey)).toString('base64url'),
    apps: ['image'], login_required: true as const
  }
  const { saveAutoConnectForLogin } = await import('@/features/brand/autoConnectRequest')
  expect(saveAutoConnectForLogin({ req, automatic: true }, true)).toBe(true)
  return req
}

it('returns an already authenticated bridge visit to the pending batch one time', async () => {
  auth.isAuthenticated = true
  const req = await saveBridgeLaunch()
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  history.replaceState(null, '', '/login?redirect=%2Fauto-connect')
  const { default: router } = await import('@/router')
  await router.push('/login?redirect=%2Fauto-connect')
  expect(auth.checkAuth.mock.calls).toEqual([[true]])
  expect(router.currentRoute.value.path).toBe('/auto-connect')
  expect(router.currentRoute.value.meta.launch).toEqual({ req, automatic: true, bridge: true })
  expect(sessionStorage.getItem('usegoodai:auto-connect:pending')).toBeNull()
})

it('preserves the batch when authentication fails before the bridge redirect commits', async () => {
  auth.isAuthenticated = true
  const req = await saveBridgeLaunch()
  const loginPath = '/login?redirect=%2Fauto-connect'
  localStorage.setItem('auth_token', 'fixture-bridge-session')
  history.replaceState(null, '', loginPath)
  const { handleAutoConnectAuthFailure } = await import('@/features/brand/autoConnectSession')
  const { enterAutoConnect } = await import('@/features/brand/autoConnectRequest')
  const { default: router } = await import('@/router')
  const replace = vi.fn()
  vi.stubGlobal('location', { ...location, replace })
  auth.checkAuth.mockImplementationOnce(() => queueMicrotask(() => {
    expect(handleAutoConnectAuthFailure('fixture-bridge-session', () => localStorage.removeItem('auth_token'))).toBe(true)
  }))

  await router.push(loginPath)

  expect(localStorage.getItem('auth_token')).toBeNull()
  expect(replace.mock.calls).toEqual([[loginPath]])
  expect(enterAutoConnect('', '/login', false, true)).toEqual({ req, automatic: true, bridge: true })
  expect(enterAutoConnect('', '/login', false, true)).toBeNull()
})

it.each(['before resume', 'during resume', 'after resume'])('keeps the batch when an existing preload fails %s after login', async timing => {
  const req = await saveBridgeLaunch()
  const loginPath = '/login?redirect=%2Fauto-connect'
  history.replaceState(null, '', loginPath)
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  const { handleAutoConnectAuthFailure } = await import('@/features/brand/autoConnectSession')
  const { enterAutoConnect } = await import('@/features/brand/autoConnectRequest')
  const crypto = await import('@/features/brand/autoConnectCrypto')
  const stageKey = vi.spyOn(crypto, 'importConnectKey')
  const { default: router } = await import('@/router')
  await router.push(loginPath)
  expect(router.currentRoute.value.path).toBe('/login')

  localStorage.setItem('auth_token', 'fixture-new-session')
  auth.isAuthenticated = true
  const replace = vi.fn()
  vi.stubGlobal('location', {
    ...location,
    get pathname() { return router.currentRoute.value.path },
    get search() { return router.currentRoute.value.fullPath.slice(router.currentRoute.value.path.length) },
    replace
  })
  const failPreload = () => {
    expect(handleAutoConnectAuthFailure('fixture-new-session', () => localStorage.removeItem('auth_token'))).toBe(true)
  }
  if (timing === 'before resume') failPreload()
  if (timing === 'during resume') router.beforeResolve(failPreload)
  await router.push('/auto-connect')
  if (timing === 'after resume') failPreload()

  expect(localStorage.getItem('auth_token')).toBeNull()
  expect(replace.mock.calls).toEqual([[loginPath]])
  expect(stageKey).not.toHaveBeenCalled()
  expect(enterAutoConnect('', '/login', false, true)).toEqual({ req, automatic: true, bridge: true })
  expect(enterAutoConnect('', '/login', false, true)).toBeNull()
})

it('leaves authentication initialization unchanged for a login without a pending bridge', async () => {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  history.replaceState(null, '', '/login?redirect=%2Fauto-connect')
  const { default: router } = await import('@/router')
  await router.push('/login?redirect=%2Fauto-connect')
  expect(auth.checkAuth.mock.calls).toEqual([[]])
  expect(router.currentRoute.value.path).toBe('/login')
})

it('keeps launch data out of the login query, then consumes it on the authenticated return', async () => {
  const pair = await webcrypto.subtle.generateKey({ name: 'ECDH', namedCurve: 'P-256' }, false, ['deriveBits'])
  const req = {
    v: 1, port: 44551, id: Buffer.alloc(32, 3).toString('base64url'), expires: Date.now() + 60000,
    public: Buffer.from(await webcrypto.subtle.exportKey('raw', pair.publicKey)).toString('base64url'), apps: ['image']
  }
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(document, 'referrer', 'get').mockReturnValue('http://127.0.0.1:44551/')
  const original = '/auto-connect#' + Buffer.from(JSON.stringify(req)).toString('base64url')
  history.replaceState(null, '', original)
  const { default: router } = await import('@/router')
  await router.push(original)
  expect(router.currentRoute.value.path).toBe('/login')
  expect(router.currentRoute.value.query).toEqual({ redirect: '/auto-connect' })
  expect(location.hash).toBe('')
  auth.isAuthenticated = true
  await router.push('/auto-connect')
  expect(router.currentRoute.value.meta.launch).toEqual({ req, automatic: true })
  expect(sessionStorage.getItem('usegoodai:auto-connect:pending')).toBeNull()
  await router.replace('/auto-connect?revisit=1')
  expect(router.currentRoute.value.meta.launch).toBeNull()
})
