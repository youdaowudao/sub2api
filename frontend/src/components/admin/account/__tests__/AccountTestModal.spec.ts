import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import AccountTestModal from '../AccountTestModal.vue'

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
    const startButton = buttons.find((button) => button.text().includes('admin.accounts.startTest'))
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
    const startButton = buttons.find((button) => button.text().includes('admin.accounts.startTest'))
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
    const start = () => wrapper.findAll('button').find(button => button.text().includes('admin.accounts.startTest'))!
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

  it('does not retain results when switching into or out of standalone search', async () => {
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

  it.each(['error', 'event'] as const)('ignores a late %s from an ordinary test while a new search is running', async (late) => {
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
    expect((wrapper.vm as any).status).toBe('connecting')
    expect(oldSignal.aborted).toBe(false)
    finishOld()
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
