import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import EnterpriseView from '../EnterpriseView.vue'
import OpenEnterprise from '../OpenEnterprise.vue'
import { enterprisePermissions, canManageMember } from '../permissions'

const api = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
const query = reactive({ tab: 'settings', section: '' })
const router = vi.hoisted(() => ({ replace: vi.fn(), push: vi.fn() }))
const auth = reactive({
  user: { id: 4, enterprise_role: 'owner', enterprise_id: 4 },
  applyEnterpriseIdentity: vi.fn(),
  refreshUser: vi.fn(),
  clearAuth: vi.fn(),
})
vi.mock('@/api/client', () => ({ apiClient: api }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores', () => ({ useAuthStore: () => auth, useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('@/utils/format', () => ({ formatDateTimeToMinute: (value: string) => value }))
vi.mock('@/utils/dashboardMetrics', () => ({ formatBalance: (value: number) => String(value) }))
vi.mock('../MembersPanel.vue', () => ({ default: {} }))
vi.mock('../FinancePanel.vue', () => ({ default: {} }))
vi.mock('../UsagePanel.vue', () => ({ default: {} }))
vi.mock('../LoginPolicy.vue', () => ({ default: {} }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: {} }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: {} }))
vi.mock('vue-router', () => ({ RouterLink: { template: '<a><slot /></a>' }, useRoute: () => ({ query }), useRouter: () => router }))
vi.mock('vue-i18n', async importOriginal => ({ ...await importOriginal<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/utils/profileEmailBound', () => ({ isEmailBound: () => true }))

const global = {
  stubs: {
    I18nT: { props: ['keypath'], template: '<p>{{ keypath }}<slot name="name" /></p>' },
    AppLayout: { template: '<div><slot /></div>' },
    BaseDialog: { props: ['show'], template: '<div v-if="show" role="dialog"><slot /></div>' },
    LoginPolicy: true, FinancePanel: true, UsagePanel: true, MembersPanel: true, RouterLink: true, ConfirmDialog: true,
  },
}

describe('company permissions', () => {
  it('includes all management permissions for the owner and protects the owner from all staff', () => {
    const admin = enterprisePermissions('admin')
    const owner = enterprisePermissions('owner')
    expect(admin.manageCompany).toBe(true)
    expect(owner).toMatchObject({ ...admin, manageAdministrators: true })
    expect(enterprisePermissions('member').manageCompany).toBe(false)
    expect(enterprisePermissions(undefined).manageCompany).toBe(false)
    expect(canManageMember('owner', 'admin')).toBe(true)
    expect(canManageMember('admin', 'admin')).toBe(false)
    expect(canManageMember('admin', 'member')).toBe(true)
    expect(canManageMember('member', 'member')).toBe(false)
    expect(canManageMember('admin', 'owner')).toBe(false)
    expect(canManageMember('owner', 'owner')).toBe(false)
  })
})

describe('company identity switch', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    query.section = ''
    auth.user = { id: 4, enterprise_role: 'owner', enterprise_id: 4 }
    api.get.mockResolvedValue({ data: { name: 'Example', self: { role: 'owner' }, created_at: '2026-01-01' } })
  })

  it('does not overwrite the new company name with a late response from a closed page', async () => {
    let finish!: (value: { data: { name: string } }) => void
    api.get.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const view = mount(EnterpriseView, { global })
    view.unmount()
    auth.user = { id: 8, enterprise_role: 'admin', enterprise_id: 12 }
    finish({ data: { name: 'First company' } })
    await flushPromises()
    expect(auth.user).not.toHaveProperty('enterprise_name')
  })

  it('saves an optional short name separately and lets a manager clear it', async () => {
    api.get.mockResolvedValueOnce({ data: { name: '星河科技有限公司', short_name: '星河', self: { role: 'owner' } } })
    const view = mount(EnterpriseView, { global })
    await flushPromises()
    expect(view.text()).toContain('星河科技有限公司')
    expect(view.text()).toContain('星河')
    await view.findAll('button').find(button => button.text() === 'enterprise.nameChange')!.trigger('click')
    const form = view.get('[role=dialog] form')
    const fields = form.findAll('input')
    expect(fields).toHaveLength(2)
    await fields[1]!.setValue('')
    await form.trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/enterprise/name', { name: '星河科技有限公司', short_name: '' })
    expect(auth.user).toMatchObject({ enterprise_name: '星河科技有限公司', enterprise_short_name: '' })
    view.unmount()
  })

  it('does not offer the switch to a company administrator', async () => {
    auth.user = { id: 8, enterprise_role: 'admin', enterprise_id: 4 }
    api.get.mockResolvedValueOnce({ data: { name: 'Example', self: { role: 'admin' }, created_at: '2026-01-01' } })
    const view = mount(EnterpriseView, { global })
    await flushPromises()
    expect(view.text()).toContain('Example')
    expect(view.text()).toContain('enterprise.nameChange')
    expect(view.text()).not.toContain('enterprise.restorePersonal')
    expect(view.text()).not.toContain('enterprise.accountSettings')
    view.unmount()
  })

  it('lets a company administrator add invoice details from company settings', async () => {
    auth.user = { id: 8, enterprise_role: 'admin', enterprise_id: 4 }
    query.section = 'invoices'
    const profile = { title: '星河科技', tax_id: 'TEST123', email: 'billing@example.test' }
    api.get.mockImplementation(async (path: string) => {
      if (path === '/enterprise/summary') return { data: { name: 'Example', self: { role: 'admin' } } }
      expect(path).toEqual('/payment/enterprise/invoice-profiles')
      return { data: api.put.mock.calls.length ? [{ id: 1, revision: 1, ...profile }] : [] }
    })
    const view = mount(EnterpriseView, { global })
    await flushPromises()
    const add = view.findAll('button').find(button => button.text() === 'enterprise.addProfile')
    expect(add).toBeDefined()
    await add!.trigger('click')
    const form = view.get('form')
    const inputs = form.findAll('input')
    await inputs[0].setValue(profile.title)
    await inputs[1].setValue(profile.tax_id)
    await inputs[2].setValue(profile.email)
    await form.trigger('submit')
    await flushPromises()
    expect(api.put).toHaveBeenCalledWith('/payment/enterprise/invoice-profiles', { id: 0, revision: 0, ...profile })
    expect(view.text()).toContain(profile.title)
    expect(view.text()).toContain('common.edit')
    expect(view.text()).toContain('common.delete')
    view.unmount()
  })

  it('keeps the company on refusal, and only switches the current account on success', async () => {
    const view = mount(OpenEnterprise, { global })
    await flushPromises()
    await view.findAll('button').find(button => button.text() === 'enterprise.restorePersonal')!.trigger('click')
    const dialog = view.get('[role=dialog]')
    expect(dialog.text()).toContain('enterprise.restoreHint')
    api.post.mockRejectedValueOnce({ reason: 'ENTERPRISE_PENDING_BANK', message: 'Pending' })
    await dialog.get('input[type=password]').setValue('fixture-password')
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(dialog.get('[role=alert]').text()).toContain('Pending')
    expect(auth.applyEnterpriseIdentity).not.toHaveBeenCalled()
    api.post.mockResolvedValueOnce({ data: { balance_notify_enabled: false } })
    await dialog.get('input[type=password]').setValue('fixture-password')
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/enterprise/personal', expect.objectContaining({ password: 'fixture-password' }))
    expect(auth.applyEnterpriseIdentity).toHaveBeenCalledWith(4, {
      enterprise_id: undefined, enterprise_role: undefined, balance_notify_enabled: false,
    })
    view.unmount()
  })

  it('keeps the identity unchanged until the challenge has been verified', async () => {
    api.post.mockResolvedValueOnce({ data: { requires_2fa: true, email_code: true, temp_token: 'fixture', user_email_masked: 'a***' } })
    const view = mount(OpenEnterprise, { global })
    await view.findAll('button').find(button => button.text() === 'enterprise.restorePersonal')!.trigger('click')
    const dialog = view.get('[role=dialog]')
    await dialog.get('input[type=password]').setValue('fixture-password')
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(auth.applyEnterpriseIdentity).not.toHaveBeenCalled()
    await dialog.get('input').setValue('123456')
    api.post.mockResolvedValueOnce({ data: { balance_notify_enabled: false } })
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenLastCalledWith('/enterprise/personal', expect.objectContaining({ temp_token: 'fixture', code: '123456' }))
    expect(auth.applyEnterpriseIdentity).toHaveBeenCalledOnce()
    view.unmount()
  })

  it('asks for a fresh sign-in when reopening a company with login verification', async () => {
    auth.user = { id: 4, enterprise_id: 0, enterprise_role: '' }
    api.post.mockResolvedValueOnce({ data: { enterprise_id: 4, enterprise_role: 'owner', login_required: true } })
    const view = mount(OpenEnterprise, { global })
    await view.get('input').setValue('Example')
    await view.findAll('input')[1]!.setValue('  EX  ')
    await view.get('form').trigger('submit')
    const dialog = view.get('[role=dialog]')
    await dialog.get('input').setValue('fixture-password')
    await dialog.get('form').trigger('submit')
    await flushPromises()
    expect(api.post).toHaveBeenCalledWith('/enterprise/open', expect.objectContaining({ name: 'Example', short_name: 'EX' }))
    expect(auth.clearAuth).toHaveBeenCalledOnce()
    expect(router.replace).toHaveBeenCalledWith('/login')
    expect(auth.applyEnterpriseIdentity).not.toHaveBeenCalled()
    view.unmount()
  })
})
