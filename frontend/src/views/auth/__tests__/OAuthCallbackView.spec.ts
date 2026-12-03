import { mount, flushPromises } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import OAuthCallbackView from '@/views/auth/OAuthCallbackView.vue'

const {
  routeState,
  locationState,
  routerReplaceMock,
  showErrorMock,
  showSuccessMock,
  setTokenMock,
  copyToClipboardMock,
  exchangePendingOAuthCompletionMock,
  apiPostMock,
  captchaSettings,
} = vi.hoisted(() => ({
  routeState: {
    path: '/auth/callback',
    query: {} as Record<string, unknown>,
  },
  locationState: {
    current: {
      href: 'http://localhost/auth/callback',
      hash: '',
    } as { href: string; hash: string },
  },
  routerReplaceMock: vi.fn(),
  showErrorMock: vi.fn(),
  showSuccessMock: vi.fn(),
  setTokenMock: vi.fn(),
  copyToClipboardMock: vi.fn(),
  exchangePendingOAuthCompletionMock: vi.fn(),
  apiPostMock: vi.fn(),
  captchaSettings: {
    captcha_scene_policy: { provider: 'tencent', register: false, login: true, forgot_password: false },
    tencent_captcha_app_id: 'fixture-app'
  }
}))

vi.mock('vue-router', () => ({
  useRoute: () => routeState,
  useRouter: () => ({
    replace: (...args: any[]) => routerReplaceMock(...args),
  }),
}))

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string) => key,
  }),
}))

vi.mock('@/stores', () => ({
  useAuthStore: () => ({
    setToken: (...args: any[]) => setTokenMock(...args),
  }),
  useAppStore: () => ({
    showError: (...args: any[]) => showErrorMock(...args),
    showSuccess: (...args: any[]) => showSuccessMock(...args),
    cachedPublicSettings: captchaSettings,
  }),
}))

vi.mock('@/api/client', () => ({
  apiClient: {
    post: (...args: any[]) => apiPostMock(...args),
  },
}))

vi.mock('@/api/auth', async () => {
  const actual = await vi.importActual<typeof import('@/api/auth')>('@/api/auth')
  return {
    ...actual,
    exchangePendingOAuthCompletion: (...args: any[]) => exchangePendingOAuthCompletionMock(...args),
    persistOAuthTokenContext: vi.fn(),
  }
})

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard: (...args: any[]) => copyToClipboardMock(...args),
  }),
}))

