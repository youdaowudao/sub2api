import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import { useAccountTextBatch } from '@/composables/useAccountTextBatch'
import type { Account } from '@/types'
import AccountTestModal from '../AccountTestModal.vue'
import AccountTextBatchPanel from '../AccountTextBatchPanel.vue'

const { getAvailableModels, copyToClipboard } = vi.hoisted(() => ({
  getAvailableModels: vi.fn(),
  copyToClipboard: vi.fn()
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      getAvailableModels
    }
  }
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copyToClipboard
  })
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  const messages: Record<string, string> = {
    'admin.accounts.imagePromptDefault': 'Generate a cute orange cat astronaut sticker on a clean pastel background.',
    'admin.accounts.openai.alphaSearchTestQueryDefault': 'Recent public technology news'
  }
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, string | number>) => {
        if (key === 'admin.accounts.batchTest.progress') return key + ' ' + JSON.stringify(params || {})
        if (key === 'admin.accounts.imageReceived' && params?.count) {
          return `received-${params.count}`
        }
        if (key === 'admin.accounts.imagePreviewAlt' && params?.index) {
          return `test-image-${params.index}`
        }
        return messages[key] || key
      }
    })
  }
})

function createStreamResponse(lines: string[]) {
  const encoder = new TextEncoder()
  const chunks = lines.map((line) => encoder.encode(line))
  let index = 0

  return {
    ok: true,
    body: {
      getReader: () => ({
        cancel: vi.fn().mockResolvedValue(undefined),
        read: vi.fn().mockImplementation(async () => {
          if (index < chunks.length) {
            return { done: false, value: chunks[index++] }
          }
          return { done: true, value: undefined }
        })
      })
    }
  } as Response
}

function controlTextTests() {
  const pending = new Map<string, { resolve: (response: Response) => void; reject: (error: Error) => void }>()
  const fetchMock = vi.fn((_url: string, request: RequestInit) => new Promise<Response>((resolve, reject) => {
    const model = JSON.parse(String(request.body)).model_id
    expect(pending.has(model)).toBe(false)
    pending.set(model, { resolve, reject })
  }))
  global.fetch = fetchMock as any
  function respond(model: string, lines = [
    'data: {"type":"content","text":"ok"}\n',
    'data: {"type":"test_complete","success":true}\n'
  ]) {
    const request = pending.get(model)!
    pending.delete(model)
    request.resolve(createStreamResponse(lines))
  }
  function reject(model: string) {
    const request = pending.get(model)!
    pending.delete(model)
    request.reject(new Error('network interrupted'))
  }
  return { fetchMock, pending, respond, reject }
}

function mountModal(account: Record<string, unknown> = {
  id: 42,
  name: 'Gemini Image Test',
  platform: 'gemini',
  type: 'apikey',
  status: 'active'
}, quickSelection?: { mappingKey: string; target: string; mode: string; session: number }) {
  return mount(AccountTestModal, {
    props: {
      show: !!quickSelection,
      account,
      quickSelection
    } as any,
    global: {
      stubs: {
        BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' },
        Select: {
          props: ['modelValue', 'options', 'disabled'],
          emits: ['update:modelValue'],
          template: `<select class="select-stub" :value="modelValue" :disabled="disabled" @change="$emit('update:modelValue', $event.target.value)"><option v-for="option in options" :key="option.value || option.id" :value="option.value || option.id">{{ option.label || option.display_name }}</option></select>`
        },
        TextArea: {
          props: ['modelValue'],
          emits: ['update:modelValue'],
          template: '<textarea class="textarea-stub" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />'
        },
        Icon: true
      }
    }
  })
}

