// @vitest-environment-options {"url":"https://www.usegoodai.com/"}
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { useRoute } from 'vue-router'
import { apiClient } from '@/api/client'
import { AxiosHeaders, type InternalAxiosRequestConfig } from 'axios'
import CustomPageView from '../CustomPageView.vue'

const { oldUrl, oldDraft } = vi.hoisted(() => {
  const oldUrl = location.href
  const oldDraft = localStorage.getItem('s2o:configuration-preview:v1')
  history.replaceState({}, '', '/?onboarding-preview=1')
  localStorage.setItem('s2o:configuration-preview:v1', JSON.stringify({ schemaVersion: 1, modules: [
    { id: 'quick-start', enabled: true, menuId: 'draft-target' },
  ] }))
  return { oldUrl, oldDraft }
})

afterAll(() => {
  history.replaceState({}, '', oldUrl)
  if (oldDraft === null) localStorage.removeItem('s2o:configuration-preview:v1')
  else localStorage.setItem('s2o:configuration-preview:v1', oldDraft)
})

// jsdom 24 has no AbortSignal.any; compose signals in the simulated DOM realm.
const abortAny = Object.getOwnPropertyDescriptor(AbortSignal, 'any')
beforeAll(() => {
  if (abortAny) return
  Object.defineProperty(AbortSignal, 'any', { configurable:true, value:(signals:AbortSignal[])=>{
    const controller=new AbortController()
    for (const signal of signals) {
      if(signal.aborted) controller.abort(signal.reason)
      else signal.addEventListener('abort',()=>controller.abort(signal.reason),{once:true})
    }
    return controller.signal
  } })
})
afterAll(()=>{ if(!abortAny) Reflect.deleteProperty(AbortSignal,'any') })

const { appStore, guideRoute, auth, adminSettings, canvasMode } = vi.hoisted(() => ({
  canvasMode: { production: false },
  guideRoute: { params: { id: 'docs' } },
  appStore: {
    publicSettingsLoaded: true,
    cachedPublicSettings: { quick_import_image_group_id: 47, custom_menu_items: [{ id: 'docs', url: 'https://example.com/docs' }] },
  },
  auth: { isAdmin: false, isAuthenticated: true, logoutVersion: 0, user: { id: 7 }, token: 'test-token' },
  adminSettings: { customMenuItems: [] as Array<{ id: string; url: string; visibility: string }> },
}))

vi.mock('@/components/layout/AppLayout.vue', () => ({
  default: { template: '<div><header><slot name="headerStatus" /></header><main><slot /></main></div>' },
}))
vi.mock('vue-router', async () => {
  const { reactive } = await import('vue')
  const route = reactive(guideRoute)
  return { useRoute: () => route }
})
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string) => {
      const messages: Record<string, string> = {
        'canvas.error.creationUncertain': 'Key creation is pending.',
        'canvas.error.savedConnectionMissing': 'No saved canvas connection was found.',
        'canvas.error.readyTimeout': 'The canvas did not report that it was ready.',
        'canvas.error.frameLoadTimeout': 'The canvas page has not finished loading.',
        'canvas.error.inspectionTimeout': 'The canvas did not report whether a connection is saved.',
        'canvas.error.resultTimeout': 'The canvas did not confirm that the connection was saved.',
      }
      return messages[key] ?? key
    },
    locale: { value: 'en' },
  }),
}))
vi.mock('@/i18n', () => ({ getLocale: () => 'en' }))
vi.mock('@/stores', () => ({ useAppStore: () => appStore }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => adminSettings }))
// Keep the existing v2 lifecycle fixtures scoped to their original protocol.
// The production entry is exercised with the real v3 host in the explicit test below.
vi.mock('@/features/canvas/hostEntry', async (importOriginal) => {
  const actual = await importOriginal<typeof import('@/features/canvas/hostEntry')>()
  return { ...actual, startLocalCanvasGroupHost: (...args: Parameters<typeof actual.startLocalCanvasGroupHost>) =>
    canvasMode.production ? actual.startLocalCanvasGroupHost(...args) : undefined }
})

let notifyResize: () => void
const wrappers: ReturnType<typeof mount>[] = []

function mountPage() {
  const wrapper = mount(CustomPageView, {
    attachTo: document.body,
    global: { stubs: { Icon: true, RouterLink: true } },
  })
  wrappers.push(wrapper)
  return wrapper
}

function canvasPeer(frame: HTMLIFrameElement) {
  const target = frame.contentWindow!
  const send = vi.spyOn(target, 'postMessage')
  const readyId = crypto.randomUUID()
  const deliver = (type: string, fields: object = {}) => window.dispatchEvent(new MessageEvent('message', {
    source: target,
    origin: 'https://canvas.usegoodai.com',
    data: { type: 'usegoodai:canvas:' + type, version: 2, readyId, ...fields },
  }))
  const request = () => send.mock.lastCall?.[0]
  return { target, send, deliver, request }
}

