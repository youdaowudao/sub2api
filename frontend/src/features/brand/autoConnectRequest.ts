export const autoConnectPath = '/auto-connect'
const pending = 'usegoodai:auto-connect:pending'

export interface ConnectRequest {
  v: 1
  port: number
  id: string
  public: string
  expires: number
  apps: string[]
}

export interface Launch {
  req: ConnectRequest
  automatic: boolean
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
    if (req.v !== 1 || !Number.isInteger(req.port) || req.port < 1024 || req.port > 65535 ||
        typeof req.id !== 'string' || !/^[A-Za-z0-9_-]{43}$/.test(req.id) ||
        typeof req.public !== 'string' || !/^[A-Za-z0-9_-]{87}$/.test(req.public) ||
        encode(decode(req.id)) !== req.id || encode(decode(req.public)) !== req.public || decode(req.public)[0] !== 4 ||
        !Number.isSafeInteger(req.expires) || req.expires <= now || req.expires > now + 31 * 60_000 ||
        !Array.isArray(req.apps) || !req.apps.length || req.apps.length > 4 ||
        req.apps.some(app => typeof app !== 'string' || !/^[a-z]{1,32}$/.test(app)) ||
        new Set(req.apps).size !== req.apps.length ||
        Object.keys(req).some(k => !['v', 'id', 'public', 'port', 'expires', 'apps'].includes(k))) return null
    const automatic = referrer === 'http://127.0.0.1:' + req.port + '/'
    return !referrer || automatic ? { req, automatic } : null
  } catch {
    return null
  }
}

// Keep only the public launch fragment across login. A direct visit cannot resume an abandoned login.
export function enterAutoConnect(fragment: string, from: string, initial: boolean, loggedIn: boolean): Launch | null {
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
    if (!saved || !loggedIn || initial ||
        !(['/login', '/register', '/email-verify'].includes(from) || from.startsWith('/auth/'))) return null
    const data = JSON.parse(saved)
    const launch = readRequest(data.fragment, '')
    return launch && { req: launch.req, automatic: data.automatic === true }
  } catch {
    return null
  }
}
