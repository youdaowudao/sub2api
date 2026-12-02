import type { CanvasDataSource, CanvasGroupData, CanvasKey, CanvasConfig, CanvasSnapshot } from './groupData'
import { CanvasKeyError } from './key'
import { isLabel, isModelId, isRequestId, isScopeId } from './groupMessages'

export function keyBelongs(key: CanvasKey, accountId: string, groupId: string) {
  return key.accountId === accountId && key.groupId === groupId
}

export function usableCanvasKey(key: CanvasKey, accountId: string, groupId: string) {
  return keyBelongs(key, accountId, groupId) && key.active &&
    typeof key.apiKey === 'string' && /^\S+$/.test(key.apiKey) &&
    isScopeId(key.keyId) && isLabel(key.name) && typeof key.createdAt === 'string' &&
    (key.expiresAt === null || Date.parse(key.expiresAt) > Date.now()) &&
    Number.isFinite(key.quota) && Number.isFinite(key.quotaUsed) &&
    (key.quota === 0 || key.quotaUsed < key.quota)
}

export function usableGroupKey(key: CanvasKey, accountId: string, group: CanvasGroupData) {
  return (key.groupPlatform === undefined || key.groupPlatform === group.platform) &&
    usableCanvasKey(key, accountId, group.groupId)
}

export type CanvasSelection = { group: CanvasGroupData; key: CanvasKey }
type Operation = { id: string; groupId: string; startedAt: number; retryAfter?: number }
const retryWindow = 120_000

function lastUsed(key: CanvasKey) {
  const time = key.lastUsedAt === null ? NaN : Date.parse(key.lastUsedAt)
  return Number.isFinite(time) ? time : -Infinity
}

function lastUsedFraction(key: CanvasKey) {
  // Go time.Time can carry sub-millisecond precision, which Date.parse truncates.
  return (key.lastUsedAt?.match(/\.(\d+)(?:Z|[+-]\d{2}:\d{2})$/i)?.[1] ?? '').padEnd(9, '0').slice(0, 9)
}

function compareId(a: string, b: string) {
  return a.length - b.length || (a < b ? -1 : a > b ? 1 : 0)
}

export function latestKey(group: CanvasGroupData, accountId: string) {
  return group.keys.filter(key => usableGroupKey(key, accountId, group))
    .sort((a, b) => {
      const recent = lastUsed(b) - lastUsed(a)
      if (recent) return recent
      const aFraction = lastUsedFraction(a)
      const bFraction = lastUsedFraction(b)
      return (bFraction > aFraction ? 1 : bFraction < aFraction ? -1 : 0) || compareId(b.keyId, a.keyId)
    })[0]
}

export function isGPTGroup(group: CanvasGroupData, config: CanvasConfig) {
  return Boolean(isModelId(config.modelId) && group.active && group.bindable &&
    group.groupId !== config.imageGroupId && config.gptGroupIds.includes(group.groupId))
}

export function isImageGroup(group: CanvasGroupData, config: CanvasConfig) {
  return group.active && group.bindable && group.platform === 'openai' && group.groupId === config.imageGroupId
}

export async function withCanvasLock<T>(accountId: string, signal: AbortSignal, run: (mayCreate: boolean) => Promise<T>) {
  if (!navigator.locks) return run(false)
  let entered = false
  try {
    return await navigator.locks.request('usegoodai:canvas:account:' + accountId, { signal }, () => {
      entered = true
      let accessible = true
      try { localStorage.getItem('usegoodai:canvas:account:' + accountId) } catch { accessible = false }
      return run(accessible)
    })
  } catch (error) {
    if (entered || signal.aborted) throw error
    return run(false)
  }
}

function readOperation(name: string): Operation | undefined {
  const raw = localStorage.getItem(name)
  if (raw === null) return
  const saved = JSON.parse(raw) as Operation
  if (!isRequestId(saved.id) || !isScopeId(saved.groupId) || !Number.isSafeInteger(saved.startedAt) ||
      saved.startedAt > Date.now() || (saved.retryAfter !== undefined && !Number.isSafeInteger(saved.retryAfter))) {
    throw Error('Uncertain key creation')
  }
  return saved
}

function operationName(accountId: string, purpose: 'image' | 'text', groupId?: string) {
  return 'usegoodai:canvas:' + purpose + ':' + accountId + (groupId ? ':' + groupId : '')
}

