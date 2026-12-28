import { getAuthToken } from '@/api/auth'
import { userGroupsAPI, type AutoConnectGroup } from '@/api/groups'
import { keysAPI } from '@/api/keys'
import type { ApiKey } from '@/types'
import { readGroupKeyPage, withGroupLock, type CanvasKeyContext, type KeyPage } from '@/features/canvas/key'
import type { ImportApp } from './config'
import { isFullKey, isImportableKey, isImportNetworkError } from './quickKey'
import type { ConnectRequest } from './autoConnectRequest'
import { importConnectKey, sealConnectMessage } from './autoConnectCrypto'

type Item =
  | { app: string; key: string; name: string; notice?: string }
  | { app: string; error: 'NO_GROUP' | 'NO_KEY' | 'CREATE_FAILED' | 'OFFLINE' | 'UNSUPPORTED' }
type Session = Omit<CanvasKeyContext, 'groupId'>
const supportedApps: readonly ImportApp[] = ['codex', 'image', 'claude', 'antigravity', 'dsh']

// The API orders by created_at DESC, id DESC. Only an exhaustive, valid search permits creation.
async function latest(ctx: CanvasKeyContext, group: AutoConnectGroup) {
  let page: KeyPage | undefined
  do {
    page = await readGroupKeyPage(ctx, page?.next ?? 1, page)
    for (const row of page.keys) {
      if (!['active', 'quota_exhausted', 'inactive', 'disabled', 'expired'].includes(row.status) ||
          (row.expires_at !== null && !Number.isFinite(Date.parse(row.expires_at))) ||
          (row.group && (row.group.id !== group.id || row.group.status !== 'active' || row.group.platform !== group.platform))) {
        throw Error('INVALID_KEY_LIST')
      }
      if (isImportableKey(row)) return row
    }
  } while (page.next)
  return null
}

function resolveKey(req: ConnectRequest, app: string, group: AutoConnectGroup, ctx: CanvasKeyContext) {
  return withGroupLock(ctx, async canCreate => {
    const existing = await latest(ctx, group)
    if (existing || !canCreate) return existing
    const operation = `auto-${req.id}-${app}-${group.id}`
    for (let attempt = 0; attempt < 2; attempt++) {
      if (!ctx.isCurrent(getAuthToken())) throw Error('EXPIRED')
      try {
        const { key, replayed } = await keysAPI.createWithIdempotency(group.name, group.id, operation, {
          signal: ctx.signal, sessionGuard: ctx.isCurrent
        })
        if (!replayed && key?.user_id === ctx.accountId && key.group_id === group.id &&
            isImportableKey(key) && isFullKey(key.key)) return key
      } catch (error) {
        if (!isImportNetworkError(error)) throw Error('CREATE_FAILED')
      }
      const created = await latest(ctx, group)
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
  const groups = await userGroupsAPI.getAutoConnectGroups({ signal: session.signal, sessionGuard: isCurrent }).catch(() => null)
  if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
  const keyByGroup = new Map<number, Promise<ApiKey | null>>()
  let ipRestricted = false
  const items = await Promise.all(req.apps.map(async (app): Promise<Item> => {
    if (!supportedApps.some(supported => supported === app)) return { app, error: 'UNSUPPORTED' }
    if (!groups || typeof groups !== 'object' || Array.isArray(groups)) return { app, error: 'OFFLINE' }
    try {
      const group = groups[app as ImportApp]
      if (group === undefined && app === 'dsh') return { app, error: 'UNSUPPORTED' }
      if (group === null) return { app, error: 'NO_GROUP' }
      if (!group || !Number.isSafeInteger(group.id) || group.id <= 0 || !group.name || !group.platform) return { app, error: 'OFFLINE' }
      let inFlight = keyByGroup.get(group.id)
      if (!inFlight) {
        inFlight = resolveKey(req, app, group, { ...session, groupId: group.id, isCurrent })
        keyByGroup.set(group.id, inFlight)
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
