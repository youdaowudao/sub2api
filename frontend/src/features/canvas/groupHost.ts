import { canvasFailure, handshakeTimeout, resultTimeout, type CanvasStatus } from './connection'
import { isGPTGroup, isImageGroup, keyBelongs, resolveCanvasText, resolveCanvasImage, resolveManualCreation, usableGroupKey, withCanvasLock, type CanvasSelection } from './groupDiscovery'
import type { CanvasDataSource, CanvasGroupData, CanvasKey, CanvasConfig, CanvasSnapshot } from './groupData'
import {
  canvasPrefix, imageRoute, isLabel, isModelId, isReady, isRecord, isRequestId, isScopeId, parseCanvasMessage, textRoute,
  type CanvasGroup, type CanvasGroupError, type CanvasIncoming, type CanvasPurpose, type CanvasRoute, type CanvasScope,
} from './groupMessages'
import { CANVAS_ORIGIN } from './menu'
import { CanvasKeyError } from './key'

type Login = { accountId: number; isCurrent: () => boolean }
type Identity = CanvasScope & { login: Login; controller: AbortController; acknowledged: boolean }
type Automatic = {
  retryCreation?: boolean
  restoreOnly: boolean
  watchReload?: boolean
  notify: (status: CanvasStatus) => void
}
type Peer = { target: Window; readyId: string; negotiated: boolean; automatic?: Automatic; inspectedFor?: Identity }
type ScopedMessage = Extract<CanvasIncoming, CanvasScope>
type ManualMessage = Extract<ScopedMessage, { kind: 'directory' | 'group-keys' | 'confirm-group' | 'invalid-confirm' }>
type Reply = Extract<CanvasIncoming, { kind: 'identity-result' | 'inspected' | 'group-result' }>

export interface CanvasLoginSource {
  read: () => Login | null
  watch: (changed: () => void) => () => void
}

const capabilityTimeout = handshakeTimeout
const scopeMatches = (a: CanvasScope, b: CanvasScope) => a.accountId === b.accountId && a.sessionId === b.sessionId
const scopeOf = ({ accountId, sessionId }: CanvasScope): CanvasScope => ({ accountId, sessionId })

async function untilAborted<T>(signal: AbortSignal, work: () => Promise<T>) {
  signal.throwIfAborted()
  let abort: () => void = () => undefined
  try {
    const aborted = new Promise<never>((_, reject) => {
      abort = () => reject(signal.reason)
      signal.addEventListener('abort', abort, { once: true })
    })
    return await Promise.race([work(), aborted])
  } finally {
    signal.removeEventListener('abort', abort)
  }
}

