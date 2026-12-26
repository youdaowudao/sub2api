import { defineComponent, h } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import EmailVerifyView from '@/views/auth/EmailVerifyView.vue'

const {
  pushMock,
  showSuccessMock,
  showErrorMock,
  registerMock,
  setTokenMock,
  setPendingAuthSessionMock,
  clearPendingAuthSessionMock,
  getPublicSettingsMock,
  sendVerifyCodeMock,
  sendPendingOAuthVerifyCodeMock,
  persistOAuthTokenContextMock,
  apiClientPostMock,
  authStoreState,
  createTurnstileResetMock,
  verifyActionMock,
} = vi.hoisted(() => ({
  pushMock: vi.fn(),
  showSuccessMock: vi.fn(),
  showErrorMock: vi.fn(),
  registerMock: vi.fn(),
  setTokenMock: vi.fn(),
  setPendingAuthSessionMock: vi.fn(),
  clearPendingAuthSessionMock: vi.fn(),
  getPublicSettingsMock: vi.fn(),
  sendVerifyCodeMock: vi.fn(),
  sendPendingOAuthVerifyCodeMock: vi.fn(),
  persistOAuthTokenContextMock: vi.fn(),
  apiClientPostMock: vi.fn(),
  createTurnstileResetMock: vi.fn(),
  verifyActionMock: vi.fn(),
  authStoreState: {
    pendingAuthSession: null as null | {
      token: string
      token_field: 'pending_auth_token' | 'pending_oauth_token'
      provider: string
      redirect?: string
      adoption_required?: boolean
      suggested_display_name?: string
      suggested_avatar_url?: string
    }
  },
}))

vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: pushMock,
  }),
}))

vi.mock('vue-i18n', () => ({
  createI18n: () => ({
    global: {
      t: (key: string) => key,
    },
  }),
  useI18n: () => ({
    t: (key: string, params?: Record<string, string | number>) => {
      if (key === 'auth.accountCreatedSuccess') {
        return `Account created for ${params?.siteName ?? 'Sub2API'}`
      }
      if (key === 'auth.emailDomainRegistrationLimit') {
        return '该邮箱域名无法注册新账户。请使用主流邮箱注册；如需使用企业邮箱，请联系客服添加域名白名单。'
      }
      return key
    },
    locale: { value: 'en' },
  }),
}))

vi.mock('@/stores', () => ({
  useAuthStore: () => ({
    pendingAuthSession: authStoreState.pendingAuthSession,
    register: (...args: any[]) => registerMock(...args),
    setToken: (...args: any[]) => setTokenMock(...args),
    setPendingAuthSession: (...args: any[]) => setPendingAuthSessionMock(...args),
    clearPendingAuthSession: (...args: any[]) => clearPendingAuthSessionMock(...args),
  }),
  useAppStore: () => ({
    showSuccess: (...args: any[]) => showSuccessMock(...args),
    showError: (...args: any[]) => showErrorMock(...args),
  }),
}))

vi.mock('@/api/auth', async () => {
  const actual = await vi.importActual<typeof import('@/api/auth')>('@/api/auth')
  return {
    ...actual,
    getPublicSettings: (...args: any[]) => getPublicSettingsMock(...args),
    sendVerifyCode: (...args: any[]) => sendVerifyCodeMock(...args),
    sendPendingOAuthVerifyCode: (...args: any[]) => sendPendingOAuthVerifyCodeMock(...args),
    persistOAuthTokenContext: (...args: any[]) => persistOAuthTokenContextMock(...args),
  }
})

vi.mock('@/api/client', () => ({
  apiClient: {
    post: (...args: any[]) => apiClientPostMock(...args),
  },
}))