describe('AccountTestModal', () => {
  beforeEach(() => {
    getAvailableModels.mockResolvedValue([
      { id: 'gemini-2.0-flash', display_name: 'Gemini 2.0 Flash' },
      { id: 'gemini-2.5-flash-image', display_name: 'Gemini 2.5 Flash Image' },
      { id: 'gemini-3.1-flash-image', display_name: 'Gemini 3.1 Flash Image' }
    ])
    copyToClipboard.mockReset()
    Object.defineProperty(globalThis, 'localStorage', {
      value: {
        getItem: vi.fn((key: string) => (key === 'auth_token' ? 'test-token' : null)),
        setItem: vi.fn(),
        removeItem: vi.fn(),
        clear: vi.fn()
      },
      configurable: true
    })
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_start","model":"gemini-2.5-flash-image"}\n',
        'data: {"type":"image","image_url":"data:image/png;base64,QUJD","mime_type":"image/png"}\n',
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('defaults to all concrete text models, runs them serially, and retries only failed ones', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'text-a', display_name: 'A' },
      { id: 'text-b', display_name: 'B' },
      { id: 'text-a', display_name: 'Duplicate' },
      { id: 'gemini-2.5-flash-image', display_name: 'Image' },
      { id: 'family-*', display_name: 'Wildcard' },
      { id: 'whisper-1', display_name: 'Speech' },
      { id: 'paid-alias-1', display_name: 'Mapped media alias' }
    ])
    let resolveFirst!: (response: Response) => void
    let finishFirst!: () => void
    const firstChunk = new TextEncoder().encode(
      'data: {"type":"test_start","model":"actual-a"}\n' +
      'data: {"type":"content","text":"ok"}\n' +
      'data: {"type":"test_complete","success":true}\n'
    )
    let readCalls = 0
    const firstResponse = { ok: true, body: { getReader: () => ({
      read: () => readCalls++ === 0
        ? Promise.resolve({ done: false, value: firstChunk })
        : new Promise(resolve => { finishFirst = () => resolve({ done: true }) }),
      releaseLock: vi.fn(), cancel: vi.fn()
    }) } } as unknown as Response
    const ok = () => createStreamResponse([
      'data: {"type":"test_start","model":"text-b"}\n',
      'data: {"type":"content","text":"ok"}\n',
      'data: {"type":"test_complete","success":true}\n'
    ])
    const fetchMock = vi.fn()
      .mockImplementationOnce(() => new Promise<Response>(resolve => { resolveFirst = resolve }))
      .mockResolvedValueOnce(createStreamResponse(['data: {"type":"error","error":"Upstream rejected test"}\n']))
      .mockImplementationOnce(async () => ok())
    global.fetch = fetchMock as any
    const wrapper = mountModal({
      id: 42, name: 'Mapped text and media', platform: 'gemini', type: 'apikey', status: 'active',
      credentials: { model_mapping: { 'paid-alias-*': 'gemini-2.5-flash-image' } }
    })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const batch = wrapper.get('[data-testid="account-text-batch"]')
    const checked = () => batch.findAll<HTMLInputElement>('input[type="checkbox"][aria-label]').filter(box => box.element.checked).map(box => box.attributes('aria-label'))
    expect(checked()).toEqual(['text-a', 'text-b'])
    expect(fetchMock).not.toHaveBeenCalled()
    await batch.get('[data-testid="account-test-concurrency"]').setValue('1')
    await batch.findAll('button').find(button => button.text() === 'admin.accounts.startTest')!.trigger('click')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ model_id: 'text-a', prompt: '' })
    resolveFirst(firstResponse)
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(1) // terminal seen, but ordinary response must drain
    finishFirst()
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(JSON.parse(fetchMock.mock.calls[1][1].body).model_id).toBe('text-b')
    expect(batch.text()).toContain('actual-a')
    expect(batch.text()).toContain('Upstream rejected test')
    await batch.findAll('button').find(button => button.text() === 'admin.accounts.batchTest.retryFailed')!.trigger('click')
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(3)
    expect(JSON.parse(fetchMock.mock.calls[2][1].body).model_id).toBe('text-b')
    expect(batch.text()).not.toContain('Upstream rejected test')
    wrapper.unmount()
  })

  it('can deselect models, and stopping leaves remaining models pending without aborting current model', async () => {
    getAvailableModels.mockResolvedValue(['a', 'b', 'c'].map(id => ({ id, display_name: id })))
    let complete!: (response: Response) => void
    const fetchMock = vi.fn(() => new Promise<Response>(resolve => { complete = resolve }))
    global.fetch = fetchMock as any
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()
    const batch = wrapper.get('[data-testid="account-text-batch"]')
    await batch.get('input[aria-label="a"]').setValue(false)
    await batch.get('[data-testid="account-test-concurrency"]').setValue('1')
    await batch.findAll('button').find(button => button.text() === 'admin.accounts.startTest')!.trigger('click')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    await batch.findAll('button').find(button => button.text() === 'admin.accounts.batchTest.stop')!.trigger('click')
    complete(createStreamResponse([
      'data: {"type":"content","text":"healthy"}\n',
      'data: {"type":"test_complete","success":true}\n'
    ]))
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(batch.text()).toContain('healthy')
    expect(batch.text()).toContain('admin.accounts.batchTest.pending')
    wrapper.unmount()
  })

  it('starts ten of thirteen models by default and fills each freed slot without waiting for the others', async () => {
    const ids = Array.from({ length: 13 }, (_, i) => `text-${i + 1}`)
    getAvailableModels.mockResolvedValue(ids.map(id => ({ id, display_name: id })))
    const { fetchMock, pending, respond, reject } = controlTextTests()
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()
    const batch = wrapper.get('[data-testid="account-text-batch"]')
    const input = batch.get<HTMLInputElement>('[data-testid="account-test-concurrency"]')
    const status = (model: string) => batch.get(`input[aria-label="${model}"]`).element.parentElement?.textContent
    expect(input.element.value).toBe('10')
    expect(fetchMock).not.toHaveBeenCalled()
    await batch.findAll('button').find(button => button.text() === 'admin.accounts.startTest')!.trigger('click')
    expect([...pending.keys()]).toEqual(ids.slice(0, 10))
    expect(input.element.disabled).toBe(true)
    for (const id of ids.slice(0, 10)) expect(status(id)).toContain('admin.accounts.batchTest.running')
    for (const id of ids.slice(10)) expect(status(id)).toContain('admin.accounts.batchTest.pending')

    respond('text-7', ['data: {"type":"error","error":"model unavailable"}\n'])
    await flushPromises()
    expect(status('text-7')).toContain('admin.accounts.batchTest.failure')
    expect(fetchMock).toHaveBeenCalledTimes(11)
    expect(pending.size).toBe(10)
    expect(pending.has('text-11')).toBe(true)
    reject('text-2')
    await flushPromises()
    expect(status('text-2')).toContain('admin.accounts.batchTest.unknown')
    expect(fetchMock).toHaveBeenCalledTimes(12)
    expect(pending.size).toBe(10)
    expect(pending.has('text-12')).toBe(true)
    respond('text-1')
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(13)
    expect(pending.size).toBe(10)
    expect(pending.has('text-13')).toBe(true)
    for (const model of [...pending.keys()]) {
      if (model === 'text-13') respond(model, ['data: {"type":"error","error":"other failure"}\n'])
      else respond(model)
    }
    await flushPromises()
    expect(fetchMock.mock.calls.map(([, request]) => JSON.parse(String(request.body)).model_id)).toEqual(ids)
    expect(input.element.disabled).toBe(false)
    expect(status('text-1')).toContain('admin.accounts.batchTest.success')
    expect(status('text-12')).toContain('admin.accounts.batchTest.success')
    await input.setValue('99')
    await batch.findAll('button').find(button => button.text() === 'admin.accounts.batchTest.retryFailed')!.trigger('click')
    expect([...pending.keys()]).toEqual(['text-7', 'text-13'])
    expect(fetchMock).toHaveBeenCalledTimes(15)
    respond('text-13')
    respond('text-7')
    await flushPromises()
    expect(status('text-13')).toContain('admin.accounts.batchTest.success')
    expect(status('text-2')).toContain('admin.accounts.batchTest.unknown')
    expect(input.element.value).toBe('99')
    wrapper.unmount()
  })

  it('rejects invalid concurrency for both start and retry, and retains the chosen value between runs', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'text-a', display_name: 'A' }])
    const fetchMock = vi.fn().mockResolvedValue(createStreamResponse(['data: {"type":"error","error":"failed"}\n']))
    global.fetch = fetchMock as any
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()
    const batch = wrapper.get('[data-testid="account-text-batch"]')
    const input = batch.get<HTMLInputElement>('[data-testid="account-test-concurrency"]')
    const start = () => batch.findAll('button').find(b => b.text() === 'admin.accounts.startTest')!
    const retry = () => batch.findAll('button').find(b => b.text() === 'admin.accounts.batchTest.retryFailed')!
    await input.setValue('3')
    await start().trigger('click')
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(input.element.value).toBe('3')
    expect(retry().attributes('disabled')).toBeUndefined()
    for (const invalid of ['', '0', '-1', '1.5', '1.0000000000000001', '9007199254740991.1', '9007199254740992']) {
      await input.setValue(invalid)
      expect(input.attributes('aria-invalid')).toBe('true')
      expect(batch.get('[role="alert"]').text()).toContain('admin.accounts.batchTest.invalidConcurrency')
      expect(start().attributes('disabled')).toBeDefined()
      expect(retry().attributes('disabled')).toBeDefined()
      await start().trigger('click')
      await retry().trigger('click')
      expect(fetchMock).toHaveBeenCalledTimes(1)
    }
    await input.setValue('2')
    expect(input.attributes('aria-invalid')).toBe('false')
    expect(batch.find('[role="alert"]').exists()).toBe(false)
    expect(start().attributes('disabled')).toBeUndefined()
    expect(retry().attributes('disabled')).toBeUndefined()
    wrapper.unmount()
  })

  it('stops claiming queued models but waits for all in-flight models before unlocking', async () => {
    getAvailableModels.mockResolvedValue(['a', 'b', 'c', 'd'].map(id => ({ id, display_name: id })))
    const { fetchMock, pending, respond } = controlTextTests()
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()
    const batch = wrapper.get('[data-testid="account-text-batch"]')
    const input = batch.get<HTMLInputElement>('[data-testid="account-test-concurrency"]')
    await input.setValue('2')
    await batch.findAll('button').find(b => b.text() === 'admin.accounts.startTest')!.trigger('click')
    expect([...pending.keys()]).toEqual(['a', 'b'])
    expect(wrapper.get('[data-testid="account-test-single-mode"]').attributes('disabled')).toBeDefined()
    await batch.findAll('button').find(b => b.text() === 'admin.accounts.batchTest.stop')!.trigger('click')
    respond('b')
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(input.element.disabled).toBe(true)
    expect(batch.findAll('button').some(b => b.text() === 'admin.accounts.startTest')).toBe(false)
    respond('a')
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(input.element.disabled).toBe(false)
    expect(input.element.value).toBe('2')
    for (const model of ['c', 'd']) {
      expect(batch.get(`input[aria-label="${model}"]`).element.parentElement?.textContent).toContain('admin.accounts.batchTest.not_started')
    }
    wrapper.unmount()
  })

  it.each(['close', 'switch'])('stops queued requests and ignores late results after %s', async (action) => {
    getAvailableModels.mockResolvedValue(['a', 'b', 'c'].map(id => ({ id, display_name: id })))
    const { fetchMock, pending, respond } = controlTextTests()
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()
    const batch = wrapper.get('[data-testid="account-text-batch"]')
    await batch.get('[data-testid="account-test-concurrency"]').setValue('2')
    await batch.findAll('button').find(b => b.text() === 'admin.accounts.startTest')!.trigger('click')
    expect([...pending.keys()]).toEqual(['a', 'b'])
    if (action === 'close') {
      await wrapper.setProps({ show: false })
      await wrapper.setProps({ show: true })
    } else {
      await wrapper.setProps({ account: { ...wrapper.props('account')!, id: 43 } })
    }
    await flushPromises()
    const nextBatch = wrapper.get('[data-testid="account-text-batch"]')
    if (action === 'switch') {
      expect(nextBatch.text()).toContain('admin.accounts.batchTest.previousFinishing')
      expect(nextBatch.find('details').text()).toContain('a')
      expect(nextBatch.find('details').text()).toContain('b')
    }
    expect(nextBatch.get<HTMLInputElement>('[data-testid="account-test-concurrency"]').element.value).toBe(action === 'close' ? '2' : '10')
    respond('a', ['data: {"type":"error","error":"old failure"}\n'])
    respond('b', ['data: {"type":"content","text":"old output"}\n', 'data: {"type":"test_complete","success":true}\n'])
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(2)
    if (action === 'close') {
      expect(nextBatch.text()).toContain('old failure'); expect(nextBatch.text()).toContain('old output')
    } else {
      expect(nextBatch.text()).not.toContain('old failure'); expect(nextBatch.text()).not.toContain('old output')
    }
    for (const model of action === 'close' ? [] : ['a', 'b', 'c']) {
      expect(nextBatch.get(`input[aria-label="${model}"]`).element.parentElement?.textContent).toContain('admin.accounts.batchTest.pending')
    }
    expect(nextBatch.get<HTMLInputElement>('[data-testid="account-test-concurrency"]').element.disabled).toBe(false)
    wrapper.unmount()
  })

  it('preserves the serial exact-target batch when callers omit concurrency', async () => {
    const { fetchMock, pending, respond } = controlTextTests()
    let batch!: ReturnType<typeof useAccountTextBatch>
    const wrapper = mount(defineComponent({ setup() { batch = useAccountTextBatch(); return () => null } }))
    const run = batch.run({ id: 42, platform: 'gemini' } as Account, ['text-a', 'text-b'], true)
    expect([...pending.keys()]).toEqual(['text-a'])
    expect(JSON.parse(String(fetchMock.mock.calls[0][1].body))).toEqual({ model_id: 'text-a', mapping_target: 'text-a' })
    respond('text-a')
    await flushPromises()
    expect([...pending.keys()]).toEqual(['text-b'])
    respond('text-b')
    await run
    expect(batch.running.value).toBe(false)
    expect(batch.results.value['text-a'].status).toBe('success')
    expect(batch.results.value['text-b'].status).toBe('success')
    wrapper.unmount()
  })

  it.each([true, false])('initializes selection only at the first ready directory, initiallyReady=%s', async (initiallyReady) => {
    const wrapper = mount(AccountTextBatchPanel, { props: {
      account: { id: 42, platform: 'gemini' } as Account,
      models: [], skippedModels: [], directoryReady: initiallyReady
    } })
    await wrapper.setProps({ models: [{ id: 'new' }], directoryReady: true })
    expect(wrapper.get<HTMLInputElement>('input[aria-label="new"]').element.checked).toBe(!initiallyReady)
    const start = wrapper.findAll('button').find(button => button.text() === 'admin.accounts.startTest')!
    expect(start.attributes('disabled') !== undefined).toBe(initiallyReady)
    wrapper.unmount()
  })
  it('retains the frozen queue and results on a same-account directory refresh', async () => {
    const { fetchMock, pending, respond } = controlTextTests()
    const wrapper = mount(AccountTextBatchPanel, { props: {
      account: { id: 42, platform: 'gemini' } as Account,
      models: ['a', 'b', 'c'].map(id => ({ id })),
      skippedModels: []
    } })
    const input = wrapper.get<HTMLInputElement>('[data-testid="account-test-concurrency"]')
    await input.setValue('2')
    await wrapper.findAll('button').find(b => b.text() === 'admin.accounts.startTest')!.trigger('click')
    expect([...pending.keys()]).toEqual(['a', 'b'])
    await wrapper.setProps({ models: [{ id: 'a' }, { id: 'd' }] })
    respond('a', ['data: {"type":"error","error":"stale result"}\n'])
    await flushPromises()
    expect(input.element.disabled).toBe(true)
    expect(fetchMock).toHaveBeenCalledTimes(3)
    respond('b')
    respond('c')
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(3)
    expect(wrapper.text()).toContain('stale result')
    expect(wrapper.text()).toContain('admin.accounts.batchTest.progress {"selected":1,"done":3,"total":4}')
    expect(wrapper.text()).toContain('admin.accounts.batchTest.notInDirectory')
    expect(wrapper.text()).not.toContain('admin.accounts.batchTest.noModels')
    expect(input.element.disabled).toBe(false)
    expect(input.element.value).toBe('2')
    await wrapper.get('input[aria-label="d"]').setValue(true)
    await wrapper.findAll('button').find(b => b.text() === 'admin.accounts.startTest')!.trigger('click')
    expect([...pending.keys()]).toEqual(['a', 'd'])
    respond('a')
    respond('d')
    await flushPromises()
    expect(fetchMock).toHaveBeenCalledTimes(5)
    wrapper.unmount()
  })
  it('records a successful empty directory for the new account while the old batch drains', async () => {
    const { respond } = controlTextTests()
    const wrapper = mount(AccountTextBatchPanel, { props: {
      account: { id: 42, platform: 'gemini' } as Account,
      models: [{ id: 'old' }], skippedModels: []
    } })
    await wrapper.findAll('button').find(button => button.text() === 'admin.accounts.startTest')!.trigger('click')
    await wrapper.setProps({ account: { id: 43, platform: 'gemini' } as Account, models: [] })
    await wrapper.setProps({ models: [{ id: 'a' }, { id: 'b' }] })
    respond('old')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[aria-label="a"]').element.checked).toBe(false)
    expect(wrapper.get<HTMLInputElement>('input[aria-label="b"]').element.checked).toBe(false)
    expect(wrapper.findAll('button').find(button => button.text() === 'admin.accounts.startTest')!.attributes('disabled')).toBeDefined()
    wrapper.unmount()
  })
  it('keeps old batch evidence but blocks new requests while a directory refresh is pending or failed', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'a', display_name: 'A' }])
    const { fetchMock, respond } = controlTextTests()
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()
    const start = () => wrapper.get('[data-testid="account-text-batch"]').findAll('button').find(button => button.text() === 'admin.accounts.startTest')!
    await start().trigger('click')
    respond('a', ['data: {"type":"error","error":"retained batch failure"}\n'])
    await flushPromises()
    let reject!: (reason: Error) => void
    getAvailableModels.mockImplementationOnce(() => new Promise((_resolve, rejectRead) => { reject = rejectRead }))
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()
    expect(start().attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('retained batch failure')
    reject(new Error('directory unavailable'))
    await flushPromises()
    expect(start().attributes('disabled')).toBeDefined()
    const retry = wrapper.get('[data-testid="account-text-batch"]').findAll('button').find(button => button.text().includes('admin.accounts.batchTest.retryFailed'))!
    expect(retry.attributes('disabled')).toBeDefined()
    await retry.trigger('click')
    expect(fetchMock).toHaveBeenCalledTimes(1)
    getAvailableModels.mockResolvedValueOnce([{ id: 'a', display_name: 'A' }])
    await wrapper.findAll('button').find(button => button.text().includes('admin.accounts.groupOptionsRetry'))!.trigger('click')
    await flushPromises()
    expect(start().attributes('disabled')).toBeUndefined()
    expect(wrapper.text()).toContain('retained batch failure')
    wrapper.unmount()
  })

  it('gemini 图片模型测试会携带提示词并渲染图片预览', async () => {
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')

    const promptInput = wrapper.find('textarea.textarea-stub')
    expect(promptInput.exists()).toBe(true)
    await promptInput.setValue('draw a tiny orange cat astronaut')

    const buttons = wrapper.findAll('button')
    const startButton = buttons.find((button) => button.isVisible() && button.text().includes('admin.accounts.startTest'))
    expect(startButton).toBeTruthy()

    await startButton!.trigger('click')
    await flushPromises()
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({
      model_id: 'gemini-3.1-flash-image',
      prompt: 'draw a tiny orange cat astronaut'
    })

    const preview = wrapper.find('img[alt="test-image-1"]')
    expect(preview.exists()).toBe(true)
    expect(preview.attributes('src')).toBe('data:image/png;base64,QUJD')
  })

  it('mounts a detailed quick test with its saved target without listing models', async () => {
    getAvailableModels.mockClear()
    const wrapper = mountModal(undefined, { mappingKey: 'public-image', target: 'gemini-2.5-flash-image', mode: 'image', session: 7 })
    await flushPromises()
    expect(getAvailableModels).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('public-image → gemini-2.5-flash-image')
    expect((wrapper.vm as any).selectedModelId).toBe('gemini-2.5-flash-image')
    await (wrapper.vm as any).startTest()
    await flushPromises()
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toMatchObject({ model_id: 'public-image', mapping_target: 'gemini-2.5-flash-image' })
    expect(wrapper.emitted('quick-result')).toHaveLength(1)
    expect(wrapper.emitted('quick-result')?.[0]?.[0]).toMatchObject({ success: true, session: 7 })
    wrapper.unmount()
  })

  it('grok 账号测试默认选择 Grok 模型', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'grok-4.3', display_name: 'Grok 4.3' },
      { id: 'grok-build-0.1', display_name: 'Grok Build 0.1' }
    ])
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_start","model":"grok-4.3"}\n',
        'data: {"type":"content","text":"ok"}\n',
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any

    const wrapper = mountModal({
      id: 13,
      name: 'Grok Account',
      platform: 'grok',
      type: 'oauth',
      status: 'active'
    })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')

    const buttons = wrapper.findAll('button')
    const startButton = buttons.find((button) => button.isVisible() && button.text().includes('admin.accounts.startTest'))
    expect(startButton).toBeTruthy()

    await startButton!.trigger('click')
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({
      model_id: 'grok-4.3',
      prompt: '',
      mode: 'text'
    })
  })
  it('selects a real text target when the Grok directory lists media first', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'grok-imagine', display_name: 'Image' }, { id: 'grok-4.5', display_name: 'Text' }])
    global.fetch = vi.fn().mockResolvedValue(createStreamResponse(['data: {"type":"test_complete","success":true}\n'])) as any
    const wrapper = mountModal({ id: 42, name: 'Grok', platform: 'grok', type: 'apikey', status: 'active' })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    expect(JSON.parse(String((global.fetch as any).mock.calls[0][1].body))).toMatchObject({ model_id: 'grok-4.5', mode: 'text' })
    wrapper.unmount()
  })
  it('initializes the original media prompt for a new pinned Grok image target', async () => {
    global.fetch = vi.fn().mockResolvedValue(createStreamResponse(['data: {"type":"test_complete","success":true}\n'])) as any
    const wrapper = mountModal({ id: 44, name: 'Grok', platform: 'grok', type: 'apikey', status: 'active' }, { mappingKey: 'image', target: 'grok-imagine', mode: 'image', session: 17 })
    await flushPromises()
    expect((wrapper.vm as any).testPrompt).toContain('cute orange cat')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    expect(JSON.parse(String((global.fetch as any).mock.calls[0][1].body))).toMatchObject({ mode: 'image', model_id: 'image', mapping_target: 'grok-imagine', prompt: expect.stringContaining('cute orange cat') })
    wrapper.unmount()
  })
  it.each(['alpha_search', 'search', 'tts', 'stt', 'realtime'])('keeps standalone %s usable when the model directory fails', async (mode) => {
    getAvailableModels.mockRejectedValue(new Error('directory unavailable'))
    global.fetch = vi.fn().mockImplementation(async () => createStreamResponse(['data: {"type":"test_complete","success":true}\n'])) as any
    const wrapper = mountModal(mode === 'alpha_search' ? alphaAccount : { id: 42, name: 'Grok', platform: 'grok', type: 'apikey', status: 'active' })
    await wrapper.setProps({ show: true })
    await flushPromises()
    if (mode === 'alpha_search') {
      ;(wrapper.vm as any).testMode = mode
      ;(wrapper.vm as any).alphaSearchModelId = 'manual-model'
      ;(wrapper.vm as any).alphaSearchPrompt = 'manual question'
    } else (wrapper.vm as any).grokTestMode = mode
    await flushPromises()
    expect((wrapper.vm as any).canStartTest).toBe(true)
    void (wrapper.vm as any).startTest()
    await flushPromises()
    expect(global.fetch).toHaveBeenCalledTimes(1)
    expect(JSON.parse(String((global.fetch as any).mock.calls[0][1].body)).mode).toBe(mode)
    wrapper.unmount()
  })
  it('retains old mode output but recalibrates a model removed from the refreshed directory', async () => {
    const media = { id: 'grok-imagine-video', display_name: 'Video' }
    getAvailableModels.mockResolvedValue([{ id: 'grok-4.3', display_name: 'Old' }, media])
    global.fetch = vi.fn().mockImplementation(async () => createStreamResponse(['data: {"type":"content","text":"old mode evidence"}\n', 'data: {"type":"test_complete","success":true}\n'])) as any
    const wrapper = mountModal({ id: 42, name: 'Grok', platform: 'grok', type: 'apikey', status: 'active' })
    await wrapper.setProps({ show: true })
    await flushPromises()
    await wrapper.get('[data-testid="account-test-single-mode"]').trigger('click')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    ;(wrapper.vm as any).grokTestMode = 'video'
    await wrapper.setProps({ show: false })
    getAvailableModels.mockResolvedValueOnce([{ id: 'grok-4.5', display_name: 'New' }, media])
    await wrapper.setProps({ show: true })
    await flushPromises()
    ;(wrapper.vm as any).grokTestMode = 'text'
    await flushPromises()
    expect(wrapper.text()).toContain('old mode evidence')
    expect((wrapper.vm as any).selectedModelId).toBe('grok-4.5')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    expect(JSON.parse(String((global.fetch as any).mock.calls[1][1].body)).model_id).toBe('grok-4.5')
    wrapper.unmount()
  })
  it.each(['media', 'empty', 'error'])('keeps the old drain visible when the next account directory is %s', async (directory) => {
    getAvailableModels.mockResolvedValueOnce([{ id: 'a', display_name: 'A' }])
    const { fetchMock, respond } = controlTextTests()
    const wrapper = mountModal()
    await wrapper.setProps({ show: true })
    await flushPromises()
    await wrapper.get('[data-testid="account-text-batch"]').findAll('button').find(button => button.text() === 'admin.accounts.startTest')!.trigger('click')
    if (directory === 'error') getAvailableModels.mockRejectedValueOnce(new Error('unavailable'))
    else getAvailableModels.mockResolvedValueOnce(directory === 'media' ? [{ id: 'gemini-2.5-flash-image', display_name: 'Image' }] : [])
    await wrapper.setProps({ account: { ...wrapper.props('account')!, id: 43 } })
    await flushPromises()
    const panel = wrapper.get('[data-testid="account-text-batch"]')
    expect(panel.isVisible()).toBe(true)
    expect(panel.text()).toContain('admin.accounts.batchTest.previousFinishing')
    expect((wrapper.vm as any).canStartTest).toBe(false)
    void (wrapper.vm as any).startTest()
    expect(fetchMock).toHaveBeenCalledTimes(1)
    respond('a')
    await flushPromises()
    expect(wrapper.get('[data-testid="account-text-batch"]').isVisible()).toBe(false)
    wrapper.unmount()
  })

  it('OpenAI Compact 探测会携带 compact 测试模式', async () => {
    getAvailableModels.mockResolvedValue([
      { id: 'gpt-5.4', display_name: 'GPT-5.4' }
    ])
    global.fetch = vi.fn().mockResolvedValue(
      createStreamResponse([
        'data: {"type":"test_complete","success":true}\n'
      ])
    ) as any

    const wrapper = mountModal({
      id: 42,
      name: 'OpenAI OAuth',
      platform: 'openai',
      type: 'oauth',
      status: 'active'
    })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')

    ;(wrapper.vm as any).selectedModelId = 'gpt-5.4'
    ;(wrapper.vm as any).testMode = 'compact'
    await (wrapper.vm as any).startTest()
    await flushPromises()

    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toMatchObject({
      model_id: 'gpt-5.4',
      prompt: '',
      mode: 'compact'
    })
  })
  const alphaAccount = {
    id: 43, name: 'Ordinary OpenAI', platform: 'openai', type: 'apikey',
    status: 'active', credentials: {}, extra: { openai_alpha_search_mode: 'disabled' }
  }

  it('standalone search tests a manually entered model even with an empty catalog and disabled routing', async () => {
    getAvailableModels.mockResolvedValue([])
    let deliver!: (response: Response) => void
    global.fetch = vi.fn().mockImplementation(() => new Promise<Response>(resolve => { deliver = resolve })) as any
    const wrapper = mountModal(alphaAccount)
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')
    await wrapper.get('[data-testid="openai-account-test-mode"]').setValue('alpha_search')
    expect(wrapper.get<HTMLTextAreaElement>('textarea.textarea-stub').element.value).toBe('Recent public technology news')
    const start = () => wrapper.findAll('button').find(button => button.isVisible() && button.text().includes('admin.accounts.startTest'))!
    expect(start().element.disabled).toBe(true)
    await wrapper.get('[data-testid="alpha-search-test-model"]').setValue(' custom-model ')
    await wrapper.get('textarea.textarea-stub').setValue(' ')
    expect(start().element.disabled).toBe(true)
    await wrapper.get('textarea.textarea-stub').setValue(' public search ')
    await start().trigger('click')
    await flushPromises()
    expect(global.fetch).toHaveBeenCalledTimes(1)
    const [, request] = (global.fetch as any).mock.calls[0]
    expect(JSON.parse(request.body)).toEqual({ model_id: 'custom-model', prompt: 'public search', mode: 'alpha_search' })
    expect(wrapper.text()).not.toContain('admin.accounts.connectedToApi')
    expect((wrapper.vm as any).status).toBe('connecting')
    deliver(createStreamResponse([
      'data: {"type":"test_start","model":"mapped-model"}\n',
      'data: {"type":"status","text":"上游 HTTP 200"}\n',
      'data: {"type":"status","text":"本次返回可识别搜索结果"}\n',
      'data: {"type":"test_complete","success":true}\n'
    ]))
    await flushPromises()
    expect(wrapper.text()).toContain('admin.accounts.openai.alphaSearchTestRequesting')
    expect(wrapper.text()).toContain('上游 HTTP 200')
    expect(wrapper.text()).toContain('本次返回可识别搜索结果')
    expect(wrapper.text()).not.toContain('admin.accounts.connectedToApi')
    expect((wrapper.vm as any).status).toBe('success')
    wrapper.unmount()
  })

  it('supports model catalog selection, but an error or EOF cannot appear as success', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'catalog-search', display_name: 'Catalog model' }])
    global.fetch = vi.fn().mockResolvedValue(createStreamResponse([
      'data: {"type":"test_start","model":"catalog-search"}\n',
      'data: {"type":"status","text":"上游 HTTP 403"}\n',
      'data: {"type":"error","error":"本次上游返回 HTTP 403"}\n'
    ])) as any
    const wrapper = mountModal(alphaAccount)
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')
    await wrapper.get('[data-testid="openai-account-test-mode"]').setValue('alpha_search')
    expect(wrapper.get<HTMLInputElement>('[data-testid="alpha-search-test-model"]').element.value).toBe('catalog-search')
    await (wrapper.vm as any).startTest()
    await flushPromises()
    expect((wrapper.vm as any).status).toBe('error')
    expect(wrapper.text()).toContain('上游 HTTP 403')
    expect(wrapper.text()).not.toContain('admin.accounts.testCompleted')
    ;(global.fetch as any).mockResolvedValueOnce(createStreamResponse(['data: {"type":"test_start","model":"catalog-search"}\n']))
    await (wrapper.vm as any).startTest()
    await flushPromises()
    expect((wrapper.vm as any).status).toBe('error')
    expect(wrapper.text()).toContain('admin.accounts.openai.alphaSearchTestIncomplete')
    wrapper.unmount()
  })

  it('keeps separate last results for ordinary, search and compact modes', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'model', display_name: 'Model' }])
    global.fetch = vi.fn().mockResolvedValueOnce(createStreamResponse([
      'data: {"type":"test_start","model":"model"}\n',
      'data: {"type":"content","text":"ordinary generation result"}\n',
      'data: {"type":"test_complete","success":true}\n'
    ])).mockResolvedValueOnce(createStreamResponse([
      'data: {"type":"test_start","model":"model"}\n',
      'data: {"type":"status","text":"本次返回可识别搜索结果"}\n',
      'data: {"type":"test_complete","success":true}\n'
    ])) as any
    const wrapper = mountModal(alphaAccount)
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')
    await (wrapper.vm as any).startTest()
    await flushPromises()
    expect((wrapper.vm as any).status).toBe('success')
    expect(wrapper.text()).toContain('ordinary generation result')
    await wrapper.get('[data-testid="openai-account-test-mode"]').setValue('alpha_search')
    expect((wrapper.vm as any).status).toBe('idle')
    expect(wrapper.text()).not.toContain('ordinary generation result')
    expect(wrapper.text()).not.toContain('admin.accounts.testCompleted')
    await (wrapper.vm as any).startTest()
    await flushPromises()
    expect((wrapper.vm as any).status).toBe('success')
    expect(wrapper.text()).toContain('本次返回可识别搜索结果')
    await wrapper.get('[data-testid="openai-account-test-mode"]').setValue('compact')
    expect((wrapper.vm as any).status).toBe('idle')
    expect(wrapper.text()).not.toContain('本次返回可识别搜索结果')
    expect(wrapper.text()).not.toContain('admin.accounts.testCompleted')
    expect(global.fetch).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })

  it.each(['error', 'event'] as const)('waits for an ordinary stream drain before starting search after a late %s', async (late) => {
    getAvailableModels.mockResolvedValue([{ id: 'model', display_name: 'Model' }])
    const encode = (text: string) => new TextEncoder().encode(text)
    let finishOld!: () => void
    const oldReader = {
      cancel: vi.fn().mockResolvedValue(undefined),
      read: vi.fn()
        .mockResolvedValueOnce({ done: false, value: encode('data: {"type":"test_complete","success":true}\n') })
        .mockImplementationOnce(() => new Promise((resolve, reject) => {
          finishOld = () => late === 'error'
            ? reject(new DOMException('Late ordinary stream error', 'AbortError'))
            : resolve({ done: false, value: encode('data: {"type":"error","error":"late ordinary event"}\n') })
        }))
        .mockResolvedValue({ done: true, value: undefined })
    }
    let deliverSearch!: (response: Response) => void
    global.fetch = vi.fn()
      .mockResolvedValueOnce({ ok: true, body: { getReader: () => oldReader } })
      .mockImplementationOnce(() => new Promise<Response>(resolve => { deliverSearch = resolve })) as any
    const wrapper = mountModal(alphaAccount)
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    expect((wrapper.vm as any).status).toBe('success')
    const oldSignal = (global.fetch as any).mock.calls[0][1].signal as AbortSignal
    await wrapper.get('[data-testid="openai-account-test-mode"]').setValue('alpha_search')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    expect((wrapper.vm as any).canStartTest).toBe(false)
    expect(global.fetch).toHaveBeenCalledTimes(1)
    expect(oldSignal.aborted).toBe(false)
    finishOld()
    await flushPromises()
    void (wrapper.vm as any).startTest()
    await flushPromises()
    expect((wrapper.vm as any).status).toBe('connecting')
    expect(wrapper.text()).not.toContain('late ordinary event')
    expect(oldReader.cancel).not.toHaveBeenCalled()
    deliverSearch(createStreamResponse([
      'data: {"type":"test_start","model":"model"}\n',
      'data: {"type":"status","text":"本次返回可识别搜索结果"}\n',
      'data: {"type":"test_complete","success":true}\n'
    ]))
    await flushPromises()
    expect((wrapper.vm as any).status).toBe('success')
    expect(wrapper.text()).toContain('本次返回可识别搜索结果')
    wrapper.unmount()
  })

  it.each([true, false])('keeps a success=%s terminal stream draining on a true account change without painting the new account', async (success) => {
    getAvailableModels.mockResolvedValue([{ id: 'model', display_name: 'Model' }])
    let finish!: (value: { done: boolean; value?: Uint8Array }) => void
    const reader = { cancel: vi.fn(), read: vi.fn()
      .mockResolvedValueOnce({ done: false, value: new TextEncoder().encode('data: ' + JSON.stringify({ type: 'test_complete', success }) + '\n') })
      .mockImplementationOnce(() => new Promise(resolve => { finish = resolve })) }
    global.fetch = vi.fn().mockResolvedValue({ ok: true, body: { getReader: () => reader } }) as any
    const wrapper = mountModal(alphaAccount)
    await wrapper.setProps({ show: true })
    await flushPromises()
    await wrapper.get('[data-testid="account-test-single-mode"]').trigger('click')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    const signal = (global.fetch as any).mock.calls[0][1].signal as AbortSignal
    expect((wrapper.vm as any).status).toBe(success ? 'success' : 'error')
    await wrapper.setProps({ account: { ...alphaAccount, id: 999 } })
    await flushPromises()
    expect(signal.aborted).toBe(false)
    expect((wrapper.vm as any).requestInFlight).toBe(true)
    const startBatch = () => wrapper.get('[data-testid="account-text-batch"]').findAll('button').find(button => button.text() === 'admin.accounts.startTest')!
    expect(startBatch().attributes('disabled')).toBeDefined()
    await startBatch().trigger('click')
    expect(global.fetch).toHaveBeenCalledTimes(1)
    finish({ done: true })
    await flushPromises()
    expect((wrapper.vm as any).requestInFlight).toBe(false)
    expect(startBatch().attributes('disabled')).toBeUndefined()
    expect((wrapper.vm as any).status).toBe('idle')
    expect(reader.cancel).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it.each(['partial', 'empty'])('does not expand the new account %s selection when an old ordinary stream drains', async (selection) => {
    getAvailableModels.mockResolvedValueOnce([{ id: 'model', display_name: 'Model' }])
    let finish!: (value: { done: boolean }) => void
    const reader = { cancel: vi.fn(), read: vi.fn()
      .mockResolvedValueOnce({ done: false, value: new TextEncoder().encode('data: {"type":"test_complete","success":true}\n') })
      .mockImplementationOnce(() => new Promise(resolve => { finish = resolve })) }
    global.fetch = vi.fn().mockResolvedValueOnce({ ok: true, body: { getReader: () => reader } })
      .mockResolvedValue(createStreamResponse(['data: {"type":"test_complete","success":true}\n'])) as any
    const wrapper = mountModal(alphaAccount)
    await wrapper.setProps({ show: true })
    await flushPromises()
    await wrapper.get('[data-testid="account-test-single-mode"]').trigger('click')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    const models = [{ id: 'text-a', display_name: 'A' }, { id: 'text-b', display_name: 'B' }]
    getAvailableModels.mockResolvedValueOnce(selection === 'empty' ? [] : models)
    await wrapper.setProps({ account: { ...alphaAccount, id: 999 } })
    await flushPromises()
    if (selection === 'empty') {
      expect(wrapper.getComponent(AccountTextBatchPanel).props('directoryReady')).toBe(true)
      getAvailableModels.mockResolvedValueOnce(models)
      await wrapper.setProps({ show: false })
      await wrapper.setProps({ show: true })
      await flushPromises()
    } else await wrapper.get('input[aria-label="text-b"]').setValue(false)
    const start = () => wrapper.get('[data-testid="account-text-batch"]').findAll('button').find(button => button.text() === 'admin.accounts.startTest')!
    expect(start().attributes('disabled')).toBeDefined()
    finish({ done: true })
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('input[aria-label="text-a"]').element.checked).toBe(selection === 'partial')
    expect(wrapper.get<HTMLInputElement>('input[aria-label="text-b"]').element.checked).toBe(false)
    expect(global.fetch).toHaveBeenCalledTimes(1)
    if (selection === 'partial') {
      await start().trigger('click')
      await flushPromises()
      expect(global.fetch).toHaveBeenCalledTimes(2)
      expect(JSON.parse((global.fetch as any).mock.calls[1][1].body).model_id).toBe('text-a')
    } else expect(start().attributes('disabled')).toBeDefined()
    expect(reader.cancel).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('does not move a previous account compact-mode history or input into the next account', async () => {
    getAvailableModels.mockResolvedValue([{ id: 'old-model', display_name: 'Old model' }])
    global.fetch = vi.fn().mockResolvedValue(createStreamResponse([
      'data: {"type":"content","text":"account A compact evidence"}\n',
      'data: {"type":"test_complete","success":true}\n'
    ])) as any
    const wrapper = mountModal(alphaAccount)
    await wrapper.setProps({ show: true })
    await flushPromises()
    await wrapper.get('[data-testid="account-test-single-mode"]').trigger('click')
    await wrapper.get('[data-testid="openai-account-test-mode"]').setValue('compact')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    expect(wrapper.text()).toContain('account A compact evidence')
    getAvailableModels.mockRejectedValueOnce(new Error('new account directory unavailable'))
    await wrapper.setProps({ account: { ...alphaAccount, id: 999 } })
    await flushPromises()
    expect((wrapper.vm as any).selectedModelId).toBe('')
    expect((wrapper.vm as any).inputSummary).toBe('')
    expect((wrapper.vm as any).canStartTest).toBe(false)
    await wrapper.get('[data-testid="openai-account-test-mode"]').setValue('compact')
    expect(wrapper.text()).not.toContain('account A compact evidence')
    expect((wrapper.vm as any).streamingContent).toBe('')
    expect(global.fetch).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
  it.each(['Image', 'Audio'])('ignores a late local %s upload read after changing accounts', async (kind) => {
    let finish!: () => void
    vi.stubGlobal('FileReader', class {
      result = 'data:fixture;base64,c3ludGhldGlj'
      onload?: () => void
      onerror?: () => void
      readAsDataURL() { finish = () => this.onload?.() }
    })
    const wrapper = mountModal(alphaAccount)
    try {
      const pending = (wrapper.vm as any)['on' + kind + 'FileChange']({ target: { files: [new File(['synthetic'], 'old-upload')], value: '' } })
      await wrapper.setProps({ account: { ...alphaAccount, id: 998 } })
      finish()
      await pending
      await flushPromises()
      expect((wrapper.vm as any)['upload' + kind + 'DataURL']).toBe('')
      expect((wrapper.vm as any)['upload' + kind + 'Name']).toBe('')
    } finally { wrapper.unmount(); vi.unstubAllGlobals() }
  })

  it('cancels search on account switch and ignores a late terminal event', async () => {
    getAvailableModels.mockResolvedValue([])
    let deliver!: (response: Response) => void
    global.fetch = vi.fn().mockImplementation(() => new Promise<Response>(resolve => { deliver = resolve })) as any
    const wrapper = mountModal(alphaAccount)
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')
    await wrapper.get('[data-testid="openai-account-test-mode"]').setValue('alpha_search')
    await wrapper.get('[data-testid="alpha-search-test-model"]').setValue('m')
    void (wrapper.vm as any).startTest()
    await flushPromises()
    const signal = (global.fetch as any).mock.calls[0][1].signal as AbortSignal
    await wrapper.setProps({ account: { ...alphaAccount, id: 44, name: 'Other account' } } as any)
    await flushPromises()
    expect(signal.aborted).toBe(true)
    deliver(createStreamResponse(['data: {"type":"test_complete","success":true}\n']))
    await flushPromises()
    expect((wrapper.vm as any).status).toBe('idle')
    expect(wrapper.find('[data-testid="alpha-search-test-model"]').exists()).toBe(false)
    wrapper.unmount()
  })

  it.each([
    { type: 'oauth' },
    { platform: 'grok' },
    { parent_account_id: 1 },
    { credentials: { openai_videos: null } },
    { extra: { synthetic_ui_test: true } }
  ])('does not expose standalone search for an inapplicable account: %j', async (patch) => {
    const wrapper = mountModal({ ...alphaAccount, ...patch })
    await wrapper.setProps({ show: true })
    await flushPromises()
    const single = wrapper.find('[data-testid="account-test-single-mode"]')
    if (single.exists()) await single.trigger('click')
    expect(wrapper.find('option[value="alpha_search"]').exists()).toBe(false)
    wrapper.unmount()
  })

})