export function startCanvasGroupHost(loginSource: CanvasLoginSource, dataSource: CanvasDataSource, getConfig: () => CanvasConfig) {
  let peer: Peer | undefined
  let identity: Identity | undefined
  let rejectedLogin: Login | undefined
  let publish: AbortController | undefined
  let capability: { requestId: string; timer: number; timedOut: boolean } | undefined
  let automatic: AbortController | undefined
  let disposed = false
  const replies = new Map<string, (reply: Reply) => void>()
  const manual = new Map<string, AbortController>()

  function send(to: Peer, kind: string, requestId: string, fields: object = {}) {
    to.target.postMessage({ type: canvasPrefix + kind, version: 3, readyId: to.readyId, requestId, ...fields }, CANVAS_ORIGIN)
  }

  function live(to: Peer) {
    return !disposed && peer === to && !to.target.closed
  }

  function clearIdentity() {
    identity?.controller.abort()
    identity = undefined
  }

  function reset() {
    window.clearTimeout(capability?.timer)
    capability = undefined
    publish?.abort()
    publish = undefined
    automatic?.abort()
    clearIdentity()
    peer = undefined
  }

  function dispose() {
    if (disposed) return
    reset()
    disposed = true
    stopWatching()
    window.removeEventListener('message', receive)
    window.removeEventListener('pagehide', pageHide)
  }

  function pageHide(event: PageTransitionEvent) {
    if (event.persisted) reset()
    else dispose()
  }

  function waitForReply(
    to: Peer, signal: AbortSignal, requestId: string, kind: Reply['kind'], fields: object, scope?: CanvasScope,
  ) {
    return new Promise<Reply | undefined>(resolve => {
      if (signal.aborted || !live(to)) return resolve(undefined)
      const finish = (reply?: Reply) => {
        window.clearTimeout(timer)
        signal.removeEventListener('abort', abort)
        replies.delete(requestId)
        resolve(reply)
      }
      const abort = () => finish()
      const timer = window.setTimeout(abort, resultTimeout)
      signal.addEventListener('abort', abort, { once: true })
      replies.set(requestId, (reply) => {
        if (reply.kind === kind && (!scope || ('sessionId' in reply && scopeMatches(reply, scope)))) finish(reply)
      })
      send(to, kind === 'identity-result' ? 'identity' : kind === 'inspected' ? 'inspect' : 'connect-group', requestId, fields)
    })
  }

  async function publishIdentity(force = false, invalid = false) {
    const to = peer
    if (!to?.negotiated || !live(to)) return
    if (invalid) rejectedLogin = identity?.login ?? rejectedLogin
    if (rejectedLogin && !rejectedLogin.isCurrent()) rejectedLogin = undefined
    const login = invalid || rejectedLogin ? null : loginSource.read()
    if (login && identity?.login.isCurrent()) {
      if (!force) return
    } else {
      if (!login && !identity && !force) return
      clearIdentity()
      if (login && isScopeId(String(login.accountId))) {
        identity = { accountId: String(login.accountId), sessionId: crypto.randomUUID(),
          login, controller: new AbortController(), acknowledged: false }
      }
    }
    publish?.abort()
    const publishing = new AbortController()
    publish = publishing
    const confirmed = identity
    const scope = confirmed ? scopeOf(confirmed) : { accountId: null, sessionId: null }
    const reply = await waitForReply(to, publishing.signal, crypto.randomUUID(), 'identity-result', scope)
    if (!live(to) || publishing.signal.aborted || identity !== confirmed) return
    if (!confirmed) {
      to.automatic?.notify({ stage: 'error', reason: 'sessionChanged' })
      return
    }
    if (reply?.kind !== 'identity-result' || !reply.ok) {
      to.automatic?.notify({ stage: 'error', reason: reply ? 'STORAGE_FAILED' : 'resultTimeout' })
      return
    }
    confirmed.acknowledged = true
    runAutomatic(to, confirmed)
  }

  function negotiate(target: Window, readyId: string, options?: Automatic) {
    if (disposed || !isRequestId(readyId) || target.closed) return false
    if (peer?.target === target && peer.readyId === readyId) {
      if (options) {
        peer.automatic = options
        peer.inspectedFor = undefined
        if (!peer.negotiated) {
          if (capability?.timedOut) requestCapabilities(peer)
        } else if (identity?.acknowledged && identity.login.isCurrent()) {
          runAutomatic(peer, identity)
        } else {
          void publishIdentity(true)
        }
      }
      return true
    }
    reset()
    const to: Peer = { target, readyId, negotiated: false, automatic: options }
    peer = to
    requestCapabilities(to)
    return true
  }

  function requestCapabilities(to: Peer) {
    window.clearTimeout(capability?.timer)
    const requestId = crypto.randomUUID()
    const timer = window.setTimeout(() => {
      if (!live(to) || capability?.requestId !== requestId) return
      capability.timedOut = true
      to.automatic?.notify({ stage: 'error', reason: 'negotiationTimeout' })
    }, capabilityTimeout)
    capability = { requestId, timer, timedOut: false }
    send(to, 'capabilities', requestId)
  }

  function groupInfo(group: CanvasGroupData, config: CanvasConfig): CanvasGroup {
    const routes: CanvasRoute[] = []
    if (isImageGroup(group, config)) routes.push(imageRoute)
    if (isGPTGroup(group, config) && config.modelId) routes.push(textRoute(config.modelId))
    return { groupId: group.groupId, groupName: group.groupName, state: routes.length ? 'qualified' : 'incompatible', routes }
  }

  function configStillCurrent(config: CanvasConfig) {
    const now = getConfig()
    return now.imageGroupId === config.imageGroupId && now.modelId === config.modelId &&
      JSON.stringify(now.gptGroupIds) === JSON.stringify(config.gptGroupIds)
  }

  async function groups(session: Identity, signal: AbortSignal): Promise<CanvasSnapshot> {
    const result = await dataSource.groups(session.accountId, signal)
    signal.throwIfAborted()
    const ids = new Set<string>()
    for (const group of result.groups) {
      if (!isScopeId(group.groupId) || !isLabel(group.groupName) || ids.has(group.groupId)) {
        throw new Error('Invalid canvas groups')
      }
      ids.add(group.groupId)
    }
    return { ...result, groups: result.groups.filter(group => group.active && group.bindable) }
  }

  async function withKeys(snapshot: CanvasSnapshot, session: Identity, signal: AbortSignal, relevant: readonly CanvasGroupData[]): Promise<CanvasSnapshot> {
    const scope = relevant.length === 1 ? relevant[0].groupId : true
    const keys = await dataSource.keys(session.accountId, signal, scope, relevant.map(group => group.groupId))
    const byGroup = new Map<string, CanvasKey[]>()
    for (const key of keys) {
      const group = relevant.find(group => group.groupId === key.groupId)
      if (!group) continue
      if (key.groupPlatform !== undefined && key.groupPlatform !== group.platform) throw Error('Inconsistent key group')
      const list = byGroup.get(key.groupId) ?? []
      list.push(key)
      byGroup.set(key.groupId, list)
    }
    return { ...snapshot, groups: snapshot.groups.map(group => ({ ...group, keys: byGroup.get(group.groupId) ?? [] })) }
  }

  function unauthorized(error: unknown) {
    return isRecord(error) && error.status === 401
  }

  function delivery(to: Peer, requestId: string, session: Identity, group: CanvasGroupData, route: CanvasRoute, key: CanvasKey) {
    if (!usableGroupKey(key, session.accountId, group) ||
        [to.readyId, requestId, session.sessionId].includes(key.apiKey)) return
    return { ...scopeOf(session), groupId: group.groupId, groupName: group.groupName, route, apiKey: key.apiKey }
  }

  function runAutomatic(to: Peer, session: Identity) {
    const options = to.automatic
    if (!options || to.inspectedFor === session || !session.login.isCurrent()) return
    to.inspectedFor = session
    automatic?.abort()
    const controller = new AbortController()
    automatic = controller
    const signal = AbortSignal.any([controller.signal, session.controller.signal])
    const config = getConfig()
    const current = () => !signal.aborted && live(to) && session.login.isCurrent() && configStillCurrent(config)
    const inspectionId = crypto.randomUUID()
    const scope = scopeOf(session)
    const fields = { ...scope, ...(config.imageGroupId ? { imageGroupId: config.imageGroupId } : {}) }

    const run = async () => {
      const inspected = await waitForReply(to, signal, inspectionId, 'inspected', fields, scope)
      if (!current()) return
      if (inspected?.kind !== 'inspected') return options.notify({ stage: 'error', reason: 'inspectionTimeout' })
      if (inspected.code) return options.notify({ stage: 'error', reason: 'STORAGE_FAILED' })
      const routes: CanvasRoute[] = []
      if (config.imageGroupId && inspected.image === 'never_connected') routes.push(imageRoute)
      if (isModelId(config.modelId) && config.gptGroupIds.length && inspected.text === 'never_connected') routes.push(textRoute(config.modelId))
      const restored = inspected.image === 'restored' || inspected.text === 'restored'
      if (!routes.length || options.restoreOnly) {
        options.notify(restored || (!config.imageGroupId && (!config.modelId || !config.gptGroupIds.length))
          ? { stage: 'existing' } : { stage: 'error', reason: 'savedConnectionMissing' })
        return
      }
      const lookupSignal = AbortSignal.any([signal, AbortSignal.timeout(resultTimeout)])
      const canUse = () => current() && !lookupSignal.aborted
      const selections = await untilAborted(lookupSignal, () => withCanvasLock(session.accountId, lookupSignal, async mayCreate => {
        let snapshot = await groups(session, lookupSignal)
        if (!snapshot.complete || !canUse()) return new Map<CanvasPurpose, CanvasSelection | CanvasKeyError | undefined>()
        const relevant = snapshot.groups.filter(group => routes.some(route =>
          route.purpose === 'image' ? isImageGroup(group, config) : isGPTGroup(group, config)))
        if (relevant.length) snapshot = await withKeys(snapshot, session, lookupSignal, relevant)
        const result = new Map<CanvasPurpose, CanvasSelection | CanvasKeyError | undefined>()
        for (const route of routes) {
          if (!canUse()) break
          try {
            const select = route.purpose === 'text' ? resolveCanvasText : resolveCanvasImage
            result.set(route.purpose, await select(dataSource, session.accountId, config, snapshot, lookupSignal,
              mayCreate, Boolean(options.retryCreation), canUse))
          } catch (error) {
            if (unauthorized(error)) throw error
            result.set(route.purpose, error instanceof CanvasKeyError ? error : undefined)
          }
        }
        return result
      }))
      if (!canUse()) return
      const results = await Promise.all(routes.map(async route => {
        const selection = selections.get(route.purpose)
        if (selection instanceof CanvasKeyError) {
          const textReasons: Record<string, string> = { groupForbidden: 'textGroupForbidden',
            creationLimited: 'textCreationLimited', createInKeys: 'textCreateInKeys' }
          const reason = route.purpose === 'text' && textReasons[selection.kind]
          return reason ? new CanvasKeyError(reason, selection.retryAfterSeconds) : selection
        }
        if (!selection) return route.purpose === 'text' ? 'textConnectionUnavailable' : 'groupUnavailable'
        const requestId = crypto.randomUUID()
        const payload = delivery(to, requestId, session, selection.group, route, selection.key)
        if (!payload || !current()) return 'noUsableKeys'
        const reply = await waitForReply(to, signal, requestId, 'group-result', { ...payload, inspectionId }, scope)
        return reply?.kind === 'group-result' && reply.ok ? 'connected' : reply ? 'connectionFailed' : 'resultTimeout'
      }))
      if (!current()) return
      const reason = results.find(result => result !== 'connected')
      options.notify(reason instanceof CanvasKeyError ? canvasFailure(reason, 'connectionFailed') :
        reason ? { stage: 'error', reason } : { stage: 'done' })
    }
    void run().catch((error: unknown) => {
      if (unauthorized(error) && live(to) && identity === session && !signal.aborted) {
        void publishIdentity(true, true)
      } else if (current()) options.notify({ stage: 'error', reason: 'connectionFailed' })
    })
  }

  function manualReply(to: Peer, message: ManualMessage) {
    const { requestId } = message
    const scope = scopeOf(message)
    const error = (code: CanvasGroupError) => send(to, 'group-error', requestId, { ...scope, code })
    const session = identity
    if (!session?.acknowledged || !scopeMatches(session, scope) || !session.login.isCurrent()) {
      error('LOGIN_REQUIRED')
      return
    }
    if (manual.has(requestId)) return
    const controller = new AbortController()
    manual.set(requestId, controller)
    const signal = AbortSignal.any([controller.signal, session.controller.signal])
    const config = getConfig()
    const current = () => live(to) && !signal.aborted && session.login.isCurrent() && configStillCurrent(config)
    const timer = window.setTimeout(() => {
      if (current()) error('HOST_UNAVAILABLE')
      controller.abort()
    }, resultTimeout)
    const cleanup = () => {
      window.clearTimeout(timer)
      if (manual.get(requestId) === controller) manual.delete(requestId)
      signal.removeEventListener('abort', cleanup)
    }
    signal.addEventListener('abort', cleanup, { once: true })
    const reply = async () => {
      if (message.kind === 'invalid-confirm') return error('GROUP_UNAVAILABLE')
      const work = async (mayCreate = false) => {
        const snapshot = await groups(session, signal)
        if (!current()) return
        if (!snapshot.complete) return error('HOST_UNAVAILABLE')
        if (message.kind === 'directory') {
          return send(to, 'directory-result', requestId, { ...scope, groups: snapshot.groups.map(group => groupInfo(group, config)) })
        }
        let group = snapshot.groups.find(item => item.groupId === message.groupId)
        const purpose: CanvasPurpose = message.kind === 'group-keys' ? message.purpose : message.route.purpose
        if (!group || !groupInfo(group, config).routes.some(route => route.purpose === purpose &&
          (message.kind === 'group-keys' || route.purpose === 'image' ||
            (message.route.purpose === 'text' && message.route.modelId === route.modelId)))) {
          return error('GROUP_UNAVAILABLE')
        }
        if (message.kind === 'group-keys' || (message.kind === 'confirm-group' && !message.keyId)) {
          const keys = await dataSource.keys(session.accountId, signal, group.groupId)
          if (!current()) return
          if (keys.some(key => key.groupPlatform !== undefined && key.groupPlatform !== group!.platform)) {
            return error('HOST_UNAVAILABLE')
          }
          group = { ...group, keys: keys.filter(key => keyBelongs(key, session.accountId, group!.groupId)) }
        }
        if (message.kind === 'group-keys') {
          const choices = group.keys.filter(key => usableGroupKey(key, session.accountId, group!))
            .map(({ keyId, name, createdAt }) => ({ keyId, name, createdAt }))
          return send(to, 'key-options', requestId, { ...scope, groupId: group.groupId, keys: choices, canCreate: group.keys.length === 0 })
        }
        const key = message.keyId
          ? await dataSource.key(session.accountId, group.groupId, message.keyId, signal)
          : (await resolveManualCreation(dataSource, session.accountId, group, purpose, signal, mayCreate, current))?.key
        if (!current()) return
        const payload = key && delivery(to, requestId, session, group, message.route, key)
        if (!payload) return error('NO_VALID_KEYS')
        send(to, 'connect-group', requestId, payload)
      }
      if (message.kind === 'confirm-group' && !message.keyId) {
        await withCanvasLock(session.accountId, signal, work)
      } else await work()
    }
    void reply().catch((failure: unknown) => {
      if (unauthorized(failure) && live(to) && identity === session && !signal.aborted) {
        error('LOGIN_REQUIRED')
        void publishIdentity(true, true)
      } else if (current()) error('HOST_UNAVAILABLE')
    }).finally(cleanup)
  }

  function receive({ source, origin, data }: MessageEvent) {
    const to = peer
    if (!to || !live(to) || source !== to.target || origin !== CANVAS_ORIGIN || !isRecord(data)) return
    if (to.automatic?.watchReload && isReady(data) && data.readyId !== to.readyId) {
      to.automatic.notify({ stage: 'waiting' })
      negotiate(to.target, data.readyId, { ...to.automatic, restoreOnly: true })
      return
    }
    const message = parseCanvasMessage(data, to.readyId)
    if (!message) return
    if (message.kind === 'capabilities-result' && message.requestId === capability?.requestId) {
      window.clearTimeout(capability.timer)
      if (capability.timedOut) to.automatic?.notify({ stage: 'waiting' })
      capability = undefined
      to.negotiated = true
      void publishIdentity(true)
      return
    }
    if (!to.negotiated) return
    if (message.kind === 'identity-request') {
      void publishIdentity(true)
    } else if (message.kind === 'identity-result' || message.kind === 'inspected' || message.kind === 'group-result') {
      replies.get(message.requestId)?.(message)
    } else if (message.kind === 'cancel') {
      if (identity && scopeMatches(identity, message)) manual.get(message.requestId)?.abort()
    } else if (message.kind === 'directory' || message.kind === 'group-keys' ||
        message.kind === 'confirm-group' || message.kind === 'invalid-confirm') {
      manualReply(to, message)
    }
  }

  window.addEventListener('message', receive)
  window.addEventListener('pagehide', pageHide)
  const stopWatching = loginSource.watch(() => {
    if (peer?.target.closed) dispose()
    else void publishIdentity()
  })
  return { negotiate, reset, dispose }
}
