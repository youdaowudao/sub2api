export const canvasPrefix = 'usegoodai:canvas:'
export const imageRoute = { purpose: 'image', protocol: 'model-list' } as const
export const textRoute = (modelId: string) => ({ purpose: 'text', protocol: 'responses', modelId } as const)

export type CanvasRoute = typeof imageRoute | ReturnType<typeof textRoute>
export type CanvasPurpose = CanvasRoute['purpose']
export type CanvasScope = { accountId: string; sessionId: string }
export type CanvasGroup = {
  groupId: string
  groupName: string
  state: 'qualified' | 'incompatible' | 'unknown'
  routes: CanvasRoute[]
}
export type CanvasKeyChoice = { keyId: string; name: string; createdAt: string }
export type CanvasGroupError = 'LOGIN_REQUIRED' | 'GROUP_UNAVAILABLE' | 'NO_VALID_KEYS' | 'HOST_UNAVAILABLE'

export const isRequestId = (value: unknown): value is string => typeof value === 'string' &&
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/i.test(value)
export const isScopeId = (value: unknown): value is string => typeof value === 'string' && /^[1-9][0-9]*$/.test(value)
export const isLabel = (value: unknown): value is string => typeof value === 'string' && Boolean(value.trim())
export const isRecord = (value: unknown): value is Record<string, unknown> =>
  Boolean(value && typeof value === 'object' && !Array.isArray(value))
export const isPurpose = (value: unknown): value is CanvasPurpose => value === 'image' || value === 'text'
const states = ['restored', 'never_connected', 'disabled', 'unavailable'] as const
export type InspectionState = typeof states[number]
const isState = (value: unknown): value is InspectionState => states.some(state => state === value)

export function hasFields(data: Record<string, unknown>, fields: string[]) {
  return Object.keys(data).length === fields.length && fields.every(field => Object.prototype.hasOwnProperty.call(data, field))
}

export function isCanvasRoute(value: unknown): value is CanvasRoute {
  if (!isRecord(value)) return false
  if (value.purpose === 'image') {
    return hasFields(value, ['purpose', 'protocol']) && value.protocol === imageRoute.protocol
  }
  return hasFields(value, ['purpose', 'protocol', 'modelId']) && value.purpose === 'text' &&
    value.protocol === 'responses' && isModelId(value.modelId)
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
  | { kind: 'group-keys'; groupId: string; purpose: CanvasPurpose }
  | { kind: 'confirm-group'; groupId: string; route: CanvasRoute; keyId?: string }
  | { kind: 'invalid-confirm' }
  | { kind: 'inspected'; image: InspectionState; text: InspectionState; code?: string }
  | ({ kind: 'group-result' } & Result)

export type CanvasIncoming = { requestId: string } & (
  | { kind: 'capabilities-result' | 'identity-request' }
  | ({ kind: 'identity-result' } & Result)
  | (CanvasScope & ScopedMessage)
)

export function parseCanvasMessage(data: Record<string, unknown>, readyId: string): CanvasIncoming | undefined {
  const { requestId, accountId, sessionId, groupId, purpose, route, keyId, create, image, text, code } = data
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
    case canvasPrefix + 'group-keys':
      if (hasFields(data, [...scope, 'groupId', 'purpose']) && isScopeId(groupId) && isPurpose(purpose)) {
        return { kind: 'group-keys', ...base, groupId, purpose }
      }
      break
    case canvasPrefix + 'confirm-group':
      if (isScopeId(groupId) && hasFields(data, [...scope, 'groupId', 'route', 'keyId']) && isScopeId(keyId)) {
        return isCanvasRoute(route) ? { kind: 'confirm-group', ...base, groupId, route, keyId } : { kind: 'invalid-confirm', ...base }
      }
      if (isScopeId(groupId) && hasFields(data, [...scope, 'groupId', 'route', 'create']) && create === true) {
        return isCanvasRoute(route) ? { kind: 'confirm-group', ...base, groupId, route } : { kind: 'invalid-confirm', ...base }
      }
      break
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
