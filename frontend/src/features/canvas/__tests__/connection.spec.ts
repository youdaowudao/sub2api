// @vitest-environment-options {"url":"https://www.usegoodai.com/"}
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { createMemoryHistory, createRouter, RouterView } from 'vue-router'
import { defineComponent, nextTick } from 'vue'
import AppLayout from '@/components/layout/AppLayout.vue'
import CanvasImportView from '@/views/user/CanvasImportView.vue'
import CustomPageView from '@/views/user/CustomPageView.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { i18n, initI18n } from '@/i18n'
import type { PublicSettings, User } from '@/types'
import axios, { AxiosError, AxiosHeaders, type AxiosRequestTransformer, type InternalAxiosRequestConfig } from 'axios'
import { apiClient } from '@/api/client'
import { authAPI } from '@/api/auth'
import { canvasMenuMode, CANVAS_URL } from '../menu'
import { confirmCanvasCreation, confirmCanvasKey, resolveCanvasKey } from '../key'
import { startCanvasConnection, startManualCanvasConnection, type CanvasHandoff } from '../connection'
import { captureCanvasIdentity, captureCanvasSession } from '../session'
import type { CanvasKeyContext } from '../key'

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

const CANVAS_ORIGIN = new URL(CANVAS_URL).origin
const fake = 'synthetic-panel-token'
const controller = new AbortController()
const context: CanvasKeyContext = {
  accountId: 12,
  groupId: 47,
  signal: controller.signal,
  isCurrent: (token) => token === fake,
}

function key(id: number, status = 'active') {
  return {
    id,
    user_id: context.accountId,
    group_id: context.groupId,
    name: '既有 Key',
    key: 'synthetic-image-key-' + id,
    status,
    created_at: '2026-11-01T10:00:00Z',
    last_used_at: null,
    quota: 0,
    quota_used: 0,
    expires_at: null,
    group: { id: context.groupId, status: 'active', platform: 'openai' },
  }
}

function page(items: ReturnType<typeof key>[], extra: Record<string, unknown> = {}) {
  return { items, page: 1, page_size: 100, pages: 1, total: items.length, ...extra }
}

function response(config: InternalAxiosRequestConfig, data: unknown, headers = new AxiosHeaders()) {
  return { config, data: { code: 0, data }, headers, status: 200, statusText: 'OK' }
}

function rejected(config: InternalAxiosRequestConfig, status: number, data: object = {}, headers = new AxiosHeaders()) {
  return new AxiosError('Synthetic response failure', undefined, config, undefined, {
    ...response(config, null), status, data, headers,
  })
}

function mockLocks() {
  const tails = new Map<string, Promise<unknown>>()
  Object.defineProperty(navigator, 'locks', {
    configurable: true,
    value: {
      request: vi.fn((name: string, options: LockOptions | LockGrantedCallback, callback?: LockGrantedCallback) => {
        const run = typeof options === 'function' ? options : callback!
        const next = (tails.get(name) ?? Promise.resolve()).then(() => run(null))
        tails.set(name, next.then(() => undefined, () => undefined))
        return next
      }),
    },
  })
}

function signedIn() {
  const pinia = createPinia()
  const app = useAppStore(pinia)
  const auth = useAuthStore(pinia)
  app.cachedPublicSettings = { quick_import_image_group_id: context.groupId } as PublicSettings
  app.publicSettingsLoaded = true
  const login = 'sample.' + btoa(JSON.stringify({ user_id: context.accountId, sid: 'synthetic-session' })) + '.sample'
  localStorage.setItem('auth_token', login)
  auth.user = { id: context.accountId, role: 'user' } as User
  auth.token = login
  return { pinia, app, auth, login }
}

function menu(id: string, url = CANVAS_URL) {
  return { id, url, visibility: 'user' as const, label: '画布', icon_svg: '', sort_order: 0 }
}

describe('canvas menu from existing settings', () => {
  it('accepts different configured IDs and preserves guide and Markdown priority', () => {
    expect(canvasMenuMode(menu('synthetic-a'))).toBe('canvas')
    expect(canvasMenuMode(menu('synthetic-b'))).toBe('canvas')
    expect(canvasMenuMode(menu('guide'), 'guide')).toBeNull()
    expect(canvasMenuMode({ ...menu('docs'), page_slug: 'example' })).toBeNull()
    expect(canvasMenuMode(menu('old', 'https://example.test/docs'))).toBeNull()
  })

  it.each([
    CANVAS_ORIGIN + '/other',
    CANVAS_URL + '?source=other',
    CANVAS_URL + '#other',
    'http://canvas.usegoodai.com/',
    'https://canvas.usegoodai.com:8443/',
  ])('rejects a canvas URL that would otherwise get login query parameters (%s)', (url) => {
    expect(canvasMenuMode(menu('synthetic-a', url))).toBe('invalid')
  })
})