function mountEmbed() {
  const wrapper = mountPage()
  const shell = wrapper.get('.custom-embed-shell').element
  const button = wrapper.get<HTMLAnchorElement>('.custom-open-fab').element
  const size = { width: 800, height: 600 }
  let capturedPointer: number | null = null
  Object.defineProperties(shell, {
    clientWidth: { get: () => size.width }, clientHeight: { get: () => size.height },
  })
  Object.defineProperties(button, {
    offsetWidth: { value: 100 }, offsetHeight: { value: 32 },
    offsetLeft: { get: () => Number.parseFloat(button.style.left || '688') },
    offsetTop: { get: () => Number.parseFloat(button.style.top || '12') },
    setPointerCapture: { value: vi.fn((id: number) => { capturedPointer = id }) },
    hasPointerCapture: { value: (id: number) => capturedPointer === id },
    releasePointerCapture: { value: vi.fn(() => { capturedPointer = null }) },
  })
  return { wrapper, button, size }
}

async function pointer(button: HTMLElement, type: string, x: number, y: number, extra = {}) {
  const event = new MouseEvent(type, { clientX: x, clientY: y, bubbles: true, cancelable: true, ...extra })
  Object.defineProperties(event, {
    pointerId: { value: 1 }, isPrimary: { value: true },
  })
  button.dispatchEvent(event)
  await nextTick()
}

function click(button: HTMLElement, detail = 1) {
  const event = new MouseEvent('click', { bubbles: true, cancelable: true, detail })
  button.dispatchEvent(event)
  return event
}

