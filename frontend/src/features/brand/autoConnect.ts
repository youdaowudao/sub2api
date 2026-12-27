import { getAuthToken } from '@/api/auth'
import { userGroupsAPI, type AutoConnectGroup } from '@/api/groups'
import { keysAPI } from '@/api/keys'
import type { ApiKey } from '@/types'
import { readGroupKeyPage, withGroupLock, type CanvasKeyContext, type KeyPage } from '@/features/canvas/key'
import { supportsDSH } from '@/utils/groupDisplay'
import { siteImportApps, type ImportApp } from './config'
import { isFullKey, isImportableKey, isImportNetworkError } from './quickKey'
import type { ConnectRequest } from './autoConnectRequest'
import { importConnectKey, sealConnectMessage } from './autoConnectCrypto'
import { originalSelection, finishSelection } from './toolIntent'

type Item =
  | { app: string; key: string; name: string; notice?: string }
  | { app: string; error: 'NO_GROUP' | 'NO_KEY' | 'CREATE_FAILED' | 'OFFLINE' | 'UNSUPPORTED' }
type Session = Omit<CanvasKeyContext, 'groupId'>
const supportedApps: readonly ImportApp[] = ['codex', 'image', 'claude', 'antigravity', 'dsh']

// The API orders by created_at DESC, id DESC. Only an exhaustive, valid search permits creation.
async function latest(ctx: CanvasKeyContext, group: AutoConnectGroup, purpose?: ApiKey['assistant_app']) {
  let page: KeyPage | undefined
  do {
    page = await readGroupKeyPage(ctx, page?.next ?? 1, page)
    for (const row of page.keys) {
      if (!['active', 'quota_exhausted', 'inactive', 'disabled', 'expired'].includes(row.status) ||
          (row.expires_at !== null && !Number.isFinite(Date.parse(row.expires_at))) ||
          (!row.group || row.group.id !== group.id || row.group.status !== 'active' || row.group.platform !== group.platform)) {
        throw Error('INVALID_KEY_LIST')
      }
      // Historical untagged records can serve coding. An image batch in a shared
      // group must never silently claim the customer's existing coding key.
      if (row.assistant_app && (purpose ? row.assistant_app !== purpose : row.assistant_app === 'image' && group.platform === 'openai')) continue
      if (!row.assistant_app && purpose === 'image' && group.platform === 'openai') continue
      if (isImportableKey(row)) return row
    }
  } while (page.next)
  return null
}

function resolveKey(req: ConnectRequest, app: string, group: AutoConnectGroup, ctx: CanvasKeyContext, purpose?: ApiKey['assistant_app']) {
  return withGroupLock(ctx, async canCreate => {
    const existing = await latest(ctx, group, purpose)
    if (existing || !canCreate) return existing
    const operation = `auto-${req.id}-${app}-${group.id}`
    for (let attempt = 0; attempt < 2; attempt++) {
      if (!ctx.isCurrent(getAuthToken())) throw Error('EXPIRED')
      try {
        const options = { signal: ctx.signal, sessionGuard: ctx.isCurrent }
        const { key, replayed } = purpose
          ? await keysAPI.createWithIdempotency(group.name.slice(0, 80) + ' · ' + purpose, group.id, operation, options, purpose)
          : await keysAPI.createWithIdempotency(group.name, group.id, operation, options)
        if (!replayed && (!purpose || key?.assistant_app === purpose) && key?.user_id === ctx.accountId && key.group_id === group.id &&
            isImportableKey(key) && isFullKey(key.key)) return key
      } catch (error) {
        if (!isImportNetworkError(error)) throw Error('CREATE_FAILED')
      }
      const created = await latest(ctx, group, purpose)
      if (created) return created
    }
    throw Error('CREATE_FAILED')
  })
}

function notice(key: ApiKey, balance?: number) {
  if (key.status === 'quota_exhausted' || (key.quota > 0 && key.quota_used >= key.quota)) {
    return 'API_KEY_QUOTA_EXHAUSTED'
  }
  if (balance === 0) return 'INSUFFICIENT_BALANCE'
}

export async function handoff(req: ConnectRequest, session: Session, balance?: number) {
  const isCurrent = (token: string | null) =>
    !session.signal.aborted && req.expires > Date.now() && session.isCurrent(token)
  if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
  // Reject invalid curve points before any authenticated lookup or creation.
  const peer = await importConnectKey(req)
  if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
  if (req.selected_key_id) {
    const selected = originalSelection(req, session.accountId)
    const entry = await keysAPI.getById(selected.id, { signal: session.signal, sessionGuard: isCurrent }, selected.group)
    if (!isCurrent(getAuthToken()) || entry.user_id !== session.accountId || entry.id !== selected.id ||
        entry.group_id !== selected.group || entry.group?.id !== selected.group ||
        (selected.app === 'dsh'
          ? req.site_id !== 'main' || entry.group.status !== 'active' || !supportsDSH(entry.group)
          : !siteImportApps(entry.group).includes(selected.app)) || !isImportableKey(entry) || !isFullKey(entry.key)) {
      throw Error('SELECTION_CHANGED')
    }
    const item = { app: selected.app, key: entry.key, name: (entry.name || entry.group.name).slice(0, 100),
      selected_key_id: req.selected_key_id, notice: notice(entry, balance) }
    const url = await sealConnectMessage(req, peer, { items: [item] })
    if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
    finishSelection(req, session.accountId)
    return { url, ipRestricted: !!(entry.ip_whitelist?.length || entry.ip_blacklist?.length) }
  }
  const groups = await userGroupsAPI.getAutoConnectGroups({ signal: session.signal, sessionGuard: isCurrent }).catch(() => null)
  if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
  const keyByUse = new Map<string, Promise<ApiKey | null>>()
  let ipRestricted = false
  const items = await Promise.all(req.apps.map(async (app): Promise<Item> => {
    if (!supportedApps.some(supported => supported === app)) return { app, error: 'UNSUPPORTED' }
    if (!groups || typeof groups !== 'object' || Array.isArray(groups)) return { app, error: 'OFFLINE' }
    try {
      const group = groups[app as ImportApp]
      if (group === undefined && app === 'dsh') return { app, error: 'UNSUPPORTED' }
      if (group === null) return { app, error: 'NO_GROUP' }
      if (!group || !Number.isSafeInteger(group.id) || group.id <= 0 || !group.name || !group.platform) return { app, error: 'OFFLINE' }
      // v1 and v2 differ on the wire, but the persisted use is the same.
      const split = groups.codex != null && groups.codex.id === groups.image?.id
      const purpose = (req.v === 2 || split) && (app === 'codex' || app === 'image') ? app : undefined
      const slot = group.id + ':' + (purpose ?? '')
      let inFlight = keyByUse.get(slot)
      if (!inFlight) {
        inFlight = resolveKey(req, app, group, { ...session, groupId: group.id, isCurrent }, purpose)
        keyByUse.set(slot, inFlight)
      }
      const key = await inFlight
      if (!key || !isFullKey(key.key)) return { app, error: 'NO_KEY' }
      if (key.ip_whitelist?.length || key.ip_blacklist?.length) ipRestricted = true
      return { app, key: key.key, name: (key.name || group.name).slice(0, 100), notice: notice(key, balance) }
    } catch (error) {
      return { app, error: error instanceof Error && error.message === 'CREATE_FAILED' ? 'CREATE_FAILED' : 'OFFLINE' }
    }
  }))
  if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
  const url = await sealConnectMessage(req, peer, { items })
  if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
  return { url, ipRestricted }
}
