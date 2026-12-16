import { keysAPI } from '@/api/keys'
import { userGroupsAPI } from '@/api/groups'
import type { SessionRequestOptions } from '@/api/client'
import type { ApiKey } from '@/types'

const pageSize = 100
const retryWindow = 120_000
const keyName = '画图视频'

export interface CanvasKeyContext {
  accountId: number
  groupId: number
  signal: AbortSignal
  isCurrent: (token: string | null) => boolean
}

export type KeyPage = { keys: ApiKey[]; next: number | null; empty: boolean; total: number; ids: Set<number> }
type Operation = { id: string; start: number; retryAfter?: number }
type Creation = { created: ApiKey } | { page: KeyPage }

export class CanvasKeyError extends Error {
  constructor(readonly kind: string, readonly retryAfterSeconds?: number) {
    super(kind)
  }
}

function panelError(error: unknown) {
  const failure = error as { code?: string; reason?: string; status?: number; retry_after_seconds?: number } | null
  const value = failure?.retry_after_seconds
  return {
    code: failure?.code, reason: failure?.reason, status: failure?.status,
    wait: typeof value === 'number' && Number.isSafeInteger(value) && value > 0 ? value : undefined,
  }
}

function readError(error: unknown, fallback: string) {
  const { code, wait } = panelError(error)
  return new CanvasKeyError(code === 'RATE_LIMITED' ? 'rateLimited' : fallback, wait)
}

function ensureCurrent(ctx: CanvasKeyContext) {
  if (ctx.signal.aborted || !ctx.isCurrent(localStorage.getItem('auth_token'))) throw new CanvasKeyError('sessionChanged')
}

function options(ctx: CanvasKeyContext): SessionRequestOptions {
  return { signal: ctx.signal, sessionGuard: ctx.isCurrent }
}

function belongs(key: ApiKey, ctx: CanvasKeyContext) {
  return key && Number.isSafeInteger(key.id) && key.id > 0 && key.user_id === ctx.accountId && key.group_id === ctx.groupId
}

function usable(key: ApiKey, ctx: CanvasKeyContext, fromCreation = false) {
  return belongs(key, ctx) && key.status === 'active' && typeof key.key === 'string' && /^\S+$/.test(key.key)
    && Number.isFinite(key.quota) && Number.isFinite(key.quota_used)
    && (key.quota === 0 || key.quota > key.quota_used)
    && (key.expires_at === null || Date.parse(key.expires_at) > Date.now())
    && (fromCreation && !key.group || (key.group?.id === ctx.groupId && key.group.status === 'active' && (key.group.platform === 'openai' || key.group.platform === 'composite')))
}

export async function readGroupKeyPage(
  ctx: CanvasKeyContext, page = 1, previous?: Pick<KeyPage, 'total' | 'ids'>,
): Promise<KeyPage> {
  ensureCurrent(ctx)
  const ids = new Set(previous?.ids)
  const result = await keysAPI.list(page, pageSize, {
    group_id: ctx.groupId, sort_by: 'created_at', sort_order: 'desc',
  }, options(ctx)).catch((error: unknown) => {
    ensureCurrent(ctx)
    throw readError(error, 'keyListFailed')
  })
  ensureCurrent(ctx)
  if (!result || result.page !== page || result.page_size !== pageSize || !Number.isSafeInteger(result.total) ||
      result.total < 0 || (previous && result.total !== previous.total) ||
      result.pages !== Math.max(1, Math.ceil(result.total / pageSize)) || page > result.pages ||
      !Array.isArray(result.items) || result.items.length !== Math.min(pageSize, result.total - (page - 1) * pageSize) ||
      result.items.some((key) => !belongs(key, ctx))) {
    throw new CanvasKeyError('keyListFailed')
  }
  for (const key of result.items) {
    if (ids.has(key.id)) throw new CanvasKeyError('keyListFailed')
    ids.add(key.id)
  }
  return {
    keys: result.items,
    next: page < result.pages ? page + 1 : null,
    empty: page === 1 && result.total === 0,
    total: result.total,
    ids,
  }
}

export async function readCanvasKeys(
  ctx: CanvasKeyContext, page = 1, previous?: Pick<KeyPage, 'total' | 'ids'>,
): Promise<KeyPage> {
  const result = await readGroupKeyPage(ctx, page, previous)
  return { ...result, keys: result.keys.filter((key) => usable(key, ctx)) }
}