describe('canvas key using the existing panel API', () => {
  const originalAdapter = apiClient.defaults.adapter

  beforeEach(() => {
    localStorage.clear()
    localStorage.setItem('auth_token', fake)
    mockLocks()
    vi.stubGlobal('crypto', { randomUUID: () => '00000000-0000-4000-8000-000000000001' })
  })

  afterEach(() => {
    apiClient.defaults.adapter = originalAdapter
    Reflect.deleteProperty(navigator, 'locks')
    localStorage.clear()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it('keeps bridge authentication failure in the current document without clearing the local session', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => { throw rejected(cfg, 401) })
    apiClient.defaults.adapter = adapter
    localStorage.setItem('refresh_token','synthetic-refresh')
    await expect(apiClient.get('/groups/available', {
      passthroughUnauthorized:true, sessionGuard:() => true,
    } as import('@/api/client').SessionRequestOptions)).rejects.toMatchObject({ status:401, code:'UNAUTHORIZED' })
    expect(adapter).toHaveBeenCalledOnce()
    expect(localStorage.getItem('auth_token')).toBe(fake)
    expect(localStorage.getItem('refresh_token')).toBe('synthetic-refresh')
    expect(window.location.pathname).toBe('/')
  })

  it('binds the login independently of the drawing group and still checks logout and renewal', async () => {
    const { app, auth, login } = signedIn()
    const identity = captureCanvasIdentity(auth)
    const drawing = captureCanvasSession(app, auth)
    app.cachedPublicSettings!.quick_import_image_group_id = -1
    expect(identity.accountId).toBe(context.accountId)
    expect(identity.isCurrent(login)).toBe(true)
    expect(drawing.isCurrent(login)).toBe(false)
    expect(identity.isCurrent(login.replace(/sample$/, 'renewed'))).toBe(true)

    auth.user = { id: context.accountId + 1, role: 'user' } as User
    expect(identity.isCurrent(login)).toBe(false)
    auth.user = { id: context.accountId, role: 'user' } as User
    auth.token = null
    expect(identity.isCurrent(login)).toBe(false)
  })

  it.each([true, false])('connects a composite group with an existing key: %s', async existing => {
    const item = key(2)
    item.group.platform = 'composite'
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') return response(cfg, item)
      return response(cfg, cfg.url === '/groups/available' ? [item.group] : page(existing ? [item] : []))
    })
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).resolves.toBe(item.key)
    expect(adapter).toHaveBeenCalledTimes(existing ? 1 : 3)
  })

  it('selects the newest valid key from the configured group on an initial import', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, page([key(6, 'inactive'), key(5), key(4)])))
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).resolves.toBe(key(5).key)
    expect(adapter).toHaveBeenCalledTimes(1)
    expect(adapter.mock.calls[0][0].params).toMatchObject({
      group_id: context.groupId, sort_by: 'created_at', sort_order: 'desc',
    })
    expect(adapter.mock.calls[0][0].params.status).toBeUndefined()
  })

  it('checks the current group before its first creation and uses the agreed name', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') return response(cfg, { ...key(2), group: undefined })
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page([]))
    })
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).resolves.toBe(key(2).key)
    expect(adapter.mock.calls.map(([cfg]) => [cfg.method, cfg.url])).toEqual([
      ['get', '/keys'], ['get', '/groups/available'], ['post', '/keys'],
    ])
    expect(JSON.parse(adapter.mock.calls[2][0].data)).toEqual({ name: '画图视频', group_id: context.groupId })
    expect(adapter.mock.calls[2][0].headers.get('Idempotency-Key')).toBeTruthy()
  })

  it.each([
    page([], { pages: 0 }),
    page([key(2, 'inactive')]),
    page([{ ...key(2), user_id: 99 }]),
  ])('does not create after an uncertain or nonempty list', async (data) => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, data))
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).rejects.toBeDefined()
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys'])
  })

  it('reads current state after an idempotency replay and never uses the old response key', async () => {
    let reads = 0
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') return response(cfg, key(1), new AxiosHeaders({ 'X-Idempotency-Replayed': 'true' }))
      if (cfg.url === '/groups/available') return response(cfg, [key(2).group])
      return response(cfg, ++reads === 1 ? page([]) : page([key(2)]))
    })
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).resolves.toBe(key(2).key)
    expect(adapter).toHaveBeenCalledTimes(4)
  })

  it('ends a replayed operation but only creates on a later explicitly empty read', async () => {
    const oldOperation = '00000000-0000-4000-8000-000000000099'
    const name = 'usegoodai:canvas:create:12:47'
    localStorage.setItem(name, JSON.stringify({ id: oldOperation, start: Date.now() }))
    let posts = 0
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') return ++posts === 1
        ? response(cfg, key(1), new AxiosHeaders({ 'X-Idempotency-Replayed': 'true' }))
        : response(cfg, { ...key(2), group: undefined })
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page([]))
    })
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context, true)).rejects.toMatchObject({ kind: 'creationUncertain' })
    expect(posts).toBe(1)
    expect(localStorage.getItem(name)).toBeNull()
    await expect(resolveCanvasKey(context, true)).resolves.toBe(key(2).key)
    const ids = adapter.mock.calls.filter(([cfg]) => cfg.method === 'post').map(([cfg]) => cfg.headers.get('Idempotency-Key'))
    expect(ids[0]).toBe(oldOperation)
    expect(ids[1]).not.toBe(oldOperation)
  })

  it('rechecks only the selected record when a user confirms and rejects a changed group', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, { ...key(3), group_id: 11 }))
    apiClient.defaults.adapter = adapter
    await expect(confirmCanvasKey(context, 3)).rejects.toMatchObject({ kind: 'keyChanged' })
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys/3'])
    adapter.mockImplementationOnce(async (cfg) => response(cfg, key(3)))
    await expect(confirmCanvasKey(context, 3)).resolves.toBe(key(3).key)
  })

  it('uses one creation when two automatic windows ask at the same time', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') return response(cfg, { ...key(2), group: undefined })
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page([]))
    })
    apiClient.defaults.adapter = adapter
    await expect(Promise.all([resolveCanvasKey(context), resolveCanvasKey(context)])).resolves.toEqual([key(2).key, key(2).key])
    expect(adapter).toHaveBeenCalledTimes(3)
  })

  it.each(['open', 'closed before list', 'closed before write'])('shares a pending lookup with an explicit retry (%s)', async (scenario) => {
    const operationId = '00000000-0000-4000-8000-000000000099'
    localStorage.setItem('usegoodai:canvas:create:12:47', JSON.stringify({ id: operationId, start: Date.now() }))
    let releaseList: (() => void) | undefined
    let open = true
    let reads = 0
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') return response(cfg, { ...key(2), group: undefined })
      if (cfg.url === '/groups/available') {
        if (scenario === 'closed before write') open = false
        return response(cfg, [key(2).group])
      }
      if (++reads > 1) return response(cfg, page([]))
      return new Promise<ReturnType<typeof response>>((resolve) => {
        releaseList = () => resolve(response(cfg, page([])))
      })
    })
    apiClient.defaults.adapter = adapter
    const first = resolveCanvasKey(context)
    await flushPromises()
    expect(releaseList).toBeDefined()
    const retry = resolveCanvasKey(context, true, () => open)
    const outcomes = Promise.allSettled([first, retry])
    if (scenario === 'closed before list') open = false
    releaseList?.()
    if (scenario === 'open') {
      expect(await outcomes).toEqual([
        { status: 'fulfilled', value: key(2).key }, { status: 'fulfilled', value: key(2).key },
      ])
      const posts = adapter.mock.calls.filter(([cfg]) => cfg.method === 'post')
      expect(posts).toHaveLength(1)
      expect(posts[0][0].headers.get('Idempotency-Key')).toBe(operationId)
    } else {
      expect(await outcomes).toMatchObject([{ status: 'rejected' }, { status: 'rejected' }])
      expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(scenario === 'closed before list'
        ? ['/keys'] : ['/keys', '/groups/available'])
      expect(JSON.parse(localStorage.getItem('usegoodai:canvas:create:12:47') ?? '{}').id).toBe(operationId)
    }
  })

  it('returns choices rather than handing off a key obtained after a manual creation timeout', async () => {
    let reads = 0
    const sameName = { ...key(2), name: '画图视频' }
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') throw { code: 'ECONNABORTED' }
      if (cfg.url === '/groups/available') return response(cfg, [key(2).group])
      return response(cfg, ++reads === 1 ? page([]) : page([sameName]))
    })
    apiClient.defaults.adapter = adapter
    await expect(confirmCanvasCreation(context)).resolves.toMatchObject({ page: { keys: [sameName] } })
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys', '/groups/available', '/keys', '/keys'])
  })

  it('does not create if the group checked at manual confirmation is already nonempty', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, page([key(2)])))
    apiClient.defaults.adapter = adapter
    await expect(confirmCanvasCreation(context)).resolves.toMatchObject({ page: { keys: [key(2)] } })
    expect(adapter).toHaveBeenCalledTimes(1)
  })

  it('refuses to send a key when the selected configured group is not available', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, cfg.url === '/groups/available'
      ? [{ ...key(1).group, platform: 'anthropic' }] : page([])))
    apiClient.defaults.adapter = adapter
    await expect(confirmCanvasCreation(context)).rejects.toMatchObject({ kind: 'groupUnavailable' })
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys', '/groups/available'])
  })

  it('cannot send the first creation using a token changed after the group check', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.url === '/groups/available') {
        localStorage.setItem('auth_token', 'synthetic-other-session')
        return response(cfg, [key(2).group])
      }
      return response(cfg, page([]))
    })
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).rejects.toBeDefined()
    expect(adapter.mock.calls.map(([cfg]) => cfg.method)).toEqual(['get', 'get'])
    expect(localStorage.getItem('auth_token')).toBe('synthetic-other-session')
  })

  it.each(['cancel before adapter', 'switch before adapter'])('clears the unsent operation on %s', async (scenario) => {
    const writable = new AbortController()
    const originalTransform = apiClient.defaults.transformRequest
    const transform = Array.isArray(originalTransform) ? originalTransform : originalTransform ? [originalTransform] : []
    apiClient.defaults.transformRequest = [
      ...transform,
      function (data: unknown) {
        if (this.method === 'post') {
          if (scenario === 'cancel before adapter') writable.abort()
          else localStorage.setItem('auth_token', 'synthetic-other-session')
        }
        return data
      } as AxiosRequestTransformer,
    ]
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg,
      cfg.url === '/groups/available' ? [key(2).group] : page([])))
    apiClient.defaults.adapter = adapter
    try {
      await expect(confirmCanvasCreation({ ...context, signal: writable.signal })).rejects.toBeDefined()
      expect(adapter.mock.calls.map(([cfg]) => cfg.method)).toEqual(['get', 'get'])
      expect(localStorage.getItem('usegoodai:canvas:create:12:47')).toBeNull()
    } finally {
      apiClient.defaults.transformRequest = originalTransform
    }
  })

  const retryScenarios = ['same session', 'session changed', 'switch before retry adapter', 'past deadline']
  it.each(retryScenarios)('guards a 401 resubmission for %s', async (scenario) => {
    if (scenario === 'past deadline') vi.useFakeTimers({ toFake: ['Date'] })
    const { login, app, auth } = signedIn()
    localStorage.setItem('refresh_token', 'synthetic-refresh')
    const ctx = await captureCanvasSession(app, auth).resolve(context.signal)
    const name = 'usegoodai:canvas:create:12:47'
    const operationId = '00000000-0000-4000-8000-000000000099'
    localStorage.setItem(name, JSON.stringify({ id: operationId, start: Date.now() - 119_000 }))
    const renewed = login.replace(/sample$/, 'renewed')
    const refresh = vi.spyOn(axios, 'post').mockImplementationOnce(async () => {
      if (scenario === 'past deadline') vi.setSystemTime(Date.now() + 1_001)
      if (scenario === 'session changed') {
        localStorage.setItem('auth_token', 'synthetic-other-session')
        localStorage.setItem('refresh_token', 'synthetic-other-refresh')
      }
      return { data: { code: 0, data: {
        access_token: renewed, refresh_token: 'synthetic-rotated', expires_in: 3600,
      } } }
    })
    let posts = 0
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') {
        if (++posts === 1) throw rejected(cfg, 401)
        return response(cfg, { ...key(2), group: undefined })
      }
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page([]))
    })
    apiClient.defaults.adapter = adapter
    const originalTransform = apiClient.defaults.transformRequest
    if (scenario === 'switch before retry adapter') {
      const transforms = Array.isArray(originalTransform) ? originalTransform : originalTransform ? [originalTransform] : []
      apiClient.defaults.transformRequest = [
        ...transforms,
        function (this: InternalAxiosRequestConfig, data: unknown) {
          if (this.method === 'post' && this.headers.get('Authorization') === 'Bearer ' + renewed) {
            localStorage.setItem('auth_token', 'synthetic-other-session')
          }
          return data
        },
      ]
    }
    try {
      const creation = confirmCanvasCreation(ctx)
      if (scenario === 'same session') await expect(creation).resolves.toMatchObject({ created: { id: 2 } })
      else await expect(creation).rejects.toMatchObject({ kind: scenario === 'past deadline' ? 'creationUncertain' : 'sessionChanged' })
    } finally {
      apiClient.defaults.transformRequest = originalTransform
    }
    expect(refresh).toHaveBeenCalledTimes(1)
    const requests = adapter.mock.calls.filter(([cfg]) => cfg.method === 'post')
    expect(requests).toHaveLength(scenario === 'same session' ? 2 : 1)
    for (const [cfg] of requests) {
      expect(cfg.headers.get('Idempotency-Key')).toBe(operationId)
      expect(JSON.parse(cfg.data)).toEqual({ name: '画图视频', group_id: context.groupId })
    }
    if (scenario === 'same session') expect(requests[1][0].headers.get('Authorization')).toBe('Bearer ' + renewed)
    if (scenario === 'session changed' || scenario === 'switch before retry adapter') {
      expect(localStorage.getItem('auth_token')).toBe('synthetic-other-session')
    }
  })

  it('serializes distinct empty-group operations with a shared lock', async () => {
    let stored = false
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') {
        stored = true
        return response(cfg, { ...key(2), group: undefined })
      }
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page(stored ? [key(2)] : []))
    })
    apiClient.defaults.adapter = adapter
    await Promise.all([confirmCanvasCreation(context), confirmCanvasCreation(context)])
    expect(navigator.locks.request).toHaveBeenCalledTimes(2)
    expect(adapter.mock.calls.map(([cfg]) => [cfg.method, cfg.url])).toEqual([
      ['get', '/keys'], ['get', '/groups/available'], ['post', '/keys'], ['get', '/keys'],
    ])
  })

  it('allows retry of the same unresolved operation with the same request body', async () => {
    let attempts = 0
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') {
        if (++attempts === 1) throw { code: 'ECONNABORTED' }
        return response(cfg, { ...key(2), group: undefined })
      }
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page([]))
    })
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).rejects.toMatchObject({ kind: 'creationUncertain' })
    await expect(resolveCanvasKey(context)).rejects.toMatchObject({ kind: 'creationUncertain' })
    await expect(resolveCanvasKey(context, true)).resolves.toBe(key(2).key)
    const [first, second] = adapter.mock.calls.filter(([cfg]) => cfg.method === 'post')
    expect(attempts).toBe(2)
    expect(second[0].data).toBe(first[0].data)
    expect(second[0].headers.get('Idempotency-Key')).toBe(first[0].headers.get('Idempotency-Key'))
  })

  it('does not create when it cannot save the operation number', async () => {
    const original = Storage.prototype.setItem
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, name, value) {
      if (name.startsWith('usegoodai:canvas:create:')) throw new DOMException('Full', 'QuotaExceededError')
      original.call(this, name, value)
    })
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg,
      cfg.url === '/groups/available' ? [key(2).group] : page([])))
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).rejects.toMatchObject({ kind: 'createInKeys' })
    expect(adapter.mock.calls.map(([cfg]) => cfg.method)).toEqual(['get', 'get'])
  })

  it.each(['list', 'available', 'detail', 'create'])('honors the panel limiter when it blocks %s', async (stage) => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.url === '/keys/2' || (stage === 'list' && cfg.url === '/keys') ||
          (stage === 'available' && cfg.url === '/groups/available') || cfg.method === 'post') {
        throw rejected(cfg, 429, { code: 'RATE_LIMITED' }, new AxiosHeaders({ 'Retry-After': '8' }))
      }
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page([]))
    })
    apiClient.defaults.adapter = adapter
    const action = stage === 'detail' ? confirmCanvasKey(context, 2) : confirmCanvasCreation(context)
    await expect(action).rejects.toMatchObject({ kind: 'rateLimited', retryAfterSeconds: 8 })
    const calls = {
      list: ['/keys'], available: ['/keys', '/groups/available'],
      detail: ['/keys/2'], create: ['/keys', '/groups/available', '/keys'],
    }
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(calls[stage as keyof typeof calls])
    expect(localStorage.getItem('usegoodai:canvas:create:12:47')).toBeNull()
  })

  it('recognizes a create permission rejection from the business reason', async () => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') throw rejected(cfg, 403, { code: 403, reason: 'GROUP_NOT_ALLOWED' })
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page([]))
    })
    apiClient.defaults.adapter = adapter
    await expect(confirmCanvasCreation(context)).rejects.toMatchObject({ kind: 'groupForbidden' })
    expect(adapter).toHaveBeenCalledTimes(3)
    expect(localStorage.getItem('usegoodai:canvas:create:12:47')).toBeNull()
  })

  it.each(['IDEMPOTENCY_IN_PROGRESS', 'IDEMPOTENCY_RETRY_BACKOFF'])('reads back and keeps the operation for %s', async (reason) => {
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') throw rejected(cfg, 409, { code: 409, reason }, new AxiosHeaders({ 'Retry-After': '8' }))
      return response(cfg, cfg.url === '/groups/available' ? [key(2).group] : page([]))
    })
    apiClient.defaults.adapter = adapter
    await expect(confirmCanvasCreation(context)).rejects.toMatchObject({ kind: 'creationUncertain', retryAfterSeconds: 8 })
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys', '/groups/available', '/keys', '/keys'])
    expect(localStorage.getItem('usegoodai:canvas:create:12:47')).toBeTruthy()
    await expect(confirmCanvasCreation(context)).rejects.toMatchObject({ kind: 'creationUncertain' })
    expect(adapter.mock.calls.filter(([cfg]) => cfg.method === 'post')).toHaveLength(1)
  })

  it('reads the current list even when saving a server retry time fails', async () => {
    const write = Storage.prototype.setItem
    let saves = 0
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(function (this: Storage, name, value) {
      if (name.startsWith('usegoodai:canvas:create:') && ++saves === 2) throw new DOMException('Full', 'QuotaExceededError')
      write.call(this, name, value)
    })
    let reads = 0
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') throw rejected(cfg, 409, { reason: 'IDEMPOTENCY_IN_PROGRESS' }, new AxiosHeaders({ 'Retry-After': '8' }))
      if (cfg.url === '/groups/available') return response(cfg, [key(2).group])
      return response(cfg, ++reads === 1 ? page([]) : page([key(2)]))
    })
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).resolves.toBe(key(2).key)
    expect(saves).toBe(2)
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys', '/groups/available', '/keys', '/keys'])
  })

  it('holds the lock through follow-up pages and rejects repeated inactive IDs', async () => {
    let inLock = false
    vi.mocked(navigator.locks.request).mockImplementationOnce(async (_name, _options, callback) => {
      inLock = true
      try { return await callback(null) } finally { inLock = false }
    })
    const first = Array.from({ length: 100 }, (_, i) => key(120 - i, 'inactive'))
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      expect(inLock).toBe(true)
      return response(cfg, cfg.params.page === 1
        ? page(first, { pages: 2, total: 101 })
        : page([first[99]], { page: 2, pages: 2, total: 101 }))
    })
    apiClient.defaults.adapter = adapter
    await expect(resolveCanvasKey(context)).rejects.toMatchObject({ kind: 'keyListFailed' })
    expect(adapter.mock.calls.map(([cfg]) => cfg.params.page)).toEqual([1, 2])
  })
})

