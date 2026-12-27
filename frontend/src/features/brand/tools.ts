import { sanitizeUrl } from '@/utils/url'

export function siteGuide(settings?: { doc_url?: string } | null) {
  const address = settings?.doc_url?.trim()
  if (!address || /[{}]|\[host\]/.test(address)) return ''
  const url = sanitizeUrl(address)
  if (!url) return ''
  const guide = new URL(url)
  guide.search = ''
  guide.hash = ''
  return guide.href.replace(/\/?$/, '/')
}

export function toolAddress(template?: string, host = window.location.hostname) {
  if (!template?.trim()) return ''
  if (template.includes('[host]') && !/^[a-z0-9.-]+$/i.test(host)) return ''
  const address = template.trim().replace(/\[host\]/g, host)
  if (!address.startsWith('https://') || /[{}\\\s]/.test(address) || address.includes('[') || address.includes(']')) return ''
  const safeURL = sanitizeUrl(address)
  if (!safeURL) return ''
  const url = new URL(safeURL)
  return url.username || url.password ? '' : url.href
}

// The shell receives one literal argument. Site settings never supply executable text.
export function helperInstallCommand(template?: string, host?: string, unix = false) {
  const address = toolAddress(template, host)
  if (unix && address) return "curl -fsS '" + address.replace(/'/g, "'\\''") + "' | bash"
  return address ? "irm '" + address.replace(/'/g, "''") + "' | iex" : ''
}
