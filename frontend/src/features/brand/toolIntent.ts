import type { ApiKey, PublicSettings } from '@/types'
import type { ImportApp } from './config'
import type { ConnectRequest } from './autoConnectRequest'

type Selection = { site: string; account: number; id: number; group: number; app: ImportApp; name: string; label: string; until: number }
const pending = 'siteconnect:selection'

// The URL contains an opaque reference and row number. Only this website can
// correlate them with the signed-in account and group that made the selection.
export function launchIntent(site: string, selected?: ApiKey, app?: ImportApp) {
  const query = new URLSearchParams({ v: '1', host: location.hostname })
  if (selected && app) {
    if (!selected.user_id || !selected.group_id || !Number.isSafeInteger(selected.id)) throw Error('INVALID_ROW')
    const intent = Array.from(crypto.getRandomValues(new Uint8Array(16)), n => n.toString(16).padStart(2, '0')).join('')
    const choice: Selection = { site, account: selected.user_id, group: selected.group_id,
      id: selected.id, app, name: (selected.name || '').slice(0, 100), label: (selected.group?.name || '').slice(0, 100),
      until: Date.now() + 30 * 60_000 }
    localStorage.setItem(pending, JSON.stringify({ intent, ...choice }))
    query.set('app', app)
    query.set('selected_key_id', String(selected.id))
    query.set('intent', intent)
  }
  return 'siteconnect://open?' + query
}

export function requestMatchesSite(req: ConnectRequest, settings?: PublicSettings | null) {
  if (req.v === 1) return !!settings && !settings.partner_customer && (!settings.tool_site_id || settings.tool_site_id === 'main')
  return !!settings?.tool_site_id && req.site_id === settings.tool_site_id &&
    !!settings.partner_customer === (req.site_id !== 'main')
}

export function originalSelection(req: ConnectRequest, account: number): Selection {
  const choice = JSON.parse(localStorage.getItem(pending) ?? 'null')
  if (!choice || !Number.isSafeInteger(choice.until) || !Number.isSafeInteger(choice.group)) throw Error('SELECTION_CHANGED')
  if (req.v !== 2 || !req.intent || choice?.intent !== req.intent || choice.site !== req.site_id ||
      choice.until <= Date.now() || choice.account !== account || choice.app !== req.apps[0] ||
      req.apps.length !== 1 || String(choice.id) !== req.selected_key_id) throw Error('SELECTION_CHANGED')
  return choice
}

export function finishSelection(req: ConnectRequest, account: number) {
  if (!req.selected_key_id) return
  originalSelection(req, account)
  localStorage.removeItem(pending)
}

const batch = 'siteconnect:batch'

// Only a fresh click in the same account and browser on this origin can skip
// the website confirmation. Protocol handlers may open another browser.
export function startBatch(site: string, account?: number) {
  try {
    localStorage.removeItem(batch)
    if (account) localStorage.setItem(batch, JSON.stringify({ site, account, until: Date.now() + 30 * 60_000 }))
  } catch { /* Private browsing may require an explicit send. */ }
}

export function consumeBatch(req: ConnectRequest, account?: number) {
  if (req.v === 1) return true
  try {
    const choice = JSON.parse(localStorage.getItem(batch) ?? 'null')
    localStorage.removeItem(batch)
    return !!account && choice?.site === req.site_id && choice.account === account &&
      Number.isSafeInteger(choice.until) && choice.until > Date.now()
  } catch {
    return false
  }
}
