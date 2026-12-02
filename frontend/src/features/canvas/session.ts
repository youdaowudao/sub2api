import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { getAuthToken } from '@/api/auth'
import { CanvasKeyError, type CanvasKeyContext } from './key'

function sessionIdentity(token: string | null, accountId: number) {
  if (!token) return null
  try {
    const encoded = token.split('.')[1].replace(/-/g, '+').replace(/_/g, '/')
    const claims = JSON.parse(atob(encoded)) as { sid?: unknown; user_id?: unknown }
    if (claims.user_id !== accountId) return null
    return typeof claims.sid === 'string' && claims.sid ? 'sid:' + claims.sid : token
  } catch {
    return null
  }
}

type IdentityState = Pick<ReturnType<typeof useAuthStore>, 'isAuthenticated' | 'isLoggingOut' | 'logoutVersion'> & {
  user: { id: number } | null
}

export function captureCanvasIdentity(auth: IdentityState) {
  const accountId = auth.user?.id ?? 0
  const identity = sessionIdentity(getAuthToken(), accountId)
  const logoutVersion = auth.logoutVersion
  const isCurrent = (token: string | null) => Boolean(identity && Number.isSafeInteger(accountId) && accountId > 0 &&
    auth.isAuthenticated && auth.user?.id === accountId && !auth.isLoggingOut &&
    auth.logoutVersion === logoutVersion &&
    sessionIdentity(token, accountId) === identity)
  return { accountId, isCurrent }
}

export function captureCanvasSession(
  app: ReturnType<typeof useAppStore>, auth: ReturnType<typeof useAuthStore>,
) {
  const identity = captureCanvasIdentity(auth)
  const initialSettings = app.cachedPublicSettings
  const initialGroupId = initialSettings?.quick_import_image_group_id
  const isCurrent = (token: string | null) => identity.isCurrent(token) &&
    (!initialSettings || app.cachedPublicSettings?.quick_import_image_group_id === initialGroupId)

  async function resolve(signal: AbortSignal): Promise<CanvasKeyContext> {
    if (signal.aborted || !isCurrent(getAuthToken())) throw new CanvasKeyError('sessionChanged')
    const settings = initialSettings ?? app.cachedPublicSettings ?? await app.fetchPublicSettings()
    if (!settings) throw new CanvasKeyError('settingsFailed')
    const groupId = settings.quick_import_image_group_id
    if (groupId === -1) throw new CanvasKeyError('groupDisabled')
    if (!groupId || !Number.isSafeInteger(groupId) || groupId < 0) throw new CanvasKeyError('groupMissing')
    const scopeIsCurrent = (token: string | null) => isCurrent(token) &&
      app.cachedPublicSettings?.quick_import_image_group_id === groupId
    if (signal.aborted || !scopeIsCurrent(getAuthToken())) throw new CanvasKeyError('sessionChanged')
    return { accountId: identity.accountId, groupId, signal, isCurrent: scopeIsCurrent }
  }

  return { isCurrent, resolve }
}
