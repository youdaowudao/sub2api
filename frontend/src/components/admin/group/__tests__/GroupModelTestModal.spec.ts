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
const concurrencyInput = '[data-testid="group-test-concurrency"]'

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
  async function startTwoProtocols(secondConcurrency = 1) {
    mocks.catalogue.mockImplementation(async (_group: number, protocol: string) => ({
      protocol, models: ['text-a', 'text-b'].map(id => ({ id, testable: true }))
    }))
    const pending = new Map<string, (result: GroupTestComplete) => void>()
    mocks.probe.mockImplementation((_group: number, model: string, protocol: string) =>
      new Promise<GroupTestComplete>(resolve => { pending.set(`${protocol}:${model}`, resolve) })
    )
    const wrapper = mountModal()
    const started = () => mocks.probe.mock.calls.map(call => [call[2], call[1]])
    function finish(protocol: string, model: string, error?: string) {
      const key = `${protocol}:${model}`
      pending.get(key)?.({ status: 'failure', elapsed_ms: 50, error })
      pending.delete(key)
    }
    await flushPromises()
    await wrapper.get(concurrencyInput).setValue('1')
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    expect(wrapper.find(concurrencyInput).exists()).toBe(false)
    const select = wrapper.get('[data-testid="group-test-protocol"]')
    expect(select.attributes('disabled')).toBeUndefined()
    await select.setValue('messages')
    await flushPromises()
    await wrapper.get(concurrencyInput).setValue(String(secondConcurrency))
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    expect(started()).toEqual([
      ['chat_completions', 'text-a'],
      ...['text-a', 'text-b'].slice(0, secondConcurrency).map(model => ['messages', model])
    ])
    return { wrapper, select, started, finish }
  }

  it.each([10, 20, 1])('limits in-flight tests to %i and fills a vacancy immediately', async concurrency => {
    const models = Array.from({ length: 23 }, (_, index) => ({ id: `model-${index + 1}`, testable: true }))
    mocks.catalogue.mockResolvedValueOnce({ models })
    const pending = new Map<string, (result: GroupTestComplete) => void>()
    mocks.probe.mockImplementation((_group: number, model: string) => new Promise<GroupTestComplete>(resolve => pending.set(model, resolve)))
    function finish(model: string) {
      pending.get(model)!({ status: 'failure', elapsed_ms: 10 })
      pending.delete(model)
    }
    const wrapper = mountModal()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(concurrencyInput).element.value).toBe('10')
    if (concurrency !== 10) await wrapper.get(concurrencyInput).setValue(String(concurrency))
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    expect([...pending.keys()]).toEqual(models.slice(0, concurrency).map(model => model.id))

    finish(models[concurrency - 1].id)
    await flushPromises()
    expect(pending.size).toBe(concurrency)
    expect(mocks.probe).toHaveBeenNthCalledWith(concurrency + 1, group.id, models[concurrency].id, 'chat_completions', expect.any(Function))

    while (pending.size > 0) {
      for (const model of pending.keys()) finish(model)
      await flushPromises()
      expect(pending.size).toBeLessThanOrEqual(concurrency)
    }
    expect(mocks.probe.mock.calls.map(call => call[1])).toEqual(models.map(model => model.id))
    expect(wrapper.find('[data-testid="group-test-stop"]').exists()).toBe(false)
  })

  it('starts each selected model once when concurrency exceeds the selection', async () => {
    mocks.catalogue.mockResolvedValueOnce({ models: ['text-a', 'text-a', 'text-b'].map(id => ({ id, testable: true })) })
    mocks.probe.mockResolvedValue({ status: 'failure', elapsed_ms: 10 })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    expect(mocks.probe.mock.calls.map(call => call[1])).toEqual(['text-a', 'text-b'])
  })

  it('blocks start and retry for invalid concurrency inputs', async () => {
    mocks.probe.mockResolvedValue({ status: 'failure', elapsed_ms: 10 })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()

    for (const value of ['', '0', '-2', '1.5', '1.0000000000000001', '1e1', '9007199254740992']) {
      const field = wrapper.get(concurrencyInput)
      await field.setValue(value)
      expect(field.attributes('aria-invalid')).toBe('true')
      expect(wrapper.text()).toContain('admin.accounts.batchTest.invalidConcurrency')
      const start = wrapper.get('[data-testid="group-test-start"]')
      const retry = wrapper.findAll('button').find(button => button.text() === 'admin.groups.modelTest.retryFailed')!
      expect(start.attributes('disabled')).toBeDefined()
      expect(retry.attributes('disabled')).toBeDefined()
      await start.trigger('click')
      await retry.trigger('click')
    }
    expect(mocks.probe).toHaveBeenCalledTimes(2)
  })

  it('keeps the first protocol running while a second protocol uses the edited draft', async () => {
    const { wrapper, select, started, finish } = await startTwoProtocols(2)
    finish('chat_completions', 'text-a')
    await flushPromises()
    expect(started()).toEqual([
      ['chat_completions', 'text-a'], ['messages', 'text-a'], ['messages', 'text-b'], ['chat_completions', 'text-b']
    ])
    finish('chat_completions', 'text-b')
    finish('messages', 'text-a')
    finish('messages', 'text-b')
    await flushPromises()
    await select.setValue('chat_completions')
    expect(wrapper.get<HTMLInputElement>(concurrencyInput).element.value).toBe('2')
  })

  it('stops only the selected protocol and keeps late results with their protocol', async () => {
    const { wrapper, select, started, finish } = await startTwoProtocols()
    await wrapper.get('[data-testid="group-test-stop"]').trigger('click')
    finish('chat_completions', 'text-a', 'p1-late-evidence')
    await flushPromises()
    expect(started()).toEqual([['chat_completions', 'text-a'], ['messages', 'text-a'], ['chat_completions', 'text-b']])
    expect(wrapper.text()).not.toContain('p1-late-evidence')
    finish('messages', 'text-a')
    await flushPromises()
    expect(started()).toHaveLength(3)
    const secondModel = wrapper.get('input[aria-label="text-b"]').element.closest('[data-testid="group-test-model"]')
    expect(secondModel?.textContent).toContain('admin.groups.modelTest.status.pending')
    await select.setValue('chat_completions')
    await flushPromises()
    expect(wrapper.text()).toContain('p1-late-evidence')
    expect(wrapper.find('[data-testid="group-test-stop"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="group-test-start"]').exists()).toBe(false)
    finish('chat_completions', 'text-b')
    await flushPromises()
  })

  it('stops all protocol queues on close and keeps the visible protocol locked after reopening', async () => {
    const { wrapper, started, finish } = await startTwoProtocols()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const stop = wrapper.get('[data-testid="group-test-stop"]')
    expect(stop.attributes('disabled')).toBeDefined()
    expect(stop.text()).toBe('admin.groups.modelTest.stopping')
    expect(wrapper.find('[data-testid="group-test-start"]').exists()).toBe(false)
    finish('chat_completions', 'text-a')
    finish('messages', 'text-a')
    await flushPromises()
    expect(started()).toEqual([['chat_completions', 'text-a'], ['messages', 'text-a']])
  })

  it('renders the existing paid-test controls in the active DOM without starting a test', async () => {
    const wrapper = mountModal()
    await flushPromises()
    for (const selector of ['[data-testid="group-test-protocol"]', '[data-testid="group-test-start"]', 'input[aria-label="text-a"]']) {
      const element = wrapper.get(selector).element
      expect(wrapper.element.contains(element)).toBe(true)
      expect(element.closest('template')).toBeNull()
    }
    expect(wrapper.text()).toContain('admin.groups.modelTest.costHint')
    expect(mocks.catalogue).toHaveBeenCalledTimes(1)
    expect(mocks.probe).not.toHaveBeenCalled()
    await wrapper.get('input[aria-label="text-b"]').setValue(false)
    expect(mocks.catalogue).toHaveBeenCalledTimes(1)
    expect(mocks.probe).not.toHaveBeenCalled()
  })

  it('does not expand a paid selection when switching protocols or reopening', async () => {
    mocks.probe.mockImplementation(async (_g: number, _m: string, _p: string, onAttempt: (item: GroupTestAttempt) => void) => {
      onAttempt(attempts[0]); return { status: 'failure', elapsed_ms: 10, error: 'evidence' }
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('input[aria-label="text-b"]').setValue(false)
    await wrapper.get('[data-testid="group-test-protocol"]').setValue('messages')
    await flushPromises()
    await wrapper.get('[data-testid="group-test-protocol"]').setValue('chat_completions')
    await flushPromises()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[aria-label="text-b"]').element.checked).toBe(false)
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    expect(mocks.probe.mock.calls.map(call => call[1])).toEqual(['text-a'])
  })
  it('counts retained rows consistently and marks models absent from a refreshed directory', async () => {
    mocks.translate.mockImplementation((key: string, params?: unknown) => key === 'admin.groups.modelTest.progress' ? JSON.stringify(params || {}) : key)
    mocks.probe.mockImplementation(async (_g: number, _m: string, _p: string, onAttempt: (item: GroupTestAttempt) => void) => {
      onAttempt(attempts[0]); return { status: 'failure', elapsed_ms: 10 }
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    mocks.catalogue.mockResolvedValueOnce({ models: [{ id: 'new-model', testable: true }] })
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(wrapper.text()).toContain('"done":2,"total":3')
    expect(wrapper.text()).toContain('admin.accounts.batchTest.notInDirectory')
    expect(wrapper.findAll('[data-testid="group-test-model"]')).toHaveLength(3)
  })
  it.each([true, false])('refreshes the directory successfully=%s while the sent request drains after reopening', async (succeeds) => {
    let finish!: (value: GroupTestComplete) => void
    mocks.probe.mockImplementation((_g: number, _m: string, _p: string, onAttempt: (item: GroupTestAttempt) => void) => {
      onAttempt(attempts[0])
      return new Promise<GroupTestComplete>(resolve => { finish = resolve })
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get(concurrencyInput).setValue('1')
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    if (succeeds) mocks.catalogue.mockResolvedValueOnce({ models: [{ id: 'text-b', testable: true }, { id: 'new', testable: true }] })
    else mocks.catalogue.mockRejectedValueOnce(new Error('catalogue unavailable'))
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(mocks.catalogue).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('old-account')
    if (succeeds) {
      expect(wrapper.get<HTMLInputElement>('input[aria-label="new"]').element.checked).toBe(false)
      expect(wrapper.get<HTMLInputElement>('input[aria-label="text-b"]').element.checked).toBe(true)
    } else expect(wrapper.text()).toContain('admin.groups.modelTest.directoryFailed')
    finish({ status: 'failure', elapsed_ms: 20, error: 'final evidence after reopening' })
    await flushPromises()
    expect(wrapper.text()).toContain('final evidence after reopening')
    expect(mocks.probe).toHaveBeenCalledTimes(1)
    expect(wrapper.find('[data-testid="group-test-stop"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="group-test-start"]').attributes('disabled') !== undefined).toBe(!succeeds)
  })
  it('does not automatically select a model added after a successful empty directory', async () => {
    mocks.catalogue.mockResolvedValueOnce({ models: [] })
    const wrapper = mountModal()
    await flushPromises()
    mocks.catalogue.mockResolvedValueOnce({ models: [{ id: 'new', testable: true }] })
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[aria-label="new"]').element.checked).toBe(false)
    expect(wrapper.get('[data-testid="group-test-start"]').attributes('disabled')).toBeDefined()
    expect(mocks.probe).not.toHaveBeenCalled()
  })
  it('does not let an obsolete same-protocol directory finally unlock the current read', async () => {
    let finishOld!: (value: unknown) => void, finishCurrent!: (value: unknown) => void
    mocks.catalogue.mockImplementationOnce(() => new Promise(resolve => { finishOld = resolve }))
    const wrapper = mountModal()
    await wrapper.get('[data-testid="group-test-protocol"]').setValue('messages')
    await flushPromises()
    mocks.catalogue.mockImplementationOnce(() => new Promise(resolve => { finishCurrent = resolve }))
    await wrapper.get('[data-testid="group-test-protocol"]').setValue('chat_completions')
    finishOld({ models: [{ id: 'obsolete', testable: true }] })
    await flushPromises()
    expect(wrapper.text()).toContain('admin.groups.modelTest.loading')
    expect(wrapper.get('[data-testid="group-test-start"]').attributes('disabled')).toBeDefined()
    finishCurrent({ models: [{ id: 'current', testable: true }] })
    await flushPromises()
    expect(wrapper.text()).not.toContain('admin.groups.modelTest.loading')
    expect(wrapper.text()).toContain('current')
    expect(wrapper.text()).not.toContain('obsolete')
  })
  it('keeps each protocol result through close and a failed catalog refresh', async () => {
    mocks.probe.mockImplementation(async (_group: number, _model: string, _protocol: string, onAttempt: (item: GroupTestAttempt) => void) => {
      onAttempt(attempts[0])
      return { status: 'failure', elapsed_ms: 50, error: 'original protocol evidence' }
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('input[aria-label="text-b"]').setValue(false)
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await flushPromises()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    expect(wrapper.text()).toContain('original protocol evidence')
    await wrapper.get('[data-testid="group-test-protocol"]').setValue('messages')
    await flushPromises()
    expect(wrapper.text()).not.toContain('original protocol evidence')
    mocks.catalogue.mockRejectedValueOnce(new Error('temporary catalog failure'))
    await wrapper.get('[data-testid="group-test-protocol"]').setValue('chat_completions')
    await flushPromises()
    expect(wrapper.text()).toContain('admin.groups.modelTest.directoryFailed')
    expect(wrapper.text()).toContain('original protocol evidence')
    expect(mocks.probe).toHaveBeenCalledTimes(1)
  })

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

  it('stops queued work and counts the in-flight items until all have finished', async () => {
    mocks.catalogue.mockResolvedValueOnce({ models: ['text-a', 'text-b', 'text-c'].map(id => ({ id, testable: true })) })
    mocks.translate.mockImplementation((key: string, params?: { count?: number }) => key === 'admin.accounts.batchTest.finishingCount' ? `waiting:${params?.count}` : key)
    const pending = new Map<string, (result: GroupTestComplete) => void>()
    mocks.probe.mockImplementation((_group: number, model: string, _protocol: string, onAttempt: (item: GroupTestAttempt) => void) => {
      onAttempt(attempts[0])
      return new Promise<GroupTestComplete>(resolve => pending.set(model, resolve))
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get(concurrencyInput).setValue('2')
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    await wrapper.get('[data-testid="group-test-stop"]').trigger('click')
    expect(mocks.probe).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('waiting:2')
    pending.get('text-b')!({ status: 'failure', elapsed_ms: 200, error: 'upstream busy' })
    await flushPromises()
    expect(wrapper.text()).toContain('waiting:1')
    expect(wrapper.text()).toContain('upstream busy')
    expect(wrapper.find('[data-testid="group-test-start"]').exists()).toBe(false)
    pending.get('text-a')!({ status: 'failure', elapsed_ms: 50 })
    await flushPromises()
    expect(mocks.probe).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).not.toContain('waiting:')
    expect(wrapper.text()).toContain('admin.groups.modelTest.status.pending')
  })

  it('keeps other models running and drains the batch even if one request rejects', async () => {
    mocks.catalogue.mockResolvedValueOnce({ models: ['text-a', 'text-b', 'text-c'].map(id => ({ id, testable: true })) })
    const pending = new Map<string, { finish: (result: GroupTestComplete) => void; fail: (error: Error) => void }>()
    mocks.probe.mockImplementation((_group: number, model: string, _protocol: string, onAttempt: (item: GroupTestAttempt) => void) => {
      if (model === 'text-b') onAttempt(attempts[0])
      return new Promise<GroupTestComplete>((finish, fail) => pending.set(model, { finish, fail }))
    })
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get(concurrencyInput).setValue('2')
    await wrapper.get('[data-testid="group-test-start"]').trigger('click')
    pending.get('text-b')!.fail(new Error('synthetic rejection'))
    await flushPromises()
    expect(mocks.probe.mock.calls.map(call => call[1])).toEqual(['text-a', 'text-b', 'text-c'])
    const row = wrapper.get('input[aria-label="text-b"]').element.closest('[data-testid="group-test-model"]')
    expect(row?.textContent).toContain('admin.groups.modelTest.status.incomplete')
    expect(row?.textContent).toContain('old-account')

    pending.get('text-c')!.finish({ status: 'failure', elapsed_ms: 10 })
    await flushPromises()
    expect(wrapper.find('[data-testid="group-test-start"]').exists()).toBe(false)
    pending.get('text-a')!.finish({ status: 'failure', elapsed_ms: 10 })
    await flushPromises()
    expect(wrapper.find('[data-testid="group-test-start"]').exists()).toBe(true)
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