describe('canvas window handoff', () => {
  const originalAdapter = apiClient.defaults.adapter
  const sessions: Array<{ dispose(): void }> = []
  const id = '00000000-0000-4000-8000-000000000001'

  function fixture() {
    const target = { postMessage: vi.fn(), closed: false }
    const peer = target as unknown as Window
    const receive = (type: string, payload: object, origin = CANVAS_ORIGIN, source = peer) => {
      window.dispatchEvent(new MessageEvent('message', {
        source, origin, data: { type: 'usegoodai:canvas:' + type, version: 2, ...payload },
      }))
    }
    const payload = () => target.postMessage.mock.lastCall?.[0]
    const notify = vi.fn()
    const start = (session: ReturnType<typeof captureCanvasSession> = {
        isCurrent: context.isCurrent,
        resolve: async (signal) => ({ ...context, signal }),
    }, handoff?: CanvasHandoff) => {
      const attempt = startCanvasConnection(() => peer, session, notify, false, { acceptLateReady: Boolean(handoff), handoff })
      sessions.push(attempt)
      return attempt
    }
    return { target, peer, receive, payload, notify, start }
  }

  beforeEach(() => {
    localStorage.clear()
    localStorage.setItem('auth_token', fake)
    let n = 0
    vi.stubGlobal('crypto', { randomUUID: () => '00000000-0000-4000-8000-' + String(++n).padStart(12, '0') })
  })

  afterEach(() => {
    sessions.splice(0).forEach((s) => s.dispose())
    apiClient.defaults.adapter = originalAdapter
    Reflect.deleteProperty(navigator, 'locks')
    localStorage.clear()
    vi.unstubAllGlobals()
    vi.restoreAllMocks()
    vi.useRealTimers()
  })

  it.each(['configured', 'manual_required', 'storage_failed'])('does not look up or send a key after %s', async (status) => {
    const adapter = vi.fn()
    apiClient.defaults.adapter = adapter
    const { start, receive, payload, notify, target } = fixture()
    start()
    receive('ready', { readyId: id })
    await flushPromises()
    const inspection = payload()
    expect(inspection).toMatchObject({
      type: 'usegoodai:canvas:inspect', accountId: String(context.accountId), groupId: String(context.groupId),
    })
    receive('inspected', { readyId: id, requestId: inspection.requestId, status })
    expect(notify.mock.lastCall?.[0].stage).toBe(status === 'configured' ? 'existing' : 'error')
    expect(target.postMessage.mock.calls.map(([data]) => data.type)).toEqual([
      'usegoodai:canvas:hello', 'usegoodai:canvas:inspect',
    ])
    expect(adapter).not.toHaveBeenCalled()
  })

  it('accepts only the actual canvas window and matched request, and ignores a late ack after account change', async () => {
    apiClient.defaults.adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, page([key(2)])))
    const { start, receive, payload, notify, target } = fixture()
    start()
    receive('ready', { readyId: id }, 'https://example.test')
    receive('ready', { readyId: id }, CANVAS_ORIGIN, window)
    receive('ready', { readyId: id, version: 1 })
    expect(target.postMessage).toHaveBeenCalledTimes(1)
    receive('ready', { readyId: id })
    await flushPromises()
    const inspection = payload()
    receive('inspected', { readyId: id, requestId: 'unmatched', status: 'empty' })
    expect(target.postMessage).toHaveBeenCalledTimes(2)
    receive('inspected', { readyId: id, requestId: inspection.requestId, status: 'empty' })
    await flushPromises()
    const connect = payload()
    expect(connect).toMatchObject({ type: 'usegoodai:canvas:connect', apiKey: key(2).key })
    expect(connect.requestId).not.toBe(inspection.requestId)
    localStorage.setItem('auth_token', 'synthetic-other-session')
    receive('result', { readyId: id, requestId: connect.requestId, ok: true })
    expect(notify).toHaveBeenCalledTimes(1)
  })

  it('waits for the registered canvas and cancels a manual handoff using the same request ID', () => {
    const { receive, payload, peer } = fixture()
    const ready = vi.fn()
    const result = vi.fn()
    const attempt = startManualCanvasConnection(peer, context.isCurrent, ready, result)
    sessions.push(attempt)
    const request = payload()
    expect(request).toMatchObject({ type: 'usegoodai:canvas:manual-hello' })
    receive('manual-ready', { requestId: request.requestId }, 'https://example.test')
    expect(ready).not.toHaveBeenCalled()
    receive('manual-ready', { requestId: request.requestId })
    expect(ready).toHaveBeenCalledTimes(1)
    expect(attempt.connect(context, key(2).key)).toBe(true)
    expect(payload()).toMatchObject({ type: 'usegoodai:canvas:manual-connect', requestId: request.requestId })
    attempt.cancel()
    expect(payload()).toMatchObject({ type: 'usegoodai:canvas:manual-cancel', requestId: request.requestId })
    receive('manual-result', { requestId: request.requestId, ok: false, code: 'CANCELLED' })
    expect(result).toHaveBeenCalledWith({ stage: 'error', reason: 'CANCELLED' })
  })

  it('uses the session recorded before ready even while logout is still awaiting its response', async () => {
    const { app, auth, login } = signedIn()
    let completeLogout: () => void = () => undefined
    vi.spyOn(authAPI, 'logout').mockImplementationOnce(() => new Promise((resolve) => { completeLogout = resolve }))
    const { start, receive, target } = fixture()
    start(captureCanvasSession(app, auth))
    const logout = auth.logout()
    try {
      expect(localStorage.getItem('auth_token')).toBe(login)
      receive('ready', { readyId: id })
      await flushPromises()
      expect(target.postMessage.mock.calls.map(([data]) => data.type)).toEqual(['usegoodai:canvas:hello'])
    } finally {
      completeLogout()
      await logout
    }
  })

  it('rejects expired inspected messages before a throttled timer can run', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    const adapter = vi.fn()
    apiClient.defaults.adapter = adapter
    const { start, receive, payload, notify } = fixture()
    start()
    receive('ready', { readyId: id })
    await flushPromises()
    const inspection = payload()
    vi.setSystemTime(Date.now() + 10_001)
    receive('inspected', { readyId: id, requestId: inspection.requestId, status: 'empty' })
    expect(notify).toHaveBeenLastCalledWith({ stage: 'error', reason: 'inspectionTimeout' })
    expect(adapter).not.toHaveBeenCalled()
  })

  it.each([
    { stage: 'ready', timeout: 10_000, reason: 'readyTimeout', requests: 0 },
    { stage: 'inspected', timeout: 10_000, reason: 'inspectionTimeout', requests: 0 },
    { stage: 'result', timeout: 30_000, reason: 'resultTimeout', requests: 1 },
  ])('reports a missing $stage without any creation or implicit retry', async ({ stage, timeout, reason, requests }) => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, page([key(2)])))
    apiClient.defaults.adapter = adapter
    const { start, receive, payload, notify, target } = fixture()
    start()
    if (stage !== 'ready') {
      receive('ready', { readyId: id })
      await flushPromises()
      expect(payload().type).toBe('usegoodai:canvas:inspect')
    }
    if (stage === 'result') {
      receive('inspected', { readyId: id, requestId: payload().requestId, status: 'empty' })
      await flushPromises()
      expect(payload().type).toBe('usegoodai:canvas:connect')
    }

    vi.advanceTimersByTime(timeout)
    expect(notify).toHaveBeenLastCalledWith({ stage: 'error', reason })
    const sent = target.postMessage.mock.calls.length
    vi.advanceTimersByTime(30_000)
    expect(target.postMessage).toHaveBeenCalledTimes(sent)
    expect(adapter.mock.calls.map(([cfg]) => cfg.method)).toEqual(requests ? ['get'] : [])
  })

  it.each(['inspected', 'result'] as const)('uses a late %s only to wake a retry against a busy canvas', async (type) => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, page([key(2)])))
    apiClient.defaults.adapter = adapter
    const { start, receive, payload, notify, target } = fixture()
    const handoff: CanvasHandoff = {}
    start(undefined, handoff)
    receive('ready', { readyId: id })
    await flushPromises()
    if (type === 'result') {
      receive('inspected', { readyId: id, requestId: payload().requestId, status: 'empty' })
      await flushPromises()
    }
    const old = payload()
    vi.advanceTimersByTime(type === 'result' ? 30_000 : 10_000)
    start(undefined, handoff)
    vi.advanceTimersByTime(10_000)
    expect(notify).toHaveBeenLastCalledWith({ stage: 'error', reason: 'readyTimeout' })

    const reply = { readyId: id, requestId: old.requestId, ...(type === 'result' ? { ok: true } : { status: 'empty' }) }
    const sent = target.postMessage.mock.calls.length
    receive(type, { ...reply, requestId: crypto.randomUUID() })
    receive(type, reply, 'https://example.test')
    receive(type, reply, CANVAS_ORIGIN, window)
    expect(target.postMessage).toHaveBeenCalledTimes(sent)
    receive(type, reply)
    receive(type, reply)
    expect(target.postMessage).toHaveBeenCalledTimes(sent + 1)
    expect(payload().type).toBe('usegoodai:canvas:hello')
    expect(notify).toHaveBeenLastCalledWith({ stage: 'waiting' })
    expect(adapter).toHaveBeenCalledTimes(type === 'result' ? 1 : 0)

    const freshReadyId = type === 'result' ? crypto.randomUUID() : id
    receive('ready', { readyId: freshReadyId })
    await flushPromises()
    const inspection = payload()
    expect(inspection.type).toBe('usegoodai:canvas:inspect')
    expect(inspection.requestId).not.toBe(old.requestId)
    receive('inspected', { readyId: freshReadyId, requestId: inspection.requestId, status: 'configured' })
    expect(notify).toHaveBeenLastCalledWith({ stage: 'existing' })
    expect(adapter.mock.calls.map(([cfg]) => cfg.method)).toEqual(type === 'result' ? ['get'] : [])
  })

  it('resends the current inspection once if a queued ready arrived while the previous inspection was busy', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    const adapter = vi.fn()
    apiClient.defaults.adapter = adapter
    const { start, receive, payload, notify, target } = fixture()
    const handoff: CanvasHandoff = {}
    start(undefined, handoff)
    receive('ready', { readyId: id })
    await flushPromises()
    const first = payload()
    vi.advanceTimersByTime(10_000)
    start(undefined, handoff)
    receive('ready', { readyId: id })
    await flushPromises()
    const current = payload()
    expect(current.type).toBe('usegoodai:canvas:inspect')
    expect(current.requestId).not.toBe(first.requestId)
    vi.advanceTimersByTime(12_000)
    expect(notify).toHaveBeenLastCalledWith({ stage: 'error', reason: 'inspectionTimeout' })
    const sent = target.postMessage.mock.calls.length
    const oldReply = { readyId: id, requestId: first.requestId, status: 'empty' }
    receive('inspected', oldReply)
    receive('inspected', oldReply)
    expect(target.postMessage).toHaveBeenCalledTimes(sent + 1)
    expect(payload()).toEqual(current)
    expect(notify).toHaveBeenLastCalledWith({ stage: 'waiting' })
    expect(adapter).not.toHaveBeenCalled()
    receive('inspected', { readyId: id, requestId: current.requestId, status: 'configured' })
    expect(adapter).not.toHaveBeenCalled()
    expect(notify).toHaveBeenLastCalledWith({ stage: 'existing' })
  })

  it('keeps the latest in-flight inspection across repeated retries after an older one has finished', async () => {
    vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] })
    const adapter = vi.fn()
    apiClient.defaults.adapter = adapter
    const { start, receive, payload, notify, target } = fixture()
    const handoff: CanvasHandoff = {}
    let attempt = start(undefined, handoff)
    receive('ready', { readyId: id })
    await flushPromises()
    const first = payload()
    expect(attempt.canRetryOnLoad()).toBe(true)
    vi.advanceTimersByTime(11_000)
    expect(attempt.canRetryOnLoad()).toBe(false)
    const sent = target.postMessage.mock.calls.length
    receive('inspected', { readyId: id, requestId: first.requestId, status: 'empty' })
    expect(notify).toHaveBeenLastCalledWith({ stage: 'error', reason: 'inspectionTimeout' })
    expect(target.postMessage).toHaveBeenCalledTimes(sent)
    expect(adapter).not.toHaveBeenCalled()

    attempt.dispose()
    attempt = start(undefined, handoff)
    receive('ready', { readyId: id })
    await flushPromises()
    const second = payload()
    expect(second.requestId).not.toBe(first.requestId)
    vi.advanceTimersByTime(10_000)
    attempt.dispose()
    start(undefined, handoff)
    vi.advanceTimersByTime(11_000)
    expect(notify).toHaveBeenLastCalledWith({ stage: 'error', reason: 'readyTimeout' })
    receive('inspected', { readyId: id, requestId: second.requestId, status: 'empty' })
    expect(notify).toHaveBeenLastCalledWith({ stage: 'waiting' })
    expect(payload().type).toBe('usegoodai:canvas:hello')
    receive('ready', { readyId: id })
    await flushPromises()
    receive('inspected', { readyId: id, requestId: payload().requestId, status: 'configured' })
    expect(notify).toHaveBeenLastCalledWith({ stage: 'existing' })
    expect(adapter).not.toHaveBeenCalled()
  })

  it.each(['deadline', 'new session'])('discards a manual success after %s', (scenario) => {
    vi.useFakeTimers({ toFake: ['Date'] })
    const { receive, payload, peer } = fixture()
    const result = vi.fn()
    const attempt = startManualCanvasConnection(peer, context.isCurrent, vi.fn(), result)
    sessions.push(attempt)
    const requestId = payload().requestId
    receive('manual-ready', { requestId })
    expect(attempt.connect(context, key(2).key)).toBe(true)
    if (scenario === 'deadline') vi.setSystemTime(Date.now() + 30_001)
    else localStorage.setItem('auth_token', 'synthetic-other-session')
    receive('manual-result', { requestId, ok: true })
    expect(result).toHaveBeenCalledWith({
      stage: 'error', reason: scenario === 'deadline' ? 'manualTimeout' : 'sessionChanged',
    })
    expect(payload().type).toBe('usegoodai:canvas:manual-cancel')
  })

  it('repeats hello until ready and releases listeners when the window closes', () => {
    vi.useFakeTimers()
    const { start, receive, target, notify } = fixture()
    start()
    vi.advanceTimersByTime(1_000)
    expect(target.postMessage.mock.calls.map(([data]) => data.type)).toEqual([
      'usegoodai:canvas:hello', 'usegoodai:canvas:hello',
    ])
    target.closed = true
    vi.advanceTimersByTime(1_000)
    receive('ready', { readyId: id })
    expect(notify).toHaveBeenLastCalledWith({ stage: 'error', reason: 'windowClosed' })
    expect(vi.getTimerCount()).toBe(0)
  })

  it.each([false, true])('checks all automatic windows before creating (another open: %s)', async (anotherOpen) => {
    mockLocks()
    let finishAvailable: (() => void) | undefined
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') return response(cfg, { ...key(2), group: undefined })
      if (cfg.url === '/groups/available') {
        return new Promise<ReturnType<typeof response>>((resolve) => {
          finishAvailable = () => resolve(response(cfg, [key(2).group]))
        })
      }
      return response(cfg, page([]))
    })
    apiClient.defaults.adapter = adapter
    async function emptyCanvas() {
      const canvas = fixture()
      canvas.start()
      canvas.receive('ready', { readyId: id })
      await flushPromises()
      canvas.receive('inspected', { readyId: id, requestId: canvas.payload().requestId, status: 'empty' })
      await flushPromises()
      return canvas
    }
    const first = await emptyCanvas()
    const second = anotherOpen ? await emptyCanvas() : undefined
    expect(finishAvailable).toBeDefined()
    first.target.closed = true
    finishAvailable?.()
    await flushPromises()
    expect(first.notify).toHaveBeenLastCalledWith({ stage: 'error', reason: 'windowClosed' })
    expect(adapter.mock.calls.map(([cfg]) => cfg.method)).toEqual(anotherOpen ? ['get', 'get', 'post'] : ['get', 'get'])
    if (second) expect(second.payload()).toMatchObject({ type: 'usegoodai:canvas:connect', apiKey: key(2).key })
  })
})

