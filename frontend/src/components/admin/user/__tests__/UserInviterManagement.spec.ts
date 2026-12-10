import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UserCreateModal from '../UserCreateModal.vue'
import UserInviterModal from '../UserInviterModal.vue'

const mocks = vi.hoisted(() => ({
  create: vi.fn(),
  getInviter: vi.fn(),
  setInviter: vi.fn(),
  lookupUsers: vi.fn(),
  showError: vi.fn(),
  showSuccess: vi.fn(),
}))

vi.mock('@/api/admin', () => ({ adminAPI: { users: mocks } }))
vi.mock('@/api/admin/affiliates', () => ({ affiliatesAPI: { lookupUsers: mocks.lookupUsers } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => mocks }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...(await importOriginal<typeof import('vue-i18n')>()),
  useI18n: () => ({ t: (key: string, values?: { email?: string }) => values?.email ?? key }),
}))
vi.mock('@/composables/useStepUp', () => ({
  useStepUp: () => ({ run: (callback: () => Promise<unknown>) => callback() }),
  isStepUpBlocked: () => false,
  isStepUpCancelled: () => false,
  stepUpBlockReason: () => undefined,
}))

enableAutoUnmount(afterEach)
const stubs = {
  BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
  TotpStepUpDialog: true,
}

const user = { id: 90, email: 'user@example.invalid' }
const first = { id: 1, email: 'first@example.invalid', username: 'first' }
const second = { id: 2, email: 'second@example.invalid', username: 'second' }
const third = { id: 3, email: 'third@example.invalid', username: 'third' }
const accountInput = '[aria-label="admin.users.inviter.account"]'
const lookupButton = '[data-test="lookup-inviter"]'
const saveButton = '[data-test="save-user-inviter"]'

beforeEach(() => {
  vi.resetAllMocks()
  mocks.getInviter.mockResolvedValue(first)
  mocks.create.mockResolvedValue(user)
})

