import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import RegisterView from '@/views/auth/RegisterView.vue'

const {
  getPublicSettingsMock,
  registerMock,
  showErrorMock,
  pushMock,
  verifyActionMock,
  appStoreMock
} = vi.hoisted(() => ({
  getPublicSettingsMock: vi.fn(),
  registerMock: vi.fn(),
  showErrorMock: vi.fn(),
  pushMock: vi.fn(),
  verifyActionMock: vi.fn(),
  appStoreMock: {
    cachedPublicSettings: null as { promo_code_enabled?: boolean } | null,
    showError: (...args: unknown[]) => showErrorMock(...args),
    showSuccess: vi.fn(),
    showWarning: vi.fn()
  }
}))

const publicSettings = {
  registration_enabled: true,
  email_verify_enabled: false,
  promo_code_enabled: false,
  invitation_code_enabled: false,
  affiliate_enabled: true,
  turnstile_enabled: true,
  turnstile_site_key: 'site-key',
  site_name: 'Sub2API',
  registration_email_suffix_whitelist: [],
  linuxdo_oauth_enabled: false,
  wechat_oauth_enabled: false,
  oidc_oauth_enabled: false,
  github_oauth_enabled: false,
  google_oauth_enabled: false
}

const query: { redirect?: string } = {}
const invite = vi.hoisted(() => ({ code: '', check: vi.fn() }))
vi.mock('@/features/enterprise/api', () => ({ enterprise: { check: invite.check } }))
vi.mock('vue-router', () => ({
  useRouter: () => ({ push: pushMock }),
  useRoute: () => ({ query, hash: invite.code })
}))

vi.mock('vue-i18n', () => ({
  createI18n: () => ({
    global: {
      t: (key: string) => key
    }
  }),
  useI18n: () => ({
    t: (key: string) =>
      key === 'auth.emailDomainRegistrationLimit'
        ? '该邮箱域名无法注册新账户。请使用主流邮箱注册；如需使用企业邮箱，请联系客服添加域名白名单。'
        : key,
    locale: { value: 'en' }
  })
}))

vi.mock('@/stores', () => ({
  useAuthStore: () => ({ register: (...args: unknown[]) => registerMock(...args) }),
  useAppStore: () => appStoreMock
}))

vi.mock('@/api/auth', async () => {
  const actual = await vi.importActual<typeof import('@/api/auth')>('@/api/auth')
  return {
    ...actual,
    getPublicSettings: (...args: unknown[]) => getPublicSettingsMock(...args)
  }
})

function mountRegister() {
  return mount(RegisterView, {
    global: {
      stubs: {
        AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
        Icon: true,
        TurnstileWidget: {
          template: '<div data-testid="turnstile-widget" />',
          methods: { verifyAction: verifyActionMock, reset: vi.fn() }
        },
        LoginAgreementPrompt: true,
        EmailOAuthButtons: true,
        LinuxDoOAuthSection: true,
        WechatOAuthSection: true,
        OidcOAuthSection: true,
        RouterLink: true,
        transition: false
      }
    }
  })
}

