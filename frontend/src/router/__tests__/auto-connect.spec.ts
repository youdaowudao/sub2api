import { webcrypto } from 'node:crypto'
import { afterEach, expect, it, vi } from 'vitest'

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

afterEach(() => {
  sessionStorage.clear()
  history.replaceState(null, '', '/')
  vi.restoreAllMocks()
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
