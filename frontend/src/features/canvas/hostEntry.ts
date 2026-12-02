import { watch } from 'vue'
import { getAuthToken } from '@/api/auth'
import type { useAuthStore } from '@/stores/auth'
import type { PublicSettings } from '@/types'
import { canvasConfig, createCanvasDataSource, type CanvasDataSource } from './groupData'
import { startCanvasGroupHost, type CanvasLoginSource } from './groupHost'
import { isReady, isRecord } from './groupMessages'
import { CANVAS_BRIDGE_PATH, CANVAS_HOST_ORIGINS, CANVAS_IMPORT_ORIGIN, CANVAS_ORIGIN } from './menu'
import { captureCanvasIdentity } from './session'

function currentLogin(state: Parameters<typeof captureCanvasIdentity>[0]) {
  try {
    const { accountId, isCurrent } = captureCanvasIdentity(state)
    const current = () => {
      try { return isCurrent(getAuthToken()) } catch { return false }
    }
    return current() ? { accountId, isCurrent: current } : null
  } catch {
    return null
  }
}

function watchStorage(changed: () => void) {
  function storage(event: StorageEvent) {
    if (event.key === 'auth_token' || event.key === 'auth_user' || event.key === 'token_expires_at' || event.key === null) changed()
  }
  window.addEventListener('storage', storage)
  return () => window.removeEventListener('storage', storage)
}

export function startLocalCanvasGroupHost(auth: ReturnType<typeof useAuthStore>, readSettings: () => PublicSettings | null | undefined) {
  if (!CANVAS_HOST_ORIGINS.includes(window.location.origin)) return
  const login: CanvasLoginSource = {
    read: () => currentLogin(auth),
    watch(changed) {
      const stop = watch(
        [() => auth.user?.id, () => auth.token, () => auth.isLoggingOut, () => auth.logoutVersion],
        changed, { flush: 'sync' },
      )
      const stopStorage = watchStorage(changed)
      return () => { stop(); stopStorage() }
    },
  }
  return startCanvasGroupHost(login, createCanvasDataSource(login.read), () => canvasConfig(readSettings()))
}

const storedLogin: CanvasLoginSource = {
  read: () => currentLogin({
    get user() {
      try { return JSON.parse(localStorage.getItem('auth_user') ?? 'null') } catch { return null }
    },
    get isAuthenticated() {
      const expiry = Number(localStorage.getItem('token_expires_at'))
      return Boolean(getAuthToken()) && (!expiry || expiry > Date.now())
    },
    get isLoggingOut() { return false },
    get logoutVersion() { return 0 },
  }),
  watch: watchStorage,
}

export function isCanvasBridgePage(location: Location) {
  return location.origin === CANVAS_IMPORT_ORIGIN && location.pathname === CANVAS_BRIDGE_PATH
}

export function startDirectCanvasBridge(data: CanvasDataSource = createCanvasDataSource(storedLogin.read, true)) {
  if (!isCanvasBridgePage(window.location) || window.parent === window) return
  const target = window.parent
  const host = startCanvasGroupHost(storedLogin, data, () => canvasConfig(window.__APP_CONFIG__))
  let readyId: string | undefined
  function ready({ source, origin, data }: MessageEvent) {
    if (source !== target || origin !== CANVAS_ORIGIN || !isRecord(data) || !isReady(data) || readyId === data.readyId) return
    readyId = data.readyId
    host.negotiate(target, readyId)
  }
  function pageHide(event: PageTransitionEvent) {
    readyId = undefined
    if (event.persisted) return
    window.removeEventListener('message', ready)
    window.removeEventListener('pagehide', pageHide)
  }
  window.addEventListener('message', ready)
  window.addEventListener('pagehide', pageHide)
}