describe('RegisterView', () => {
  beforeEach(() => {
    getPublicSettingsMock.mockReset()
    registerMock.mockReset()
    invite.code = ''
    invite.check.mockReset()
    showErrorMock.mockReset()
    appStoreMock.showSuccess.mockReset()
    pushMock.mockReset()
    verifyActionMock.mockReset()
    appStoreMock.cachedPublicSettings = null
    sessionStorage.removeItem('register_data')
    verifyActionMock.mockResolvedValue({ token: 'ticket', randstr: 'randstr' })
    getPublicSettingsMock.mockResolvedValue(publicSettings)
    registerMock.mockResolvedValue({})
  })

  it.each([true, false])('keeps only the helper return path through registration (email=%s)', async verify => {
    query.redirect = '/auto-connect'
    try {
      getPublicSettingsMock.mockResolvedValue({ ...publicSettings, turnstile_enabled: false, email_verify_enabled: verify })
      const wrapper = mountRegister()
      await flushPromises()
      await wrapper.get('#email').setValue('test@example.com')
      await wrapper.get('#password').setValue('example-password')
      await wrapper.get('#confirmPassword').setValue('example-password')
      await wrapper.get('form').trigger('submit.prevent')
      await flushPromises()
      expect(pushMock).toHaveBeenCalledWith(verify ? '/email-verify' : '/auto-connect')
      if (verify) expect(JSON.parse(sessionStorage.getItem('register_data')!).pending_redirect).toBe('/auto-connect')
      wrapper.unmount()
    } finally { delete query.redirect }
  })

  it.each([true, false])('keeps the enterprise invitation when email verification is %s', async verify => {
    invite.code = '#enterprise=fixture'
    invite.check.mockResolvedValue({ name: 'Example company' })
    getPublicSettingsMock.mockResolvedValue({ ...publicSettings, email_verify_enabled: verify, turnstile_enabled: false, google_oauth_enabled: true, promo_code_enabled: true })
    const wrapper = mountRegister()
    await flushPromises()
    expect(invite.check).toHaveBeenCalledWith('fixture')
    expect(wrapper.find('#promo_code').exists()).toBe(false)
    expect(wrapper.find('#affiliate_code').exists()).toBe(false)
    await wrapper.get('#email').setValue('test@example.com')
    await wrapper.get('#password').setValue('example-password')
    await wrapper.get('#confirmPassword').setValue('example-password')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    const data = verify ? JSON.parse(sessionStorage.getItem('register_data')!) : registerMock.mock.calls[0][0]
    expect(data.enterprise_invitation).toBe('fixture')
    expect(data.aff_code).toBeUndefined()
    wrapper.unmount()
  })

  it('does not fall back to personal registration when the enterprise invitation is invalid', async () => {
    invite.code = '#enterprise=invalid'
    invite.check.mockRejectedValue({ reason: 'ENTERPRISE_INVITATION_INVALID' })
    const wrapper = mountRegister()
    await flushPromises()
    expect(wrapper.text()).toContain('enterprise.invalidLink')
    expect(wrapper.find('form').exists()).toBe(false)
    wrapper.unmount()
  })

  it('does not flash the promo-code field before disabled settings finish loading', async () => {
    let resolveSettings!: (settings: typeof publicSettings) => void
    getPublicSettingsMock.mockReturnValueOnce(
      new Promise<typeof publicSettings>((resolve) => {
        resolveSettings = resolve
      })
    )

    const wrapper = mountRegister()

    expect(wrapper.find('#promo_code').exists()).toBe(false)

    resolveSettings(publicSettings)
    await flushPromises()

    expect(wrapper.find('#promo_code').exists()).toBe(false)
  })

  it('uses injected public settings to show an enabled promo-code field on first render', () => {
    appStoreMock.cachedPublicSettings = { promo_code_enabled: true }
    getPublicSettingsMock.mockReturnValueOnce(new Promise(() => {}))

    const wrapper = mountRegister()

    expect(wrapper.find('#promo_code').exists()).toBe(true)
  })

  it.each([
    ['', 'auth.confirmPasswordRequired'],
    ['different-password', 'auth.passwordsDoNotMatch']
  ])('blocks invalid confirmation %j before captcha and allows correction', async (confirmation, error) => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      turnstile_enabled: false,
      tencent_captcha_enabled: true,
      tencent_captcha_app_id: 'app-id'
    })
    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('user@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue(confirmation)
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(showErrorMock).toHaveBeenCalledWith(error)
    expect(wrapper.get('#confirmPassword').classes()).toContain('input-error')
    expect(registerMock).not.toHaveBeenCalled()
    expect(verifyActionMock).not.toHaveBeenCalled()
    expect(pushMock).not.toHaveBeenCalled()
    expect(sessionStorage.getItem('register_data')).toBeNull()

    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(wrapper.get('#confirmPassword').classes()).not.toContain('input-error')
    expect(verifyActionMock).toHaveBeenCalledOnce()
    expect(registerMock).toHaveBeenCalledWith({
      email: 'user@example.com',
      password: 'secret-123',
      turnstile_token: undefined,
      tencent_captcha_ticket: 'ticket',
      tencent_captcha_randstr: 'randstr',
      promo_code: undefined,
      invitation_code: undefined
    })
    expect(pushMock).toHaveBeenCalledWith('/dashboard')
  })

  it('requires matching confirmation before storing only the registration fields for email verification', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      turnstile_enabled: false,
      email_verify_enabled: true
    })
    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('user@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('different-password')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(sessionStorage.getItem('register_data')).toBeNull()
    expect(pushMock).not.toHaveBeenCalled()

    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(JSON.parse(sessionStorage.getItem('register_data')!)).toEqual({
      email: 'user@example.com',
      password: 'secret-123'
    })
    expect(pushMock).toHaveBeenCalledWith('/email-verify')
    expect(registerMock).not.toHaveBeenCalled()
  })

  it('opens email verification without adding a human challenge for email-only registration', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      captcha_scene_policy: { provider: 'tencent', register: false, login: true, forgot_password: false },
      tencent_captcha_app_id: 'app-id'
    })
    registerMock.mockRejectedValueOnce({ reason: 'REGISTRATION_EMAIL_VERIFICATION_REQUIRED' })
    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('user@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(wrapper.find('[data-testid="registration-turnstile"]').exists()).toBe(false)
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(registerMock).toHaveBeenCalledOnce()
    expect(verifyActionMock).not.toHaveBeenCalled()
    expect(JSON.parse(sessionStorage.getItem('register_data')!)).toMatchObject({ registration_verification_mode: 'email' })
    expect(pushMock).toHaveBeenCalledWith('/email-verify')
    wrapper.unmount()
  })

  it('completes a captcha-only registration in the original form without visiting email verification', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      captcha_scene_policy: { provider: 'tencent', register: false, login: true, forgot_password: false },
      tencent_captcha_app_id: 'app-id'
    })
    registerMock.mockRejectedValueOnce({ reason: 'REGISTRATION_CAPTCHA_REQUIRED' })
    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('user@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(wrapper.find('[data-testid="registration-turnstile"]').exists()).toBe(true)
    expect(pushMock).not.toHaveBeenCalled()
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(registerMock).toHaveBeenCalledTimes(2)
    expect(registerMock).toHaveBeenLastCalledWith(expect.objectContaining({ tencent_captcha_ticket: 'ticket', tencent_captcha_randstr: 'randstr' }))
    expect(pushMock).not.toHaveBeenCalledWith('/email-verify')
    expect(sessionStorage.getItem('register_data')).toBeNull()
    wrapper.unmount()
  })

  it.each([false, true])('continues a rejected registration with a fresh send proof (global register captcha=%s)', async (globalCaptcha) => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      captcha_scene_policy: { provider: 'tencent', register: globalCaptcha, login: true, forgot_password: false },
      tencent_captcha_app_id: 'app-id'
    })
    registerMock.mockRejectedValueOnce({ reason: 'REGISTRATION_VERIFICATION_REQUIRED' })
    if (globalCaptcha) verifyActionMock.mockResolvedValueOnce({ token: 'first-ticket', randstr: 'first-rand' })
    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('user@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(registerMock).toHaveBeenCalledOnce()
    expect(showErrorMock).toHaveBeenCalledWith('auth.errors.REGISTRATION_VERIFICATION_REQUIRED')
    expect(wrapper.find('[data-testid="registration-turnstile"]').exists()).toBe(true)
    expect(verifyActionMock).toHaveBeenCalledTimes(globalCaptcha ? 1 : 0)
    if (globalCaptcha) {
      expect(registerMock).toHaveBeenCalledWith(expect.objectContaining({
        tencent_captcha_ticket: 'first-ticket', tencent_captcha_randstr: 'first-rand'
      }))
    }
    expect(pushMock).not.toHaveBeenCalled()

    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(registerMock).toHaveBeenCalledOnce()
    expect(verifyActionMock).toHaveBeenCalledTimes(globalCaptcha ? 2 : 1)
    expect(JSON.parse(sessionStorage.getItem('register_data')!)).toMatchObject({
      email: 'user@example.com', password: 'secret-123',
      registration_verification_required: true,
      tencent_captcha_ticket: 'ticket', tencent_captcha_randstr: 'randstr'
    })
    expect(pushMock).toHaveBeenCalledWith('/email-verify')
    expect(getPublicSettingsMock).toHaveBeenCalledOnce()
    wrapper.unmount()
  })

  it('keeps the optional affiliate invitation field before Turnstile', async () => {
    const wrapper = mountRegister()
    await flushPromises()

    const invitationField = wrapper.get('[data-testid="affiliate-invitation-field"]')
    const turnstile = wrapper.get('[data-testid="registration-turnstile"]')

    expect(invitationField.get('input').attributes('id')).toBe('affiliate_code')
    expect(invitationField.text()).toContain('common.optional')
    expect(
      invitationField.element.compareDocumentPosition(turnstile.element) &
        Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
  })

  it('uses the mandatory invitation field without duplicating the affiliate field', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      invitation_code_enabled: true
    })

    const wrapper = mountRegister()
    await flushPromises()

    expect(wrapper.find('[data-testid="affiliate-invitation-field"]').exists()).toBe(false)
    expect(wrapper.get('#invitation_code').exists()).toBe(true)
  })

  it('submits a non-whitelist email domain so the backend can enforce its registration quota', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      turnstile_enabled: false,
      registration_email_suffix_whitelist: ['allowed.com'],
      registration_email_domain_quota_enabled: true
    })

    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('first@custom.example')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(registerMock).toHaveBeenCalledWith(
      expect.objectContaining({ email: 'first@custom.example' })
    )
    expect(showErrorMock).not.toHaveBeenCalled()
  })

  it('shows the localized registration domain quota message returned by the backend', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      turnstile_enabled: false,
      registration_email_suffix_whitelist: ['allowed.com'],
      registration_email_domain_quota_enabled: true
    })
    registerMock.mockRejectedValueOnce({
      reason: 'EMAIL_DOMAIN_REGISTRATION_LIMIT',
      message: 'raw backend message'
    })

    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('second@custom.example')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(showErrorMock).toHaveBeenCalledWith(
      '该邮箱域名无法注册新账户。请使用主流邮箱注册；如需使用企业邮箱，请联系客服添加域名白名单。'
    )
  })

  it('shows localized IP registration rejection without successful login', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      turnstile_enabled: false,
      registration_email_suffix_whitelist: ['allowed.com'],
      registration_email_domain_quota_enabled: true
    })
    registerMock.mockRejectedValueOnce({
      reason: 'REGISTRATION_IP_BLOCKED',
      message: 'raw backend message'
    })

    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('second@custom.example')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(showErrorMock).toHaveBeenCalledWith(
      'auth.errors.REGISTRATION_IP_BLOCKED'
    )
    expect(registerMock).toHaveBeenCalledOnce()
    expect(appStoreMock.showSuccess).not.toHaveBeenCalled()
    expect(pushMock).not.toHaveBeenCalled()
    expect(sessionStorage.getItem('register_data')).toBeNull()
  })

  // 域名限量注册开关默认关闭：恢复 PR5423 之前的客户端白名单预检，非白名单域名不发起注册请求。
  it('rejects a non-whitelist email domain locally when the domain quota switch is disabled', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      turnstile_enabled: false,
      registration_email_suffix_whitelist: ['allowed.com']
    })

    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('first@custom.example')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(registerMock).not.toHaveBeenCalled()
    // 校验失败通过 validationToastMessage watcher 弹 toast
    expect(showErrorMock).toHaveBeenCalledWith('auth.emailSuffixNotAllowedWithAllowed')
    expect(wrapper.get('#email').classes()).toContain('input-error')
  })

  it('still submits whitelisted email domains when the domain quota switch is disabled', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      turnstile_enabled: false,
      registration_email_suffix_whitelist: ['allowed.com']
    })

    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('user@allowed.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()

    expect(registerMock).toHaveBeenCalledWith(
      expect.objectContaining({ email: 'user@allowed.com' })
    )
    expect(showErrorMock).not.toHaveBeenCalled()
  })
  it('keeps ordinary registration navigation and errors independent of retired guide storage', async () => {
    getPublicSettingsMock.mockResolvedValue({ ...publicSettings, turnstile_enabled: false })
    registerMock.mockResolvedValue({ id: 42, role: 'user' })
    sessionStorage.removeItem('s2o:registration:v1')
    sessionStorage.setItem('s2o:visit-suppressed:v1', '1')
    sessionStorage.setItem('s2o:progress:v1', 'old progress')
    const wrapper = mountRegister()
    await flushPromises()
    await wrapper.get('#email').setValue('guide@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(sessionStorage.getItem('s2o:registration:v1')).toBeNull()
    expect(pushMock).toHaveBeenCalledWith('/dashboard')
    expect(appStoreMock.showSuccess).toHaveBeenCalled()
    expect(sessionStorage.getItem('s2o:visit-suppressed:v1')).toBe('1')
    expect(sessionStorage.getItem('s2o:progress:v1')).toBe('old progress')
    registerMock.mockRejectedValueOnce(new Error('registration rejected'))
    pushMock.mockReset()
    appStoreMock.showSuccess.mockClear()
    await wrapper.get('form').trigger('submit.prevent')
    await flushPromises()
    expect(sessionStorage.getItem('s2o:registration:v1')).toBeNull()
    expect(pushMock).not.toHaveBeenCalled()
    expect(showErrorMock).toHaveBeenCalled()
    expect(appStoreMock.showSuccess).not.toHaveBeenCalled()
    expect(sessionStorage.getItem('s2o:visit-suppressed:v1')).toBe('1')
    expect(sessionStorage.getItem('s2o:progress:v1')).toBe('old progress')
    sessionStorage.removeItem('s2o:visit-suppressed:v1')
    sessionStorage.removeItem('s2o:progress:v1')
    wrapper.unmount()
  })

  it('keeps successful signup navigation when optional browser storage is unavailable', async () => {
    getPublicSettingsMock.mockResolvedValue({ ...publicSettings, turnstile_enabled: false })
    registerMock.mockResolvedValue({ id: 42, role: 'user' })
    const wrapper = mountRegister(); await flushPromises()
    await wrapper.get('#email').setValue('guide@example.com')
    await wrapper.get('#password').setValue('secret-123')
    await wrapper.get('#confirmPassword').setValue('secret-123')
    const storage = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new DOMException('Denied') })
    try {
      await wrapper.get('form').trigger('submit.prevent'); await flushPromises()
      expect(pushMock).toHaveBeenCalledWith('/dashboard')
      expect(appStoreMock.showSuccess).toHaveBeenCalled()
    } finally { storage.mockRestore(); wrapper.unmount() }
  })

})

