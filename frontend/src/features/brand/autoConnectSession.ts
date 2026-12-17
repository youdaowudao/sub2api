import { readAutoConnectLoginBridge, saveAutoConnectForLogin, type Launch } from './autoConnectRequest'
import { importConnectKey, sealConnectMessage } from './autoConnectCrypto'
import { sessionIdentity } from '@/utils/authSessionIdentity'

export const autoConnectLoginPath = '/login?redirect=%2Fauto-connect'

interface Attempt {
  launch: Launch
  controller: AbortController
  signingIn: boolean
  accessToken: string | null
  accountID: number
  identity: string | null
}

let active: Attempt | undefined

export function trackAutoConnect(launch: Launch) {
  if (active?.launch.req.id !== launch.req.id) {
    active?.controller.abort()
    const accessToken = localStorage.getItem('auth_token')
    let accountID = 0
    try {
      accountID = JSON.parse(localStorage.getItem('auth_user') ?? 'null')?.id ?? 0
    } catch {
      // The auth store handles an unreadable stored profile.
    }
    active = { launch, controller: new AbortController(), signingIn: false, accessToken, accountID,
      identity: sessionIdentity(accessToken, accountID) }
  }
  return active
}

export function clearAutoConnect(id?: string) {
  if (!active || (id && id !== active.launch.req.id)) return
  active.controller.abort()
  active = undefined
}

export function isAutoConnectSigningIn() {
  return active?.signingIn === true
}

function beginLogin(attempt: Attempt) {
  if (attempt.signingIn) return true
  if (attempt.launch.req.expires <= Date.now() || !saveAutoConnectForLogin(attempt.launch)) return false
  attempt.signingIn = true
  attempt.controller.abort()
  return true
}

async function navigateToLogin(attempt: Attempt) {
  const { launch } = attempt
  let destination = autoConnectLoginPath
  if (launch.automatic && launch.req.login_required && !launch.bridge) {
    try {
      const peer = await importConnectKey(launch.req)
      const bridge = await sealConnectMessage(launch.req, peer, { stage: 'LOGIN_REQUIRED' })
      if (active !== attempt) return
      if (launch.req.expires > Date.now() && saveAutoConnectForLogin(launch, true)) destination = bridge
    } catch {
      // Ordinary login can still resume the public request if the notice fails.
    }
  }
  if (active === attempt) window.location.replace(destination)
}

export function useAutoConnectLoginBridge(launch: Launch) {
  if (!launch.automatic || !launch.req.login_required) return false
  const attempt = trackAutoConnect(launch)
  if (!beginLogin(attempt)) return false
  void navigateToLogin(attempt)
  return true
}

// Any request in this document can discover that its session has expired,
// including preloads. Only the terminal failure of the current token may
// interrupt the attempt. The first caller owns the cleanup and navigation.
export function handleAutoConnectAuthFailure(sentToken: string | null, clearSession: () => void) {
  const currentToken = localStorage.getItem('auth_token')
  let attempt = active
  if (!attempt && sentToken && sentToken === currentToken &&
      window.location.pathname + window.location.search === autoConnectLoginPath) {
    // An existing page preload can fail before the post-login route guard starts.
    const launch = readAutoConnectLoginBridge()
    if (launch) attempt = trackAutoConnect(launch)
  }
  if (!attempt) return false
  if (attempt.signingIn || !sentToken || sentToken !== currentToken) return true
  if (sentToken !== attempt.accessToken &&
      (!attempt.identity || sessionIdentity(sentToken, attempt.accountID) !== attempt.identity)) return true
  if (!beginLogin(attempt)) return false
  clearSession()
  void navigateToLogin(attempt)
  return true
}