describe('OAuthCallbackView', () => {
  beforeEach(() => {
    routeState.path = '/auth/callback'
    routeState.query = {}
    locationState.current = {
      href: 'http://localhost/auth/callback',
      hash: '',
    }
    Object.defineProperty(window, 'location', {
      configurable: true,
      value: locationState.current,
    })
    routerReplaceMock.mockReset()
    showErrorMock.mockReset()
    showSuccessMock.mockReset()
    setTokenMock.mockReset()
    copyToClipboardMock.mockReset()
    exchangePendingOAuthCompletionMock.mockReset()
    apiPostMock.mockReset()
    captchaSettings.captcha_scene_policy.provider = 'tencent'
    captchaSettings.captcha_scene_policy.register = false
    captchaSettings.tencent_captcha_app_id = 'fixture-app'
    window.sessionStorage.clear()
  })

  it('localizes the registration IP refusal from the callback fragment', () => {
    routeState.path = '/auth/oauth/callback'
    locationState.current.hash = '#error=REGISTRATION_IP_BLOCKED&error_message=raw'
    const wrapper = mount(OAuthCallbackView)
    expect(showErrorMock).toHaveBeenCalledWith('auth.errors.REGISTRATION_IP_BLOCKED')
    expect(setTokenMock).not.toHaveBeenCalled()
    expect(exchangePendingOAuthCompletionMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('renders localized callback copy actions', () => {
    routeState.query = {
      code: 'oauth-code',
      state: 'oauth-state',
    }

    const wrapper = mount(OAuthCallbackView)

    expect(wrapper.text()).toContain('auth.oauth.callbackTitle')
    expect(wrapper.text()).toContain('auth.oauth.callbackHint')
    expect(wrapper.text()).toContain('common.copy')
    expect(wrapper.find('input[value="oauth-code"]').exists()).toBe(true)
    expect(wrapper.find('input[value="oauth-state"]').exists()).toBe(true)
  })

  it('sends callback errors to toast instead of rendering inline red text', () => {
    routeState.query = {
      error: 'oauth failed',
    }

    const wrapper = mount(OAuthCallbackView)

    expect(showErrorMock).toHaveBeenCalledWith('oauth failed')
    expect(wrapper.text()).not.toContain('oauth failed')
    expect(wrapper.find('.bg-red-50').exists()).toBe(false)
  })

  it('does not render manual copy fields for direct email oauth callback visits', async () => {
    routeState.path = '/auth/oauth/callback'
    exchangePendingOAuthCompletionMock.mockRejectedValue(new Error('pending session not found'))

    const wrapper = mount(OAuthCallbackView)
    await vi.dynamicImportSettled()

    expect(exchangePendingOAuthCompletionMock).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('auth.oauth.invalidCallbackTitle')
    expect(wrapper.text()).toContain('auth.oauth.invalidCallbackHint')
    expect(wrapper.find('input[readonly]').exists()).toBe(false)
  })

  it('forwards frontend email oauth provider callbacks back to the backend callback endpoint', async () => {
    routeState.path = '/auth/oauth/callback'
    routeState.query = {
      code: 'provider-code',
      state: 'provider-state',
    }
    window.sessionStorage.setItem('email_oauth_pending_provider', 'google')

    mount(OAuthCallbackView)
    await vi.dynamicImportSettled()

    expect(locationState.current.href).toBe(
      '/api/v1/auth/oauth/google/callback?code=provider-code&state=provider-state'
    )
    expect(exchangePendingOAuthCompletionMock).not.toHaveBeenCalled()
  })

  it('submits stored affiliate code when completing invited email oauth registration', async () => {
    routeState.path = '/auth/oauth/callback'
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'invitation_required',
      provider: 'google',
      redirect: '/dashboard',
      resolved_email: 'pending@example.com',
      invitation_required: true,
    })
    apiPostMock.mockResolvedValue({
      data: {
        access_token: 'token-1',
      },
    })
    window.sessionStorage.setItem('oauth_aff_code', 'AFF456')

    const wrapper = mount(OAuthCallbackView)
    await vi.dynamicImportSettled()
    const passwordInputs = wrapper.findAll('input[type="password"]')
    await passwordInputs[0].setValue('secret-123')
    await passwordInputs[1].setValue('secret-123')
    const invitationInput = wrapper.find('input[type="text"]')
    await invitationInput.setValue('INVITE456')
    await wrapper.findAll('button').at(0)?.trigger('click')

    expect(apiPostMock).toHaveBeenCalledWith('/auth/oauth/google/complete-registration', {
      password: 'secret-123',
      invitation_code: 'INVITE456',
      aff_code: 'AFF456',
    })
    expect(setTokenMock).toHaveBeenCalledWith('token-1')
  })

  it('can finish with a valid email code and one newly-required human proof without resending', async () => {
    routeState.path = '/auth/oauth/callback'
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'registration_completion_required', provider: 'github', redirect: '/dashboard',
      resolved_email: 'verified@example.com', invitation_required: false, registration_verification_mode: 'email'
    })
    apiPostMock.mockResolvedValueOnce({ data: { countdown: 60 } })
      .mockRejectedValueOnce({ reason: 'REGISTRATION_CAPTCHA_REQUIRED' })
      .mockResolvedValueOnce({ data: { access_token: 'completed-token' } })
    const verifyAction = vi.fn().mockResolvedValue({ token: 'ticket', randstr: 'rand' })
    const wrapper = mount(OAuthCallbackView, {
      global: { stubs: { CaptchaChallenge: { template: '<div />', methods: { verifyAction, reset: vi.fn() } } } }
    })
    await flushPromises()
    const passwords = wrapper.findAll('input[type="password"]')
    await passwords[0].setValue('secret-456')
    await passwords[1].setValue('secret-456')
    await wrapper.get('[data-testid="oauth-registration-send-code"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="oauth-registration-verify-code"]').setValue('123456')
    const complete = () => wrapper.findAll('button').find(button => button.text() === 'auth.oidc.completeRegistration')!
    await complete().trigger('click')
    await flushPromises()
    expect((wrapper.get('[data-testid="oauth-registration-verify-code"]').element as HTMLInputElement).value).toBe('123456')
    await complete().trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenCalledTimes(3)
    expect(apiPostMock).toHaveBeenNthCalledWith(3, '/auth/oauth/github/complete-registration', {
      password: 'secret-456', verify_code: '123456', tencent_captcha_ticket: 'ticket', tencent_captcha_randstr: 'rand'
    })
    expect(verifyAction).toHaveBeenCalledOnce()
    expect(setTokenMock).toHaveBeenCalledWith('completed-token')
    wrapper.unmount()
  })

  it('preserves email verification when a send request adds human verification', async () => {
    routeState.path = '/auth/oauth/callback'
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'registration_completion_required', provider: 'google', redirect: '/dashboard',
      resolved_email: 'verified@example.com', invitation_required: false,
      registration_verification_mode: 'email'
    })
    apiPostMock.mockRejectedValueOnce({ reason: 'REGISTRATION_VERIFICATION_REQUIRED' })
      .mockResolvedValueOnce({ data: { countdown: 60 } })
    const verifyAction = vi.fn().mockResolvedValue({ token: 'ticket', randstr: 'rand' })
    const wrapper = mount(OAuthCallbackView, {
      global: { stubs: { CaptchaChallenge: { template: '<div />', methods: { verifyAction, reset: vi.fn() } } } }
    })
    await flushPromises()
    const send = () => wrapper.get('[data-testid="oauth-registration-send-code"]')
    await send().trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenNthCalledWith(1, '/auth/oauth/pending/send-verify-code', { email: 'verified@example.com' })
    expect(verifyAction).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="oauth-registration-verify-code"]').exists()).toBe(true)
    await send().trigger('click')
    await flushPromises()
    expect(verifyAction).toHaveBeenCalledOnce()
    expect(apiPostMock).toHaveBeenNthCalledWith(2, '/auth/oauth/pending/send-verify-code', {
      email: 'verified@example.com', tencent_captcha_ticket: 'ticket', tencent_captcha_randstr: 'rand'
    })
    wrapper.unmount()
  })

  it.each(['github', 'google'])('keeps %s captcha-only completion on the original form', async (provider) => {
    routeState.path = '/auth/oauth/callback'
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'registration_completion_required', provider, redirect: '/dashboard',
      resolved_email: 'verified@example.com', invitation_required: false,
    })
    apiPostMock.mockRejectedValueOnce({ reason: 'REGISTRATION_CAPTCHA_REQUIRED' })
      .mockResolvedValueOnce({ data: { access_token: 'completed-token' } })
    const verifyAction = vi.fn().mockResolvedValue({ token: 'ticket', randstr: 'rand' })
    const wrapper = mount(OAuthCallbackView, {
      global: { stubs: { CaptchaChallenge: { template: '<div />', methods: { verifyAction, reset: vi.fn() } } } }
    })
    await flushPromises()
    const passwords = wrapper.findAll('input[type="password"]')
    await passwords[0].setValue('secret-456')
    await passwords[1].setValue('secret-456')
    const complete = () => wrapper.findAll('button').find(button => button.text() === 'auth.oidc.completeRegistration')!
    await complete().trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('auth.errors.REGISTRATION_CAPTCHA_REQUIRED')
    expect(wrapper.find('[data-testid="oauth-registration-send-code"]').exists()).toBe(false)
    await complete().trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenNthCalledWith(2, '/auth/oauth/' + provider + '/complete-registration', {
      password: 'secret-456', tencent_captcha_ticket: 'ticket', tencent_captcha_randstr: 'rand'
    })
    expect(verifyAction).toHaveBeenCalledOnce()
    expect(setTokenMock).toHaveBeenCalledWith('completed-token')
    wrapper.unmount()
  })

  it.each(['github', 'google'])('uses the original %s verified-email completion after risk rejection', async (provider) => {
    routeState.path = '/auth/oauth/callback'
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'registration_completion_required', provider, redirect: '/dashboard',
      resolved_email: 'verified@example.com', invitation_required: false,
    })
    apiPostMock.mockRejectedValueOnce({ reason: 'REGISTRATION_VERIFICATION_REQUIRED' })
      .mockResolvedValueOnce({ data: { countdown: 60 } })
      .mockResolvedValueOnce({ data: { access_token: 'completed-token' } })
    const verifyAction = vi.fn().mockResolvedValue({ token: 'ticket', randstr: 'rand' })
    const wrapper = mount(OAuthCallbackView, {
      global: { stubs: { CaptchaChallenge: { template: '<div />', methods: { verifyAction, reset: vi.fn() } } } }
    })
    await flushPromises()
    const passwords = wrapper.findAll('input[type="password"]')
    await passwords[0].setValue('secret-456')
    await passwords[1].setValue('secret-456')
    const complete = () => wrapper.findAll('button').find(button => button.text() === 'auth.oidc.completeRegistration')!
    await complete().trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('auth.errors.REGISTRATION_VERIFICATION_REQUIRED')
    expect(wrapper.get('input[type="email"]').attributes('readonly')).toBeDefined()
    expect(setTokenMock).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="oauth-registration-send-code"]').trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenNthCalledWith(2, '/auth/oauth/pending/send-verify-code', {
      email: 'verified@example.com', tencent_captcha_ticket: 'ticket', tencent_captcha_randstr: 'rand'
    })
    await wrapper.get('[data-testid="oauth-registration-verify-code"]').setValue('123456')
    await complete().trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenNthCalledWith(3, '/auth/oauth/' + provider + '/complete-registration', {
      password: 'secret-456', verify_code: '123456'
    })
    expect(verifyAction).toHaveBeenCalledOnce()
    expect(exchangePendingOAuthCompletionMock).toHaveBeenCalledOnce()
    expect(setTokenMock).toHaveBeenCalledWith('completed-token')
    wrapper.unmount()
  })

  it('does not mistake an account-state transition for sent mail', async () => {
    routeState.path = '/auth/oauth/callback'
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'registration_completion_required', provider: 'google',
      resolved_email: 'verified@example.com', registration_verification_required: true
    })
    apiPostMock.mockResolvedValueOnce({ data: { auth_result: 'pending_session', step: 'choose_account_action_required' } })
    const verifyAction = vi.fn().mockResolvedValue({ token: 'ticket', randstr: 'rand' })
    const wrapper = mount(OAuthCallbackView, {
      global: { stubs: { CaptchaChallenge: { template: '<div />', methods: { verifyAction, reset: vi.fn() } } } }
    })
    await flushPromises()
    const passwords = wrapper.findAll('input[type="password"]')
    await passwords[0].setValue('secret-456')
    await passwords[1].setValue('secret-456')
    await wrapper.get('[data-testid="oauth-registration-send-code"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('auth.errors.OAUTH_REGISTRATION_CHANGED')
    expect(wrapper.text()).not.toContain('auth.codeSentSuccess')
    expect(wrapper.text()).not.toContain('auth.resendCountdown')
    expect(wrapper.get('a[href="/login"]').exists()).toBe(true)
    await wrapper.findAll('button').find(button => button.text() === 'auth.oidc.completeRegistration')!.trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenCalledOnce()
    expect(setTokenMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('lets the server re-evaluate a stale risk requirement without a configured provider', async () => {
    routeState.path = '/auth/oauth/callback'
    captchaSettings.captcha_scene_policy.provider = 'turnstile'
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'registration_completion_required', provider: 'github',
      resolved_email: 'verified@example.com', registration_verification_required: true
    })
    apiPostMock.mockRejectedValueOnce({ reason: 'REGISTRATION_VERIFICATION_UNAVAILABLE' })
      .mockResolvedValueOnce({ data: { access_token: 'risk-disabled-token' } })
    const wrapper = mount(OAuthCallbackView)
    await flushPromises()
    expect(wrapper.text()).toContain('auth.errors.REGISTRATION_VERIFICATION_UNAVAILABLE')
    await wrapper.get('[data-testid="oauth-registration-send-code"]').trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenNthCalledWith(1, '/auth/oauth/pending/send-verify-code', { email: 'verified@example.com' })
    expect(wrapper.text()).not.toContain('auth.codeSentSuccess')
    const passwords = wrapper.findAll('input[type="password"]')
    await passwords[0].setValue('secret-456')
    await passwords[1].setValue('secret-456')
    await wrapper.findAll('button').find(button => button.text() === 'auth.oidc.completeRegistration')!.trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenNthCalledWith(2, '/auth/oauth/github/complete-registration', { password: 'secret-456', verify_code: '' })
    expect(setTokenMock).toHaveBeenCalledWith('risk-disabled-token')
    wrapper.unmount()
  })

  it('retains the old independent global captcha when a verified-email flow also needs an email code', async () => {
    routeState.path = '/auth/oauth/callback'
    captchaSettings.captcha_scene_policy.register = true
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'registration_completion_required', provider: 'github',
      resolved_email: 'verified@example.com', registration_verification_required: true
    })
    apiPostMock.mockResolvedValueOnce({ data: { countdown: 60 } })
      .mockResolvedValueOnce({ data: { access_token: 'verified-token' } })
    const verifyAction = vi.fn()
      .mockResolvedValueOnce({ token: 'send-ticket', randstr: 'send-rand' })
      .mockResolvedValueOnce({ token: 'create-ticket', randstr: 'create-rand' })
    const wrapper = mount(OAuthCallbackView, {
      global: { stubs: { CaptchaChallenge: { template: '<div />', methods: { verifyAction, reset: vi.fn() } } } }
    })
    await flushPromises()
    const passwords = wrapper.findAll('input[type="password"]')
    await passwords[0].setValue('secret-456')
    await passwords[1].setValue('secret-456')
    await wrapper.get('[data-testid="oauth-registration-send-code"]').trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenNthCalledWith(1, '/auth/oauth/pending/send-verify-code', {
      email: 'verified@example.com', tencent_captcha_ticket: 'send-ticket', tencent_captcha_randstr: 'send-rand'
    })
    await wrapper.get('[data-testid="oauth-registration-verify-code"]').setValue('123456')
    await wrapper.findAll('button').find(button => button.text() === 'auth.oidc.completeRegistration')!.trigger('click')
    await flushPromises()
    expect(apiPostMock).toHaveBeenNthCalledWith(2, '/auth/oauth/github/complete-registration', {
      password: 'secret-456', verify_code: '123456', tencent_captcha_ticket: 'create-ticket', tencent_captcha_randstr: 'create-rand'
    })
    expect(verifyAction).toHaveBeenCalledTimes(2)
    expect(setTokenMock).toHaveBeenCalledWith('verified-token')
    wrapper.unmount()
  })

  it('completes email oauth registration with readonly email and without posting email', async () => {
    routeState.path = '/auth/oauth/callback'
    exchangePendingOAuthCompletionMock.mockResolvedValue({
      error: 'registration_completion_required',
      provider: 'github',
      redirect: '/dashboard',
      resolved_email: 'verified@example.com',
      invitation_required: false,
    })
    apiPostMock.mockResolvedValue({
      data: {
        access_token: 'token-2',
      },
    })

    const wrapper = mount(OAuthCallbackView)
    await vi.dynamicImportSettled()

    const emailInput = wrapper.find('input[type="email"]')
    expect(emailInput.exists()).toBe(true)
    expect((emailInput.element as HTMLInputElement).value).toBe('verified@example.com')
    expect(emailInput.attributes('readonly')).toBeDefined()
    expect(emailInput.attributes('disabled')).toBeDefined()

    const passwordInputs = wrapper.findAll('input[type="password"]')
    await passwordInputs[0].setValue('secret-456')
    await passwordInputs[1].setValue('secret-456')
    await wrapper.findAll('button').at(0)?.trigger('click')

    expect(apiPostMock).toHaveBeenCalledWith('/auth/oauth/github/complete-registration', {
      password: 'secret-456',
    })
    expect(apiPostMock.mock.calls[0][1]).not.toHaveProperty('email')
    expect(setTokenMock).toHaveBeenCalledWith('token-2')
  })
})