describe('admin inviter management', () => {
  it('selects an inviter by referral code when creating a regular user', async () => {
    mocks.lookupUsers.mockResolvedValue([second])
    const wrapper = mount(UserCreateModal, { props: { show: true }, global: { stubs } })
    await wrapper.get('input[type="email"]').setValue(user.email)
    await wrapper.get('input[required][type="text"]').setValue('example-password')
    await wrapper.get('[aria-label="admin.users.inviter.lookupMethod"]').setValue('inviter_code')
    await wrapper.get('input[aria-label="admin.users.inviter.code"]').setValue(' SECOND_REFERRAL ')
    await wrapper.get(lookupButton).trigger('click')
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    await flushPromises()

    expect(mocks.lookupUsers).toHaveBeenCalledWith('SECOND_REFERRAL', 'inviter_code')
    expect(mocks.create).toHaveBeenCalledWith(expect.objectContaining({ email: user.email, inviter_id: second.id }))
  })

  it('ignores an old lookup and does not submit while the latest input is unconfirmed', async () => {
    let resolveLookup!: (result: typeof first[]) => void
    mocks.lookupUsers.mockReturnValue(new Promise<typeof first[]>(resolve => { resolveLookup = resolve }))
    const wrapper = mount(UserCreateModal, { props: { show: true }, global: { stubs } })
    await wrapper.get(accountInput).setValue(String(first.id))
    await wrapper.get(lookupButton).trigger('click')
    await wrapper.get(accountInput).setValue(String(second.id))
    resolveLookup([first])
    await flushPromises()
    await wrapper.get('form').trigger('submit')

    expect(wrapper.text()).not.toContain(first.email)
    expect(mocks.create).not.toHaveBeenCalled()
    expect(mocks.showError).toHaveBeenCalledWith('admin.users.inviter.confirmSelection')
  })

  it('distinguishes a rejected create form from an unconfirmed result', async () => {
    mocks.lookupUsers.mockResolvedValue([second])
    mocks.create.mockRejectedValueOnce({ status: 400, reason: 'INVALID_CREATE_USER_WITH_INVITER' })
      .mockRejectedValueOnce({ status: 400, reason: 'INVITED_USER_PASSWORD_TOO_LONG' })
      .mockRejectedValueOnce({ status: 502 })
    const wrapper = mount(UserCreateModal, { props: { show: true }, global: { stubs } })
    await wrapper.get(accountInput).setValue(String(second.id))
    await wrapper.get(lookupButton).trigger('click')
    await flushPromises()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.showError).toHaveBeenLastCalledWith('admin.users.inviter.createInvalidInput')

    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.showError).toHaveBeenLastCalledWith('admin.users.inviter.createPasswordTooLong')

    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(mocks.showError).toHaveBeenLastCalledWith('admin.users.inviter.createUnknown')
  })

  it('uses the previous save response for another change without reloading, and removes only explicitly', async () => {
    mocks.lookupUsers.mockResolvedValueOnce([second]).mockResolvedValueOnce([third]).mockResolvedValueOnce([first])
    mocks.setInviter.mockResolvedValueOnce(second).mockResolvedValueOnce(third).mockResolvedValueOnce(null)
    const wrapper = mount(UserInviterModal, { props: { user }, global: { stubs } })
    await flushPromises()
    for (const candidate of [second, third]) {
      await wrapper.get(accountInput).setValue(String(candidate.id))
      await wrapper.get(lookupButton).trigger('click')
      await flushPromises()
      await wrapper.get(saveButton).trigger('click')
      await flushPromises()
      expect(wrapper.get('[data-test="current-inviter"]').text()).toBe(candidate.email)
    }
    await wrapper.get(accountInput).setValue(String(first.id))
    await wrapper.get(lookupButton).trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="clear-inviter-selection"]').trigger('click')
    expect(wrapper.get(saveButton).attributes()).toHaveProperty('disabled')

    await wrapper.get('[data-test="remove-user-inviter"]').trigger('click')
    await wrapper.get(saveButton).trigger('click')
    await flushPromises()
    expect(mocks.getInviter).toHaveBeenCalledTimes(1)
    expect(mocks.setInviter.mock.calls).toEqual([
      [user.id, first.id, second.id],
      [user.id, second.id, third.id],
      [user.id, third.id, 0],
    ])
    expect(wrapper.get('[data-test="current-inviter"]').text()).toBe('admin.users.inviter.unbound')
  })

  it('allows retry after a rollback but requires a reload after an unknown outcome', async () => {
    mocks.lookupUsers.mockResolvedValue([second])
    mocks.setInviter
      .mockRejectedValueOnce({ reason: 'INVITER_CHANGE_ROLLED_BACK' })
      .mockRejectedValueOnce({ status: 502 })
    const wrapper = mount(UserInviterModal, { props: { user }, global: { stubs } })
    await flushPromises()
    await wrapper.get(accountInput).setValue(String(second.id))
    await wrapper.get(lookupButton).trigger('click')
    await flushPromises()
    await wrapper.get(saveButton).trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('admin.users.inviter.saveRolledBack')
    expect(wrapper.get(saveButton).attributes()).not.toHaveProperty('disabled')

    await wrapper.get(saveButton).trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe('admin.users.inviter.saveUnknown')
    expect(wrapper.get(saveButton).attributes()).toHaveProperty('disabled')
    mocks.getInviter.mockResolvedValueOnce(second)
    await wrapper.get('[data-test="reload-user-inviter"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-test="current-inviter"]').text()).toBe(second.email)
  })

  it('blocks Escape during saving and ignores the save after leaving the dialog', async () => {
    mocks.lookupUsers.mockResolvedValue([second])
    let resolveSave!: (inviter: typeof second) => void
    mocks.setInviter.mockReturnValue(new Promise<typeof second>(resolve => { resolveSave = resolve }))
    const wrapper = mount(UserInviterModal, { props: { user }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get(accountInput).setValue(String(second.id))
    await wrapper.get(lookupButton).trigger('click')
    await flushPromises()
    await wrapper.get(saveButton).trigger('click')
    document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(wrapper.emitted('close')).toBeUndefined()

    wrapper.unmount()
    mocks.getInviter.mockResolvedValueOnce(third)
    const next = mount(UserInviterModal, { props: { user: { ...user, id: 91 } }, global: { stubs } })
    await flushPromises()
    resolveSave(second)
    await flushPromises()
    expect(next.get('[data-test="current-inviter"]').text()).toBe(third.email)
    expect(mocks.showSuccess).not.toHaveBeenCalled()
  })
})