it('keeps the real main layout and sidebar available while opening canvas from the header', async () => {
  await initI18n()
  const { pinia, app } = signedIn()
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/dashboard', name: 'Dashboard', component: defineComponent({ template: '<div />' }) },
      { path: '/custom/:id', name: 'CustomPage', component: defineComponent({ template: '<div />' }) },
      { path: '/:pathMatch(.*)*', component: defineComponent({ template: '<div />' }) },
    ],
  })
  await router.push('/dashboard')
  app.cachedPublicSettings = { ...app.cachedPublicSettings, custom_menu_items: [menu('synthetic-first')] } as PublicSettings
  const originalAdapter = apiClient.defaults.adapter
  apiClient.defaults.adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, {}))
  const target = { postMessage: vi.fn(), closed: false }
  const open = vi.spyOn(window, 'open').mockReturnValueOnce(null).mockReturnValue(target as unknown as Window)
  const lookupDeadline = new AbortController()
  const lookupTimeout = vi.spyOn(AbortSignal, 'timeout').mockReturnValueOnce(lookupDeadline.signal)
  const shell = defineComponent({
    components: { AppLayout },
    template: `<AppLayout :key="$route.path" :canvas-page="$route.name === 'CustomPage'">
      <template v-if="$route.name === 'CustomPage'" #headerStatus><span data-testid="canvas-status">Canvas status</span></template>
      <div>Page content</div>
    </AppLayout>`,
  })
  const wrapper = mount(shell, { global: {
    plugins: [pinia, router, i18n], stubs: { AnnouncementBell: true, SubscriptionProgressMini: true },
  } })
  try {
    const headerButton = (label: string) => wrapper.findAll('header button').find((entry) => entry.attributes('title') === i18n.global.t(label))
    expect(wrapper.get('main').classes()).toContain('pt-4')
    expect(headerButton('canvas.title')).toBeDefined()
    await router.push('/custom/synthetic-first')
    await nextTick()
    expect(wrapper.get('main').classes()).not.toContain('pt-4')
    expect(wrapper.get('header .header-row .header-actions [data-testid="canvas-status"]').text()).toBe('Canvas status')
    const selector = 'a[href="/custom/synthetic-first"]'
    expect(wrapper.find(selector).exists()).toBe(true)
    const button = headerButton('customPage.openInNewTab')
    expect(button).toBeDefined()
    await button?.trigger('click')
    expect(open).toHaveBeenCalledWith(CANVAS_URL, '_blank')
    expect(app.toasts.some(({ message }) => message === i18n.global.t('canvas.error.popupBlocked'))).toBe(true)
    await button?.trigger('click')
    await router.push('/dashboard')
    await nextTick()
    expect(wrapper.get('main').classes()).toContain('pt-4')
    expect(wrapper.find('[data-testid="canvas-status"]').exists()).toBe(false)
    const deliver = (type: string, data: object) => window.dispatchEvent(new MessageEvent('message', {
      source: target as unknown as Window, origin: CANVAS_ORIGIN,
      data: { type: 'usegoodai:canvas:' + type, version: 2, ...data },
    }))
    const readyAndInspect = async () => {
      const readyId = crypto.randomUUID()
      deliver('ready', { readyId })
      await flushPromises()
      const capabilities = target.postMessage.mock.lastCall?.[0]
      expect(capabilities.type).toBe('usegoodai:canvas:capabilities')
      deliver('capabilities-result', { version:3, readyId, requestId:capabilities.requestId, ok:true })
      await flushPromises()
      const identity = target.postMessage.mock.lastCall?.[0]
      expect(identity.type).toBe('usegoodai:canvas:identity')
      deliver('identity-result', { version:3, readyId, requestId:identity.requestId, ok:true })
      await flushPromises()
      const inspect = target.postMessage.mock.lastCall?.[0]
      expect(inspect.type).toBe('usegoodai:canvas:inspect')
      return inspect
    }
    const first = await readyAndInspect()
    deliver('inspected', { version:3, readyId:first.readyId, requestId:first.requestId, accountId:first.accountId, sessionId:first.sessionId,
      image:'restored', text:'restored' })
    await flushPromises()
    expect(app.toasts.some(({ message }) => message === i18n.global.t('canvas.existing'))).toBe(true)

    mockLocks()
    let posts = 0
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.method === 'post') {
        if (++posts === 1) {
          // The host's existing lookup deadline expires after the POST was dispatched.
          return await new Promise<never>((_resolve,reject) => {
            cfg.signal?.addEventListener?.('abort', () => reject({code:'ERR_CANCELED'}))
          })
        }
        return response(cfg, { ...key(2), group: undefined })
      }
      return response(cfg, cfg.url === '/groups/available' ? [{ ...key(2).group, name:'Image' }] : page([]))
    })
    apiClient.defaults.adapter = adapter
    const signalEmpty = async () => {
      const inspect = await readyAndInspect()
      deliver('inspected', { version:3, readyId:inspect.readyId, requestId:inspect.requestId, accountId:inspect.accountId, sessionId:inspect.sessionId,
        image:'never_connected', text:'restored' })
      await flushPromises()
    }
    await headerButton('canvas.title')?.trigger('click')
    await router.push('/custom/synthetic-first')
    await nextTick()
    await signalEmpty()
    expect(posts).toBe(1)
    lookupDeadline.abort(new DOMException('Lookup deadline','TimeoutError'))
    await flushPromises()
    expect(app.toasts.some(({ message }) => message === i18n.global.t('canvas.error.connectionFailed'))).toBe(true)
    await headerButton('customPage.openInNewTab')?.trigger('click')
    await signalEmpty()
    expect(posts).toBe(2)
    const operations = adapter.mock.calls.filter(([cfg]) => cfg.method === 'post').map(([cfg]) => cfg.headers.get('Idempotency-Key'))
    expect(operations[0]).toBe(operations[1])
    const connected = target.postMessage.mock.lastCall?.[0]
    expect(connected.type).toBe('usegoodai:canvas:connect-group')
    deliver('group-result', { version:3, readyId:connected.readyId, requestId:connected.requestId, accountId:connected.accountId,
      sessionId:connected.sessionId, ok:true })


    await router.push('/dashboard')
    app.cachedPublicSettings = { custom_menu_items: [menu('synthetic-other')] } as PublicSettings
    await flushPromises()
    expect(wrapper.find(selector).exists()).toBe(false)
    expect(wrapper.find('a[href="/custom/synthetic-other"]').exists()).toBe(true)
  } finally {
    wrapper.unmount()
    open.mockRestore()
    lookupTimeout.mockRestore()
    apiClient.defaults.adapter = originalAdapter
    localStorage.removeItem('auth_token')
    localStorage.removeItem('usegoodai:canvas:create:12:47')
    Reflect.deleteProperty(navigator, 'locks')
  }
})

