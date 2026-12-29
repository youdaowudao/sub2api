import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'

// Mock authAPI
const mockLogin = vi.fn()
const mockLogin2FA = vi.fn()
const mockLogout = vi.fn()
const mockGetCurrentUser = vi.fn()
const mockRegister = vi.fn()
const mockRefreshToken = vi.fn()

vi.mock('@/api', () => ({
  authAPI: {
    login: (...args: any[]) => mockLogin(...args),
    login2FA: (...args: any[]) => mockLogin2FA(...args),
    logout: (...args: any[]) => mockLogout(...args),
    getCurrentUser: (...args: any[]) => mockGetCurrentUser(...args),
    register: (...args: any[]) => mockRegister(...args),
    refreshToken: (...args: any[]) => mockRefreshToken(...args),
  },
  isTotp2FARequired: (response: any) => response?.requires_2fa === true,
}))

const fakeUser = {
  id: 1,
  username: 'testuser',
  email: 'test@example.com',
  role: 'user' as const,
  balance: 100,
  concurrency: 5,
  status: 'active' as const,
  allowed_groups: null,
  created_at: '2024-01-01',
  updated_at: '2024-01-01',
}

const fakeAdminUser = {
  ...fakeUser,
  id: 2,
  username: 'admin',
  email: 'admin@example.com',
  role: 'admin' as const,
}

const fakeAuthResponse = {
  access_token: 'test-token-123',
  refresh_token: 'refresh-token-456',
  expires_in: 3600,
  token_type: 'Bearer',
  user: { ...fakeUser },
}

function delayProfile() {
  type Profile = { data: typeof fakeUser & { run_mode?: 'standard' | 'simple' } }
  let resolve!: (value: Profile) => void
  let reject!: (error: unknown) => void
  mockGetCurrentUser.mockReturnValueOnce(new Promise<Profile>((ok, fail) => {
    resolve = ok
    reject = fail
  }))
  return { resolve, reject }
}

