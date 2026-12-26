import { flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import LoginView from '@/views/auth/LoginView.vue'

const { getPublicSettingsMock, pushMock } = vi.hoisted(() => ({
  getPublicSettingsMock: vi.fn(),
  pushMock: vi.fn()
}))

const publicSettings = {
  registration_enabled: true,
  turnstile_enabled: false,
  turnstile_site_key: '',
  tencent_captcha_enabled: false,
  tencent_captcha_app_id: '',
  aliyun_captcha_enabled: false,
  aliyun_captcha_scene_id: '',
  aliyun_captcha_prefix: '',
  linuxdo_oauth_enabled: false,
  dingtalk_oauth_enabled: false,
  wechat_oauth_enabled: false,
  backend_mode_enabled: false,
  oidc_oauth_enabled: false,
  oidc_oauth_provider_name: 'OIDC',
  github_oauth_enabled: false,
  google_oauth_enabled: false,
  password_reset_enabled: false,
  passkey_enabled: false,
  login_agreement_enabled: false,
  login_agreement_documents: []
}

const query: { redirect?: string } = {}
vi.mock('vue-router', () => ({
  useRouter: () => ({
    push: pushMock,
    currentRoute: { value: { query } }
  })
}))

vi.mock('vue-i18n', () => ({
  createI18n: () => ({
    global: {
      t: (key: string) => key
    }
  }),
  useI18n: () => ({
    t: (key: string) => key
  })
}))

vi.mock('@/stores', () => ({
  useAuthStore: () => ({
    login: vi.fn(),
    loginWithPasskey: vi.fn(),
    login2FA: vi.fn()
  }),
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showWarning: vi.fn()
  })
}))

vi.mock('@/api/auth', () => ({
  buildOAuthLoginStartURL: vi.fn(),
  getPublicSettings: (...args: unknown[]) => getPublicSettingsMock(...args),
  isTotp2FARequired: vi.fn(() => false),
  isWeChatWebOAuthEnabled: vi.fn(() => false),
  startOAuthLogin: vi.fn()
}))

function mountLogin() {
  return mount(LoginView, {
    global: {
      stubs: {
        AuthLayout: { template: '<div><slot /><slot name="footer" /></div>' },
        DingTalkOAuthSection: true,
        EmailOAuthButtons: true,
        Icon: true,
        LinuxDoOAuthSection: true,
        LoginAgreementPrompt: true,
        OidcOAuthSection: true,
        RouterLink: RouterLinkStub,
        TotpLoginModal: true,
        TurnstileWidget: true,
        WechatOAuthSection: true,
        transition: false
      }
    }
  })
}

describe('LoginView registration entry', () => {
  beforeEach(() => {
    getPublicSettingsMock.mockReset()
    pushMock.mockReset()
    getPublicSettingsMock.mockResolvedValue(publicSettings)
  })

  it('passes the assistant return path to registration and password login', async () => {
    query.redirect = '/auto-connect'
    try {
      const wrapper = mountLogin()
      await flushPromises()
      const link = wrapper.findAllComponents(RouterLinkStub).find(a => a.text().includes('auth.signUp'))
      expect(link?.props('to')).toEqual({ path: '/register', query: { redirect: '/auto-connect' } })
      await wrapper.get('#email').setValue('test@example.com')
      await wrapper.get('#password').setValue('example-password')
      await wrapper.get('form').trigger('submit')
      await flushPromises()
      expect(pushMock).toHaveBeenCalledWith('/auto-connect')
      wrapper.unmount()
    } finally { delete query.redirect }
  })

  it('shows the registration entry when registration is enabled', async () => {
    const wrapper = mountLogin()
    await flushPromises()

    expect(wrapper.text()).toContain('auth.signUp')
  })

  it('hides the registration entry when registration is disabled', async () => {
    getPublicSettingsMock.mockResolvedValueOnce({
      ...publicSettings,
      registration_enabled: false
    })

    const wrapper = mountLogin()
    await flushPromises()

    expect(wrapper.text()).not.toContain('auth.signUp')
  })
})

describe('LoginView password reset entry', () => {
  beforeEach(() => {
    getPublicSettingsMock.mockReset()
  })

  it.each([
    [true, false, true],
    [false, false, false],
    [true, true, false]
  ])(
    'password reset %s and backend mode %s shows entry: %s',
    async (passwordResetEnabled, backendModeEnabled, visible) => {
      getPublicSettingsMock.mockResolvedValue({
        ...publicSettings,
        email_verify_enabled: false,
        password_reset_enabled: passwordResetEnabled,
        backend_mode_enabled: backendModeEnabled
      })

      const wrapper = mountLogin()
      await flushPromises()

      expect(wrapper.text().includes('auth.forgotPassword')).toBe(visible)
    }
  )
})

describe('LoginView site contact', () => {
  it('leaves the title free of contact and promotion for an empty site', async () => {
    getPublicSettingsMock.mockReset().mockResolvedValue({ ...publicSettings, site_brand: null, contact_info: 'private text' })
    const wrapper = mountLogin()
    await flushPromises()
    expect(wrapper.find('[data-testid="qq-inline"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('private text')
    wrapper.unmount()
  })

  it('uses a WeChat-only contact without a QQ image, join target or copy action', async () => {
    getPublicSettingsMock.mockReset().mockResolvedValue({
      ...publicSettings, site_brand: { kind: 'wechat', qr_url: '/site/qr.png', welcome: 'Site support' }
    })
    const wrapper = mountLogin()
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