async function createInGroup(data: CanvasDataSource, accountId: string, candidates: readonly CanvasGroupData[],
  name: string, purpose: 'image' | 'text', signal: AbortSignal, retry: boolean, current: () => boolean): Promise<CanvasSelection | undefined> {
  let pending: Operation | undefined
  try { pending = readOperation(name) } catch { throw new CanvasKeyError('creationUncertain') }
  const target = pending ? candidates.find(group => group.groupId === pending.groupId) : candidates[0]
  if (!target) { if (pending) throw new CanvasKeyError('creationUncertain'); return }
  const operation = pending ?? { id: crypto.randomUUID(), groupId: target.groupId, startedAt: Date.now() }
  const validWindow = () => !signal.aborted && current() && Date.now() < operation.startedAt + retryWindow &&
    (!pending || (retry && Date.now() >= (pending.retryAfter ?? 0)))
  if (!validWindow()) {
    const seconds = Math.ceil(((operation.retryAfter ?? 0) - Date.now()) / 1000)
    throw new CanvasKeyError('creationUncertain', seconds > 0 ? seconds : undefined)
  }
  try { localStorage.setItem(name, JSON.stringify(operation)) } catch { throw new CanvasKeyError('createInKeys') }
  let dispatched = false
  let retryAfterSeconds: number | undefined
  const beforeDispatch = () => {
    if (!validWindow()) return false
    dispatched = true
    return true
  }
  try {
    const result = await data.create(accountId, target.groupId, signal, operation.id, beforeDispatch, purpose)
    signal.throwIfAborted()
    if (!current()) return
    if (!result.replayed && result.key && usableGroupKey(result.key, accountId, target)) {
      localStorage.removeItem(name)
      return { group: target, key: result.key }
    }
  } catch (error) {
    if (!pending && !dispatched) {
      try { localStorage.removeItem(name) } catch { /* preserve uncertain state */ }
    }
    signal.throwIfAborted()
    const failure = (error ?? {}) as { status?: number; code?: string; reason?: string; retry_after_seconds?: number }
    if (failure.status === 401) throw error
    if (!current()) return
    if (!dispatched) throw new CanvasKeyError('creationUncertain')
    const rejected = failure.code === 'RATE_LIMITED' ? 'rateLimited' :
      failure.reason === 'GROUP_NOT_ALLOWED' ? 'groupForbidden' :
        failure.reason === 'API_KEY_COUNT_EXCEEDED' || failure.reason === 'API_KEY_CREATE_RATE_LIMITED' ? 'creationLimited' : undefined
    if (Number.isSafeInteger(failure.retry_after_seconds) && Number(failure.retry_after_seconds) > 0) {
      retryAfterSeconds = Number(failure.retry_after_seconds)
      if (!rejected || pending) {
        localStorage.setItem(name, JSON.stringify({ ...operation, retryAfter: Date.now() + retryAfterSeconds * 1000 }))
      }
    }
    if (rejected) {
      if (pending) throw new CanvasKeyError('creationUncertain', retryAfterSeconds)
      localStorage.removeItem(name)
      throw new CanvasKeyError(rejected, retryAfterSeconds)
    }
  }
  // The response may be a replay or lost. Read the original group instead of
  // trusting an old/possibly redacted response or creating in a different group.
  let keys: CanvasKey[]
  try {
    keys = await data.keys(accountId, signal, target.groupId)
  } catch (error) {
    if ((error as { status?: number })?.status === 401) throw error
    signal.throwIfAborted()
    throw new CanvasKeyError('creationUncertain', retryAfterSeconds)
  }
  if (!current()) return
  const group = { ...target, keys }
  const key = purpose === 'image'
    ? group.keys.find(key => usableGroupKey(key, accountId, group))
    : latestKey(group, accountId)
  if (group && key) {
    localStorage.removeItem(name)
    return { group, key }
  }
  throw new CanvasKeyError('creationUncertain', retryAfterSeconds)
}

export async function resolveCanvasText(data: CanvasDataSource, accountId: string, config: CanvasConfig,
  snapshot: CanvasSnapshot, signal: AbortSignal, mayCreate: boolean, retry: boolean, current: () => boolean) {
  if (!snapshot.complete || !isModelId(config.modelId) || !current()) return
  const candidates = config.gptGroupIds.flatMap(id => {
    const group = snapshot.groups.find(group => group.groupId === id)
    return group && isGPTGroup(group, config) ? [group] : []
  })
  const name = operationName(accountId, 'text')
  for (const group of candidates) {
    const key = latestKey(group, accountId)
    if (key) {
      if (mayCreate) {
        try {
          const pending = readOperation(name)
          if (pending && candidates.some(candidate => candidate.groupId === pending.groupId && latestKey(candidate, accountId))) {
            localStorage.removeItem(name)
          }
        } catch { /* A valid key can be reused even if a pending record cannot be read. */ }
      }
      return { group, key }
    }
  }
  if (mayCreate) return createInGroup(data, accountId, candidates, name, 'text', signal, retry, current)
  if (candidates.length) throw new CanvasKeyError('createInKeys')
}

export async function resolveCanvasImage(data: CanvasDataSource, accountId: string, config: CanvasConfig,
  snapshot: CanvasSnapshot, signal: AbortSignal, mayCreate: boolean, retry: boolean, current: () => boolean) {
  if (!snapshot.complete || !current()) return
  const group = snapshot.groups.find(group => isImageGroup(group, config))
  if (!group) return
  const name = operationName(accountId, 'image', group.groupId)
  const key = group.keys.find(key => usableGroupKey(key, accountId, group))
  if (key) {
    if (mayCreate) localStorage.removeItem(name)
    return { group, key }
  }
  if (group.keys.length) throw new CanvasKeyError('noUsableKeys')
  if (!mayCreate) throw new CanvasKeyError('createInKeys')
  return createInGroup(data, accountId, [group], name, 'image', signal, retry, current)
}

// Called only after explicit confirmation and while the same account lock is held.
export async function resolveManualCreation(data: CanvasDataSource, accountId: string, group: CanvasGroupData,
  purpose: 'image' | 'text', signal: AbortSignal, mayCreate: boolean, current: () => boolean) {
  const existing = purpose === 'text' ? latestKey(group, accountId) : group.keys.find(key => usableGroupKey(key, accountId, group))
  if (existing) return { group, key: existing }
  if (!mayCreate || group.keys.length !== 0) return
  return createInGroup(data, accountId, [group], operationName(accountId, purpose, purpose === 'image' ? group.groupId : undefined), purpose, signal, true, current)
}