describe('useAuthStore', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    localStorage.clear()
    vi.useFakeTimers()
    vi.clearAllMocks()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it.each([0, 1])('keeps checking for a first reply when creation beats the initial profile response, unread=%i', async unread => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const empty = { open: {}, unread: {}, managed: 0, latest_event: 0 }
    let complete!: (value: unknown) => void
    mockGetCurrentUser.mockReturnValueOnce(new Promise(resolve => { complete = resolve }))
    const first = store.refreshUser()
    store.syncTicket({ id: 8, status: 'open', version: 11, answer_id: 0, unread: false })
    const old = unread ? { ...empty, unread: { 9: 10 } } : empty
    complete({ data: { ...fakeUser, tickets: old } })
    await first
    expect(store.unreadTickets).toBe(unread)
    const replies = unread ? { 8: 12, 9: 10 } : { 8: 12 }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: { ...empty, open: { 8: 12 }, unread: replies } } })
    await vi.advanceTimersByTimeAsync(60000)
    expect(mockGetCurrentUser.mock.calls.map(call => call[1])).toEqual(['initial', true])
    expect(store.unreadTickets).toBe(unread + 1)
  })

  it('keeps the latest finance count and the support events from a slower profile', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue({ ...fakeAuthResponse, user: fakeAdminUser })
    await store.login({ email: 'test@example.com', password: '123456' })
    let complete!: (value: unknown) => void
    mockGetCurrentUser.mockReturnValueOnce(new Promise(resolve => { complete = resolve }))
    const first = store.refreshUser()
    store.updateFinance(1)
    complete({ data: { ...fakeAdminUser, tickets: { open: {}, unread: {}, managed: 4, latest_event: 15, finance: 2, latest_invoice: 13 } } })
    await first
    expect(store.tickets).toMatchObject({ managed: 4, latest_event: 15, finance: 1, latest_invoice: 13 })
  })

  it('checks on the next automatic refresh after a timer fires a few milliseconds late', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const tickets = { open: { 8: 10 }, managed: 0, latest_event: 0, unread: {} }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets } })
    const initial = Date.now()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(initial + 60005)
    try {
      await vi.advanceTimersByTimeAsync(60005)
      clock.mockReturnValue(initial + 120000)
      await vi.advanceTimersByTimeAsync(59995)
      expect(mockGetCurrentUser).toHaveBeenCalledTimes(1)
      clock.mockReturnValue(initial + 120005)
      await vi.advanceTimersByTimeAsync(5)
      expect(mockGetCurrentUser.mock.calls.map(call => call[1])).toEqual(['initial', true])
    } finally {
      clock.mockRestore()
    }
  })

  it.each([
    { name: 'newer open summary after closure', local: 11, remote: 12, checks: true },
    { name: 'older open summary after closure', local: 11, remote: 10, checks: false },
    { name: 'stale archive list after another device reopens', local: 10, remote: 12, checks: true }
  ])('respects the version in $name', async ({ local, remote, checks }) => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const tickets = { open: { 8: 10 }, managed: 0, latest_event: 0, unread: {} }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets } })
    await store.refreshUser()
    vi.setSystemTime(Date.now() + 60000)
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: { ...tickets, open: { 8: remote } } } })
    const pending = store.refreshUser()
    store.syncTicket({ id: 8, status: 'resolved', version: local, answer_id: 0, unread: false })
    await pending
    vi.setSystemTime(Date.now() + 60000)
    await store.refreshUser()
    expect(mockGetCurrentUser.mock.calls.map(call => call[1])).toEqual(['initial', true, checks])
  })

  it('keeps a ticket closed when an earlier summary first mentions it after a local closure', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const tickets = { open: { 8: 11 }, managed: 0, latest_event: 0, unread: {} }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets } })
    const pending = store.refreshUser()
    store.syncTicket({ id: 8, status: 'open', version: 11, answer_id: 0, unread: false })
    store.syncTicket({ id: 8, status: 'resolved', version: 12, answer_id: 0, unread: false })
    await pending
    vi.setSystemTime(Date.now() + 60000)
    await store.refreshUser()
    expect(mockGetCurrentUser.mock.calls.map(call => call[1])).toEqual(['initial', false])
  })

  it('keeps checking after a ticket is resolved and reopened during a summary request', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const tickets = { open: { 8: 10 }, managed: 0, latest_event: 0, unread: {} }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets } })
    await store.refreshUser()
    vi.setSystemTime(Date.now() + 60000)
    let finish!: (value: unknown) => void
    mockGetCurrentUser.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const pending = store.refreshUser()
    store.syncTicket({ id: 8, status: 'resolved', version: 12, answer_id: 0, unread: false })
    store.syncTicket({ id: 8, status: 'open', version: 13, answer_id: 0, unread: false })
    finish({ data: { ...fakeUser, tickets: { ...tickets, open: {} } } })
    await pending
    vi.setSystemTime(Date.now() + 60000)
    await store.refreshUser()
    expect(mockGetCurrentUser.mock.calls.map(call => call[1])).toEqual(['initial', true, true])
  })

  it('uses the first profile response after a third-party login with no cached account', async () => {
    const store = useAuthStore()
    const tickets = { open: {}, unread: { 8: 12 }, managed: 0, latest_event: 0 }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets } })
    await store.setToken('synthetic-login')
    expect(store.user?.id).toBe(fakeUser.id)
    expect(store.unreadTickets).toBe(1)
    expect(mockGetCurrentUser).toHaveBeenCalledTimes(1)
  })

  it('requests no reply summary for an idle profile after a fresh session check', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: { open: {}, unread: {}, managed: 0, latest_event: 0 } } })
    await store.refreshUser()
    await vi.advanceTimersByTimeAsync(120000)
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60000)
    expect(mockGetCurrentUser.mock.calls.map(call => call[1])).toEqual(['initial', false, false, false])
  })

  it('leaves idle tickets alone on tab return, stops at the last closure and resumes on reopen', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const empty = { open: {}, unread: {}, managed: 0, latest_event: 0 }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: empty } })
    await store.refreshUser()
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60000)
    expect(mockGetCurrentUser).toHaveBeenLastCalledWith(undefined, false)
    const change = (id: number, status: 'open' | 'closed' | 'resolved', version: number) =>
      store.syncTicket({ id, status, version, answer_id: 0, unread: false })
    change(1, 'open', 10)
    change(2, 'open', 11)
    store.syncTicket({ id: 1, answer_id: 11, unread: true })
    expect(store.activeUnreadTickets).toBe(1)
    change(1, 'resolved', 12)
    expect(store.activeUnreadTickets).toBe(0)
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: { ...empty, open: { 2: 11 } } } })
    await vi.advanceTimersByTimeAsync(60000)
    expect(mockGetCurrentUser).toHaveBeenLastCalledWith(undefined, true)
    change(2, 'closed', 13)
    document.dispatchEvent(new Event('visibilitychange'))
    await vi.advanceTimersByTimeAsync(60000)
    expect(mockGetCurrentUser).toHaveBeenLastCalledWith(undefined, false)
    change(1, 'open', 14)
    await vi.advanceTimersByTimeAsync(60000)
    expect(mockGetCurrentUser).toHaveBeenLastCalledWith(undefined, true)
  })

  it('reuses one login refresh for ticket summaries and leaves them out of stored profiles', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const summary = { open: {}, unread: {}, managed: 0, latest_event: 0 }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: summary } })
    await store.refreshUser()
    await store.refreshUser()
    expect(mockGetCurrentUser.mock.calls.map(call => call[1])).toEqual(['initial', false])
    expect(store.tickets).toEqual({ managed: 0, latest_event: 0 })
    expect(store.unreadTickets).toBe(0)
    expect(JSON.parse(localStorage.getItem('auth_user')!)).not.toHaveProperty('tickets')
    await vi.advanceTimersByTimeAsync(60000)
    expect(mockGetCurrentUser).toHaveBeenLastCalledWith(undefined, false)
    store.syncTicket({ id: 8, status: 'open', version: 11, answer_id: 0, unread: false })
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: { ...summary, open: { 8: 12 }, unread: { 8: 12 } } } })
    await vi.advanceTimersByTimeAsync(60000)
    expect(mockGetCurrentUser).toHaveBeenLastCalledWith(undefined, true)
    expect(store.unreadTickets).toBe(1)
    mockLogout.mockResolvedValue(undefined)
    await store.logout()
    expect(store.tickets).toBeUndefined()
  })

  it('decrements just the one read ticket when two are unread', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    mockGetCurrentUser.mockResolvedValue({
      data: { ...fakeUser, tickets: { open: {}, unread: { 8: 12, 9: 14 }, managed: 0, latest_event: 0 } }
    })
    await store.refreshUser()
    store.syncTicket({ id: 8, answer_id: 12, unread: false })
    store.syncTicket({ id: 8, answer_id: 12, unread: false })
    expect(store.unreadTickets).toBe(1)
  })

  it('discards an older ticket response after a local action and skips hidden tabs', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const summary = { open: { 8: 12 }, unread: { 8: 12 }, managed: 0, latest_event: 0 }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: summary } })
    await store.refreshUser()
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(true)
    try {
      await vi.advanceTimersByTimeAsync(60000)
      expect(mockGetCurrentUser).toHaveBeenLastCalledWith(undefined, false)
      hidden.mockReturnValue(false)
      const pending = store.refreshUser()
      store.syncTicket({ id: 8, answer_id: 12, unread: false })
      await pending
      expect(store.unreadTickets).toBe(0)
    } finally {
      hidden.mockRestore()
    }
  })

  it.each([false, true])('merges a pending summary with a newer reply and read receipt, summary first=%s', async first => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const tickets = { open: { 8: 12 }, unread: { 8: 12 }, managed: 0, latest_event: 0 }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets } })
    await store.refreshUser()
    vi.setSystemTime(Date.now() + 60000)
    const pending = store.refreshUser()
    if (first) await pending
    store.syncTicket({ id: 9, answer_id: 15, unread: true })
    store.syncTicket({ id: 8, answer_id: 12, unread: false })
    await pending
    expect(store.unreadTickets).toBe(1)
    store.syncTicket({ id: 8, answer_id: 12, unread: true })
    expect(store.unreadTickets).toBe(1)
    store.syncTicket({ id: 9, answer_id: 15, unread: false })
    expect(store.unreadTickets).toBe(0)
    expect(mockGetCurrentUser).toHaveBeenCalledTimes(2)
  })

  it('keeps a new reply on another ticket when a pending summary has a higher reply number', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const tickets = { open: { 8: 12, 9: 13 }, unread: { 9: 13 }, managed: 0, latest_event: 0 }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets } })
    const pending = store.refreshUser()
    store.syncTicket({ id: 8, answer_id: 12, unread: true })
    await pending
    expect(store.unreadTickets).toBe(2)
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: { ...tickets, unread: { 8: 12, 9: 13 } } } })
    await vi.advanceTimersByTimeAsync(60000)
    expect(store.unreadTickets).toBe(2)
  })

  it('does not request two summaries on repeated startup and clears old ticket data on a different account', async () => {
    const store = useAuthStore()
    mockLogin.mockResolvedValue(fakeAuthResponse)
    await store.login({ email: 'test@example.com', password: '123456' })
    const summary = { open: {}, unread: { 8: 5 }, managed: 0, latest_event: 0 }
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, tickets: summary } })
    store.checkAuth()
    store.checkAuth()
    await vi.advanceTimersByTimeAsync(1)
    expect(mockGetCurrentUser.mock.calls.map(call => call[1])).toEqual(['initial', false])
    expect(store.unreadTickets).toBe(1)
    mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, id: 2 } })
    await store.refreshUser()
    expect(store.user?.id).toBe(2)
    expect(store.tickets).toBeUndefined()
    expect(store.unreadTickets).toBe(0)
    await store.refreshUser()
    expect(mockGetCurrentUser).toHaveBeenLastCalledWith(undefined, 'initial')
  })

  // --- login ---

  describe('login', () => {
    it('成功登录后设置 token 和 user', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()

      await store.login({ email: 'test@example.com', password: '123456' })

      expect(store.token).toBe('test-token-123')
      expect(store.user).toEqual(fakeUser)
      expect(store.isAuthenticated).toBe(true)
      expect(localStorage.getItem('auth_token')).toBe('test-token-123')
      expect(localStorage.getItem('auth_user')).toBe(JSON.stringify(fakeUser))
    })

    it('登录失败时清除状态并抛出错误', async () => {
      mockLogin.mockRejectedValue(new Error('Invalid credentials'))
      const store = useAuthStore()

      await expect(store.login({ email: 'test@example.com', password: 'wrong' })).rejects.toThrow(
        'Invalid credentials'
      )

      expect(store.token).toBeNull()
      expect(store.user).toBeNull()
      expect(store.isAuthenticated).toBe(false)
    })

    it('需要 2FA 时返回响应但不设置认证状态', async () => {
      const twoFAResponse = { requires_2fa: true, temp_token: 'temp-123' }
      mockLogin.mockResolvedValue(twoFAResponse)
      const store = useAuthStore()

      const result = await store.login({ email: 'test@example.com', password: '123456' })

      expect(result).toEqual(twoFAResponse)
      expect(store.token).toBeNull()
      expect(store.isAuthenticated).toBe(false)
    })
  })

  // --- login2FA ---

  describe('login2FA', () => {
    it('2FA 验证成功后设置认证状态', async () => {
      mockLogin2FA.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()

      const user = await store.login2FA('temp-123', '654321')

      expect(store.token).toBe('test-token-123')
      expect(store.user).toEqual(fakeUser)
      expect(user).toEqual(fakeUser)
      expect(mockLogin2FA).toHaveBeenCalledWith({
        temp_token: 'temp-123',
        totp_code: '654321',
      })
    })

    it('2FA 验证失败时清除状态并抛出错误', async () => {
      mockLogin2FA.mockRejectedValue(new Error('Invalid TOTP'))
      const store = useAuthStore()

      await expect(store.login2FA('temp-123', '000000')).rejects.toThrow('Invalid TOTP')
      expect(store.token).toBeNull()
      expect(store.isAuthenticated).toBe(false)
    })
  })

  // --- logout ---

  describe('logout', () => {
    it('注销后清除所有状态和 localStorage', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      mockLogout.mockResolvedValue(undefined)
      const store = useAuthStore()

      // 先登录
      await store.login({ email: 'test@example.com', password: '123456' })
      expect(store.isAuthenticated).toBe(true)

      // 注销
      await store.logout()

      expect(store.token).toBeNull()
      expect(store.user).toBeNull()
      expect(store.isAuthenticated).toBe(false)
      expect(localStorage.getItem('auth_token')).toBeNull()
      expect(localStorage.getItem('auth_user')).toBeNull()
      expect(localStorage.getItem('refresh_token')).toBeNull()
      expect(localStorage.getItem('token_expires_at')).toBeNull()
    })
  })

  // --- checkAuth ---

  describe('checkAuth', () => {
    it('从 localStorage 恢复持久化状态', () => {
      localStorage.setItem('auth_token', 'saved-token')
      localStorage.setItem('auth_user', JSON.stringify(fakeUser))

      // Mock refreshUser (getCurrentUser) 防止后台刷新报错
      mockGetCurrentUser.mockResolvedValue({ data: fakeUser })

      const store = useAuthStore()
      store.checkAuth()

      expect(store.token).toBe('saved-token')
      expect(store.user).toEqual(fakeUser)
      expect(store.isAuthenticated).toBe(true)
    })

    it('localStorage 无数据时保持未认证状态', () => {
      const store = useAuthStore()
      store.checkAuth()

      expect(store.token).toBeNull()
      expect(store.user).toBeNull()
      expect(store.isAuthenticated).toBe(false)
    })

    it.each([true, false])('接入启动时忽略已替换会话的资料响应（401：%s）', async denied => {
      localStorage.setItem('auth_token', 'previous-profile')
      localStorage.setItem('auth_user', JSON.stringify(fakeUser))
      const warning = vi.spyOn(console, 'error').mockImplementation(() => {})
      let finish!: () => void
      mockGetCurrentUser.mockImplementationOnce(() => new Promise((resolve, reject) => {
        finish = () => denied ? reject({ status: 401, code: 'AUTH_SESSION_CHANGED' }) :
          resolve({ data: { ...fakeUser, balance: -1 }, config: { headers: { Authorization: 'Bearer previous-profile' } } })
      }))
      const store = useAuthStore()
      store.checkAuth(true)
      expect(mockGetCurrentUser.mock.calls[0][0].sessionGuard('previous-profile')).toBe(true)
      mockLogin.mockResolvedValueOnce({ ...fakeAuthResponse, user: fakeAdminUser })
      await store.login({ email: fakeAdminUser.email, password: 'fixture-password' })
      finish()
      await vi.advanceTimersByTimeAsync(0)
      expect(store.user).toEqual(fakeAdminUser)
      expect(localStorage.getItem('auth_token')).toBe(fakeAuthResponse.access_token)
      warning.mockRestore()
    })

    it('接入资料的迟到 401 不重复清理已轮换令牌的会话', async () => {
      const claims = btoa(JSON.stringify({ user_id: fakeUser.id, sid: 'fixture-session' }))
      const previous = `fixture.${claims}.old`
      const current = `fixture.${claims}.new`
      localStorage.setItem('auth_token', previous)
      localStorage.setItem('auth_user', JSON.stringify(fakeUser))
      const warning = vi.spyOn(console, 'error').mockImplementation(() => {})
      let deny!: (error: unknown) => void
      mockGetCurrentUser.mockImplementationOnce(() => new Promise((_resolve, reject) => { deny = reject }))
      const store = useAuthStore()
      store.checkAuth(true)
      localStorage.setItem('auth_token', current)
      expect(mockGetCurrentUser.mock.calls[0][0].sessionGuard(current)).toBe(true)

      deny({ status: 401, code: 'TOKEN_EXPIRED' })
      await vi.advanceTimersByTimeAsync(0)

      expect(localStorage.getItem('auth_token')).toBe(current)
      expect(store.user).toEqual(fakeUser)
      warning.mockRestore()
    })

    it('localStorage 中用户数据损坏时清除状态', () => {
      localStorage.setItem('auth_token', 'saved-token')
      localStorage.setItem('auth_user', 'invalid-json{{{')

      const store = useAuthStore()
      store.checkAuth()

      expect(store.token).toBeNull()
      expect(store.user).toBeNull()
      expect(localStorage.getItem('auth_token')).toBeNull()
    })

    it('恢复 refresh token 和过期时间', () => {
      const futureTs = String(Date.now() + 3600_000)
      localStorage.setItem('auth_token', 'saved-token')
      localStorage.setItem('auth_user', JSON.stringify(fakeUser))
      localStorage.setItem('refresh_token', 'saved-refresh')
      localStorage.setItem('token_expires_at', futureTs)

      mockGetCurrentUser.mockResolvedValue({ data: fakeUser })

      const store = useAuthStore()
      store.checkAuth()

      expect(store.isAuthenticated).toBe(true)
    })

    it('恢复持久化 pending auth session', () => {
      localStorage.setItem(
        'pending_auth_session',
        JSON.stringify({
          token: 'pending-token',
          token_field: 'pending_auth_token',
          provider: 'wechat',
          redirect: '/profile',
        })
      )

      const store = useAuthStore()
      store.checkAuth()

      expect(store.hasPendingAuthSession).toBe(true)
      expect(store.pendingAuthSession).toEqual({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'wechat',
        redirect: '/profile',
      })
    })
  })

  describe('pending auth session', () => {
    it('persists and clears pending auth session state', () => {
      const store = useAuthStore()

      store.setPendingAuthSession({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'wechat',
        redirect: '/profile',
      })

      expect(store.hasPendingAuthSession).toBe(true)
      expect(JSON.parse(localStorage.getItem('pending_auth_session') || 'null')).toEqual({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'wechat',
        redirect: '/profile',
      })

      store.clearPendingAuthSession()

      expect(store.hasPendingAuthSession).toBe(false)
      expect(localStorage.getItem('pending_auth_session')).toBeNull()
    })

    it('restores a persisted pending oauth session without requiring a token value', () => {
      const firstStore = useAuthStore()

      firstStore.setPendingAuthSession({
        token: '',
        token_field: 'pending_oauth_token',
        provider: 'oidc',
        redirect: '/welcome',
        adoption_required: true,
        suggested_display_name: 'OIDC Nick'
      })

      setActivePinia(createPinia())
      const restoredStore = useAuthStore()
      restoredStore.checkAuth()

      expect(restoredStore.isAuthenticated).toBe(false)
      expect(restoredStore.hasPendingAuthSession).toBe(true)
      expect(restoredStore.pendingAuthSession).toEqual({
        token: '',
        token_field: 'pending_oauth_token',
        provider: 'oidc',
        redirect: '/welcome',
        adoption_required: true,
        suggested_display_name: 'OIDC Nick',
        suggested_avatar_url: undefined
      })
    })

    it('preserves pending auth session when registration fails', async () => {
      const store = useAuthStore()
      store.setPendingAuthSession({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'oidc',
        redirect: '/register',
      })
      mockRegister.mockRejectedValue(new Error('Register failed'))

      await expect(
        store.register({ email: 'user@example.com', password: 'secret-123' })
      ).rejects.toThrow('Register failed')

      expect(store.hasPendingAuthSession).toBe(true)
      expect(store.pendingAuthSession).toEqual({
        token: 'pending-token',
        token_field: 'pending_auth_token',
        provider: 'oidc',
        redirect: '/register',
      })
    })
  })

  // --- isAdmin ---

  describe('isAdmin', () => {
    it('管理员用户返回 true', async () => {
      const adminResponse = { ...fakeAuthResponse, user: { ...fakeAdminUser } }
      mockLogin.mockResolvedValue(adminResponse)
      const store = useAuthStore()

      await store.login({ email: 'admin@example.com', password: '123456' })

      expect(store.isAdmin).toBe(true)
    })

    it('普通用户返回 false', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()

      await store.login({ email: 'test@example.com', password: '123456' })

      expect(store.isAdmin).toBe(false)
    })

    it('未登录时返回 false', () => {
      const store = useAuthStore()
      expect(store.isAdmin).toBe(false)
    })
  })

  // --- refreshUser ---

  describe('refreshUser', () => {
    it('定时刷新晚于充值后的刷新完成时，保留已更新的余额和运行模式', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValue(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: '123456' })
      const delayed = delayProfile()
      const old = store.refreshUser()
      const paid = { ...fakeUser, balance: 120 }
      mockGetCurrentUser.mockResolvedValueOnce({ data: { ...paid, run_mode: 'standard' } })
      await store.refreshUser()
      delayed.resolve({ data: { ...fakeUser, run_mode: 'simple' } })

      expect(await old).toEqual(paid)
      expect(store.user).toEqual(paid)
      expect(store.isSimpleMode).toBe(false)
      expect(JSON.parse(localStorage.getItem('auth_user')!)).toEqual(paid)
    })

    it('较新的刷新遇到网络错误时仍可应用之前成功的结果', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValue(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: '123456' })
      const delayed = delayProfile()
      const old = store.refreshUser()
      mockGetCurrentUser.mockRejectedValueOnce({ status: 503 })
      await expect(store.refreshUser()).rejects.toMatchObject({ status: 503 })
      delayed.resolve({ data: { ...fakeUser, balance: 80 } })
      await old
      expect(store.user?.balance).toBe(80)
    })

    it('旧请求的 401 不影响已成功刷新的用户，当前请求的 401 仍然退出', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValue(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: '123456' })
      const delayed = delayProfile()
      const old = store.refreshUser()
      mockGetCurrentUser.mockResolvedValueOnce({ data: { ...fakeUser, balance: 110 } })
      await store.refreshUser()
      delayed.reject({ status: 401 })
      await expect(old).rejects.toMatchObject({ status: 401 })
      expect(store.user?.balance).toBe(110)

      mockGetCurrentUser.mockRejectedValueOnce({ status: 401 })
      await expect(store.refreshUser()).rejects.toMatchObject({ status: 401 })
      expect(store.isAuthenticated).toBe(false)
      expect(localStorage.getItem('auth_user')).toBeNull()
    })

    it('退出后不再写入旧请求返回的用户资料', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValue(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: '123456' })
      const delayed = delayProfile()
      const old = store.refreshUser()
      await store.logout()
      delayed.resolve({ data: fakeUser })
      await expect(old).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
      expect(store.user).toBeNull()
      expect(localStorage.getItem('auth_user')).toBeNull()
    })

    it.each(['success', '401'])('新登录不能被旧 setToken 的 %s 响应覆盖或清除', async (result) => {
      const store = useAuthStore()
      const delayed = delayProfile()
      const old = store.setToken('first')
      mockLogin.mockResolvedValue({ ...fakeAuthResponse, user: fakeAdminUser })
      await store.login({ email: fakeAdminUser.email, password: '123456' })
      if (result === 'success') delayed.resolve({ data: fakeUser })
      else delayed.reject({ status: 401 })
      await expect(old).rejects.toBeDefined()
      expect(store.user).toEqual(fakeAdminUser)
      expect(store.token).toBe(fakeAuthResponse.access_token)
      expect(JSON.parse(localStorage.getItem('auth_user')!)).toEqual(fakeAdminUser)
    })

    it('拦截器报告其他标签页切换了登录时保留新会话', async () => {
      const store = useAuthStore()
      mockLogin.mockResolvedValue(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: '123456' })
      const delayed = delayProfile()
      const old = store.refreshUser()
      localStorage.setItem('auth_token', 'another-session')
      localStorage.setItem('auth_user', JSON.stringify(fakeAdminUser))
      delayed.reject({ status: 401, code: 'AUTH_SESSION_CHANGED' })
      await expect(old).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
      expect(localStorage.getItem('auth_token')).toBe('another-session')
      expect(JSON.parse(localStorage.getItem('auth_user')!)).toEqual(fakeAdminUser)
    })

    it.each([true, false])('其他标签页更换令牌后仅接受同一用户的刷新数据，是否同一用户 %s', async (sameUser) => {
      const store = useAuthStore()
      mockLogin.mockResolvedValue(fakeAuthResponse)
      await store.login({ email: fakeUser.email, password: '123456' })
      const delayed = delayProfile()
      const old = store.refreshUser()
      localStorage.setItem('auth_token', 'new-token')
      localStorage.setItem('auth_user', JSON.stringify(sameUser ? fakeUser : fakeAdminUser))
      delayed.resolve({ data: { ...fakeUser, balance: 125 } })
      if (sameUser) {
        await old
        expect(store.user?.balance).toBe(125)
      } else {
        await expect(old).rejects.toMatchObject({ code: 'AUTH_SESSION_CHANGED' })
        expect(JSON.parse(localStorage.getItem('auth_user')!)).toEqual(fakeAdminUser)
      }
    })

    it('刷新用户数据并更新 localStorage', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()
      await store.login({ email: 'test@example.com', password: '123456' })

      const updatedUser = { ...fakeUser, username: 'updated-name' }
      mockGetCurrentUser.mockResolvedValue({ data: updatedUser })

      const result = await store.refreshUser()

      expect(result).toEqual(updatedUser)
      expect(store.user).toEqual(updatedUser)
      expect(JSON.parse(localStorage.getItem('auth_user')!)).toEqual(updatedUser)
    })

    it('签到余额不会被更早发起的刷新覆盖，其他字段照常更新', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()
      await store.login({ email: 'test@example.com', password: '123456' })
      let resolve!: (value: { data: typeof fakeUser }) => void
      mockGetCurrentUser.mockReturnValueOnce(new Promise(r => { resolve = r }))
      const pending = store.refreshUser()
      store.applyBalance(12.57)
      expect(store.user?.balance).toBe(12.57)
      resolve({ data: { ...fakeUser, username: 'updated-name' } })
      await pending
      expect(store.user?.balance).toBe(12.57)
      expect(store.user?.username).toBe('updated-name')
      expect(JSON.parse(localStorage.getItem('auth_user')!).balance).toBe(12.57)
      mockGetCurrentUser.mockResolvedValue({ data: { ...fakeUser, balance: 12.1 } })
      await store.refreshUser()
      expect(store.user?.balance).toBe(12.1)
    })

    it('切回个人后，较早的资料请求不会恢复企业身份', async () => {
      mockLogin.mockResolvedValue(fakeAuthResponse)
      const store = useAuthStore()
      await store.login({ email: 'test@example.com', password: '123456' })
      let resolve!: (value: { data: typeof fakeUser }) => void
      mockGetCurrentUser.mockReturnValueOnce(new Promise(r => { resolve = r }))
      const pending = store.refreshUser()
      store.applyEnterpriseIdentity(fakeUser.id, { enterprise_id: undefined, enterprise_role: undefined, balance_notify_enabled: false })
      const previous = { ...fakeUser, enterprise_id: fakeUser.id, enterprise_role: 'owner', enterprise_name: 'Old company', enterprise_short_name: 'Old', balance_notify_enabled: true }
      resolve({ data: previous })
      await pending
      expect(store.user?.enterprise_id).toBeUndefined()
      expect(store.user?.enterprise_name).toBeUndefined()
      expect(store.user?.enterprise_short_name).toBeUndefined()
      expect(store.user?.balance_notify_enabled).toBe(false)
      expect(JSON.parse(localStorage.getItem('auth_user')!).enterprise_role).toBeUndefined()
    })

    it('未认证时抛出错误', async () => {
      const store = useAuthStore()
      await expect(store.refreshUser()).rejects.toThrow('Not authenticated')
    })
  })

  // --- isSimpleMode ---

  describe('isSimpleMode', () => {
    it('run_mode 为 simple 时返回 true', async () => {
      const simpleResponse = {
        ...fakeAuthResponse,
        user: { ...fakeUser, run_mode: 'simple' as const },
      }
      mockLogin.mockResolvedValue(simpleResponse)
      const store = useAuthStore()

      await store.login({ email: 'test@example.com', password: '123456' })

      expect(store.isSimpleMode).toBe(true)
    })

    it('默认为 standard 模式', () => {
      const store = useAuthStore()
      expect(store.isSimpleMode).toBe(false)
    })
  })
})
