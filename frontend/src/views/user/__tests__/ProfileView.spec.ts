import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, reactive } from 'vue'
import ProfileView from '@/views/user/ProfileView.vue'
import type { CheckinDetails } from '@/api/checkin'

const {
  fetchPublicSettingsMock,
  refreshUserMock,
  authState
} = vi.hoisted(() => ({
  fetchPublicSettingsMock: vi.fn(),
  refreshUserMock: vi.fn(),
  authState: {
    user: null as Record<string, unknown> | null,
    refreshUser: vi.fn()
  }
}))

const { getCheckin, getHistory, replace } = vi.hoisted(() => ({ getCheckin: vi.fn(), getHistory: vi.fn(), replace: vi.fn() }))
const reactiveAuth = reactive(authState)
const route = reactive({ query: {} as Record<string,string> })
vi.mock('vue-router', () => ({ RouterLink: { template: '<a><slot /></a>' }, useRoute: () => route, useRouter: () => ({ replace }) }))
vi.mock('@/api/checkin', () => ({ checkinAPI: { get: getCheckin, records: vi.fn() } }))
vi.mock('@/api/redeem', () => ({ redeemAPI: { getHistory } }))
vi.mock('@/stores/auth', () => ({
  useAuthStore: () => reactiveAuth
}))

const profileSettings = reactive({
  partner_customer: false,
  enterprise_opening_enabled: undefined as boolean | undefined
})
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    cachedPublicSettings: profileSettings,
    fetchPublicSettings: fetchPublicSettingsMock
  })
}))

vi.mock('@/utils/format', () => ({
  formatDate: () => 'April 2026'
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key, locale: { value: 'en' }
    })
  }
})


function checkinDetail(status: CheckinDetails['status']): CheckinDetails {
  return {enabled:true,status,today:'2026-11-28',seconds_until_reset:3600,registered_month:'2026-11',needs_captcha:false,needs_email:false,today_amount:status==='done'?.2:null,stats:{total_days:0,total_amount:0,streak:0},month:'2026-11',month_amount:0,records:[]}
}
const shellStubs = { AccountDetails:true, AppLayout:{template:'<div><slot name="header-actions"/><slot/></div>'},ProfileInfoCard:{template:'<div><slot/><slot name="balance-actions"/></div>'},ProfilePasswordForm:true,ProfileTotpCard:true,ProfilePasskeyCard:true,ProfileBalanceNotifyCard:true,UserDashboardCheckin:true,Icon:true }

enableAutoUnmount(afterEach)