it.each([
  { desktop: true, wasCollapsed: false },
  { desktop: true, wasCollapsed: true },
  { desktop: false, wasCollapsed: false },
])('scopes the canvas sidebar to the desktop and restores the previous state ($desktop, $wasCollapsed)', async ({ desktop, wasCollapsed }) => {
  await initI18n()
  const { pinia, app } = signedIn()
  const matchMedia = window.matchMedia
  const desktopMedia = Object.assign(new EventTarget(), { matches: desktop })
  const mediaSpy = vi.spyOn(window, 'matchMedia').mockImplementation((query) =>
    query === '(min-width: 1024px)' ? desktopMedia as MediaQueryList : matchMedia(query),
  )
  app.setSidebarCollapsed(wasCollapsed)
  app.cachedPublicSettings = {
    ...app.cachedPublicSettings,
    affiliate_enabled: true,
    custom_menu_items: [
      { ...menu('renamed-canvas'), label: '工作台' },
      { ...menu('ordinary-page', 'https://example.com/docs'), label: '无限画布' },
    ],
  } as PublicSettings
  const router = createRouter({
    history: createMemoryHistory(),
    routes: [
      { path: '/dashboard', component: defineComponent({ components: { AppLayout }, template: '<AppLayout />' }) },
      { path: '/custom/:id', name: 'CustomPage', component: CustomPageView },
      { path: '/:pathMatch(.*)*', component: defineComponent({ template: '<div />' }) },
    ],
  })
  await router.push('/dashboard')
  const originalAdapter = apiClient.defaults.adapter
  const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
    if (cfg.url === '/user/aff/rate') throw rejected(cfg, 503)
    return response(cfg, {})
  })
  apiClient.defaults.adapter = adapter
  const wrapper = mount(RouterView, {
    attachTo: document.body,
    global: { plugins: [pinia, router, i18n], stubs: { AnnouncementBell: true, SubscriptionProgressMini: true } },
  })
  const clickMenu = async (path: string) => {
    await wrapper.get(`aside a[href="${path}"]`).trigger('click')
    await flushPromises()
    expect(router.currentRoute.value.path).toBe(path)
  }
  try {
    await clickMenu('/custom/ordinary-page')
    expect(app.sidebarCollapsed).toBe(wasCollapsed)
    const count = () => adapter.mock.calls.filter(([config]) => config.url === '/user/aff/rate').length
    const previousRateReads = count()
    expect(previousRateReads).toBe(wasCollapsed ? 0 : 2)
    await clickMenu('/custom/renamed-canvas')
    expect(app.sidebarCollapsed).toBe(desktop)
    expect(wrapper.get('aside.sidebar').classes()).toContain(desktop ? 'lg:w-[68px]' : 'lg:w-[232px]')
    const frame = wrapper.get<HTMLIFrameElement>('iframe')
    expect(frame.attributes('src')).toBe(CANVAS_URL)
    expect(Array.from(frame.element.parentElement!.children)).toEqual([frame.element])
    const headerActions = wrapper.get('header .header-actions')
    expect(headerActions.get('[role="status"]').text()).toBe(i18n.global.t('canvas.loadingPage'))
    expect(headerActions.get('summary').text()).toBe(i18n.global.t('canvas.loadingPage'))
    await frame.trigger('load')
    expect(headerActions.get('[role="status"]').text()).toBe(i18n.global.t('canvas.waiting'))
    const details = headerActions.get<HTMLDetailsElement>('details')
    await details.get('summary').trigger('click')
    expect(details.element.open).toBe(true)
    expect(wrapper.get('main').classes()).toContain('flex-1')
    expect(wrapper.find('main [role="status"]').exists()).toBe(false)
    expect(count()).toBe(previousRateReads)
    if (desktop) {
      const manual = wrapper.findAll('aside button').find(item => item.attributes('title') === i18n.global.t('nav.expand'))
      expect(manual).toBeDefined()
      await manual?.trigger('click')
      await flushPromises()
      expect(count()).toBe(previousRateReads + (wasCollapsed ? 1 : 0))
      desktopMedia.matches = false
      desktopMedia.dispatchEvent(new Event('change'))
      await nextTick()
      desktopMedia.matches = true
      desktopMedia.dispatchEvent(new Event('change'))
      await nextTick()
    }
    expect(app.sidebarCollapsed).toBe(false)
    await clickMenu('/custom/ordinary-page')
    expect(app.sidebarCollapsed).toBe(wasCollapsed)
    expect(count()).toBe(previousRateReads + (desktop && wasCollapsed ? 1 : 0))
    await clickMenu('/custom/renamed-canvas')
    await clickMenu('/dashboard')
    expect(app.sidebarCollapsed).toBe(wasCollapsed)
  } finally {
    wrapper.unmount()
    mediaSpy.mockRestore()
    apiClient.defaults.adapter = originalAdapter
    localStorage.removeItem('auth_token')
  }
})

