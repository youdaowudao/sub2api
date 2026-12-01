import { getAuthToken } from '@/api/auth'
import { CANVAS_ORIGIN, CANVAS_HOST_ORIGINS } from './menu'
import { CanvasKeyError, resolveCanvasKey, type CanvasKeyContext } from './key'
import type { captureCanvasSession } from './session'

const prefix = 'usegoodai:canvas:'
const interval = 1_000
const handshakeTimeout = 10_000
const resultTimeout = 30_000
const uuid = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i

type Session = ReturnType<typeof captureCanvasSession>
interface CanvasConnectionOptions {
  restoreOnly?: boolean
  acceptLateReady?: boolean
  onReady?: () => void
  handoff?: { sentReadyId?: string }
}
export type CanvasStatus = { stage: 'waiting' | 'existing' | 'done' | 'error'; reason?: string; retryAfterSeconds?: number }

export function canvasFailure(error: unknown, fallback: string): CanvasStatus {
  return error instanceof CanvasKeyError
    ? { stage: 'error', reason: error.kind, retryAfterSeconds: error.retryAfterSeconds }
    : { stage: 'error', reason: fallback }
}

function message(event: MessageEvent, target: Window | null) {
  const data: unknown = event.data
  if (!target || event.origin !== CANVAS_ORIGIN || event.source !== target ||
      !data || typeof data !== 'object' || Array.isArray(data)) return null
  const fields = data as Record<string, unknown>
  return fields.version === 2 && typeof fields.type === 'string' ? fields : null
}

function send(target: Window, type: string, fields?: object) {
  target.postMessage({ type: prefix + type, version: 2, ...fields }, CANVAS_ORIGIN)
}

function scope(ctx: CanvasKeyContext) {
  return { accountId: String(ctx.accountId), groupId: String(ctx.groupId) }
}

export function startCanvasConnection(
  openTarget: () => Window | null, session: Session, notify: (status: CanvasStatus) => void, retry = false,
  { restoreOnly = false, acceptLateReady = false, onReady, handoff }: CanvasConnectionOptions = {},
) {
  const controller = new AbortController()
  let target: Window | null = null
  let context: CanvasKeyContext | undefined
  let state: 'ready' | 'scope' | 'inspect' | 'lookup' | 'result' = 'ready'
  let readyId = ''
  let requestId = ''
  let deadline = Date.now() + handshakeTimeout
  let waitingForLateReady = false
  let timer: number | undefined
  const dispose = () => {
    controller.abort()
    window.clearInterval(timer)
    window.removeEventListener('message', receive)
    window.removeEventListener('pagehide', dispose)
  }
  const finish = (status: CanvasStatus) => {
    if (controller.signal.aborted) return
    dispose()
    notify(status)
  }
  const fail = (reason: string) => finish({ stage: 'error', reason })
  const valid = () => Boolean(!controller.signal.aborted && target && !target.closed &&
    (context ?? session).isCurrent(getAuthToken()))
  const timeoutReason = () => {
    if (waitingForLateReady || Date.now() < deadline) return
    if (state === 'ready') return 'readyTimeout'
    if (state === 'inspect') return 'inspectionTimeout'
    if (state === 'result') return 'resultTimeout'
  }
  const reportTimeout = (reason: string) => {
    if (reason !== 'readyTimeout' || !acceptLateReady) {
      fail(reason)
      return
    }
    // The first document can start after the parent has stopped sending hello.
    waitingForLateReady = true
    window.clearInterval(timer)
    notify({ stage: 'error', reason })
  }
  const resume = () => {
    if (!waitingForLateReady) return
    waitingForLateReady = false
    timer = window.setInterval(poll, interval)
    notify({ stage: 'waiting' })
  }
  const hello = (loaded = false) => {
    if (state !== 'ready' || !target || !valid()) return
    if (loaded) {
      deadline = Date.now() + handshakeTimeout
      resume()
    }
    send(target, 'hello')
  }

  async function receive(event: MessageEvent) {
    const data = message(event, target)
    if (!data || !valid() || !target) return
    const timeout = timeoutReason()
    if (timeout) reportTimeout(timeout)
    if (controller.signal.aborted) return
    if (state === 'ready' && data.type === prefix + 'ready' &&
        typeof data.readyId === 'string' && uuid.test(data.readyId) && data.readyId !== handoff?.sentReadyId) {
      state = 'scope'
      readyId = data.readyId
      resume()
      onReady?.()
      try {
        context = await session.resolve(controller.signal)
        if (!valid()) return
        state = 'inspect'
        requestId = crypto.randomUUID()
        deadline = Date.now() + handshakeTimeout
        send(target, 'inspect', { readyId, requestId, ...scope(context) })
      } catch (error) {
        finish(canvasFailure(error, 'settingsFailed'))
      }
      return
    }
    if (data.readyId !== readyId || data.requestId !== requestId) return
    if (state === 'inspect' && data.type === prefix + 'inspected' && context) {
      if (data.status === 'configured') {
        finish({ stage: 'existing' })
      } else if (data.status === 'manual_required' || data.status === 'storage_failed') {
        fail(data.status === 'manual_required' ? 'MANUAL_REQUIRED' : 'STORAGE_FAILED')
      } else if (data.status === 'empty') {
        if (restoreOnly) {
          fail('savedConnectionMissing')
          return
        }
        state = 'lookup'
        try {
          const apiKey = await resolveCanvasKey(context, retry, () => Boolean(target && !target.closed))
          if (!valid()) return
          state = 'result'
          requestId = crypto.randomUUID()
          deadline = Date.now() + resultTimeout
          if (handoff) handoff.sentReadyId = readyId
          send(target, 'connect', { readyId, requestId, ...scope(context), apiKey })
        } catch (error) {
          if (target.closed) fail('windowClosed')
          else finish(canvasFailure(error, 'keyListFailed'))
        }
      }
    } else if (state === 'result' && data.type === prefix + 'result' && typeof data.ok === 'boolean') {
      if (data.ok) finish({ stage: 'done' })
      else fail(typeof data.code === 'string' ? data.code : 'connectionFailed')
    }
  }

  function poll() {
    const timeout = timeoutReason()
    if (target?.closed) fail('windowClosed')
    else if (!valid()) fail('sessionChanged')
    else if (timeout) reportTimeout(timeout)
    else hello()
  }
  if (!CANVAS_HOST_ORIGINS.includes(window.location.origin)) {
    fail('unsupportedHost')
    return { dispose, hello }
  }
  if (typeof crypto.randomUUID !== 'function') {
    fail('unsupportedBrowser')
    return { dispose, hello }
  }
  if (!session.isCurrent(getAuthToken())) {
    fail('sessionChanged')
    return { dispose, hello }
  }
  window.addEventListener('message', receive)
  window.addEventListener('pagehide', dispose)
  target = openTarget()
  if (!target || target.closed) {
    fail('popupBlocked')
    return { dispose, hello }
  }
  timer = window.setInterval(poll, interval)
  notify({ stage: 'waiting' })
  hello()
  return { dispose, hello }
}