describe('ProfileView', () => {
  beforeEach(() => {
    profileSettings.partner_customer = false
    profileSettings.enterprise_opening_enabled = undefined
    route.query = {}
    replace.mockReset().mockImplementation(({query}) => { route.query = query; return Promise.resolve() })
    getCheckin.mockReset().mockResolvedValue({enabled:false})
    getHistory.mockReset().mockResolvedValue({items:[]})
    refreshUserMock.mockReset()
    fetchPublicSettingsMock.mockReset()
    refreshUserMock.mockResolvedValue(undefined)
    authState.refreshUser = refreshUserMock
    authState.user = {
      id: 1,
      username: 'alice',
      email: 'alice@example.com',
      role: 'user',
      balance: 10,
      concurrency: 2,
      status: 'active',
      allowed_groups: null,
      balance_notify_enabled: true,
      balance_notify_threshold: null,
      balance_notify_extra_emails: [],
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-20T00:00:00Z'
    }
    fetchPublicSettingsMock.mockResolvedValue({
      contact_info: '',
      balance_low_notify_enabled: false,
      balance_low_notify_threshold: 0,
      linuxdo_oauth_enabled: true,
      wechat_oauth_enabled: true,
      wechat_oauth_open_enabled: true,
      wechat_oauth_mp_enabled: false,
      oidc_oauth_enabled: true,
      oidc_oauth_provider_name: 'OIDC'
    })
  })

  it('shows enterprise opening only when enabled, including direct profile links', async () => {
    route.query = { tab: 'enterprise' }
    const wrapper = mount(ProfileView, { global: { stubs: { ...shellStubs, OpenEnterprise: true } } })
    await flushPromises()
    const hasTab = () => wrapper.findAll('[role=tab]').some(tab => tab.text() === 'enterprise.account')
    expect(hasTab()).toBe(false)
    expect(wrapper.find('open-enterprise-stub').exists()).toBe(false)

    profileSettings.enterprise_opening_enabled = true
    await flushPromises()
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('enterprise.account')
    expect(wrapper.find('open-enterprise-stub').exists()).toBe(true)

    profileSettings.enterprise_opening_enabled = false
    await flushPromises()
    expect(hasTab()).toBe(false)
    expect(wrapper.find('open-enterprise-stub').exists()).toBe(false)
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('profile.redesign.account')
  })

  it('keeps the enterprise tab for the owner to switch back', async () => {
    profileSettings.enterprise_opening_enabled = false
    reactiveAuth.user = { ...reactiveAuth.user, enterprise_id: 1, enterprise_role: 'owner' }
    route.query = { tab: 'enterprise' }
    const wrapper = mount(ProfileView, { global: { stubs: shellStubs } })
    await flushPromises()
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('enterprise.account')
    expect(wrapper.text()).toContain('profile.redesign.checkin')
    expect(wrapper.text()).toContain('profile.redesign.recharge')
    expect(getCheckin).toHaveBeenCalledOnce()
  })

  it.each(['admin', 'member'])('redirects %s from old tabs without fetching check-in or recharge data', async role => {
    profileSettings.enterprise_opening_enabled = true
    reactiveAuth.user = { ...reactiveAuth.user, enterprise_id: 2, enterprise_role: role }
    route.query = { tab: 'recharge' }
    const wrapper = mount(ProfileView, { global: { stubs: shellStubs } })
    await flushPromises()
    expect(wrapper.text()).not.toContain('enterprise.account')
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('profile.redesign.account')
    expect(wrapper.text()).not.toContain('profile.redesign.recharge')
    await wrapper.get('[role=tab]:last-child').trigger('click')
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('profile.redesign.security')
    expect(wrapper.find('profile-password-form-stub').exists()).toBe(true)
    expect(wrapper.find('profile-totp-card-stub').exists()).toBe(true)
    expect(wrapper.find('profile-passkey-card-stub').exists()).toBe(true)
    expect(getCheckin).not.toHaveBeenCalled()
    expect(getHistory).not.toHaveBeenCalled()
    route.query = { tab: 'checkin' }
    await flushPromises()
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toBe('profile.redesign.account')
  })

  it('allows the customer to manage their password without loading main records', async () => {
    profileSettings.partner_customer = true
    route.query = { tab: 'security' }
    const w = mount(ProfileView, { global: { stubs: shellStubs } })
    await flushPromises()
    expect(w.get('.profile-security').isVisible()).toBe(true)
    expect(getCheckin).not.toHaveBeenCalled()
    expect(getHistory).not.toHaveBeenCalled()
    expect(fetchPublicSettingsMock).not.toHaveBeenCalled()
  })

  it('renders the simplified single-column profile shell without separate stat cards', async () => {
    const wrapper = mount(ProfileView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          StatCard: { template: '<div class="stat-card" />' },
          ProfileInfoCard: { template: '<div data-testid="profile-info-card"><slot /><slot name="balance-actions" /></div>' },
          ProfileBalanceNotifyCard: { template: '<div data-testid="profile-balance-notify-card" />' },
          ProfilePasswordForm: { template: '<div data-testid="profile-password-form" />' },
          ProfileTotpCard: { template: '<div data-testid="profile-totp-card" />' },
          ProfilePasskeyCard: true, UserDashboardCheckin: true,
          Icon: true
        }
      }
    })

    await flushPromises()

    expect(wrapper.findAll('.stat-card')).toHaveLength(0)
    expect(wrapper.find('[data-testid="profile-balance-notify-card"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="profile-shell"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="profile-shell"]').html()).toContain('profile-info-card')
    expect(wrapper.get('[data-testid="profile-shell"]').html()).toContain('profile-password-form')
    expect(wrapper.get('[data-testid="profile-shell"]').html()).toContain('profile-totp-card')
  })

  it('shows only the original balance notification card when enabled globally, with a missing preference off', async () => {
    delete authState.user!.balance_notify_enabled
    fetchPublicSettingsMock.mockResolvedValue({ balance_low_notify_enabled: true, balance_low_notify_threshold: 5 })
    const wrapper = mount(ProfileView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          ProfileInfoCard: { template: '<div><slot /><slot name="balance-actions" /></div>' },
          ProfilePasswordForm: true,
          ProfileTotpCard: true,
          ProfilePasskeyCard: true, UserDashboardCheckin: true,
          ProfileBalanceNotifyCard: { props: ['enabled'], template: '<div data-testid="profile-balance-notify-card" :data-enabled="enabled" />' },
          Icon: true
        }
      }
    })
    await flushPromises()
    expect(wrapper.get('[data-testid="profile-balance-notify-card"]').attributes('data-enabled')).toBe('false')
  })

  it('waits for settings before resolving notify and preserves a click made before status loads', async () => {
    let resolveSettings!: (value: unknown) => void
    fetchPublicSettingsMock.mockReturnValue(new Promise(resolve => { resolveSettings = resolve }))
    route.query = {tab:'notify'}
    const wrapper = mount(ProfileView, {global:{stubs:{AppLayout:{template:'<div><slot name="header-actions"/><slot/></div>'},ProfileInfoCard:{template:'<div><slot/><slot name="balance-actions"/></div>'},ProfilePasswordForm:true,ProfileTotpCard:true,ProfilePasskeyCard:true,ProfileBalanceNotifyCard:true,UserDashboardCheckin:true,Icon:true}}})
    await flushPromises()
    expect(getHistory).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[role=tab][aria-selected=true]').exists()).toBe(false)
    resolveSettings({balance_low_notify_enabled:true})
    await flushPromises()
    expect(wrapper.get('[role=tab][aria-selected=true]').text()).toContain('profile.redesign.notify')
    expect(replace).not.toHaveBeenCalled()
    await wrapper.findAll('[role=tab]')[2].trigger('click')
    expect(replace).toHaveBeenLastCalledWith({query:{tab:'account'}})
    expect(getCheckin).toHaveBeenCalledTimes(1)
    expect(getHistory).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('selects a clicked tab while the initial status is still loading', async () => {
    let resolve!: (value: CheckinDetails) => void
    getCheckin.mockReturnValueOnce(new Promise(r => { resolve=r }))
    const w=mount(ProfileView,{global:{stubs:shellStubs}})
    await flushPromises()
    await w.findAll('[role=tab]')[3].trigger('click')
    resolve(checkinDetail('available'));await flushPromises()
    expect(w.get('[role=tab][aria-selected=true]').text()).toBe('profile.redesign.security')
    expect(getCheckin).toHaveBeenCalledTimes(1)
  })
  it('defaults to recharge only when disabled, and retains mounted security components', async () => {
    const securityMount = vi.fn()
    const w = mount(ProfileView, { global: { stubs: { ...shellStubs, ProfileTotpCard: { mounted: securityMount, template: '<div />' } } } })
    await flushPromises()
    expect(w.get('[role=tab][aria-selected=true]').text()).toContain('profile.redesign.recharge')
    expect(w.find('[data-testid=profile-checkin-header]').exists()).toBe(false)
    await w.findAll('[role=tab]')[3].trigger('click')
    await w.findAll('[role=tab]')[0].trigger('click')
    await w.findAll('[role=tab]')[3].trigger('click')
    await flushPromises()
    expect(securityMount).toHaveBeenCalledTimes(1)
    expect(getCheckin).toHaveBeenCalledTimes(1)
    expect(getHistory).toHaveBeenCalledTimes(1)
  })
  it('selects check-in on initial failure and responds to the binding link route', async () => {
    getCheckin.mockRejectedValueOnce(new Error('offline'))
    const w = mount(ProfileView, { global: { stubs: shellStubs } })
    await flushPromises()
    expect(w.get('[role=tab][aria-selected=true]').text()).toBe('profile.redesign.checkin')
    route.query = { tab: 'account' }
    await flushPromises()
    expect(w.get('[role=tab][aria-selected=true]').text()).toBe('profile.redesign.account')
    expect(getCheckin).toHaveBeenCalledTimes(1)
  })
  it('opens a completed check-in tab without requesting status again', async () => {
    getCheckin.mockResolvedValue(checkinDetail('done'))
    route.query={tab:'account'}
    const fromHeader = vi.fn()
    const card = defineComponent({setup(_, {expose}) { expose({fromHeader,actionBusy:false});return ()=>null }})
    const w=mount(ProfileView,{global:{stubs:{...shellStubs,UserDashboardCheckin:card}}})
    await flushPromises()
    await w.get('[data-testid=profile-checkin-header]').trigger('click');await flushPromises()
    expect(w.get('[role=tab][aria-selected=true]').text()).toBe('profile.redesign.checkin')
    expect(getCheckin).toHaveBeenCalledTimes(1)
    expect(fromHeader).not.toHaveBeenCalled()
  })
  it('waits for an in-flight status then refreshes only a bind_email result after binding', async () => {
    let resolve!: (value: CheckinDetails) => void
    getCheckin.mockReturnValueOnce(new Promise(r => { resolve=r })).mockResolvedValueOnce(checkinDetail('available'))
    reactiveAuth.user = { ...reactiveAuth.user, email_bound:false }
    mount(ProfileView,{global:{stubs:shellStubs}})
    await flushPromises()
    reactiveAuth.user = { ...reactiveAuth.user, email_bound:true }
    await flushPromises()
    expect(getCheckin).toHaveBeenCalledTimes(1)
    resolve(checkinDetail('bind_email'));await flushPromises()
    expect(getCheckin).toHaveBeenCalledTimes(2)
  })
  it.each(['available','done','too_new','unavailable'] as const)('does not reload %s when email becomes bound', async status => {
    getCheckin.mockResolvedValue(checkinDetail(status))
    reactiveAuth.user = { ...reactiveAuth.user, email_bound:false }
    mount(ProfileView,{global:{stubs:shellStubs}})
    await flushPromises()
    reactiveAuth.user = { ...reactiveAuth.user, email_bound:true }
    await flushPromises()
    expect(getCheckin).toHaveBeenCalledTimes(1)
  })

})