export async function confirmCanvasKey(ctx: CanvasKeyContext, keyId: number) {
  ensureCurrent(ctx)
  const key = await keysAPI.getById(keyId, options(ctx)).catch((error: unknown) => {
    ensureCurrent(ctx)
    if (panelError(error).status === 404) throw new CanvasKeyError('keyChanged')
    throw readError(error, 'keyDetailFailed')
  })
  ensureCurrent(ctx)
  if (key?.id !== keyId || !usable(key, ctx)) throw new CanvasKeyError('keyChanged')
  return key.key
}

async function selectNewest(ctx: CanvasKeyContext, first: KeyPage) {
  let page = first
  while (!page.keys.length && page.next) {
    page = await readCanvasKeys(ctx, page.next, page)
  }
  if (!page.keys.length) throw new CanvasKeyError('noUsableKeys')
  return page
}

function storageName(ctx: CanvasKeyContext) {
  return 'usegoodai:canvas:create:' + ctx.accountId + ':' + ctx.groupId
}

function readOperation(name: string) {
  const text = localStorage.getItem(name)
  if (text === null) return null
  try {
    const op = JSON.parse(text) as Operation
    if (op && /^[\da-f-]{36}$/i.test(op.id) && Number.isSafeInteger(op.start) && op.start <= Date.now() &&
        (op.retryAfter === undefined || Number.isSafeInteger(op.retryAfter))) return op
  } catch {
    throw new CanvasKeyError('creationUncertain')
  }
  throw new CanvasKeyError('creationUncertain')
}

function clearOperation(name: string) {
  try { localStorage.removeItem(name) } catch { /* Existing keys can still be reused. */ }
}

function rejectedCreation(error: { code?: string; reason?: string }) {
  if (error.code === 'RATE_LIMITED') return 'rateLimited'
  if (error.reason === 'GROUP_NOT_ALLOWED') return 'groupForbidden'
  if (error.reason === 'API_KEY_COUNT_EXCEEDED' || error.reason === 'API_KEY_CREATE_RATE_LIMITED') return 'creationLimited'
}

async function createIfEmpty(ctx: CanvasKeyContext, name: string, canRetry: () => boolean): Promise<Creation> {
  const operation = readOperation(name)
  if (operation && (!canRetry() || Date.now() < (operation.retryAfter ?? 0) || Date.now() >= operation.start + retryWindow)) {
    const seconds = Math.ceil(((operation.retryAfter ?? 0) - Date.now()) / 1_000)
    throw new CanvasKeyError('creationUncertain', seconds > 0 ? seconds : undefined)
  }

  const groups = await userGroupsAPI.getAvailable(options(ctx)).catch((error: unknown) => {
    ensureCurrent(ctx)
    throw readError(error, 'groupCheckFailed')
  })
  ensureCurrent(ctx)
  if (!Array.isArray(groups) || !groups.some((g) => g.id === ctx.groupId && g.status === 'active' && (g.platform === 'openai' || g.platform === 'composite'))) {
    throw new CanvasKeyError('groupUnavailable')
  }

  const fresh = !operation
  const start = Date.now()
  const pending = operation ?? { id: crypto.randomUUID(), start, retryAfter: start }
  try { localStorage.setItem(name, JSON.stringify(pending)) } catch {
    throw new CanvasKeyError('createInKeys')
  }
  let dispatched = false
  let retryAfterSeconds: number | undefined
  try {
    const result = await keysAPI.createWithIdempotency(keyName, ctx.groupId, pending.id, {
      ...options(ctx),
      beforeDispatch: () => {
        if ((operation && !canRetry()) || Date.now() >= pending.start + retryWindow) return false
        dispatched = true
        return true
      },
    })
    ensureCurrent(ctx)
    if (result.replayed) {
      clearOperation(name)
    } else if (usable(result.key, ctx, true)) {
      clearOperation(name)
      return { created: result.key }
    }
  } catch (error) {
    const failure = panelError(error)
    const rejected = rejectedCreation(failure)
    if (fresh && (!dispatched || rejected)) clearOperation(name)
    ensureCurrent(ctx)
    if (rejected) throw new CanvasKeyError(rejected, failure.wait)
    if (!dispatched) throw new CanvasKeyError('creationUncertain')
    if (failure.wait !== undefined) {
      retryAfterSeconds = failure.wait
      try {
        localStorage.setItem(name, JSON.stringify({ ...pending, retryAfter: Date.now() + failure.wait * 1_000 }))
      } catch {
        // Keep the operation number and still read back the current list.
      }
    }
  }

  try {
    const page = await readCanvasKeys(ctx)
    if (!page.empty) {
      clearOperation(name)
      return { page }
    }
  } catch {
    ensureCurrent(ctx)
  }
  throw new CanvasKeyError('creationUncertain', retryAfterSeconds)
}

