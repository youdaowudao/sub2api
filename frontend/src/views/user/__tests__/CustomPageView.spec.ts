// @vitest-environment-options {"url":"https://www.usegoodai.com/"}
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { useRoute } from 'vue-router'
import { apiClient } from '@/api/client'
import { AxiosHeaders, type InternalAxiosRequestConfig } from 'axios'
import CustomPageView from '../CustomPageView.vue'

const { appStore, guideRoute, auth, adminSettings } = vi.hoisted(() => ({
  guideRoute: { params: { id: 'docs' } },
  appStore: {
    publicSettingsLoaded: true,
    cachedPublicSettings: { quick_import_image_group_id: 47, custom_menu_items: [{ id: 'docs', url: 'https://example.com/docs' }] },
  },
  auth: { isAdmin: false, isAuthenticated: true, logoutVersion: 0, user: { id: 7 }, token: 'test-token' },
  adminSettings: { customMenuItems: [] as Array<{ id: string; url: string; visibility: string }> },
}))

vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('vue-router', async () => {
  const { reactive } = await import('vue')
  const route = reactive(guideRoute)
  return { useRoute: () => route }
})
vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string) => key === 'canvas.error.creationUncertain' ? 'Key creation is pending.' : key,
    locale: { value: 'en' },
  }),
}))
vi.mock('@/i18n', () => ({ getLocale: () => 'en' }))
vi.mock('@/stores', () => ({ useAppStore: () => appStore }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/adminSettings', () => ({ useAdminSettingsStore: () => adminSettings }))
let notifyResize: () => void
const wrappers: ReturnType<typeof mount>[] = []

function mountPage() {
  const wrapper = mount(CustomPageView, {
    attachTo: document.body,
    global: { stubs: { AppLayout: { template: '<div><slot /></div>' }, Icon: true, RouterLink: true } },
  })
  wrappers.push(wrapper)
  return wrapper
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

  it('ends the successful iframe handshake until the user explicitly creates a new one', async () => {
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
    deliver('ready')
    await flushPromises()
    const inspect = send.mock.lastCall?.[0]
    expect(inspect.type).toBe('usegoodai:canvas:inspect')
    deliver('inspected', { requestId: inspect.requestId, status: 'configured' })
    await nextTick()
    expect(wrapper.get('[role="status"]').text()).toBe('canvas.existing')
    const count = send.mock.calls.length
    await frame.trigger('load')
    deliver('ready')
    expect(send).toHaveBeenCalledTimes(count)
    const retry = wrapper.findAll('button').find((item) => item.text() === 'canvas.reconnect')
    expect(retry).toBeDefined()
    await retry?.trigger('click')
    await nextTick()
    expect(wrapper.get<HTMLIFrameElement>('iframe').element).not.toBe(frame.element)
    expect(wrapper.get('[role="status"]').text()).toBe('canvas.waiting')
  })

  it('does not repeat a pending creation when navigating to another canvas menu after a retry', async () => {
    const url = 'https://canvas.usegoodai.com/'
    Object.assign(appStore.cachedPublicSettings.custom_menu_items[0], { url, visibility: 'user' })
    appStore.cachedPublicSettings.custom_menu_items.push({ id: 'other-canvas', url, visibility: 'user' } as typeof appStore.cachedPublicSettings.custom_menu_items[number])
    const wrapper = mountPage()
    await nextTick()
    const retry = wrapper.findAll('button').find((button) => button.text() === 'canvas.reconnect')
    expect(retry).toBeDefined()
    await retry?.trigger('click')
    await nextTick()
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
    expect(wrapper.get('iframe').attributes('src')).toContain('https://example.com/docs')
  })

  it('preserves the embedded URL, secure link attributes, and normal clicks with small pointer movements', async () => {
    const { wrapper, button } = mountEmbed()
    expect(button.href).toBe(wrapper.get('iframe').attributes('src'))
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
  it('renders the bound built-in quick start without fetching a page or building an iframe URL', async () => {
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
    expect(wrapper.findAll('#windows-command')).toHaveLength(1)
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