export function startManualCanvasConnection(
  target: Window, isCurrent: (token: string | null) => boolean,
  onReady: (signal: AbortSignal) => void, onResult: (status: CanvasStatus) => void,
) {
  const controller = new AbortController()
  const requestId = crypto.randomUUID()
  let state = 'ready'
  let deadline = Date.now() + handshakeTimeout

  const cancelMessage = () => {
    if (state !== 'done' && !target.closed) send(target, 'manual-cancel', { requestId })
  }
  const expire = () => {
    if (state === 'choice' || Date.now() < deadline) return false
    cancelMessage()
    finish({ stage: 'error', reason: state === 'ready' ? 'manualReopen' : 'manualTimeout' })
    return true
  }
  const dispose = () => {
    cancelMessage()
    controller.abort()
    window.clearInterval(timer)
    window.removeEventListener('message', receive)
    window.removeEventListener('pagehide', dispose)
    state = 'done'
  }
  const finish = (status: CanvasStatus) => {
    state = 'done'
    dispose()
    onResult(status)
  }
  function receive(event: MessageEvent) {
    const data = message(event, target)
    if (!data || data.requestId !== requestId || target.closed || expire()) return
    if (!isCurrent(getAuthToken())) {
      cancelMessage()
      finish({ stage: 'error', reason: 'sessionChanged' })
      return
    }
    if (state === 'ready' && data.type === prefix + 'manual-ready') {
      state = 'choice'
      onReady(controller.signal)
    } else if (['result', 'cancel'].includes(state) && data.type === prefix + 'manual-result' && typeof data.ok === 'boolean') {
      finish(data.ok ? { stage: 'done' } : { stage: 'error', reason: typeof data.code === 'string' ? data.code : 'connectionFailed' })
    }
  }
  const hello = () => send(target, 'manual-hello', { requestId })
  window.addEventListener('message', receive)
  window.addEventListener('pagehide', dispose)
  const timer = window.setInterval(() => {
    if (target.closed) {
      finish({ stage: 'error', reason: 'manualReopen' })
      return
    }
    if (expire()) return
    if (state !== 'cancel' && !isCurrent(getAuthToken())) {
      cancelMessage()
      finish({ stage: 'error', reason: 'sessionChanged' })
    } else if (state === 'ready') hello()
  }, interval)
  hello()

  return {
    dispose,
    cancel: () => {
      if (state === 'done' || state === 'cancel') return
      controller.abort()
      state = 'cancel'
      deadline = Date.now() + handshakeTimeout
      cancelMessage()
    },
    connect: (ctx: CanvasKeyContext, apiKey: string) => {
      if (state !== 'choice' || target.closed || controller.signal.aborted || !ctx.isCurrent(getAuthToken())) return false
      state = 'result'
      deadline = Date.now() + resultTimeout
      send(target, 'manual-connect', { requestId, ...scope(ctx), apiKey })
      return true
    },
  }
}