describe('custom page open button', () => {
  beforeEach(() => {
    guideRoute.params.id = 'docs'
    canvasMode.production = false
    appStore.cachedPublicSettings.custom_menu_items = [{ id: 'docs', url: 'https://example.com/docs' }]
    auth.isAdmin = false
    adminSettings.customMenuItems = []
    localStorage.setItem('auth_token', 'sample.' + btoa(JSON.stringify({ user_id: 7, sid: 'synthetic-session' })) + '.sample')
    vi.stubGlobal('ResizeObserver', class {
      constructor(callback: () => void) { notifyResize = callback }
      observe() {}
      disconnect() {}
    })
  })

  afterEach(() => {
    wrappers.splice(0).forEach(wrapper => wrapper.unmount())
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    vi.useRealTimers()
    localStorage.removeItem('auth_token')
  })

  it.each(['canvas-demo-one', 'canvas-demo-two'])('uses the configured canvas URL without login parameters for %s', async (id) => {
    guideRoute.params.id = id
    appStore.cachedPublicSettings.custom_menu_items = [
      { id, url: 'https://canvas.usegoodai.com/', visibility: 'user' } as typeof appStore.cachedPublicSettings.custom_menu_items[number],
    ]
    const wrapper = mountPage()
    await nextTick()
    expect(wrapper.get('iframe').attributes('title')).toBe('canvas.title')
    expect(wrapper.find('.custom-open-fab').exists()).toBe(false)
    const source = wrapper.get('iframe').attributes('src')
    expect(source).toBe('https://canvas.usegoodai.com/')
  })

  it('shows the production v3 iframe without an overlay and reports loading in the header before handshake and delayed Key lookup', async () => {
    canvasMode.production = true
    Object.assign(appStore.cachedPublicSettings, { quick_import_gpt_group_ids: [48], quick_import_text_model_id: 'configured-text' })
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const originalAdapter = apiClient.defaults.adapter
    let releaseGroups!: () => void
    const delayedGroups = new Promise<void>(resolve => { releaseGroups = resolve })
    const adapter = vi.fn(async (req: InternalAxiosRequestConfig) => {
      if (req.url === '/groups/available') await delayedGroups
      return {
        config: req, status: 200, statusText: 'OK', headers: new AxiosHeaders(),
        data: { code: 0, data: req.url === '/groups/available'
          ? [{ id:47, name:'Image', status:'active', platform:'openai' }, { id:48, name:'Text', status:'active', platform:'openai' }]
          : { page:1, page_size:100, pages:1, total:2, items:
            [47,48].map(group_id => ({ id:group_id+100, user_id:7,group_id,key:'test-key-'+group_id, name:'Test',status:'active',
              created_at:'2026-01-01T00:00:00Z', last_used_at:null, quota:0,quota_used:0, expires_at:null,
              group:{ id:group_id, status:'active', platform:'openai' } })) } },
      }
    })
    apiClient.defaults.adapter = adapter
    try {
      const wrapper = mountPage()
      await nextTick()
      const frame = wrapper.get<HTMLIFrameElement>('iframe')
      const peer = canvasPeer(frame.element)
      expect(Array.from(frame.element.parentElement!.children)).toEqual([frame.element])
      expect(wrapper.get('main').text()).toBe('')
      expect(wrapper.get('header summary').text()).toBe('canvas.loadingPage')
      expect(wrapper.get('header [role="status"]').text()).toBe('canvas.loadingPage')
      await frame.trigger('load')
      expect(wrapper.get('main').text()).toBe('')
      expect(wrapper.get('header summary').text()).toBe('canvas.waiting')
      expect(adapter).not.toHaveBeenCalled()
      peer.deliver('ready')
      await flushPromises()
      const cap = peer.request()
      expect(cap.type).toBe('usegoodai:canvas:capabilities')
      peer.deliver('capabilities-result', { version:3, requestId:cap.requestId, ok:true })
      await flushPromises()
      const identity = peer.request()
      peer.deliver('identity-result', { version:3, requestId:identity.requestId, ok:true })
      await flushPromises()
      const inspect = peer.request()
      peer.deliver('inspected', { version:3, requestId:inspect.requestId, accountId:identity.accountId, sessionId:identity.sessionId,
        image:'never_connected',text:'never_connected' })
      await flushPromises()
      expect(adapter).toHaveBeenCalledWith(expect.objectContaining({url:'/groups/available'}))
      expect(wrapper.get('iframe').element).toBe(frame.element)
      expect(Array.from(frame.element.parentElement!.children)).toEqual([frame.element])
      expect(wrapper.get('main').text()).toBe('')
      expect(wrapper.get('header [role="status"]').text()).toBe('canvas.waiting')
      expect(peer.send.mock.calls.some(([packet])=>packet.type==='usegoodai:canvas:connect-group')).toBe(false)
      releaseGroups()
      await flushPromises()
      const deliveries = peer.send.mock.calls.map(([packet])=>packet).filter(packet=>packet.type==='usegoodai:canvas:connect-group')
      expect(deliveries.map(packet=>[packet.groupId, packet.route])).toEqual([
        ['47',{purpose:'image',protocol:'model-list'}],
        ['48',{purpose:'text',protocol:'responses',modelId:'configured-text'}],
      ])
    } finally {
      releaseGroups()
      apiClient.defaults.adapter = originalAdapter
      Reflect.deleteProperty(appStore.cachedPublicSettings,'quick_import_gpt_group_ids')
      Reflect.deleteProperty(appStore.cachedPublicSettings,'quick_import_text_model_id')
    }
  })

  it('does not restore a hidden enterprise page from the admin cache', () => {
    auth.isAdmin = true
    Object.assign(auth.user, { enterprise_id: 17 })
    try {
      const item = { id: 'docs', url: 'https://example.com/docs', visibility: 'user', show_for_enterprise: false }
      appStore.cachedPublicSettings.custom_menu_items = [item]
      const cached = { ...item, show_for_enterprise: true }
      adminSettings.customMenuItems = [cached]
      const wrapper = mountPage()
      expect(wrapper.find('iframe').exists()).toBe(false)
      wrapper.unmount()
    } finally {
      Reflect.deleteProperty(auth.user, 'enterprise_id')
    }
  })

  it('never embeds an invalid canvas menu URL', () => {
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], {
      url: 'https://canvas.usegoodai.com/?query=example', visibility: 'user',
    })
    const wrapper = mountPage()
    expect(wrapper.find('iframe').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toBe('canvas.error.menuInvalid')
  })

  it.each(['https://canvas.usegoodai.com/', 'https://canvas.usegoodai.com/?other=1'])(
    'blocks old admin-only canvas cache entries (%s)', (url) => {
      auth.isAdmin = true
      appStore.cachedPublicSettings.custom_menu_items = []
      adminSettings.customMenuItems = [{ id: 'docs', url, visibility: 'user' }]
      const wrapper = mountPage()
      expect(wrapper.find('iframe').exists()).toBe(false)
      expect(wrapper.get('[role="alert"]').text()).toBe('canvas.error.menuInvalid')
    },
  )

  it('ignores a late first load and restores the saved connection after the iframe reloads', async () => {
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const wrapper = mountPage()
    await nextTick()
    const frame = wrapper.get<HTMLIFrameElement>('iframe')
    const target = frame.element.contentWindow!
    const send = vi.spyOn(target, 'postMessage')
    const readyId = crypto.randomUUID()
    const deliver = (type: string, data: object = {}) => window.dispatchEvent(new MessageEvent('message', {
      source: target, origin: 'https://canvas.usegoodai.com',
      data: { type: 'usegoodai:canvas:' + type, version: 2, readyId, ...data },
    }))
    expect(wrapper.get('header [role="status"]').text()).toBe('canvas.loadingPage')
    expect(wrapper.find('main [role="status"]').exists()).toBe(false)
    deliver('ready')
    await flushPromises()
    const inspect = send.mock.lastCall?.[0]
    expect(inspect.type).toBe('usegoodai:canvas:inspect')
    deliver('inspected', { requestId: inspect.requestId, status: 'configured' })
    await nextTick()
    expect(wrapper.find('header [role="status"]').exists()).toBe(false)
    const count = send.mock.calls.length
    await frame.trigger('load')
    deliver('ready')
    expect(send).toHaveBeenCalledTimes(count)
    expect(wrapper.find('header button').exists()).toBe(false)
    await frame.trigger('load')
    const nextReadyId = crypto.randomUUID()
    deliver('ready', { readyId: nextReadyId })
    await flushPromises()
    const nextInspect = send.mock.lastCall?.[0]
    expect(nextInspect).toMatchObject({ type: 'usegoodai:canvas:inspect', readyId: nextReadyId })
    expect(nextInspect.requestId).not.toBe(inspect.requestId)
    deliver('inspected', { readyId: nextReadyId, requestId: nextInspect.requestId, status: 'configured' })
    await nextTick()
    expect(wrapper.get('iframe').element).toBe(frame.element)
    expect(wrapper.find('header [role="status"]').exists()).toBe(false)
  })

  it.each(['configured', 'waiting for ready', 'timed out waiting for ready'])('does not query or create keys on reload after %s', async (previous) => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const wrapper = mountPage()
    await nextTick()
    const frame = wrapper.get<HTMLIFrameElement>('iframe')
    const target = frame.element.contentWindow!
    const send = vi.spyOn(target, 'postMessage')
    const readyId = crypto.randomUUID()
    const deliver = (type: string, data: object = {}) => window.dispatchEvent(new MessageEvent('message', {
      source: target, origin: 'https://canvas.usegoodai.com',
      data: { type: 'usegoodai:canvas:' + type, version: 2, readyId, ...data },
    }))
    const original = apiClient.defaults.adapter
    const adapter = vi.fn()
    apiClient.defaults.adapter = adapter
    try {
      await frame.trigger('load')
      if (previous === 'configured') {
        deliver('ready')
        await flushPromises()
        deliver('inspected', { requestId: send.mock.lastCall?.[0].requestId, status: 'configured' })
        await nextTick()
      } else if (previous === 'timed out waiting for ready') {
        vi.advanceTimersByTime(10_000)
        await nextTick()
        expect(wrapper.get('header [role="status"]').text()).toBe('The canvas did not report that it was ready.')
      }
      await frame.trigger('load')
      deliver('ready')
      await flushPromises()
      deliver('inspected', { requestId: send.mock.lastCall?.[0].requestId, status: 'empty' })
      await flushPromises()
      expect(adapter).not.toHaveBeenCalled()
      expect(wrapper.get('header [role="status"]').text()).toBe('No saved canvas connection was found.')
      expect(wrapper.get('header button').text()).toBe('canvas.reconnect')
    } finally {
      apiClient.defaults.adapter = original
    }
  })

  it.each(['normal', 'late ready', 'late result'])('reuses the existing key after disconnect and re-entry (%s)', async (scenario) => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    const url = 'https://canvas.usegoodai.com/'
    appStore.cachedPublicSettings.custom_menu_items.push(
      { id: 'canvas', url, visibility: 'user' } as typeof appStore.cachedPublicSettings.custom_menu_items[number],
    )
    const original = apiClient.defaults.adapter
    const savedKey = {
      id: 12, user_id: 7, group_id: 47, key: 'synthetic-drawing-key', status: 'active',
      quota: 0, quota_used: 0, expires_at: null, group: { id: 47, status: 'active', platform: 'openai' },
    }
    const adapter = vi.fn(async (config: InternalAxiosRequestConfig) => ({
      config, headers: new AxiosHeaders(), status: 200, statusText: 'OK',
      data: { code: 0, data: { items: [savedKey], total: 1, page: 1, page_size: 100, pages: 1 } },
    }))
    apiClient.defaults.adapter = adapter
    const wrapper = mountPage()
    const navigate = async (id: string) => {
      useRoute().params.id = id
      await nextTick()
    }
    try {
      await navigate('canvas')
      const firstFrame = wrapper.get<HTMLIFrameElement>('iframe').element
      const prior = canvasPeer(firstFrame)
      prior.deliver('ready')
      await flushPromises()
      prior.deliver('inspected', { requestId: prior.request().requestId, status: 'configured' })
      await nextTick()
      expect(adapter).not.toHaveBeenCalled()

      await navigate('docs')
      expect(firstFrame.isConnected).toBe(false)
      await navigate('canvas')
      const frameWrapper = wrapper.get<HTMLIFrameElement>('iframe')
      const frame = frameWrapper.element
      const current = canvasPeer(frame)
      expect(wrapper.get('main').text()).toBe('')
      expect(wrapper.get('header [role="status"]').text()).toBe('canvas.loadingPage')
      if (scenario === 'late ready') {
        await frameWrapper.trigger('load')
        vi.advanceTimersByTime(10_000)
        await nextTick()
        expect(wrapper.get('header [role="status"]').text()).toBe('The canvas did not report that it was ready.')
        expect(adapter).not.toHaveBeenCalled()
        const sentBeforeLateReady = current.send.mock.calls.length
        vi.advanceTimersByTime(20_000)
        expect(current.send).toHaveBeenCalledTimes(sentBeforeLateReady)
      }
      current.deliver('ready')
      await flushPromises()
      expect(wrapper.get('main').text()).not.toContain('canvas.loadingPage')
      expect(current.request().type).toBe('usegoodai:canvas:inspect')
      prior.deliver('inspected', { requestId: current.request().requestId, status: 'empty' })
      await flushPromises()
      expect(adapter).not.toHaveBeenCalled()
      // Simulate the v2 peer's inspection after local storage removed the managed association.
      current.deliver('inspected', { requestId: current.request().requestId, status: 'empty' })
      await flushPromises()
      expect(adapter.mock.calls.map(([request]) => request.method)).toEqual(['get'])
      expect(current.request()).toMatchObject({ type: 'usegoodai:canvas:connect', groupId: '47', apiKey: savedKey.key })
      const sent = current.request()
      if (scenario === 'late result') {
        vi.advanceTimersByTime(30_000)
        await nextTick()
        expect(wrapper.get('header [role="status"]').text()).toBe('The canvas did not confirm that the connection was saved.')
        await wrapper.get('header summary').trigger('click')
        await wrapper.get('header button').trigger('click')
        current.deliver('ready')
        current.deliver('result', { requestId: sent.requestId, ok: true })
        await flushPromises()
        expect(current.request().type).toBe('usegoodai:canvas:hello')

        const nextReadyId = crypto.randomUUID()
        current.deliver('ready', { readyId: nextReadyId })
        await flushPromises()
        expect(current.request()).toMatchObject({ type: 'usegoodai:canvas:inspect', readyId: nextReadyId })
        current.deliver('inspected', { readyId: nextReadyId, requestId: current.request().requestId, status: 'configured' })
      } else {
        current.deliver('result', { requestId: sent.requestId, ok: true })
      }
      await nextTick()
      expect(wrapper.get('iframe').element).toBe(frame)
      expect(wrapper.find('header details').exists()).toBe(false)
      expect(adapter).toHaveBeenCalledTimes(1)
    } finally {
      apiClient.defaults.adapter = original
    }
  })

  it('reattaches after a cached parent returns and inspects without querying keys', async () => {
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const wrapper = mountPage()
    await nextTick()
    const frame = wrapper.get<HTMLIFrameElement>('iframe').element
    const peer = canvasPeer(frame)
    const original = apiClient.defaults.adapter
    const adapter = vi.fn()
    apiClient.defaults.adapter = adapter
    try {
      peer.deliver('ready')
      await flushPromises()
      const interrupted = peer.request().requestId
      window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true }))
      peer.deliver('inspected', { requestId: interrupted, status: 'empty' })
      await flushPromises()
      expect(adapter).not.toHaveBeenCalled()

      window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }))
      expect(peer.request().type).toBe('usegoodai:canvas:hello')
      peer.deliver('ready')
      await flushPromises()
      expect(peer.request()).toMatchObject({ type: 'usegoodai:canvas:inspect' })
      expect(peer.request().requestId).not.toBe(interrupted)
      peer.deliver('inspected', { requestId: peer.request().requestId, status: 'configured' })
      await nextTick()
      expect(adapter).not.toHaveBeenCalled()
      expect(wrapper.get('iframe').element).toBe(frame)
      expect(wrapper.find('header details').exists()).toBe(false)
    } finally {
      apiClient.defaults.adapter = original
    }
  })

  it('reopens the ready listener when the first iframe load is late', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const wrapper = mountPage()
    await nextTick()
    const frame = wrapper.get<HTMLIFrameElement>('iframe')
    const peer = canvasPeer(frame.element)
    expect(wrapper.get('main').text()).toBe('')
    expect(wrapper.get('header [role="status"]').text()).toBe('canvas.loadingPage')
    vi.advanceTimersByTime(10_000)
    await nextTick()
    expect(wrapper.get('header [role="status"]').text()).toBe('The canvas page has not finished loading.')
    expect(wrapper.get('main').text()).toBe('')
    expect(Array.from(frame.element.parentElement!.children)).toEqual([frame.element])
    await frame.trigger('load')
    expect(wrapper.get('main').text()).toBe('')
    expect(peer.request().type).toBe('usegoodai:canvas:hello')
    peer.deliver('ready')
    await flushPromises()
    expect(peer.request().type).toBe('usegoodai:canvas:inspect')
    peer.deliver('inspected', { requestId: peer.request().requestId, status: 'configured' })
    await nextTick()
    expect(wrapper.find('header details').exists()).toBe(false)
  })

  it.each([false, true])('opens a fresh iframe only when the user chooses to reopen (load fired: %s)', async (loaded) => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const wrapper = mountPage()
    await nextTick()
    const stalled = wrapper.get<HTMLIFrameElement>('iframe')
    if (loaded) await stalled.trigger('load')
    vi.advanceTimersByTime(10_000)
    await nextTick()
    expect(Array.from(stalled.element.parentElement!.children)).toEqual([stalled.element])
    expect(wrapper.get('header [role="status"]').text()).toBe(loaded
      ? 'The canvas did not report that it was ready.' : 'The canvas page has not finished loading.')
    await wrapper.get('header summary').trigger('click')
    expect(wrapper.get<HTMLDetailsElement>('header details').element.open).toBe(true)
    const reopen = wrapper.findAll('header button').find((button) => button.text() === 'canvas.reopenPage')!
    expect(wrapper.get('main').text()).toBe('')
    expect(wrapper.get('iframe').element).toBe(stalled.element)
    await reopen.trigger('click')
    const fresh = wrapper.get<HTMLIFrameElement>('iframe')
    expect(fresh.element).not.toBe(stalled.element)
    expect(fresh.attributes('src')).toBe(stalled.attributes('src'))
    expect(Array.from(fresh.element.parentElement!.children)).toEqual([fresh.element])
    expect(wrapper.get('main').text()).toBe('')
    expect(wrapper.get('header [role="status"]').text()).toBe('canvas.loadingPage')
  })

  it.each([false, true])('keeps an explicit retry across iframe load (ready before load: %s)', async (readyBeforeLoad) => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const wrapper = mountPage()
    await nextTick()
    const frame = wrapper.get<HTMLIFrameElement>('iframe')
    const peer = canvasPeer(frame.element)
    const original = apiClient.defaults.adapter
    const savedKey = {
      id: 1, user_id: 7, group_id: 47, status: 'active', key: 'synthetic-drawing-key',
      quota: 0, quota_used: 0, expires_at: null, group: { id: 47, status: 'active', platform: 'openai' },
    }
    const adapter = vi.fn(async (config: InternalAxiosRequestConfig) => ({
      config, headers: new AxiosHeaders(), status: 200, statusText: 'OK',
      data: { code: 0, data: { items: [savedKey], total: 1, page: 1, page_size: 100, pages: 1 } },
    }))
    apiClient.defaults.adapter = adapter
    try {
      await frame.trigger('load')
      vi.advanceTimersByTime(10_000)
      await nextTick()
      expect(wrapper.get('main').text()).toBe('')
      expect(wrapper.get('header [role="status"]').text()).toBe('The canvas did not report that it was ready.')
      await wrapper.get('header button').trigger('click')
      let priorInspection: string | undefined
      if (readyBeforeLoad) {
        peer.deliver('ready')
        await flushPromises()
        priorInspection = peer.request().requestId
      }
      await frame.trigger('load')
      if (priorInspection) {
        peer.deliver('inspected', { requestId: priorInspection, status: 'empty' })
        await flushPromises()
      }
      expect(adapter).not.toHaveBeenCalled()
      peer.deliver('ready')
      await flushPromises()
      peer.deliver('inspected', { requestId: peer.request().requestId, status: 'empty' })
      await flushPromises()
      expect(adapter.mock.calls.map(([request]) => [request.method, request.url])).toEqual([['get', '/keys']])
      expect(peer.request().type).toBe('usegoodai:canvas:connect')
      peer.deliver('result', { requestId: peer.request().requestId, ok: true })
      await nextTick()
      expect(wrapper.get('iframe').element).toBe(frame.element)
      expect(wrapper.find('header details').exists()).toBe(false)
    } finally {
      apiClient.defaults.adapter = original
    }
  })

  it('retries an inspection timeout in the existing iframe and ignores the old result', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const wrapper = mountPage()
    await nextTick()
    const frame = wrapper.get<HTMLIFrameElement>('iframe').element
    const target = frame.contentWindow!
    const send = vi.spyOn(target, 'postMessage')
    const readyId = crypto.randomUUID()
    const deliver = (type: string, data: object = {}) => window.dispatchEvent(new MessageEvent('message', {
      source: target, origin: 'https://canvas.usegoodai.com',
      data: { type: 'usegoodai:canvas:' + type, version: 2, readyId, ...data },
    }))
    deliver('ready')
    await flushPromises()
    const first = send.mock.lastCall?.[0].requestId
    vi.advanceTimersByTime(10_000)
    await nextTick()
    expect(wrapper.get('header [role="status"]').text()).toBe('The canvas did not report whether a connection is saved.')
    await wrapper.get('header summary').trigger('click')
    expect(wrapper.get<HTMLDetailsElement>('header details').element.open).toBe(true)
    const button = wrapper.get('header button')
    expect(button.text()).toBe('canvas.reconnect')
    await button.trigger('click')
    expect(wrapper.get('iframe').element).toBe(frame)
    expect(frame.contentWindow).toBe(target)
    expect(frame.src).toBe('https://canvas.usegoodai.com/')
    expect(wrapper.get('header [role="status"]').text()).toBe('canvas.waiting')
    deliver('ready')
    await flushPromises()
    const second = send.mock.lastCall?.[0].requestId
    expect(second).not.toBe(first)
    deliver('inspected', { requestId: first, status: 'configured' })
    await nextTick()
    expect(wrapper.get('header [role="status"]').text()).toBe('canvas.waiting')
    deliver('inspected', { requestId: second, status: 'configured' })
    await nextTick()
    expect(wrapper.find('header [role="status"]').exists()).toBe(false)
  })

  it('keeps an earlier unresolved creation pending when an in-place retry follows a handshake timeout', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url: 'https://canvas.usegoodai.com/', visibility: 'user' })
    const wrapper = mountPage()
    await nextTick()
    const frame = wrapper.get<HTMLIFrameElement>('iframe').element
    const peer = canvasPeer(frame)
    const operationName = 'usegoodai:canvas:create:7:47'
    const operation = JSON.stringify({ id: crypto.randomUUID(), start: Date.now() })
    localStorage.setItem(operationName, operation)
    Object.defineProperty(navigator, 'locks', {
      configurable: true, value: { request: (_name: string, _options: LockOptions, run: LockGrantedCallback) => run(null) },
    })
    const original = apiClient.defaults.adapter
    const adapter = vi.fn(async (config: InternalAxiosRequestConfig) => ({
      config, headers: new AxiosHeaders(), status: 200, statusText: 'OK',
      data: { code: 0, data: { items: [], total: 0, page: 1, page_size: 100, pages: 1 } },
    }))
    apiClient.defaults.adapter = adapter
    try {
      vi.advanceTimersByTime(10_000)
      await nextTick()
      expect(adapter).not.toHaveBeenCalled()
      await wrapper.get('header button').trigger('click')
      peer.deliver('ready')
      await flushPromises()
      expect(adapter).not.toHaveBeenCalled()
      peer.deliver('inspected', { requestId: peer.request().requestId, status: 'empty' })
      await flushPromises()
      expect(adapter.mock.calls.map(([request]) => [request.method, request.url])).toEqual([['get', '/keys']])
      expect(localStorage.getItem(operationName)).toBe(operation)
      expect(wrapper.get('iframe').element).toBe(frame)
    } finally {
      apiClient.defaults.adapter = original
      localStorage.removeItem(operationName)
      Reflect.deleteProperty(navigator, 'locks')
    }
  })

  it('does not repeat a pending creation when navigating to another canvas menu after a retry', async () => {
    const url = 'https://canvas.usegoodai.com/'
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url, visibility: 'user' })
    appStore.cachedPublicSettings.custom_menu_items.push({ id: 'other-canvas', url, visibility: 'user' } as typeof appStore.cachedPublicSettings.custom_menu_items[number])
    const wrapper = mountPage()
    await nextTick()
    const firstTarget = wrapper.get<HTMLIFrameElement>('iframe').element.contentWindow!
    const firstSend = vi.spyOn(firstTarget, 'postMessage')
    const firstReady = crypto.randomUUID()
    const firstMessage = (type: string, data: object = {}) => window.dispatchEvent(new MessageEvent('message', {
      source: firstTarget, origin: 'https://canvas.usegoodai.com',
      data: { type: 'usegoodai:canvas:' + type, version: 2, readyId: firstReady, ...data },
    }))
    firstMessage('ready')
    await flushPromises()
    firstMessage('inspected', { requestId: firstSend.mock.lastCall?.[0].requestId, status: 'storage_failed' })
    await nextTick()
    await wrapper.get('header button').trigger('click')
    const operationName = 'usegoodai:canvas:create:7:47'
    localStorage.setItem(operationName, JSON.stringify({ id: crypto.randomUUID(), start: Date.now() }))
    Object.defineProperty(navigator, 'locks', {
      configurable: true, value: { request: (_name: string, _options: LockOptions, run: LockGrantedCallback) => run(null) },
    })
    const original = apiClient.defaults.adapter
    const adapter = vi.fn(async (config: InternalAxiosRequestConfig) => ({
      config, headers: new AxiosHeaders(), status: 200, statusText: 'OK',
      data: { code: 0, data: { items: [], total: 0, page: 1, page_size: 100, pages: 1 } },
    }))
    apiClient.defaults.adapter = adapter
    try {
      useRoute().params.id = 'other-canvas'
      await nextTick()
      const target = wrapper.get<HTMLIFrameElement>('iframe').element.contentWindow!
      const send = vi.spyOn(target, 'postMessage')
      const readyId = crypto.randomUUID()
      const deliver = (type: string, data: object = {}) => window.dispatchEvent(new MessageEvent('message', {
        source: target, origin: 'https://canvas.usegoodai.com',
        data: { type: 'usegoodai:canvas:' + type, version: 2, readyId, ...data },
      }))
      deliver('ready')
      await flushPromises()
      const inspect = send.mock.lastCall?.[0]
      expect(inspect.type).toBe('usegoodai:canvas:inspect')
      deliver('inspected', { requestId: inspect.requestId, status: 'empty' })
      await flushPromises()
      expect(adapter.mock.calls.map(([config]) => [config.method, config.url])).toEqual([['get', '/keys']])
      expect(wrapper.get('[role="status"]').text()).toBe('Key creation is pending.')
    } finally {
      apiClient.defaults.adapter = original
      localStorage.removeItem(operationName)
      Reflect.deleteProperty(navigator, 'locks')
    }
  })

  it.each([undefined, false, true])('honors the per-menu hide button setting %s while keeping the iframe', (hidden) => {
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { hide_open_button: hidden })
    const wrapper = mountPage()
    expect(wrapper.find('.custom-open-fab').exists()).toBe(hidden !== true)
    expect(wrapper.get('iframe').attributes('src')).toBe('https://example.com/docs')
    expect(wrapper.get('iframe').attributes('referrerpolicy')).toBe('no-referrer')
  })

  it('uses only the public shop URL in both the frame and the new tab for an admin menu', () => {
    auth.isAdmin = true
    appStore.cachedPublicSettings.custom_menu_items = []
    const url = 'https://shop.example.com/store?shop=7&item=red%20book#order'
    adminSettings.customMenuItems = [{ id: 'docs', url, visibility: 'admin' }]
    const { wrapper, button } = mountEmbed()
    const frame = wrapper.get('iframe')
    expect(frame.attributes('src')).toBe(url)
    expect(button.href).toBe(url)
    expect(frame.attributes('referrerpolicy')).toBe('no-referrer')
  })

  it('preserves the embedded URL, secure link attributes, and normal clicks with small pointer movements', async () => {
    appStore.cachedPublicSettings.custom_menu_items[0].url = 'https://docs.usegoodai.com/guide'
    const { wrapper, button } = mountEmbed()
    expect(button.href).toBe(wrapper.get('iframe').attributes('src'))
    expect(wrapper.get('iframe').attributes('referrerpolicy')).toBeUndefined()
    expect(button.href).toContain('user_id=7')
    expect(button.href).toContain('token=test-token')
    expect(button.target).toBe('_blank')
    expect(button.rel).toBe('noopener noreferrer')
    await pointer(button, 'pointerdown', 700, 24)
    await pointer(button, 'pointermove', 702, 25)
    await pointer(button, 'pointerup', 702, 25)
    expect(button.style.left).toBe('')
    expect(click(button).defaultPrevented).toBe(false)
    expect(click(button, 0).defaultPrevented).toBe(false)
  })

  it('captures the pointer across iframe content and suppresses only the click following a drag', async () => {
    const { button } = mountEmbed()
    await pointer(button, 'pointerdown', 700, 24)
    expect(button.setPointerCapture).toHaveBeenCalledWith(1)
    await pointer(button, 'pointermove', 200, 124)
    expect(button.style.left).toBe('188px')
    expect(button.style.top).toBe('112px')
    await pointer(button, 'pointerup', 200, 124)
    expect(button.releasePointerCapture).toHaveBeenCalledWith(1)
    expect(click(button).defaultPrevented).toBe(true)
    expect(click(button).defaultPrevented).toBe(false)
    await pointer(button, 'pointerdown', 200, 124)
    await pointer(button, 'pointermove', 220, 124)
    await pointer(button, 'pointerup', 220, 124)
    expect(click(button, 0).defaultPrevented).toBe(false)
  })

  it('keeps the button inside each boundary and reachable when the container shrinks', async () => {
    const { button, size } = mountEmbed()
    await pointer(button, 'pointerdown', 700, 24)
    await pointer(button, 'pointermove', -1000, -1000)
    expect([button.style.left, button.style.top]).toEqual(['0px', '0px'])
    await pointer(button, 'pointermove', 2000, 2000)
    expect([button.style.left, button.style.top]).toEqual(['700px', '568px'])
    await pointer(button, 'pointerup', 2000, 2000)
    size.width = 300
    size.height = 200
    notifyResize()
    await nextTick()
    expect([button.style.left, button.style.top]).toEqual(['200px', '168px'])
  })

  it('stops moving on cancellation or lost pointer capture and permits the next normal click', async () => {
    const { button } = mountEmbed()
    for (const endEvent of ['pointercancel', 'lostpointercapture']) {
      await pointer(button, 'pointerdown', 700, 24)
      await pointer(button, 'pointermove', 500, 124)
      await pointer(button, endEvent, 500, 124)
      const position = button.style.cssText
      await pointer(button, 'pointermove', 400, 224)
      expect(button.style.cssText).toBe(position)
      await pointer(button, 'pointerdown', 500, 124)
      await pointer(button, 'pointerup', 500, 124)
      expect(click(button).defaultPrevented).toBe(false)
    }
  })

  it('leaves secondary mouse button gestures alone', async () => {
    const { button } = mountEmbed()
    await pointer(button, 'pointerdown', 700, 24, { button: 2 })
    await pointer(button, 'pointermove', 500, 124)
    expect(button.setPointerCapture).not.toHaveBeenCalled()
    expect(button.style.left).toBe('')
  })

  it('keeps Markdown pages separate from the embedded-page controls', async () => {
    appStore.cachedPublicSettings.custom_menu_items = [{ id: 'docs', url: 'md:guide' }]
    vi.stubGlobal('fetch', vi.fn().mockResolvedValue({ ok: true, text: async () => '# Guide' }))
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.find('.custom-open-fab').exists()).toBe(false)
    expect(wrapper.find('iframe').exists()).toBe(false)
    expect(wrapper.get('.markdown-page-content h1').text()).toBe('Guide')
  })
  it('renders the built-in quick start without fetching a page or building an iframe URL despite an old preview draft', async () => {
    guideRoute.params.id = 'onboarding-quick-start'
    appStore.cachedPublicSettings.custom_menu_items = [{ id: 'onboarding-quick-start', url: 'md:legacy' }]
    const fetchPage = vi.fn().mockResolvedValue({ ok: true, text: async () => '# Legacy' })
    vi.stubGlobal('fetch', fetchPage)
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.find('.s2o-quick-start').exists()).toBe(true)
    expect(wrapper.find('iframe').exists()).toBe(false)
    expect(wrapper.find('.custom-open-fab').exists()).toBe(false)
    expect(fetchPage).not.toHaveBeenCalled()
    expect(wrapper.find('#windows-command').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('SITE_INSTALL_BASE')
    expect(wrapper.find('.s2o-quick-start h1').text()).toBe('快速开始')
  })

  it.each([
    { id: 'onboarding-quick-start', article: true },
    { id: 'draft-target', article: false },
  ])('keeps Canvas layout and the built-in article mutually exclusive for $id', async ({ id, article }) => {
    guideRoute.params.id = id
    appStore.cachedPublicSettings.custom_menu_items = [
      { id, url: 'https://canvas.usegoodai.com/', visibility: 'user' } as typeof appStore.cachedPublicSettings.custom_menu_items[number],
    ]
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.find('.s2o-quick-start').exists()).toBe(article)
    expect(wrapper.find('iframe[title="canvas.title"]').exists()).toBe(!article)
    expect(wrapper.find('.canvas-page-layout').exists()).toBe(!article)
    expect(wrapper.find('.canvas-status-trigger').exists()).toBe(!article)
  })

  it('keeps the built-in article readable with onboarding=off and preserves missing-menu handling', async () => {
    history.replaceState({}, '', '/custom/onboarding-quick-start?onboarding=off')
    guideRoute.params.id = 'onboarding-quick-start'
    appStore.cachedPublicSettings.custom_menu_items = [{ id: 'onboarding-quick-start', url: 'https://example.com/ignored' }]
    const wrapper = mountPage(); await flushPromises()
    expect(wrapper.find('.s2o-quick-start').exists()).toBe(true)
    expect(wrapper.find('iframe').exists()).toBe(false)
    wrapper.unmount(); wrappers.pop()
    appStore.cachedPublicSettings.custom_menu_items = []
    const missing = mountPage(); await flushPromises()
    expect(missing.text()).toContain('customPage.notFoundTitle')
    expect(missing.find('.s2o-quick-start').exists()).toBe(false)
    history.replaceState({}, '', '/')
  })

})
