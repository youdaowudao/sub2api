export const canvasPrefix = 'usegoodai:canvas:'
export const imageRoute = { purpose: 'image', protocol: 'model-list' } as const
export const textRoute = (modelId: string) => ({ purpose: 'text', protocol: 'responses', modelId } as const)

export type CanvasRoute = typeof imageRoute | ReturnType<typeof textRoute>
export type CanvasPurpose = CanvasRoute['purpose']
export type CanvasScope = { accountId: string; sessionId: string }
export type CanvasDirectoryKey = {
  keyId: string
  name: string
  groupId: string
  groupName: string
  maskedKey: string
}
export type CanvasKeyChoice = { keyId: string; name: string; createdAt: string }
export type CanvasGroupError = 'LOGIN_REQUIRED' | 'GROUP_UNAVAILABLE' | 'NO_VALID_KEYS' | 'HOST_UNAVAILABLE'

const automaticErrorReasons = [
  'inspectionTimeout', 'STORAGE_FAILED', 'savedConnectionMissing', 'textConnectionUnavailable',
  'groupUnavailable', 'noUsableKeys', 'connectionFailed', 'resultTimeout', 'creationUncertain',
  'createInKeys', 'groupForbidden', 'creationLimited', 'rateLimited', 'textGroupForbidden',
  'textCreationLimited', 'textCreateInKeys',
] as const

export function automaticResult(stage: 'existing' | 'done' | 'error', reason?: string, retryAfterSeconds?: number) {
  if (stage !== 'error') return { stage }
  const safeReason = automaticErrorReasons.find(code => code === reason) ?? 'connectionFailed'
  return {
    stage, reason: safeReason,
    ...(typeof retryAfterSeconds === 'number' && Number.isSafeInteger(retryAfterSeconds) && retryAfterSeconds > 0
      ? { retryAfterSeconds } : {}),
  }
}

export const isRequestId = (value: unknown): value is string => typeof value === 'string' &&
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value)
export const isScopeId = (value: unknown): value is string => typeof value === 'string' && /^[1-9][0-9]*$/.test(value)
export const isLabel = (value: unknown): value is string => typeof value === 'string' && Boolean(value.trim())
export const isRecord = (value: unknown): value is Record<string, unknown> =>
  Boolean(value && typeof value === 'object' && !Array.isArray(value))
const states = ['restored', 'never_connected', 'disabled', 'unavailable'] as const
export type InspectionState = typeof states[number]
const isState = (value: unknown): value is InspectionState => states.some(state => state === value)

export function hasFields(data: Record<string, unknown>, fields: string[]) {
  return Object.keys(data).length === fields.length && fields.every(field => Object.prototype.hasOwnProperty.call(data, field))
}

export function isModelId(value: unknown): value is string {
  return typeof value === 'string' && value.length > 0 && value.length <= 256 && !/\s/u.test(value)
}

const envelope = ['type', 'version', 'readyId', 'requestId']
const scope = [...envelope, 'accountId', 'sessionId']

export function isReady(data: Record<string, unknown>): data is Record<string, unknown> & { readyId: string } {
  return data.type === canvasPrefix + 'ready' && data.version === 2 && isRequestId(data.readyId) &&
    hasFields(data, ['type', 'version', 'readyId'])
}

type Result = { ok: true } | { ok: false; code: string; retryable: boolean }

function isResult(data: Record<string, unknown>, fields: string[], identity = false): data is Record<string, unknown> & Result {
  if (data.ok === true) return hasFields(data, [...fields, 'ok'])
  return data.ok === false && typeof data.code === 'string' &&
    hasFields(data, [...fields, 'ok', 'code', 'retryable']) &&
    (identity ? data.code === 'STORAGE_FAILED' && data.retryable === true :
      data.retryable === (data.code === 'STORAGE_FAILED' || data.code === 'CONNECTION_CHANGED'))
}

type ScopedMessage =
  | { kind: 'directory' }
  | { kind: 'cancel' }
  | { kind: 'confirm-group'; keyId: string }
  | { kind: 'invalid-confirm' }
  | { kind: 'inspected'; image: InspectionState; text: InspectionState; code?: string }
  | ({ kind: 'group-result' } & Result)

export type CanvasIncoming = { requestId: string } & (
  | { kind: 'capabilities-result' | 'identity-request' }
  | ({ kind: 'identity-result' } & Result)
  | (CanvasScope & ScopedMessage)
)

export function parseCanvasMessage(data: Record<string, unknown>, readyId: string): CanvasIncoming | undefined {
  const { requestId, accountId, sessionId, keyId, image, text, code } = data
  if (data.version !== 3 || data.readyId !== readyId || !isRequestId(requestId)) return
  if (data.type === canvasPrefix + 'capabilities-result' && data.ok === true && hasFields(data, [...envelope, 'ok'])) {
    return { kind: 'capabilities-result', requestId }
  }
  if (data.type === canvasPrefix + 'identity-request' && hasFields(data, envelope)) {
    return { kind: 'identity-request', requestId }
  }
  if (data.type === canvasPrefix + 'identity-result' && isResult(data, envelope, true)) {
    return { kind: 'identity-result', requestId, ...result(data) }
  }
  if (!isScopeId(accountId) || !isRequestId(sessionId)) return
  const base = { requestId, accountId, sessionId }
  switch (data.type) {
    case canvasPrefix + 'directory':
      if (hasFields(data, scope)) return { kind: 'directory', ...base }
      break
    case canvasPrefix + 'cancel':
      if (hasFields(data, scope)) return { kind: 'cancel', ...base }
      break
    case canvasPrefix + 'confirm-group':
      return hasFields(data, [...scope, 'keyId']) && isScopeId(keyId) && Number.isSafeInteger(Number(keyId))
        ? { kind: 'confirm-group', ...base, keyId } : { kind: 'invalid-confirm', ...base }
    case canvasPrefix + 'inspected':
      if (isState(image) && isState(text) &&
          (hasFields(data, [...scope, 'image', 'text']) ||
           typeof code === 'string' && hasFields(data, [...scope, 'image', 'text', 'code']))) {
        return { kind: 'inspected', ...base, image, text, ...(typeof code === 'string' ? { code } : {}) }
      }
      break
    case canvasPrefix + 'group-result':
      if (isResult(data, scope)) return { kind: 'group-result', ...base, ...result(data) }
  }
}

function result(data: Result): Result {
  return data.ok ? { ok: true } : { ok: false, code: data.code, retryable: data.retryable }
}