describe('RegisterView site contact', () => {
  it('leaves the title free of contact and promotion for an empty site', async () => {
    getPublicSettingsMock.mockReset().mockResolvedValue({ ...publicSettings, site_brand: null, contact_info: 'private text' })
    const wrapper = mountRegister()
    await flushPromises()
    expect(wrapper.find('[data-testid="qq-inline"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('private text')
    wrapper.unmount()
  })

  it('uses a WeChat-only contact without a QQ image, join target or copy action', async () => {
    getPublicSettingsMock.mockReset().mockResolvedValue({
      ...publicSettings, site_brand: { kind: 'wechat', qr_url: '/site/qr.png', welcome: 'Site support' }
    })
    const wrapper = mountRegister()
    await flushPromises()
    const row = wrapper.get('[data-testid="qq-inline"]')
    expect(row.text()).toContain('Site support')
    expect(row.find('img').exists()).toBe(false)
    expect(row.find('[data-testid="qq-link"]').exists()).toBe(false)
    expect(row.find('[data-testid="qq-copy"]').exists()).toBe(false)
    await row.get('[data-testid="qq-scan"]').trigger('click')
    await flushPromises()
    expect(document.querySelector('[data-testid="qq-qr-image"]')?.getAttribute('src')).toBe('/site/qr.png')
    wrapper.unmount()
  })
})
