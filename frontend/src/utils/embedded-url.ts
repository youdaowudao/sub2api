import { get, parse } from 'psl'

const EMBEDDED_USER_ID_QUERY_KEY = 'user_id'
const EMBEDDED_AUTH_TOKEN_QUERY_KEY = 'token'
const EMBEDDED_THEME_QUERY_KEY = 'theme'
const EMBEDDED_LANG_QUERY_KEY = 'lang'
const EMBEDDED_UI_MODE_QUERY_KEY = 'ui_mode'
const EMBEDDED_UI_MODE_VALUE = 'embedded'
const EMBEDDED_SRC_HOST_QUERY_KEY = 'src_host'
const EMBEDDED_SRC_QUERY_KEY = 'src_url'

function sharesMainDomain(target: URL): boolean {
  if (typeof window === 'undefined' || !['https:', 'http:'].includes(target.protocol)) return false
  const hostname = window.location.hostname
  if (target.hostname === hostname) return true

  // Unlisted suffixes and IP addresses cannot establish trust between different hosts.
  const source = parse(hostname)
  return 'domain' in source && source.listed && !!source.domain && source.domain === get(target.hostname)
}

export function buildEmbeddedTarget(
  baseUrl: string,
  userId?: number,
  authToken?: string | null,
  theme: 'light' | 'dark' = 'light',
  lang?: string,
): { url: string; referrerPolicy?: 'no-referrer' } {
  if (!baseUrl) return { url: baseUrl }
  try {
    const url = new URL(baseUrl)
    if (!sharesMainDomain(url)) {
      // Old menu URLs may already contain parameters from a copied embed link.
      for (const key of [EMBEDDED_USER_ID_QUERY_KEY, EMBEDDED_AUTH_TOKEN_QUERY_KEY,
        EMBEDDED_SRC_HOST_QUERY_KEY, EMBEDDED_SRC_QUERY_KEY]) {
        if (url.searchParams.has(key)) url.searchParams.delete(key)
      }
      return { url: url.toString(), referrerPolicy: 'no-referrer' }
    }

    if (userId) {
      url.searchParams.set(EMBEDDED_USER_ID_QUERY_KEY, String(userId))
    }
    if (authToken) {
      url.searchParams.set(EMBEDDED_AUTH_TOKEN_QUERY_KEY, authToken)
    }
    url.searchParams.set(EMBEDDED_THEME_QUERY_KEY, theme)
    if (lang) {
      url.searchParams.set(EMBEDDED_LANG_QUERY_KEY, lang)
    }
    url.searchParams.set(EMBEDDED_UI_MODE_QUERY_KEY, EMBEDDED_UI_MODE_VALUE)
    url.searchParams.set(EMBEDDED_SRC_HOST_QUERY_KEY, window.location.origin)
    url.searchParams.set(EMBEDDED_SRC_QUERY_KEY, window.location.href)
    return { url: url.toString() }
  } catch {
    return { url: baseUrl, referrerPolicy: 'no-referrer' }
  }
}

export function buildEmbeddedUrl(...args: Parameters<typeof buildEmbeddedTarget>): string {
  return buildEmbeddedTarget(...args).url
}

export function detectTheme(): 'light' | 'dark' {
  if (typeof document === 'undefined') return 'light'
  return document.documentElement.classList.contains('dark') ? 'dark' : 'light'
}