it('lists options only after a real handoff and checks the manual selection before sending it', async () => {
  await initI18n()
  const { pinia } = signedIn()
  const target = { postMessage: vi.fn(), closed: false }
  vi.stubGlobal('opener', target)
  const originalAdapter = apiClient.defaults.adapter
  const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg,
    cfg.url === '/keys' ? page([key(3), key(2)]) : key(2)))
  apiClient.defaults.adapter = adapter
  const wrapper = mount(CanvasImportView, { global: { plugins: [pinia, i18n] } })
  try {
    expect(adapter).not.toHaveBeenCalled()
    const first = target.postMessage.mock.lastCall?.[0] as { requestId: string }
    window.dispatchEvent(new MessageEvent('message', {
      origin: CANVAS_ORIGIN, source: target as unknown as Window,
      data: { type: 'usegoodai:canvas:manual-ready', version: 2, requestId: first.requestId },
    }))
    await flushPromises()
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys'])
    expect(target.postMessage).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).not.toContain(key(2).key)
    await wrapper.get('input[value="2"]').setValue(true)
    const confirm = wrapper.findAll('button').find((button) => button.text() === i18n.global.t('canvas.confirm'))
    expect(confirm).toBeDefined()
    await confirm?.trigger('click')
    await flushPromises()
    expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys', '/keys/2'])
    expect(target.postMessage).toHaveBeenLastCalledWith({
      type: 'usegoodai:canvas:manual-connect', version: 2, requestId: first.requestId,
      accountId: String(context.accountId), groupId: String(context.groupId), apiKey: key(2).key,
    }, CANVAS_ORIGIN)
    window.dispatchEvent(new Event('pagehide'))
    expect(target.postMessage).toHaveBeenLastCalledWith({
      type: 'usegoodai:canvas:manual-cancel', version: 2, requestId: first.requestId,
    }, CANVAS_ORIGIN)
  } finally {
    wrapper.unmount()
    apiClient.defaults.adapter = originalAdapter
    localStorage.removeItem('auth_token')
    vi.unstubAllGlobals()
  }
})

