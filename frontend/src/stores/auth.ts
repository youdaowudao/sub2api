/**
 * Authentication Store
 * Manages user authentication state, login/logout, token refresh, and token persistence
 */

import { defineStore } from 'pinia'
import { reactive, ref, computed, readonly } from 'vue'
import { authAPI, isTotp2FARequired, passkeyAPI, type LoginResponse } from '@/api'
import { getStoredUserID } from '@/api/tokenRefresh'
import { requestAccessToken } from '@/api/client'
import type { TicketItem, TicketSummary } from '@/api/tickets'
import { sessionIdentity } from '@/utils/authSessionIdentity'
import { PAYMENT_RECOVERY_STORAGE_KEY } from '@/components/payment/paymentFlow'
import type {
  User,
  LoginRequest,
  RegisterRequest,
  AuthResponse,
  ActionCaptchaRequestProof
} from '@/types'

const AUTH_TOKEN_KEY = 'auth_token'
const AUTH_USER_KEY = 'auth_user'
const REFRESH_TOKEN_KEY = 'refresh_token'
const TOKEN_EXPIRES_AT_KEY = 'token_expires_at' // 存储过期时间戳而非有效期
const PENDING_AUTH_SESSION_KEY = 'pending_auth_session'
const AUTO_REFRESH_INTERVAL = 60 * 1000 // 60 seconds for user data refresh
const TOKEN_REFRESH_BUFFER = 120 * 1000 // 120 seconds before expiry to refresh token

function sessionChangedError() {
  return Object.assign(new Error('Authentication session changed while refreshing.'), {
    code: 'AUTH_SESSION_CHANGED'
  })
}

function sessionChanged(error: unknown) {
  return (error as { code?: string } | null)?.code === 'AUTH_SESSION_CHANGED'
}

type PendingAuthTokenField = 'pending_auth_token' | 'pending_oauth_token'

interface PendingAuthSessionSummary {
  token: string
  token_field: PendingAuthTokenField
  provider: string
  redirect?: string
  adoption_required?: boolean
  suggested_display_name?: string
  suggested_avatar_url?: string
}

function normalizePendingAuthTokenField(value: unknown): PendingAuthTokenField {
  return value === 'pending_oauth_token' ? 'pending_oauth_token' : 'pending_auth_token'
}

function getPersistedPendingAuthSession(): PendingAuthSessionSummary | null {
  const raw = localStorage.getItem(PENDING_AUTH_SESSION_KEY)
  if (!raw) {
    return null
  }

  try {
    const parsed = JSON.parse(raw) as Partial<PendingAuthSessionSummary> | null
    const provider = typeof parsed?.provider === 'string' ? parsed.provider.trim() : ''
    if (!provider) {
      localStorage.removeItem(PENDING_AUTH_SESSION_KEY)
      return null
    }
    return {
      token: typeof parsed?.token === 'string' ? parsed.token : '',
      token_field: normalizePendingAuthTokenField(parsed?.token_field),
      provider,
      redirect: typeof parsed?.redirect === 'string' ? parsed.redirect : undefined,
      adoption_required: typeof parsed?.adoption_required === 'boolean' ? parsed.adoption_required : undefined,
      suggested_display_name: typeof parsed?.suggested_display_name === 'string' ? parsed.suggested_display_name : undefined,
      suggested_avatar_url: typeof parsed?.suggested_avatar_url === 'string' ? parsed.suggested_avatar_url : undefined
    }
  } catch {
    localStorage.removeItem(PENDING_AUTH_SESSION_KEY)
    return null
  }
}

function persistPendingAuthSession(session: PendingAuthSessionSummary): void {
  localStorage.setItem(PENDING_AUTH_SESSION_KEY, JSON.stringify(session))
}

function clearPendingAuthSessionStorage(): void {
  localStorage.removeItem(PENDING_AUTH_SESSION_KEY)
}