describe('EmailVerifyView', () => {
  beforeEach(() => {
    pushMock.mockReset()
    showSuccessMock.mockReset()
    showErrorMock.mockReset()
    registerMock.mockReset()
    setTokenMock.mockReset()
    setPendingAuthSessionMock.mockReset()
    clearPendingAuthSessionMock.mockReset()
    getPublicSettingsMock.mockReset()
    sendVerifyCodeMock.mockReset()
    sendPendingOAuthVerifyCodeMock.mockReset()
    persistOAuthTokenContextMock.mockReset()
    apiClientPostMock.mockReset()
    createTurnstileResetMock.mockReset()
    verifyActionMock.mockReset()
    authStoreState.pendingAuthSession = null
    sessionStorage.clear()
    localStorage.clear()

    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: [],
    })
    sendVerifyCodeMock.mockResolvedValue({ countdown: 60 })
    sendPendingOAuthVerifyCodeMock.mockResolvedValue({ countdown: 60 })
    setTokenMock.mockResolvedValue({})
  })

  it.each([true, false])('keeps the invitation independent of an old OAuth session (back=%s)', async back => {
    authStoreState.pendingAuthSession = { token: 'pending-fixture', token_field: 'pending_auth_token', provider: 'github' }
    sessionStorage.setItem('register_data', JSON.stringify({
      email: 'test@example.com', password: 'example-password', enterprise_invitation: 'fixture', enterprise_name: 'Company'
    }))
    registerMock.mockResolvedValueOnce({ id: 7 })
    const wrapper = mount(EmailVerifyView, { global: { stubs: {
      AuthLayout: { template: '<div><slot /><footer><slot name="footer" /></footer></div>' },
      Icon: true, TurnstileWidget: true, transition: false
    } } })
    await flushPromises()
    expect(sendVerifyCodeMock).toHaveBeenCalledOnce()
    expect(sendPendingOAuthVerifyCodeMock).not.toHaveBeenCalled()
    if (back) {
      await wrapper.get('footer button').trigger('click')
      expect(pushMock).toHaveBeenCalledWith('/register#enterprise=fixture')
    } else {
      await wrapper.get('#code').setValue('123456')
      await wrapper.get('form').trigger('submit.prevent')
      await flushPromises()
      expect(registerMock).toHaveBeenCalledWith(expect.objectContaining({ enterprise_invitation: 'fixture', verify_code: '123456' }))
    }
    wrapper.unmount()
  })

  it.each([true, false])('preserves the helper return when verifying or going back (back=%s)', async back => {
    sessionStorage.setItem('register_data', JSON.stringify({
      email: 'test@example.com', password: 'example-password', pending_redirect: '/auto-connect'
    }))
    registerMock.mockResolvedValueOnce({ id: 7 })
    const wrapper = mount(EmailVerifyView, { global: { stubs: {
      AuthLayout: { template: '<div><slot /><footer><slot name="footer" /></footer></div>' },
      Icon: true, TurnstileWidget: true, transition: false
    } } })
    await flushPromises()
    if (back) {
      await wrapper.get('footer button').trigger('click')
      expect(pushMock).toHaveBeenCalledWith({ path: '/register', query: { redirect: '/auto-connect' } })
    } else {
      await wrapper.get('#code').setValue('123456')
      await wrapper.get('form').trigger('submit.prevent')
      await flushPromises()
      expect(pushMock).toHaveBeenCalledWith('/auto-connect')
    }
    expect(sessionStorage.getItem('register_data')).toBeNull()
    wrapper.unmount()
  })

  it('keeps an issued email code when registration adds a human challenge', async () => {
    getPublicSettingsMock.mockResolvedValue({
      captcha_scene_policy: { provider: 'tencent', register: false, login: true, forgot_password: false },
      tencent_captcha_app_id: 'fixture-app',
      registration_email_suffix_whitelist: []
    })
    sendVerifyCodeMock.mockResolvedValue({ countdown: 0 })
    registerMock.mockRejectedValueOnce({ reason: 'REGISTRATION_VERIFICATION_REQUIRED' }).mockResolvedValueOnce({ id: 1 })
    verifyActionMock.mockResolvedValue({ token: 'fresh-ticket', randstr: 'rand' })
    sessionStorage.setItem('register_data', JSON.stringify({
      email: 'fresh@example.com', password: 'secret-123', registration_verification_mode: 'email'
    }))
    const captcha = defineComponent({
      setup(_, { expose }) {
        expose({ verifyAction: verifyActionMock, reset: createTurnstileResetMock })
        return () => h('div')
      }
    })
    const wrapper = mount(EmailVerifyView, {
      global: { stubs: { AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' }, Icon: true, TurnstileWidget: captcha, transition: false } }
    })
    await flushPromises()
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect((wrapper.get('#code').element as HTMLInputElement).value).toBe('123456')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(sendVerifyCodeMock).toHaveBeenCalledOnce()
    expect(registerMock).toHaveBeenLastCalledWith(expect.objectContaining({
      verify_code: '123456', tencent_captcha_ticket: 'fresh-ticket', tencent_captcha_randstr: 'rand'
    }))
    expect(pushMock).toHaveBeenCalledWith('/dashboard')
    wrapper.unmount()
  })

  it.each(['send', 'submit'])('continues after risk verification is required during %s without reusing a ticket', async (stage) => {
    getPublicSettingsMock.mockResolvedValue({
      captcha_scene_policy: { provider: 'tencent', register: false, login: true, forgot_password: false },
      tencent_captcha_app_id: 'fixture-app',
      registration_email_suffix_whitelist: []
    })
    sendVerifyCodeMock.mockResolvedValue({ countdown: 0 })
    if (stage === 'send') {
      sendVerifyCodeMock.mockRejectedValueOnce({ reason: 'REGISTRATION_VERIFICATION_REQUIRED' })
    } else {
      registerMock.mockRejectedValueOnce({ reason: 'REGISTRATION_VERIFICATION_REQUIRED' })
    }
    registerMock.mockResolvedValue({ id: 1 })
    verifyActionMock.mockResolvedValue({ token: 'new-ticket', randstr: 'rand' })
    sessionStorage.setItem('register_data', JSON.stringify({
      email: 'fresh@example.com', password: 'secret-123',
      invitation_code: 'invite', promo_code: 'promo', aff_code: 'aff'
    }))
    const CaptchaChallengeStub = defineComponent({
      setup(_, { expose }) {
        expose({ verifyAction: verifyActionMock, reset: createTurnstileResetMock })
        return () => h('div')
      }
    })
    const wrapper = mount(EmailVerifyView, {
      global: { stubs: {
        AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
        Icon: true, TurnstileWidget: CaptchaChallengeStub, transition: false
      } }
    })
    await flushPromises()
    if (stage === 'submit') {
      await wrapper.get('#code').setValue('123456')
      await wrapper.get('form').trigger('submit.prevent')
      await flushPromises()
    }
    expect(showErrorMock).toHaveBeenCalledWith('auth.errors.REGISTRATION_VERIFICATION_REQUIRED')
    expect(pushMock).not.toHaveBeenCalled()
    await wrapper.findAll('button').find(button => button.text() === (stage === 'submit' ? 'auth.clickToResend' : 'auth.resendCode'))!.trigger('click')
    await flushPromises()
    expect(sendVerifyCodeMock).toHaveBeenLastCalledWith(expect.objectContaining({
      email: 'fresh@example.com', tencent_captcha_ticket: 'new-ticket', tencent_captcha_randstr: 'rand'
    }))
    await wrapper.get('#code').setValue('654321')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(registerMock).toHaveBeenLastCalledWith(expect.objectContaining({
      email: 'fresh@example.com', password: 'secret-123', verify_code: '654321',
      invitation_code: 'invite', promo_code: 'promo', aff_code: 'aff',
      tencent_captcha_ticket: undefined
    }))
    expect(verifyActionMock).toHaveBeenCalledOnce()
    expect(pushMock).toHaveBeenCalledWith('/dashboard')
    wrapper.unmount()
  })

  it.each([false, true])('does not acquire a third challenge at final ordinary registration (global email=%s)', async (globalEmail) => {
    getPublicSettingsMock.mockResolvedValue({
      email_verify_enabled: globalEmail,
      captcha_scene_policy: { provider: 'tencent', register: true, login: true, forgot_password: false },
      tencent_captcha_app_id: 'fixture-app', registration_email_suffix_whitelist: []
    })
    sessionStorage.setItem('register_data', JSON.stringify({
      email: 'fresh@example.com', password: 'secret-123', registration_verification_required: true,
      tencent_captcha_ticket: 'send-ticket', tencent_captcha_randstr: 'send-rand'
    }))
    registerMock.mockResolvedValue({ id: 1 })
    verifyActionMock.mockResolvedValue({ token: 'create-ticket', randstr: 'create-rand' })
    const CaptchaChallengeStub = defineComponent({
      setup(_, { expose }) {
        expose({ verifyAction: verifyActionMock, reset: createTurnstileResetMock })
        return () => h('div')
      }
    })
    const wrapper = mount(EmailVerifyView, { global: { stubs: {
      AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
      Icon: true, TurnstileWidget: CaptchaChallengeStub, transition: false
    } } })
    await flushPromises()
    expect(sendVerifyCodeMock).toHaveBeenCalledWith(expect.objectContaining({
      tencent_captcha_ticket: 'send-ticket', tencent_captcha_randstr: 'send-rand'
    }))
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(registerMock).toHaveBeenCalledWith(expect.objectContaining({
      verify_code: '123456', tencent_captcha_ticket: undefined, tencent_captcha_randstr: undefined
    }))
    expect(verifyActionMock).not.toHaveBeenCalled()
    expect(pushMock).toHaveBeenCalledWith('/dashboard')
    wrapper.unmount()
  })

  it('obtains a fresh final challenge only when ordinary registration still requires it', async () => {
    getPublicSettingsMock.mockResolvedValue({
      email_verify_enabled: false,
      captcha_scene_policy: { provider: 'tencent', register: true, login: true, forgot_password: false },
      tencent_captcha_app_id: 'fixture-app', registration_email_suffix_whitelist: []
    })
    sessionStorage.setItem('register_data', JSON.stringify({
      email: 'fresh@example.com', password: 'secret-123', registration_verification_required: true,
      tencent_captcha_ticket: 'send-ticket', tencent_captcha_randstr: 'send-rand'
    }))
    registerMock.mockRejectedValueOnce({ reason: 'TENCENT_CAPTCHA_VERIFICATION_FAILED' }).mockResolvedValueOnce({ id: 1 })
    verifyActionMock.mockResolvedValue({ token: 'create-ticket', randstr: 'create-rand' })
    const CaptchaChallengeStub = defineComponent({
      setup(_, { expose }) {
        expose({ verifyAction: verifyActionMock, reset: createTurnstileResetMock })
        return () => h('div')
      }
    })
    const wrapper = mount(EmailVerifyView, { global: { stubs: {
      AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
      Icon: true, TurnstileWidget: CaptchaChallengeStub, transition: false
    } } })
    await flushPromises()
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(registerMock).toHaveBeenNthCalledWith(1, expect.objectContaining({
      verify_code: '123456', tencent_captcha_ticket: undefined
    }))
    expect(verifyActionMock).not.toHaveBeenCalled()
    expect(pushMock).not.toHaveBeenCalled()
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(registerMock).toHaveBeenNthCalledWith(2, expect.objectContaining({
      verify_code: '123456', tencent_captcha_ticket: 'create-ticket', tencent_captcha_randstr: 'create-rand'
    }))
    expect(verifyActionMock).toHaveBeenCalledOnce()
    expect(pushMock).toHaveBeenCalledWith('/dashboard')
    wrapper.unmount()
  })

  it('acquires a fresh Tencent proof for each resend action', async () => {
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      tencent_captcha_enabled: true,
      tencent_captcha_app_id: 'tencent-app-id',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: [],
    })
    sendVerifyCodeMock.mockResolvedValue({ countdown: 0 })
    verifyActionMock
      .mockResolvedValueOnce({ token: 'ticket-1', randstr: '@rand-1' })
      .mockResolvedValueOnce({ token: 'ticket-2', randstr: '@rand-2' })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
        tencent_captcha_ticket: 'initial-ticket',
        tencent_captcha_randstr: '@initial-rand',
      })
    )

    const CaptchaChallengeStub = defineComponent({
      setup(_, { expose }) {
        expose({ verifyAction: verifyActionMock, reset: createTurnstileResetMock })
        return () => h('div')
      },
    })
    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: CaptchaChallengeStub,
          transition: false,
        },
      },
    })

    await flushPromises()
    const resendButton = () => wrapper.findAll('button').find((button) =>
      button.text().includes('auth.clickToResend')
    )!

    await resendButton().trigger('click')
    await flushPromises()
    await resendButton().trigger('click')
    await flushPromises()

    expect(verifyActionMock).toHaveBeenCalledTimes(2)
    expect(sendVerifyCodeMock).toHaveBeenNthCalledWith(2, expect.objectContaining({
      tencent_captcha_ticket: 'ticket-1',
      tencent_captcha_randstr: '@rand-1',
    }))
    expect(sendVerifyCodeMock).toHaveBeenNthCalledWith(3, expect.objectContaining({
      tencent_captcha_ticket: 'ticket-2',
      tencent_captcha_randstr: '@rand-2',
    }))
  })

  it('uses the pending oauth verify-code endpoint when register data carries a pending auth session', async () => {
    authStoreState.pendingAuthSession = {
      token: 'pending-token-1',
      token_field: 'pending_auth_token',
      provider: 'wechat',
      redirect: '/profile',
    }
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
      })
    )

    mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(sendPendingOAuthVerifyCodeMock).toHaveBeenCalledWith({
      email: 'fresh@example.com',
      pending_auth_token: 'pending-token-1',
    })
    expect(sendVerifyCodeMock).not.toHaveBeenCalled()
  })

  it('requires a fresh captcha proof after the initial send-code request fails', async () => {
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: true,
      turnstile_site_key: 'site-key',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: [],
    })
    sendVerifyCodeMock.mockRejectedValue(new Error('send failed'))
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
        turnstile_token: 'initial-proof',
      })
    )

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: {
            template: '<button data-testid="resend-captcha" @click="$emit(\'verify\', \'fresh-proof\')">verify</button>',
          },
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(sendVerifyCodeMock).toHaveBeenCalledWith(expect.objectContaining({
      turnstile_token: 'initial-proof',
    }))
    expect(wrapper.find('[data-testid="resend-captcha"]').exists()).toBe(true)
  })

  it('skips the registration email suffix whitelist for pending oauth verification', async () => {
    authStoreState.pendingAuthSession = {
      token: 'pending-token-2',
      token_field: 'pending_auth_token',
      provider: 'oidc',
      redirect: '/profile',
    }
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
      })
    )

    mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(sendPendingOAuthVerifyCodeMock).toHaveBeenCalledWith({
      email: 'fresh@example.com',
      pending_auth_token: 'pending-token-2',
    })
    expect(showErrorMock).not.toHaveBeenCalled()
  })

  it('sends a verification code for a non-whitelist email domain', async () => {
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
      registration_email_domain_quota_enabled: true,
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'first@custom.example',
        password: 'secret-123',
      })
    )

    mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(sendVerifyCodeMock).toHaveBeenCalledWith(
      expect.objectContaining({ email: 'first@custom.example' })
    )
    expect(showErrorMock).not.toHaveBeenCalled()
  })

  it('shows the localized domain quota message when sending a verification code is rejected', async () => {
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
      registration_email_domain_quota_enabled: true,
    })
    sendVerifyCodeMock.mockRejectedValueOnce({
      reason: 'EMAIL_DOMAIN_REGISTRATION_LIMIT',
      message: 'raw backend message',
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'second@custom.example',
        password: 'secret-123',
      })
    )

    mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(showErrorMock).toHaveBeenLastCalledWith(
      '该邮箱域名无法注册新账户。请使用主流邮箱注册；如需使用企业邮箱，请联系客服添加域名白名单。'
    )
  })

  it('shows the localized domain quota message when verified registration is rejected', async () => {
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
      registration_email_domain_quota_enabled: true,
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'second@custom.example',
        password: 'secret-123',
      })
    )
    registerMock.mockRejectedValueOnce({
      reason: 'EMAIL_DOMAIN_REGISTRATION_LIMIT',
      message: 'raw backend message',
    })

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(registerMock).toHaveBeenCalled()
    expect(showErrorMock).toHaveBeenLastCalledWith(
      '该邮箱域名无法注册新账户。请使用主流邮箱注册；如需使用企业邮箱，请联系客服添加域名白名单。'
    )
  })

  it('shows localized IP registration rejection without successful login', async () => {
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
      registration_email_domain_quota_enabled: true,
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'second@custom.example',
        password: 'secret-123',
      })
    )
    registerMock.mockRejectedValueOnce({
      reason: 'REGISTRATION_IP_BLOCKED',
      message: 'raw backend message',
    })

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(registerMock).toHaveBeenCalled()
    expect(showErrorMock).toHaveBeenLastCalledWith(
      'auth.errors.REGISTRATION_IP_BLOCKED'
    )
    expect(showSuccessMock).not.toHaveBeenCalled()
    expect(pushMock).not.toHaveBeenCalled()
    expect(setTokenMock).not.toHaveBeenCalled()
    expect(setPendingAuthSessionMock).not.toHaveBeenCalled()
    expect(persistOAuthTokenContextMock).not.toHaveBeenCalled()
  })

  // 域名限量注册开关默认关闭：恢复 PR5423 之前的客户端白名单预检，非白名单域名不发送验证码。
  it('blocks sending a verification code for a non-whitelist email domain when the quota switch is disabled', async () => {
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'first@custom.example',
        password: 'secret-123',
      })
    )

    mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(sendVerifyCodeMock).not.toHaveBeenCalled()
    expect(showErrorMock).toHaveBeenCalledWith('auth.emailSuffixNotAllowedWithAllowed')
  })

  it('uses the pending oauth verify-code endpoint when auth store only carries the pending provider', async () => {
    authStoreState.pendingAuthSession = {
      token: '',
      token_field: 'pending_oauth_token',
      provider: 'oidc',
      redirect: '/profile',
    }
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
      })
    )

    mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(sendPendingOAuthVerifyCodeMock).toHaveBeenCalledWith({
      email: 'fresh@example.com',
      pending_oauth_token: undefined,
    })
    expect(sendVerifyCodeMock).not.toHaveBeenCalled()
    expect(showErrorMock).not.toHaveBeenCalled()
  })

  it('returns to the oauth callback flow when pending send-code detects an existing account email', async () => {
    authStoreState.pendingAuthSession = {
      token: '',
      token_field: 'pending_oauth_token',
      provider: 'oidc',
      redirect: '/profile/security',
    }
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
    })
    sendPendingOAuthVerifyCodeMock.mockResolvedValue({
      auth_result: 'pending_session',
      provider: 'oidc',
      redirect: '/profile/security',
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
      })
    )

    mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(setPendingAuthSessionMock).toHaveBeenCalledWith({
      token: '',
      token_field: 'pending_oauth_token',
      provider: 'oidc',
      redirect: '/profile/security',
    })
    expect(pushMock).toHaveBeenCalledWith('/auth/oidc/callback')
    expect(showErrorMock).not.toHaveBeenCalled()
  })

  it('submits pending auth account creation when session storage has no pending metadata but auth store does', async () => {
    authStoreState.pendingAuthSession = {
      token: 'pending-token-1',
      token_field: 'pending_auth_token',
      provider: 'wechat',
      redirect: '/profile',
    }
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
        aff_code: 'AFF123',
      })
    )
    apiClientPostMock.mockResolvedValue({
      data: {
        access_token: 'oauth-access-token',
        refresh_token: 'oauth-refresh-token',
        expires_in: 3600,
        token_type: 'Bearer',
      },
    })

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(apiClientPostMock).toHaveBeenCalledWith('/auth/oauth/pending/create-account', {
      email: 'fresh@example.com',
      password: 'secret-123',
      verify_code: '123456',
      aff_code: 'AFF123',
    })
    expect(persistOAuthTokenContextMock).toHaveBeenCalledWith({
      access_token: 'oauth-access-token',
      refresh_token: 'oauth-refresh-token',
      expires_in: 3600,
      token_type: 'Bearer',
    })
    expect(setTokenMock).toHaveBeenCalledWith('oauth-access-token')
    expect(clearPendingAuthSessionMock).toHaveBeenCalled()
    expect(pushMock).toHaveBeenCalledWith('/profile')
    expect(registerMock).not.toHaveBeenCalled()
    expect(sessionStorage.getItem('s2o:registration:v1')).toBeNull()
  })

  it('requires and submits a fresh turnstile token for pending oauth account creation', async () => {
    authStoreState.pendingAuthSession = {
      token: 'pending-token-3',
      token_field: 'pending_auth_token',
      provider: 'oidc',
      redirect: '/profile',
    }
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: true,
      turnstile_site_key: 'site-key',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
        turnstile_token: 'send-code-token',
      })
    )
    apiClientPostMock.mockResolvedValue({
      data: {
        access_token: 'oauth-access-token',
        refresh_token: 'oauth-refresh-token',
        expires_in: 3600,
        token_type: 'Bearer',
      },
    })

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: {
            template: '<button data-testid="create-turnstile" @click="$emit(\'verify\', \'create-token\')">verify</button>',
            methods: {
              reset: createTurnstileResetMock,
            },
          },
          transition: false,
        },
      },
    })

    await flushPromises()

    expect(sendPendingOAuthVerifyCodeMock).toHaveBeenCalledWith({
      email: 'fresh@example.com',
      pending_auth_token: 'pending-token-3',
      turnstile_token: 'send-code-token',
    })

    await wrapper.get('#code').setValue('123456')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()

    await wrapper.get('[data-testid="create-turnstile"]').trigger('click')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()

    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(apiClientPostMock).toHaveBeenCalledWith('/auth/oauth/pending/create-account', {
      email: 'fresh@example.com',
      password: 'secret-123',
      verify_code: '123456',
      turnstile_token: 'create-token',
    })
    expect(setTokenMock).toHaveBeenCalledWith('oauth-access-token')
  })

  it('resets the pending oauth create-account turnstile after submit failure', async () => {
    authStoreState.pendingAuthSession = {
      token: 'pending-token-4',
      token_field: 'pending_auth_token',
      provider: 'oidc',
      redirect: '/profile',
    }
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: true,
      turnstile_site_key: 'site-key',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
        turnstile_token: 'send-code-token',
      })
    )
    apiClientPostMock.mockRejectedValue(new Error('invalid verify code'))

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: {
            template: '<button data-testid="create-turnstile" @click="$emit(\'verify\', \'create-token\')">verify</button>',
            methods: {
              reset: createTurnstileResetMock,
            },
          },
          transition: false,
        },
      },
    })

    await flushPromises()
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('[data-testid="create-turnstile"]').trigger('click')
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeUndefined()

    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(apiClientPostMock).toHaveBeenCalledWith('/auth/oauth/pending/create-account', {
      email: 'fresh@example.com',
      password: 'secret-123',
      verify_code: '123456',
      turnstile_token: 'create-token',
    })
    expect(createTurnstileResetMock).toHaveBeenCalled()
    expect(wrapper.get('button[type="submit"]').attributes('disabled')).toBeDefined()
  })

  it('returns to the oauth callback flow when pending account creation becomes bind-login', async () => {
    authStoreState.pendingAuthSession = {
      token: '',
      token_field: 'pending_oauth_token',
      provider: 'oidc',
      redirect: '/profile/security',
    }
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: ['allowed.com'],
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'fresh@example.com',
        password: 'secret-123',
      })
    )
    apiClientPostMock.mockResolvedValue({
      data: {
        auth_result: 'pending_session',
        provider: 'oidc',
        step: 'bind_login_required',
        redirect: '/profile/security',
        email: 'fresh@example.com',
      },
    })

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()
    await wrapper.get('#code').setValue('123456')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(apiClientPostMock).toHaveBeenCalledWith('/auth/oauth/pending/create-account', {
      email: 'fresh@example.com',
      password: 'secret-123',
      verify_code: '123456',
    })
    expect(setPendingAuthSessionMock).toHaveBeenCalledWith({
      token: '',
      token_field: 'pending_oauth_token',
      provider: 'oidc',
      redirect: '/profile/security',
    })
    expect(pushMock).toHaveBeenCalledWith('/auth/oidc/callback')
    expect(setTokenMock).not.toHaveBeenCalled()
    expect(persistOAuthTokenContextMock).not.toHaveBeenCalled()
    expect(clearPendingAuthSessionMock).not.toHaveBeenCalled()
    expect(showSuccessMock).not.toHaveBeenCalled()
  })

  it('keeps the normal email registration flow unchanged', async () => {
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'normal@example.com',
        password: 'secret-456',
        promo_code: 'PROMO',
        invitation_code: 'INVITE',
      })
    )
    registerMock.mockResolvedValue({})

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: true,
          transition: false,
        },
      },
    })

    await flushPromises()
    await wrapper.get('#code').setValue('654321')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(registerMock).toHaveBeenCalledWith({
      email: 'normal@example.com',
      password: 'secret-456',
      verify_code: '654321',
      turnstile_token: undefined,
      tencent_captcha_ticket: undefined,
      tencent_captcha_randstr: undefined,
      promo_code: 'PROMO',
      invitation_code: 'INVITE',
    })
    expect(apiClientPostMock).not.toHaveBeenCalled()
    expect(pushMock).toHaveBeenCalledWith('/dashboard')
  })

  it('does not require another Tencent proof for final email registration', async () => {
    getPublicSettingsMock.mockResolvedValue({
      turnstile_enabled: false,
      turnstile_site_key: '',
      tencent_captcha_enabled: true,
      tencent_captcha_app_id: 'tencent-app-id',
      site_name: 'Sub2API',
      registration_email_suffix_whitelist: [],
    })
    sessionStorage.setItem(
      'register_data',
      JSON.stringify({
        email: 'normal@example.com',
        password: 'secret-456',
        tencent_captcha_ticket: 'send-code-ticket',
        tencent_captcha_randstr: '@send-code-rand',
      })
    )
    registerMock.mockResolvedValue({})

    const wrapper = mount(EmailVerifyView, {
      global: {
        stubs: {
          AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
          Icon: true,
          TurnstileWidget: {
            template: '<span />',
            methods: {
              reset: createTurnstileResetMock,
            },
          },
          transition: false,
        },
      },
    })

    await flushPromises()
    expect(sendVerifyCodeMock).toHaveBeenCalledWith(expect.objectContaining({
      tencent_captcha_ticket: 'send-code-ticket',
      tencent_captcha_randstr: '@send-code-rand',
    }))
    expect(JSON.parse(sessionStorage.getItem('register_data') || '{}')).toEqual({
      email: 'normal@example.com',
      password: 'secret-456',
    })

    await wrapper.get('#code').setValue('654321')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(registerMock).toHaveBeenCalledWith(expect.objectContaining({
      email: 'normal@example.com',
      verify_code: '654321',
      tencent_captcha_ticket: undefined,
      tencent_captcha_randstr: undefined,
    }))
  })
  it('keeps email registration navigation and errors independent of retired guide storage', async () => {
    sessionStorage.setItem('s2o:visit-suppressed:v1', '1')
    sessionStorage.setItem('s2o:progress:v1', 'old progress')
    sessionStorage.setItem('register_data', JSON.stringify({ email: 'guide@example.com', password: 'secret-123' }))
    registerMock.mockResolvedValue({ id: 43, role: 'user' })
    const wrapper = mount(EmailVerifyView, { global: { stubs: {
      AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
      Icon: true, TurnstileWidget: true, transition: false
    } } })
    await flushPromises()
    await wrapper.get('#code').setValue('654321')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(sessionStorage.getItem('s2o:registration:v1')).toBeNull()
    expect(pushMock).toHaveBeenCalledWith('/dashboard')
    expect(showSuccessMock).toHaveBeenCalled()
    expect(sessionStorage.getItem('register_data')).toBeNull()
    expect(sessionStorage.getItem('s2o:visit-suppressed:v1')).toBe('1')
    expect(sessionStorage.getItem('s2o:progress:v1')).toBe('old progress')
    pushMock.mockReset()
    showSuccessMock.mockClear()
    registerMock.mockRejectedValueOnce(new Error('invalid code'))
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(sessionStorage.getItem('s2o:registration:v1')).toBeNull()
    expect(pushMock).not.toHaveBeenCalled()
    expect(showErrorMock).toHaveBeenCalled()
    expect(showSuccessMock).not.toHaveBeenCalled()
    expect(sessionStorage.getItem('s2o:visit-suppressed:v1')).toBe('1')
    expect(sessionStorage.getItem('s2o:progress:v1')).toBe('old progress')
    wrapper.unmount()
  })

  it('keeps email signup navigation when optional browser storage is unavailable', async () => {
    sessionStorage.setItem('register_data', JSON.stringify({ email: 'guide@example.com', password: 'secret-123' }))
    registerMock.mockResolvedValue({ id: 43, role: 'user' })
    const wrapper = mount(EmailVerifyView, { global: { stubs: {
      AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' }, Icon: true, TurnstileWidget: true, transition: false
    } } })
    await flushPromises(); await wrapper.get('#code').setValue('654321')
    const storage = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('Denied') })
    try {
      await wrapper.get('form').trigger('submit.prevent'); await flushPromises()
      expect(pushMock).toHaveBeenCalledWith('/dashboard')
      expect(showSuccessMock).toHaveBeenCalled()
    } finally { storage.mockRestore(); wrapper.unmount() }
  })

})