it.each(['cancel', 'opener closed', 'group changed', 'removed key', 'detail unavailable'])(
  'keeps the original configuration when a manual confirmation encounters %s', async (scenario) => {
    await initI18n()
    const { pinia, app } = signedIn()
    const target = { postMessage: vi.fn(), closed: false }
    vi.stubGlobal('opener', target)
    const originalAdapter = apiClient.defaults.adapter
    let finishDetail: (() => void) | undefined
    const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
      if (cfg.url === '/keys') return response(cfg, page(scenario === 'opener closed' ? [] : [key(2)]))
      if (scenario === 'removed key') throw rejected(cfg, 404)
      if (scenario === 'detail unavailable') throw rejected(cfg, 503)
      return new Promise<ReturnType<typeof response>>((resolve) => {
        finishDetail = () => resolve(response(cfg, key(2)))
      })
    })
    apiClient.defaults.adapter = adapter
    const wrapper = mount(CanvasImportView, { global: { plugins: [pinia, i18n] } })
    const deliver = (type: string, data: object = {}, source = target) => window.dispatchEvent(new MessageEvent('message', {
      origin: CANVAS_ORIGIN, source: source as unknown as Window,
      data: { type: 'usegoodai:canvas:' + type, version: 2, requestId: target.postMessage.mock.calls[0][0].requestId, ...data },
    }))
    const button = (label: string) => wrapper.findAll('button').find((item) => item.text() === i18n.global.t(label))
    try {
      deliver('manual-ready', {}, { ...target })
      expect(adapter).not.toHaveBeenCalled()
      deliver('manual-ready')
      await flushPromises()
      if (scenario === 'opener closed') target.closed = true
      const confirm = button(scenario === 'opener closed' ? 'canvas.createAndImport' : 'canvas.confirm')
      expect(confirm).toBeDefined()
      await confirm?.trigger('click')
      await flushPromises()
      if (scenario === 'cancel' || scenario === 'group changed') {
        expect(finishDetail).toBeDefined()
        if (scenario === 'cancel') await button('common.cancel')?.trigger('click')
        else app.cachedPublicSettings = { ...app.cachedPublicSettings, quick_import_image_group_id: 91 } as PublicSettings
        finishDetail?.()
        await flushPromises()
        expect(target.postMessage.mock.lastCall?.[0].type).toBe('usegoodai:canvas:manual-cancel')
        deliver('manual-result', { ok: false, code: 'CANCELLED' })
        await nextTick()
        expect(wrapper.get('[role="status"]').text()).toBe(i18n.global.t(
          scenario === 'cancel' ? 'canvas.error.CANCELLED' : 'canvas.error.sessionChanged',
        ))
      }
      if (scenario === 'removed key' || scenario === 'detail unavailable') {
        expect(wrapper.get('[role="status"]').text()).toBe(i18n.global.t(
          scenario === 'removed key' ? 'canvas.error.keyChanged' : 'canvas.error.keyDetailFailed',
        ))
      }
      expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(scenario === 'opener closed' ? ['/keys'] : ['/keys', '/keys/2'])
      expect(target.postMessage.mock.calls.every(([data]) => data.type !== 'usegoodai:canvas:manual-connect')).toBe(true)
    } finally {
      wrapper.unmount()
      apiClient.defaults.adapter = originalAdapter
      localStorage.removeItem('auth_token')
      vi.unstubAllGlobals()
    }
  },
)

