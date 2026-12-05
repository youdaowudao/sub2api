import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { AdminGroup } from '@/types'
import type { GroupTestAttempt, GroupTestComplete } from '@/api/admin/groupTest'
import GroupModelTestModal from '../GroupModelTestModal.vue'
import zhOverview from '@/i18n/locales/zh/admin/overview'
import enOverview from '@/i18n/locales/en/admin/overview'

const mocks = vi.hoisted(() => ({ catalogue: vi.fn(), probe: vi.fn(), translate: vi.fn((key: string) => key) }))
vi.mock('@/api/admin/groupTest', () => ({
  getGroupTestModels: mocks.catalogue,
  testGroupModel: mocks.probe,
  groupTestProtocols: () => ['chat_completions', 'messages']
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: mocks.translate }) }))
enableAutoUnmount(afterEach)
const group = { id: 7, name: 'Test group', platform: 'composite', status: 'active' } as AdminGroup
const attempts: GroupTestAttempt[] = [
  { sequence: 1, group_id: 7, group_name: 'group', account_id: 4, account_name: 'old-account', upstream_model: 'upstream-a', action: 'first', status: 'failed', http_status: 429 },
  { sequence: 2, group_id: 7, group_name: 'group', account_id: 5, account_name: 'new-account', upstream_model: 'upstream-b', action: 'switch', status: 'success', http_status: 200 }
]
function mountModal(value = group) {
  return mount(GroupModelTestModal, {
    props: { group: value },
    global: { stubs: { BaseDialog: { template: '<div><slot /></div>' } } }
  })
}

beforeEach(() => {
  vi.clearAllMocks()
  mocks.translate.mockImplementation((key: string) => key)
  mocks.catalogue.mockResolvedValue({
    protocol: 'chat_completions',
    models: [{ id: 'text-a', testable: true }, { id: 'text-b', testable: true }, { id: 'media', testable: false, reason: 'media' }]
  })
})

