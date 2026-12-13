import { getAuthToken } from '@/api/auth'
import { userGroupsAPI } from '@/api/groups'
import { keysAPI } from '@/api/keys'
import type { ApiKey, Group } from '@/types'
import { readGroupKeyPage, withGroupLock, type CanvasKeyContext, type KeyPage } from '@/features/canvas/key'
import { importAppForGroup } from './config'
import { isFullKey, isImportableKey, isImportNetworkError } from './quickKey'
import { decode, encode, type ConnectRequest } from './autoConnectRequest'

type Item =
  | { app: string; key: string; name: string; notice?: string }
  | { app: string; error: 'NO_GROUP' | 'NO_KEY' | 'CREATE_FAILED' | 'OFFLINE' | 'UNSUPPORTED' }
type Session = Omit<CanvasKeyContext, 'groupId'>
const algorithm = { name: 'ECDH', namedCurve: 'P-256' }
const utf8 = new TextEncoder()

async function seal(req: ConnectRequest, peer: CryptoKey, items: Item[]) {
  const site = await crypto.subtle.generateKey(algorithm, false, ['deriveBits'])
  const raw = await crypto.subtle.deriveBits({ name: 'ECDH', public: peer }, site.privateKey, 256)
  const digest = await crypto.subtle.digest('SHA-256', new Uint8Array([...new Uint8Array(raw), ...utf8.encode(req.id)]))
  const key = await crypto.subtle.importKey('raw', digest, 'AES-GCM', false, ['encrypt'])
  const iv = crypto.getRandomValues(new Uint8Array(12))
  const additionalData = utf8.encode(`usegoodai:1:${req.port}:${req.id}`)
  const body = utf8.encode(JSON.stringify({ v: 1, port: req.port, id: req.id, items }))
  const sealed = await crypto.subtle.encrypt({ name: 'AES-GCM', iv, additionalData }, key, body)
  const pub = await crypto.subtle.exportKey('raw', site.publicKey)
  const result = encode(new Uint8Array([...new Uint8Array(pub), ...iv, ...new Uint8Array(sealed)]))
  if (result.length > 32768) throw Error('TOO_LARGE')
  return `http://127.0.0.1:${req.port}/return#${result}`
}

// The API orders by created_at DESC, id DESC. Only an exhaustive, valid search permits creation.
async function latest(ctx: CanvasKeyContext, group: Group) {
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

function resolveKey(req: ConnectRequest, app: string, group: Group, ctx: CanvasKeyContext) {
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

export async function handoff(req: ConnectRequest, session: Session, imageGroupId?: number, balance?: number) {
  const isCurrent = (token: string | null) =>
    !session.signal.aborted && req.expires > Date.now() && session.isCurrent(token)
  if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
  // Reject invalid curve points before any authenticated lookup or creation.
  const peer = await crypto.subtle.importKey('raw', decode(req.public), algorithm, false, [])
  const groups = await userGroupsAPI.getAvailable({ signal: session.signal, sessionGuard: isCurrent }).catch(() => null)
  let ipRestricted = false
  const items = await Promise.all(req.apps.map(async (app): Promise<Item> => {
    if (!['codex', 'image', 'claude', 'antigravity'].includes(app)) return { app, error: 'UNSUPPORTED' }
    if (!Array.isArray(groups)) return { app, error: 'OFFLINE' }
    try {
      const group = groups.find(g => g.status === 'active' && importAppForGroup(g, imageGroupId) === app)
      if (!group) return { app, error: 'NO_GROUP' }
      if (!Number.isSafeInteger(group.id) || group.id <= 0 || !group.name) return { app, error: 'OFFLINE' }
      const key = await resolveKey(req, app, group, { ...session, groupId: group.id, isCurrent })
      if (!key || !isFullKey(key.key)) return { app, error: 'NO_KEY' }
      if (key.ip_whitelist?.length || key.ip_blacklist?.length) ipRestricted = true
      return { app, key: key.key, name: (key.name || group.name).slice(0, 100), notice: notice(key, balance) }
    } catch (error) {
      return { app, error: error instanceof Error && error.message === 'CREATE_FAILED' ? 'CREATE_FAILED' : 'OFFLINE' }
    }
  }))
  const url = await seal(req, peer, items)
  if (!isCurrent(getAuthToken())) throw Error('EXPIRED')
  return { url, ipRestricted }
}