it.each(['new', 'replay', 'timeout'])('sends a key from the manual empty-group view only for a fresh success (%s)', async (outcome) => {
  await initI18n()
  const { pinia } = signedIn()
  mockLocks()
  const target = { postMessage: vi.fn(), closed: false }
  vi.stubGlobal('opener', target)
  const originalAdapter = apiClient.defaults.adapter
  const created = { ...key(2), name: '画图视频' }
  let reads = 0
  const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => {
    if (cfg.method === 'post') {
      if (outcome === 'timeout') throw { code: 'ECONNABORTED' }
      if (outcome === 'replay') return response(cfg, key(1), new AxiosHeaders({ 'X-Idempotency-Replayed': 'true' }))
      return response(cfg, { ...created, group: undefined })
    }
    if (cfg.url === '/groups/available') return response(cfg, [created.group])
    return response(cfg, ++reads <= 2 ? page([]) : page([created]))
  })
  apiClient.defaults.adapter = adapter
  const wrapper = mount(CanvasImportView, { global: { plugins: [pinia, i18n] } })
  try {
    window.dispatchEvent(new MessageEvent('message', {
      source: target as unknown as Window, origin: CANVAS_ORIGIN,
      data: { ...target.postMessage.mock.calls[0][0], type: 'usegoodai:canvas:manual-ready' },
    }))
    await flushPromises()
    expect(adapter.mock.calls.map(([cfg]) => cfg.method)).toEqual(['get'])
    expect(target.postMessage).toHaveBeenCalledTimes(1)
    const create = wrapper.findAll('button').find((button) => button.text() === i18n.global.t('canvas.createAndImport'))
    expect(create).toBeDefined()
    await create?.trigger('click')
    await flushPromises()
    if (outcome === 'new') {
      expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys', '/keys', '/groups/available', '/keys'])
      expect(target.postMessage.mock.lastCall?.[0]).toMatchObject({ type: 'usegoodai:canvas:manual-connect', apiKey: created.key })
    } else {
      expect(adapter.mock.calls.map(([cfg]) => cfg.url)).toEqual(['/keys', '/keys', '/groups/available', '/keys', '/keys'])
      expect(target.postMessage).toHaveBeenCalledTimes(1)
      expect(wrapper.get('input[value="2"]').exists()).toBe(true)
      expect(wrapper.text()).toContain(created.name)
      expect(wrapper.text()).toContain(i18n.global.t('canvas.confirm'))
    }
  } finally {
    wrapper.unmount()
    apiClient.defaults.adapter = originalAdapter
    localStorage.removeItem('auth_token')
    localStorage.removeItem('usegoodai:canvas:create:12:47')
    Reflect.deleteProperty(navigator, 'locks')
    vi.unstubAllGlobals()
  }
})

it('returns to the existing authenticated import route and rejects direct access without a canvas', async () => {
  await initI18n()
  localStorage.clear()
  const pinia = createPinia()
  setActivePinia(pinia)
  const { default: router } = await import('@/router')
  const originalAdapter = apiClient.defaults.adapter
  const adapter = vi.fn(async (cfg: InternalAxiosRequestConfig) => response(cfg, {}))
  apiClient.defaults.adapter = adapter
  const scroll = vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  try {
    await router.push('/canvas/import')
    expect(router.currentRoute.value.path).toBe('/login')
    expect(router.currentRoute.value.query.redirect).toBe('/canvas/import')
    const auth = useAuthStore(pinia)
    auth.user = { id: context.accountId, role: 'user' } as User
    auth.token = fake
    useAppStore(pinia).publicSettingsLoaded = true
    await router.push('/canvas/import')
    expect(router.currentRoute.value.name).toBe('CanvasImport')
    vi.stubGlobal('opener', null)
    const wrapper = mount(CanvasImportView, { global: { plugins: [pinia, i18n] } })
    try {
      await nextTick()
      expect(wrapper.get('[role="status"]').text()).toBe(i18n.global.t('canvas.error.manualReopen'))
      expect(adapter.mock.calls.some(([cfg]) => cfg.url === '/keys')).toBe(false)
    } finally {
      wrapper.unmount()
    }
  } finally {
    scroll.mockRestore()
    apiClient.defaults.adapter = originalAdapter
    vi.unstubAllGlobals()
  }
})