export const useAuthStore = defineStore('auth', () => {
  // ==================== State ====================

  const user = ref<User | null>(null)
  let balanceSeq = 0
  let enterpriseSeq = 0
  const logoutVersion = ref(0)
  const isLoggingOut = ref(false)
  const token = ref<string | null>(null)
  const refreshTokenValue = ref<string | null>(null)
  const tokenExpiresAt = ref<number | null>(null) // 过期时间戳（毫秒）
  const runMode = ref<'standard' | 'simple'>('standard')
  const pendingAuthSession = ref<PendingAuthSessionSummary | null>(null)
  let refreshIntervalId: ReturnType<typeof setTimeout> | null = null
  let tokenRefreshTimeoutId: ReturnType<typeof setTimeout> | null = null
  // Profile reads from the timer, dashboard and payments can finish out of order.
  // Token rotation keeps the session, while login, restoration and logout replace it.
  let sessionVersion = 0
  let profileRequest = 0
  let appliedProfileRequest = 0

  const tickets = ref<Omit<TicketSummary, 'open' | 'unread'>>()
  const openTickets = reactive(new Set<number>())
  const ticketVersions = new Map<number, number>()
  const unreadReplies = ref<Record<number, number>>({})
  const unreadTickets = computed(() => Object.keys(unreadReplies.value).length)
  // History keeps its own read receipts. Only live threads need a sidebar badge.
  const activeUnreadTickets = computed(() => Object.keys(unreadReplies.value).filter(id => openTickets.has(Number(id))).length)
  let readThrough: Record<number, number> = {}
  let ticketRefreshAt = 0
  let ticketGeneration = 0
  let ticketChanges = 0
  let financeChanges = 0
  let nextOwnerRequest = 0
  let appliedOwnerRequest = 0
  let personalTicketsChecked = false

  function resetTickets() {
    personalTicketsChecked = false
    tickets.value = undefined
    openTickets.clear()
    ticketVersions.clear()
    unreadReplies.value = {}
    readThrough = {}
    ticketRefreshAt = 0
    ticketGeneration++
  }

  // A tab reload can see the old queue while a reopen is committing.
  // Only a later successful mutation can supersede an earlier receipt.
  function ownerQueueReceipt(source: 'list' | 'change') {
    const session = sessionVersion
    const previous = appliedOwnerRequest
    const request = source === 'change' ? ++nextOwnerRequest : 0
    return (count: number) => {
      if (session !== sessionVersion) return
      if (source === 'change') {
        if (request <= appliedOwnerRequest) return
        appliedOwnerRequest = request
      } else if (previous !== appliedOwnerRequest) return

      ticketChanges++
      tickets.value = { managed: 0, latest_event: 0, ...tickets.value, partner_open: count }
    }
  }

  function updateFinance(count: number) {
    financeChanges++
    tickets.value = { managed: 0, latest_event: 0, ...tickets.value, finance: Math.max(0, count) }
  }

  function updateTickets(change: Pick<TicketSummary, 'managed'>) {
    ticketChanges++
    if (!tickets.value) return
    tickets.value = { ...tickets.value, managed: Math.max(0, tickets.value.managed + change.managed) }
  }

  function syncStatus(id: number, version: number, open: boolean) {
    if (version < (ticketVersions.get(id) ?? 0)) return
    ticketVersions.set(id, version)
    if (open) openTickets.add(id)
    else openTickets.delete(id)
  }

  // Only a personal ticket response can confirm which reply was read.
  function syncTicket({ id, answer_id, unread, status, version }: Pick<TicketItem, 'id' | 'answer_id' | 'unread'> & Partial<Pick<TicketItem, 'status' | 'version'>>) {
    if (status && version !== undefined) {
      syncStatus(id, version, status === 'open')
    }
    const latest = unreadReplies.value[id] ?? 0
    if (unread) {
      if (answer_id > latest && answer_id > (readThrough[id] ?? 0)) {
        unreadReplies.value[id] = answer_id
      }
    } else if (answer_id) {
      readThrough[id] = Math.max(readThrough[id] ?? 0, answer_id)
      if (latest && latest <= answer_id) delete unreadReplies.value[id]
    }
    return !!unreadReplies.value[id]
  }

  function applyTicketSummary(summary: TicketSummary, before: { changes: number; financeChanges: number; open: Map<number, number>; unread: Record<number, number> }) {
    const { open, unread, ...counts } = summary
    for (const [id, version] of Object.entries(open)) {
      syncStatus(Number(id), version, true)
    }
    // A missing ticket can only retire the version known when the request started.
    for (const [id, version] of before.open) {
      if (!open[id] && ticketVersions.get(id) === version) syncStatus(id, version, false)
    }
    // Absence only confirms a reply that was already known when this request started.
    for (const [id, reply] of Object.entries(before.unread)) {
      if (!unread[Number(id)]) {
        syncTicket({ id: Number(id), answer_id: reply, unread: false })
      }
    }
    for (const [id, reply] of Object.entries(unread)) {
      syncTicket({ id: Number(id), answer_id: reply, unread: true })
    }
    // An owner list can populate its queue before the first personal profile.
    // Merge independent counters without letting a stale response undo a local change.
    const current = tickets.value
    const incoming = !current || before.changes === ticketChanges ? counts :
      personalTicketsChecked ? current : { ...counts, ...current }
    tickets.value = {
      ...incoming,
      finance: before.financeChanges === financeChanges ? counts.finance : current?.finance,
      latest_invoice: counts.latest_invoice,
    }
    personalTicketsChecked = true
  }

  function requestTicketSummary() {
    const now = Date.now()
    if (document.hidden || now < ticketRefreshAt) return false
    if (personalTicketsChecked && !isAdmin.value && !openTickets.size && !tickets.value?.partner_open) return false
    ticketRefreshAt = now + AUTO_REFRESH_INTERVAL
    return true
  }

  // ==================== Computed ====================

  const isAuthenticated = computed(() => {
    return !!token.value && !!user.value
  })

  const isAdmin = computed(() => {
    return user.value?.role === 'admin'
  })

  const isSimpleMode = computed(() => runMode.value === 'simple')
  const hasPendingAuthSession = computed(() => pendingAuthSession.value !== null)

  // ==================== Actions ====================

  /**
   * Initialize auth state from localStorage
   * Call this on app startup to restore session
   * Also starts auto-refresh and immediately fetches latest user data
   */
  function checkAuth(guardInitialProfile = false): void {
    const savedToken = localStorage.getItem(AUTH_TOKEN_KEY)
    const savedUser = localStorage.getItem(AUTH_USER_KEY)
    const savedRefreshToken = localStorage.getItem(REFRESH_TOKEN_KEY)
    const savedExpiresAt = localStorage.getItem(TOKEN_EXPIRES_AT_KEY)
    pendingAuthSession.value = getPersistedPendingAuthSession()

    if (savedToken && savedUser) {
      try {
        const profile: User = JSON.parse(savedUser)
        if (user.value?.id !== profile.id) resetTickets()
        if (user.value?.id !== profile.id || token.value !== savedToken) sessionVersion++
        token.value = savedToken
        user.value = profile
        refreshTokenValue.value = savedRefreshToken
        tokenExpiresAt.value = savedExpiresAt ? parseInt(savedExpiresAt, 10) : null

        // Immediately refresh user data from backend (async, don't block)
        refreshUser(guardInitialProfile).catch((error) => {
          console.error('Failed to refresh user on init:', error)
        })

        // Start auto-refresh interval for user data
        startAutoRefresh()

        // Start proactive token refresh if we have refresh token and expiry info
        // Note: use !== null to handle case when tokenExpiresAt.value is 0 (expired)
        if (savedRefreshToken && tokenExpiresAt.value !== null) {
          scheduleTokenRefreshAt(tokenExpiresAt.value)
        }
      } catch (error) {
        console.error('Failed to parse saved user data:', error)
        clearAuth({ preservePendingAuthSession: true })
      }
    }
  }

  /**
   * Start auto-refresh interval for user data
   * Refreshes user data every 60 seconds
   */
  function startAutoRefresh(): void {
    // Clear existing interval if any
    stopAutoRefresh()

    const refresh = () => {
      // A late tick can leave the next interval a few milliseconds short of the cooldown.
      const remaining = ticketRefreshAt - Date.now()
      if (remaining > 0 && remaining < 1000) {
        refreshIntervalId = setTimeout(refresh, remaining)
        return
      }
      if (token.value) {
        refreshUser().catch((error) => {
          console.error('Auto-refresh user failed:', error)
        })
      }
      refreshIntervalId = setTimeout(refresh, AUTO_REFRESH_INTERVAL)
    }
    refreshIntervalId = setTimeout(refresh, AUTO_REFRESH_INTERVAL)
  }

  /**
   * Stop auto-refresh interval
   */
  function stopAutoRefresh(): void {
    if (refreshIntervalId) {
      clearTimeout(refreshIntervalId)
      refreshIntervalId = null
    }
  }

  /**
   * Schedule proactive token refresh before expiry (based on expiry timestamp)
   * @param expiresAtMs - Token expiry timestamp in milliseconds
   */
  function scheduleTokenRefreshAt(expiresAtMs: number): void {
    // Clear any existing timeout
    if (tokenRefreshTimeoutId) {
      clearTimeout(tokenRefreshTimeoutId)
      tokenRefreshTimeoutId = null
    }

    // Calculate remaining time until refresh (buffer time before expiry)
    const now = Date.now()
    const refreshInMs = Math.max(0, expiresAtMs - now - TOKEN_REFRESH_BUFFER)

    if (refreshInMs <= 0) {
      // Token is about to expire or already expired, refresh immediately
      performTokenRefresh()
      return
    }

    tokenRefreshTimeoutId = setTimeout(() => {
      performTokenRefresh()
    }, refreshInMs)
  }

  /**
   * Schedule proactive token refresh before expiry (based on expires_in seconds)
   * @param expiresInSeconds - Token expiry time in seconds from now
   */
  function scheduleTokenRefresh(expiresInSeconds: number): void {
    const expiresAtMs = Date.now() + expiresInSeconds * 1000
    tokenExpiresAt.value = expiresAtMs
    localStorage.setItem(TOKEN_EXPIRES_AT_KEY, String(expiresAtMs))
    scheduleTokenRefreshAt(expiresAtMs)
  }

  /**
   * Perform the actual token refresh
   */
  async function performTokenRefresh(): Promise<void> {
    if (!refreshTokenValue.value) {
      return
    }

    try {
      const response = await authAPI.refreshToken()

      // Update state
      token.value = response.access_token
      refreshTokenValue.value = response.refresh_token

      // Schedule next refresh (this also updates tokenExpiresAt and localStorage)
      scheduleTokenRefresh(response.expires_in)
    } catch (error) {
      console.error('Token refresh failed:', error)
      // Don't clear auth here - the interceptor will handle 401 errors
    }
  }

  /**
   * Stop token refresh timeout
   */
  function stopTokenRefresh(): void {
    if (tokenRefreshTimeoutId) {
      clearTimeout(tokenRefreshTimeoutId)
      tokenRefreshTimeoutId = null
    }
  }

  /**
   * User login
   * @param credentials - Login credentials (email and password)
   * @returns Promise resolving to the login response (may require 2FA)
   * @throws Error if login fails
   */
  async function login(credentials: LoginRequest): Promise<LoginResponse> {
    try {
      const response = await authAPI.login(credentials)

      // If 2FA is required, return the response without setting auth state
      if (isTotp2FARequired(response)) {
        return response
      }

      // Set auth state from the response
      setAuthFromResponse(response)

      return response
    } catch (error) {
      // Clear any partial state on error
      clearAuth({ preservePendingAuthSession: pendingAuthSession.value !== null })
      throw error
    }
  }

  /**
   * Complete login with 2FA code
   * @param tempToken - Temporary token from initial login
   * @param totpCode - 6-digit TOTP code
   * @returns Promise resolving to the authenticated user
   * @throws Error if 2FA verification fails
   */
  async function login2FA(tempToken: string, totpCode: string): Promise<User> {
    try {
      const response = await authAPI.login2FA({ temp_token: tempToken, totp_code: totpCode })
      setAuthFromResponse(response)
      return user.value!
    } catch (error) {
      clearAuth({ preservePendingAuthSession: pendingAuthSession.value !== null })
      throw error
    }
  }

  async function loginWithPasskey(proof?: ActionCaptchaRequestProof): Promise<User> {
    try {
      const response = await passkeyAPI.login(proof)
      setAuthFromResponse(response)
      return user.value!
    } catch (error) {
      clearAuth({ preservePendingAuthSession: pendingAuthSession.value !== null })
      throw error
    }
  }

  /**
   * Set auth state from an AuthResponse
   * Internal helper function
   */
  function setAuthFromResponse(response: AuthResponse): void {
    if (user.value?.id !== response.user.id) localStorage.removeItem(PAYMENT_RECOVERY_STORAGE_KEY)
    sessionVersion++
    // Store token and user
    resetTickets()
    token.value = response.access_token

    // Store refresh token if present
    if (response.refresh_token) {
      refreshTokenValue.value = response.refresh_token
      localStorage.setItem(REFRESH_TOKEN_KEY, response.refresh_token)
    }

    // Extract run_mode if present
    if (response.user.run_mode) {
      runMode.value = response.user.run_mode
    }
    const { run_mode: _run_mode, ...userData } = response.user
    user.value = userData

    // Persist to localStorage
    localStorage.setItem(AUTH_TOKEN_KEY, response.access_token)
    localStorage.setItem(AUTH_USER_KEY, JSON.stringify(userData))
    clearPendingAuthSession()

    // Start auto-refresh interval for user data
    startAutoRefresh()

    // Start proactive token refresh if we have refresh token and expiry info
    // scheduleTokenRefresh will also store the expiry timestamp
    if (response.refresh_token && response.expires_in) {
      scheduleTokenRefresh(response.expires_in)
    }
  }

  /**
   * User registration
   * @param userData - Registration data (username, email, password)
   * @returns Promise resolving to the newly registered and authenticated user
   * @throws Error if registration fails
   */
  async function register(userData: RegisterRequest): Promise<LoginResponse> {
    try {
      const response = await authAPI.register(userData)
      if (!isTotp2FARequired(response)) setAuthFromResponse(response)
      return response
    } catch (error) {
      // Clear any partial state on error
      clearAuth({ preservePendingAuthSession: pendingAuthSession.value !== null })
      throw error
    }
  }

  /**
   * 直接设置 token（用于 OAuth/SSO 回调），并加载当前用户信息。
   * 会自动读取 localStorage 中已设置的 refresh_token 和 token_expires_in
   * @param newToken - 后端签发的 JWT access token
   */
  async function setToken(newToken: string): Promise<User> {
    const session = ++sessionVersion
    // Clear any previous state first (avoid mixing sessions)
    localStorage.removeItem(PAYMENT_RECOVERY_STORAGE_KEY)
    // Note: Don't clear localStorage here as OAuth callback may have set refresh_token
    stopAutoRefresh()
    stopTokenRefresh()
    token.value = null
    user.value = null
    resetTickets()

    token.value = newToken
    localStorage.setItem(AUTH_TOKEN_KEY, newToken)

    // Read refresh token and expires_at from localStorage if set by OAuth callback
    const savedRefreshToken = localStorage.getItem(REFRESH_TOKEN_KEY)
    const savedExpiresAt = localStorage.getItem(TOKEN_EXPIRES_AT_KEY)

    if (savedRefreshToken) {
      refreshTokenValue.value = savedRefreshToken
    }
    if (savedExpiresAt) {
      tokenExpiresAt.value = parseInt(savedExpiresAt, 10)
    }

    try {
      const userData = await refreshUser()
      if (session !== sessionVersion) throw sessionChangedError()
      startAutoRefresh()

      // Start proactive token refresh if we have refresh token and expiry info
      // Note: use !== null to handle case when tokenExpiresAt.value is 0 (expired)
      if (savedRefreshToken && tokenExpiresAt.value !== null) {
        scheduleTokenRefreshAt(tokenExpiresAt.value)
      }

      clearPendingAuthSession()
      return userData
    } catch (error) {
      if (session === sessionVersion && !sessionChanged(error)) {
        clearAuth({ preservePendingAuthSession: pendingAuthSession.value !== null })
      }
      throw error
    }
  }

  function setPendingAuthSession(session: PendingAuthSessionSummary | null): void {
    pendingAuthSession.value = session

    if (session) {
      persistPendingAuthSession(session)
      return
    }

    clearPendingAuthSessionStorage()
  }

  function clearPendingAuthSession(): void {
    setPendingAuthSession(null)
  }

  /**
   * User logout
   * Clears all authentication state and persisted data
   */
  async function logout(): Promise<void> {
    sessionStorage.removeItem('enterprise.transfer')
    isLoggingOut.value = true
    const version = ++logoutVersion.value
    try {
      // Call API logout (revokes refresh token on server)
      await authAPI.logout()
    } catch (err) {
      // 服务端吊销失败（网络/5xx/超时）不应阻止本地登出，否则用户点了退出仍处于登录态。
      console.warn('Logout API call failed, clearing local session anyway', err)
    } finally {
      // Always clear local state (tokens, user data, refresh timers)
      clearAuth()
      if (logoutVersion.value === version) isLoggingOut.value = false
    }
  }

  /**
   * Refresh current user data
   * Fetches latest user info from the server
   * @returns Promise resolving to the updated user
   * @throws Error if not authenticated or request fails
   */
  function applyBalance(balance: number): void {
    if (!user.value) return
    balanceSeq++
    user.value.balance = balance
    localStorage.setItem(AUTH_USER_KEY, JSON.stringify(user.value))
  }

  function finishAccountTransfer() {
    sessionStorage.removeItem('enterprise.transfer')
    logoutVersion.value++
    clearAuth()
    sessionStorage.removeItem('register_data')
  }

  function applyEnterpriseIdentity(id: number, identity: Pick<User, 'enterprise_id' | 'enterprise_role' | 'enterprise_name' | 'enterprise_short_name' | 'balance_notify_enabled'>) {
    if (user.value?.id !== id) return
    enterpriseSeq++
    user.value = { ...user.value, enterprise_name: undefined, enterprise_short_name: undefined, enterprise_daily: undefined, ...identity, company_disabled: false, owner_api_disabled: false }
    localStorage.setItem(AUTH_USER_KEY, JSON.stringify(user.value))
  }

  async function refreshUser(guardProfile = false): Promise<User> {
    if (!token.value) {
      throw new Error('Not authenticated')
    }

    const session = sessionVersion
    const request = ++profileRequest
    const requestBalanceSeq = balanceSeq
    const requestEnterpriseSeq = enterpriseSeq
    const accountID = user.value?.id ?? 0
    const generation = logoutVersion.value
    const startedToken = localStorage.getItem(AUTH_TOKEN_KEY)
    const identity = sessionIdentity(startedToken, accountID)
    const isCurrent = (current: string | null) => generation === logoutVersion.value &&
      !isLoggingOut.value && (user.value?.id ?? 0) === accountID &&
      !!current && (current === startedToken || (identity !== null && sessionIdentity(current, accountID) === identity))
    const withTickets = requestTicketSummary()
    const ticketMode = withTickets && !personalTicketsChecked && !isAdmin.value && !openTickets.size ? 'initial' : withTickets
    const ticketRequest = withTickets
      ? {
          generation: ++ticketGeneration,
          changes: ticketChanges,
          financeChanges,
          open: new Map(Array.from(openTickets, id => [id, ticketVersions.get(id)!] as const)),
          unread: { ...unreadReplies.value }
        }
      : undefined
    try {
      const response = await authAPI.getCurrentUser(guardProfile ? { sessionGuard: isCurrent } : undefined, ticketMode)
      const current = localStorage.getItem(AUTH_TOKEN_KEY)
      if (
        session !== sessionVersion ||
        (startedToken !== current && (!current || getStoredUserID() !== response.data.id)) ||
        (guardProfile && (!isCurrent(current) || requestAccessToken(response.config) !== current || response.data.id !== accountID))
      ) {
        throw sessionChangedError()
      }
      // Repeated startup reads the summary once. A faster profile-only reply
      // supersedes the profile, but cannot supersede a same-session summary.
      if (ticketRequest && ticketRequest.generation === ticketGeneration && response.data.tickets && isCurrent(localStorage.getItem(AUTH_TOKEN_KEY))) {
        applyTicketSummary(response.data.tickets, ticketRequest)
      }
      // Only a later successful profile read supersedes this one.
      if (request < appliedProfileRequest && user.value) return user.value
      appliedProfileRequest = request
      if (response.data.run_mode) {
        runMode.value = response.data.run_mode
      }
      const { run_mode: _run_mode, tickets: _summary, ...userData } = response.data
      if (generation !== logoutVersion.value || isLoggingOut.value || (user.value?.id ?? 0) !== accountID) {
        throw new Error('Authentication session changed before the profile returned')
      }
      if (accountID && userData.id !== accountID) resetTickets()
      if (requestBalanceSeq !== balanceSeq && user.value?.id === userData.id) {
        userData.balance = user.value.balance
      }
      if (requestEnterpriseSeq !== enterpriseSeq && user.value?.id === userData.id) {
        userData.enterprise_id = user.value.enterprise_id
        userData.enterprise_role = user.value.enterprise_role
        userData.enterprise_name = user.value.enterprise_name
        userData.enterprise_short_name = user.value.enterprise_short_name
        userData.enterprise_daily = user.value.enterprise_daily
        userData.company_disabled = user.value.company_disabled
        userData.owner_api_disabled = user.value.owner_api_disabled
        userData.balance_notify_enabled = user.value.balance_notify_enabled
      }
      if (accountID && userData.id !== accountID) localStorage.removeItem(PAYMENT_RECOVERY_STORAGE_KEY)
      user.value = userData

      // Update localStorage
      localStorage.setItem(AUTH_USER_KEY, JSON.stringify(userData))

      return userData
    } catch (error) {
      // For a guarded startup, the client owns terminal 401 handling with the actual sent token.
      if (
        !guardProfile &&
        (error as { status?: number } | null)?.status === 401 &&
        session === sessionVersion &&
        request === profileRequest &&
        startedToken === localStorage.getItem(AUTH_TOKEN_KEY) &&
        !sessionChanged(error)
      ) {
        clearAuth({ preservePendingAuthSession: pendingAuthSession.value !== null })
      }
      throw error
    }
  }

  /**
   * Clear all authentication state
   * Internal helper function
   */
  function clearAuth(options?: { preservePendingAuthSession?: boolean }): void {
    sessionVersion++
    // Stop auto-refresh
    stopAutoRefresh()
    // Stop token refresh
    stopTokenRefresh()

    token.value = null
    refreshTokenValue.value = null
    tokenExpiresAt.value = null
    user.value = null
    resetTickets()
    localStorage.removeItem(AUTH_TOKEN_KEY)
    localStorage.removeItem(AUTH_USER_KEY)
    localStorage.removeItem(PAYMENT_RECOVERY_STORAGE_KEY)
    localStorage.removeItem(REFRESH_TOKEN_KEY)
    localStorage.removeItem(TOKEN_EXPIRES_AT_KEY)

    if (options?.preservePendingAuthSession) {
      pendingAuthSession.value = getPersistedPendingAuthSession()
      return
    }

    pendingAuthSession.value = null
    clearPendingAuthSessionStorage()
  }

  // ==================== Return Store API ====================

  return {
    // State
    user,
    token,
    tickets: readonly(tickets),
    unreadTickets,
    activeUnreadTickets,
    syncTicket,
    updateTickets,
    updateFinance,
    ownerQueueReceipt,
    runMode: readonly(runMode),
    pendingAuthSession: readonly(pendingAuthSession),
    logoutVersion: readonly(logoutVersion),
    isLoggingOut: readonly(isLoggingOut),

    // Computed
    isAuthenticated,
    isAdmin,
    isSimpleMode,
    hasPendingAuthSession,

    // Actions
    login,
    loginWithPasskey,
    login2FA,
    register,
    setToken,
    logout,
    finishAccountTransfer,
    clearAuth,
    checkAuth,
    refreshUser,
    applyBalance,
    applyEnterpriseIdentity,
    setPendingAuthSession,
    clearPendingAuthSession
  }
})