describe('GroupModelTestModal', () => {
  it.each([
    { locale: 'zh', messages: zhOverview, expected: '未完成', old: '未完成/路径不完整' },
    { locale: 'en', messages: enOverview, expected: 'Incomplete', old: 'Incomplete / unconfirmed route' }
  ])('shows the actual $locale incomplete label and response reason', async ({ messages, expected, old }) => {
    const translations: Record<string, string> = {
      'admin.groups.modelTest.status.incomplete': messages.groups.modelTest.status.incomplete
    }
    mocks.translate.mockImplementation((key: string) => translations[key] ?? key)
    const error = '上游报告达到输出上限，本次回答未完成。'
    mocks.probe.mockResolvedValue({ status: 'incomplete', elapsed_ms: 100, error })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('input[aria-label="text-b"]').setValue(false)
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    const label = wrapper.findAll('[data-testid="group-test-status"]')[0].text().replace(/\s+/g, ' ').trim()
    expect(label).toBe(`${expected} · 0.1s`)
    expect(wrapper.text()).not.toContain(old)
    expect(wrapper.text()).toContain(error)
    expect(wrapper.text()).not.toContain('admin.groups.modelTest.status.success')
    expect(mocks.probe).toHaveBeenCalledTimes(1)
  })

  it('retries only explicit failures when results include incomplete and inapplicable models', async () => {
    const statuses: Record<string, GroupTestComplete['status']> = {
      bad: 'failure', partial: 'incomplete', blocked: 'not_applicable', good: 'success'
    }
    mocks.catalogue.mockResolvedValue({
      protocol: 'chat_completions', models: Object.keys(statuses).map(id => ({ id, testable: true }))
    })
    mocks.probe.mockImplementation(async (_group: number, model: string, _protocol: string, onAttempt: (item: GroupTestAttempt) => void): Promise<GroupTestComplete> => {
      const status = statuses[model]
      if (status === 'success') onAttempt({ ...attempts[1], sequence: 1, action: 'first', upstream_model: model })
      return { status, elapsed_ms: 10, error: status === 'success' ? undefined : `synthetic ${status}` }
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    expect(mocks.probe).toHaveBeenCalledTimes(4)
    mocks.probe.mockClear()
    const retry = wrapper.findAll('button').find(button => button.text() === 'admin.groups.modelTest.retryFailed')
    expect(retry).toBeDefined()
    await retry?.trigger('click')
    await flushPromises()
    expect(mocks.probe).toHaveBeenCalledTimes(1)
    expect(mocks.probe).toHaveBeenCalledWith(7, 'bad', 'chat_completions', expect.any(Function))
  })

  it('selects concrete text variants only and keeps real failover path', async () => {
    mocks.probe.mockImplementation(async (_group: number, _model: string, _protocol: string, onAttempt: (item: GroupTestAttempt) => void): Promise<GroupTestComplete> => {
      attempts.forEach(onAttempt)
      return { status: 'switch_success', elapsed_ms: 300, account_id: 5, upstream_model: 'upstream-b' }
    })
    const wrapper = mountModal()
    await flushPromises()
    expect(wrapper.get('input[aria-label="text-a"]').element).toHaveProperty('checked', true)
    expect(wrapper.get('input[aria-label="text-b"]').element).toHaveProperty('checked', true)
    expect(wrapper.get('input[aria-label="media"]').attributes('disabled')).toBeDefined()
    expect(mocks.probe).not.toHaveBeenCalled()
    await wrapper.get('input[aria-label="text-b"]').setValue(false)
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    expect(mocks.probe).toHaveBeenCalledTimes(1)
    expect(mocks.probe).toHaveBeenCalledWith(7, 'text-a', 'chat_completions', expect.any(Function))
    expect(wrapper.text()).toContain('admin.groups.modelTest.status.switch_success')
    expect(wrapper.text()).toContain('old-account')
    expect(wrapper.text()).toContain('upstream-a')
    expect(wrapper.text()).toContain('429')
    expect(wrapper.text()).toContain('new-account')
    expect(wrapper.text()).toContain('upstream-b')
  })

  it('stops only queued work; completed first request remains visible', async () => {
    let finish: ((value: GroupTestComplete) => void) | undefined
    mocks.probe.mockImplementation((_a: number, _b: string, _c: string, onAttempt: (item: GroupTestAttempt) => void) => {
      onAttempt(attempts[0])
      return new Promise<GroupTestComplete>(resolve => { finish = resolve })
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await wrapper.get('[data-testid="group-test-stop"]').trigger('click')
    expect(mocks.probe).toHaveBeenCalledTimes(1)
    finish?.({ status: 'failure', elapsed_ms: 200, error: 'upstream busy' })
    await flushPromises()
    expect(mocks.probe).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('upstream busy')
    expect(wrapper.text()).toContain('admin.groups.modelTest.status.pending')
  })

  it('retracts a confirmed unsent plugin row while retaining earlier physical attempts', async () => {
    mocks.probe.mockImplementation(async (_group: number, _model: string, _protocol: string, onAttempt: (item: GroupTestAttempt) => void): Promise<GroupTestComplete> => {
      onAttempt(attempts[0])
      onAttempt({ ...attempts[1], status: 'dispatching' })
      onAttempt({ ...attempts[1], status: 'not_sent' })
      return { status: 'not_applicable', elapsed_ms: 80, error: 'plugin confirmed no request sent' }
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('input[aria-label="text-b"]').setValue(false)
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    expect(wrapper.findAll('[data-testid="group-test-attempt"]')).toHaveLength(1)
    expect(wrapper.text()).toContain('old-account')
    expect(wrapper.text()).not.toContain('new-account')
    expect(wrapper.text()).toContain('plugin confirmed no request sent')
  })

  it('does not accept a success label without the actual attempts', async () => {
    mocks.probe.mockResolvedValue({ status: 'switch_success', elapsed_ms: 50 })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('admin.groups.modelTest.status.incomplete')
    expect(wrapper.text()).not.toContain('admin.groups.modelTest.status.switch_success')
  })

  it('never loads or sends a probe for disabled groups', async () => {
    const wrapper = mountModal({ ...group, status: 'inactive' })
    await flushPromises()
    expect(wrapper.text()).toContain('admin.groups.modelTest.inactive')
    expect(mocks.catalogue).not.toHaveBeenCalled()
    expect(mocks.probe).not.toHaveBeenCalled()
  })
})
