export const autoConnectPath = '/auto-connect'
const pending = 'usegoodai:auto-connect:pending'

export interface ConnectRequest {
  v: 1 | 2
  site_id?: string
  selected_key_id?: string
  intent?: string
  port: number
  id: string
  public: string
  expires: number
  apps: string[]
  login_required?: true
}

export interface Launch {
  req: ConnectRequest
  automatic: boolean
  bridge?: true
}

export function decode(text: string) {
  return Uint8Array.from(atob(text.replace(/-/g, '+').replace(/_/g, '/')), c => c.charCodeAt(0))
}

export function encode(bytes: Uint8Array) {
  return btoa(String.fromCharCode(...bytes)).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export function readRequest(fragment: string, referrer: string): Launch | null {
  if (!/^#[A-Za-z0-9_-]{1,1500}$/.test(fragment)) return null
  try {
    const req: ConnectRequest = JSON.parse(new TextDecoder().decode(decode(fragment.slice(1))))
    const now = Date.now()
    if (!req || typeof req !== 'object') return null
    const fields = ['v', 'id', 'public', 'port', 'expires', 'apps', 'login_required']
    if (req.v === 2) {
      if (typeof req.site_id !== 'string' || !/^(main|[1-9][0-9]{0,18})$/.test(req.site_id)) return null
      fields.push('site_id')
      if ('selected_key_id' in req || 'intent' in req) {
        if (req.apps?.length !== 1 || typeof req.selected_key_id !== 'string' ||
            !/^[1-9][0-9]*$/.test(req.selected_key_id) || !Number.isSafeInteger(Number(req.selected_key_id)) ||
            typeof req.intent !== 'string' || !/^[a-f0-9]{32}$/.test(req.intent)) return null
        fields.push('selected_key_id', 'intent')
      }
    } else if (req.v !== 1) return null
    if (!Number.isInteger(req.port) || req.port < 1024 || req.port > 65535 ||
        typeof req.id !== 'string' || !/^[A-Za-z0-9_-]{43}$/.test(req.id) ||
        typeof req.public !== 'string' || !/^[A-Za-z0-9_-]{87}$/.test(req.public) ||
        encode(decode(req.id)) !== req.id || encode(decode(req.public)) !== req.public || decode(req.public)[0] !== 4 ||
        !Number.isSafeInteger(req.expires) || req.expires <= now || req.expires > now + 31 * 60_000 ||
        !Array.isArray(req.apps) || !req.apps.length || req.apps.length > 4 ||
        req.apps.some(app => typeof app !== 'string' || !/^[a-z]{1,32}$/.test(app)) ||
        new Set(req.apps).size !== req.apps.length ||
        ('login_required' in req && req.login_required !== true) ||
        Object.keys(req).some(k => !fields.includes(k))) return null
    const automatic = referrer === 'http://127.0.0.1:' + req.port + '/'
    return !referrer || automatic ? { req, automatic } : null
  } catch {
    return null
  }
}

export function saveAutoConnectForLogin(launch: Launch, bridge = launch.bridge === true) {
  try {
    const fragment = '#' + encode(new TextEncoder().encode(JSON.stringify(launch.req)))
    sessionStorage.setItem(pending, JSON.stringify({ fragment, automatic: launch.automatic, ...(bridge ? { bridge } : {}) }))
    return true
  } catch {
    return false
  }
}

function readSavedLaunch(raw: string | null): Launch | null {
  if (!raw) return null
  const saved = JSON.parse(raw)
  const launch = readRequest(saved.fragment, '')
  if (!launch) return null
  const automatic = saved.automatic === true
  const bridge = automatic && saved.bridge === true && launch.req.login_required === true
  return { req: launch.req, automatic, ...(bridge ? { bridge: true as const } : {}) }
}

export function readAutoConnectLoginBridge(): Launch | null {
  try {
    const launch = readSavedLaunch(sessionStorage.getItem(pending))
    return launch?.bridge ? launch : null
  } catch {
    return null
  }
}

// Keep only the public launch fragment across login. A direct visit cannot resume an abandoned login.
export function enterAutoConnect(fragment: string, from: string, initial: boolean, loggedIn: boolean, bridgeReturn = false): Launch | null {
  try {
    const saved = sessionStorage.getItem(pending)
    sessionStorage.removeItem(pending)
    if (fragment) {
      if (!initial || fragment !== location.hash) return null
      const launch = readRequest(fragment, document.referrer)
      if (launch && !loggedIn) {
        sessionStorage.setItem(pending, JSON.stringify({ fragment, automatic: launch.automatic }))
      }
      return loggedIn ? launch : null
    }
    if (!saved || !loggedIn) return null
    if (bridgeReturn) {
      const launch = readSavedLaunch(saved)
      return launch?.bridge ? launch : null
    }
    if (initial || !(['/login', '/register', '/email-verify'].includes(from) || from.startsWith('/auth/'))) {
      return null
    }
    return readSavedLaunch(saved)
  } catch {
    return null
  }
}