async function findOrCreate(ctx: CanvasKeyContext, signal: AbortSignal, manual: boolean, canRetry: () => boolean) {
  ensureCurrent(ctx)
  const scoped = { ...ctx, signal }
  const name = storageName(ctx)
  const run = async (canCreate: boolean): Promise<Creation> => {
    const page = await readCanvasKeys(scoped)
    if (!page.empty) {
      if (canCreate) clearOperation(name)
    } else {
      if (!canCreate) throw new CanvasKeyError('createInKeys')
      const result = await createIfEmpty(scoped, name, canRetry)
      if ('created' in result) return result
      return { page: manual ? result.page : await selectNewest(scoped, result.page) }
    }
    return { page: manual ? page : await selectNewest(scoped, page) }
  }
  return withGroupLock(scoped, run, manual)
}

export async function withGroupLock<T>(
  ctx: CanvasKeyContext, run: (canCreate: boolean) => Promise<T>, manual = false,
): Promise<T> {
  const name = storageName(ctx)
  const { signal } = ctx
  if (!navigator.locks) {
    if (manual) throw new CanvasKeyError('createInKeys')
    return run(false)
  }

  let entered = false
  try {
    return await navigator.locks.request(name, { signal }, async () => {
      entered = true
      let canCreate = true
      try { localStorage.getItem(name) } catch { canCreate = false }
      return run(canCreate)
    })
  } catch (error) {
    if (entered || signal.aborted) throw error
    return run(false)
  }
}

export function confirmCanvasCreation(ctx: CanvasKeyContext) {
  return findOrCreate(ctx, ctx.signal, true, () => true)
}

type Consumer = { retry: boolean; isCurrent: CanvasKeyContext['isCurrent'] }
type Lookup = {
  controller: AbortController
  promise: Promise<string>
  consumers: Set<Consumer>
  isCurrent: CanvasKeyContext['isCurrent']
}
const lookups = new Map<string, Lookup>()

export async function resolveCanvasKey(ctx: CanvasKeyContext, retry = false, isWindowOpen = () => true) {
  ensureCurrent(ctx)
  const name = storageName(ctx)
  const consumer: Consumer = {
    retry,
    isCurrent: (token) => !ctx.signal.aborted && isWindowOpen() && ctx.isCurrent(token),
  }
  let lookup = lookups.get(name)
  if (!lookup || lookup.controller.signal.aborted || !lookup.isCurrent(localStorage.getItem('auth_token'))) {
    lookup?.controller.abort()
    const controller = new AbortController()
    const consumers = new Set([consumer])
    const isCurrent = (token: string | null) => {
      for (const stillWaiting of consumers) {
        if (stillWaiting.isCurrent(token)) return true
      }
      return false
    }
    const canRetry = () => {
      const token = localStorage.getItem('auth_token')
      for (const stillWaiting of consumers) {
        if (stillWaiting.retry && stillWaiting.isCurrent(token)) return true
      }
      return false
    }
    const combined = { ...ctx, signal: controller.signal, isCurrent }
    const promise = findOrCreate(combined, controller.signal, false, canRetry)
      .then((result) => 'created' in result ? result.created.key : result.page.keys[0].key)
      .finally(() => {
        if (lookups.get(name)?.controller === controller) lookups.delete(name)
      })
    lookup = { controller, promise, consumers, isCurrent }
    lookups.set(name, lookup)
  }

  const shared = lookup
  shared.consumers.add(consumer)
  let rejectAbort: (() => void) | undefined
  try {
    const key = await Promise.race([shared.promise, new Promise<never>((_, reject) => {
      rejectAbort = () => reject(new CanvasKeyError('sessionChanged'))
      ctx.signal.addEventListener('abort', rejectAbort, { once: true })
    })])
    if (!consumer.isCurrent(localStorage.getItem('auth_token'))) throw new CanvasKeyError('sessionChanged')
    return key
  } finally {
    if (rejectAbort) ctx.signal.removeEventListener('abort', rejectAbort)
    shared.consumers.delete(consumer)
    if (shared.consumers.size === 0) shared.controller.abort()
  }
}
