import { webcrypto } from 'node:crypto'
import { afterEach, beforeAll, beforeEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { enterAutoConnect, readRequest, type ConnectRequest } from '@/features/brand/autoConnectRequest'
import { handoff } from '@/features/brand/autoConnect'
import { clearAutoConnect, handleAutoConnectAuthFailure, trackAutoConnect, useAutoConnectLoginBridge } from '@/features/brand/autoConnectSession'
import { keysAPI } from '@/api/keys'
import { launchIntent, requestMatchesSite, startBatch } from '@/features/brand/toolIntent'
import AutoConnectView from '../AutoConnectView.vue'

const { list, create, groups, auth, router } = vi.hoisted(() => ({
  list: vi.fn(), create: vi.fn(), groups: vi.fn(),
  auth: { user: { id: 7, balance: 0 }, isAuthenticated: true, logoutVersion: 0, isLoggingOut: false },
  router: { currentRoute: { value: { hash: '' } }, replace: vi.fn() }
}))
vi.mock('@/api/keys', () => ({ keysAPI: { list, createWithIdempotency: create, getById: vi.fn() } }))
vi.mock('@/api/groups', () => ({ userGroupsAPI: { getAutoConnectGroups: groups } }))
vi.mock('@/api/auth', () => ({ getAuthToken: () => localStorage.getItem('auth_token') }))
const publicSite = vi.hoisted(() => ({ cachedPublicSettings: {} as import('@/types').PublicSettings }))
vi.mock('@/stores/app', () => ({ useAppStore: () => publicSite }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/components/layout', () => ({ AuthLayout: { template: '<div><slot/></div>' } }))
vi.mock('vue-router', () => ({ useRouter: () => router }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)
const origin = 'http://127.0.0.1:35701/'
const group = (id: number, platform = 'openai') => ({ id, platform, status: 'active', name: 'group-' + id })
const row = (group_id: number, extra = {}) => ({
  id: group_id, group_id, group: group(group_id, group_id === 2 ? 'anthropic' : 'openai'), user_id: 7, key: 'synthetic_fixture_' + group_id, status: 'active', expires_at: null,
  name: 'key-' + group_id, created_at: '2026-01-01T00:00:00Z', ...extra
})
const ec = { name: 'ECDH', namedCurve: 'P-256' }
let pair: CryptoKeyPair
let request: ConnectRequest
let baseline: ConnectRequest
let rows: ReturnType<typeof row>[]
const fragment = (changes = {}) => '#' + Buffer.from(JSON.stringify({ ...request, ...changes })).toString('base64url')
const session = { accountId: 7, signal: new AbortController().signal, isCurrent: () => true }
const replace = vi.fn()

beforeAll(async () => {
  pair = await webcrypto.subtle.generateKey(ec, false, ['deriveBits'])
  request = { v: 1, port: 35701, apps: ['codex'], expires: Date.now() + 600000,
    id: Buffer.alloc(32, 7).toString('base64url'),
    public: Buffer.from(await webcrypto.subtle.exportKey('raw', pair.publicKey)).toString('base64url') }
})

beforeEach(() => {
  baseline ??= request
  request = { ...baseline }
  vi.resetAllMocks()
  vi.stubGlobal('crypto', webcrypto)
  auth.isAuthenticated = true
  publicSite.cachedPublicSettings = {} as import('@/types').PublicSettings
  sessionStorage.clear()
  localStorage.setItem('auth_token', 'test.' + btoa(JSON.stringify({ user_id: 7, sid: 'test' })) + '.test')
  rows = []
  groups.mockResolvedValue({ codex: group(8), image: group(11), claude: group(2, 'anthropic'), antigravity: null })
  list.mockImplementation(async (page, size, filters) => {
    const all = rows.filter(k => k.group_id === filters.group_id)
    return { page, page_size: size, pages: Math.max(1, Math.ceil(all.length / size)), total: all.length,
      items: all.slice((page - 1) * size, page * size) }
  })
  create.mockImplementation(async (name, id) => {
    const key = row(id, { name })
    rows.push(key)
    return { key, replayed: false }
  })
  let tail = Promise.resolve()
  const locks = { request: vi.fn((_name, _opts, run) => (tail = tail.then(run, run))) }
  vi.stubGlobal('navigator', { locks })
  vi.stubGlobal('location', { hash: fragment(), pathname: '/auto-connect', replace })
  router.currentRoute.value.hash = fragment()
  vi.spyOn(document, 'referrer', 'get').mockReturnValue(origin)
})
afterEach(() => {
  clearAutoConnect()
  localStorage.clear()
  sessionStorage.clear()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

async function decrypt(url: string, stage = false) {
  expect(url.split('#')[0]).toBe(origin + (stage ? 'login-required' : 'return'))
  expect(url).not.toContain('synthetic')
  const bytes = Buffer.from(url.split('#')[1], 'base64url')
  const peer = await crypto.subtle.importKey('raw', bytes.subarray(0, 65), ec, false, [])
  const raw = await crypto.subtle.deriveBits({ name: 'ECDH', public: peer }, pair.privateKey, 256)
  const digest = await crypto.subtle.digest('SHA-256', Buffer.concat([Buffer.from(raw), Buffer.from(request.id)]))
  const key = await crypto.subtle.importKey('raw', digest, 'AES-GCM', false, ['decrypt'])
  const additionalData = Buffer.from('usegoodai:' + request.v + ':35701:' + request.id + (stage ? ':login-required' : ''))
  const body = await crypto.subtle.decrypt({ name: 'AES-GCM', additionalData, iv: bytes.subarray(65, 77) }, key, bytes.subarray(77))
  const result = JSON.parse(Buffer.from(body).toString())
  expect(result).toMatchObject({ id: request.id, port: 35701, v: request.v })
  return stage ? result.stage : result.items
}

async function collect(apps = request.apps) {
  const result = await handoff({ ...request, apps }, session, 0)
  return decrypt(result.url)
}

it('accepts DSH alone or as the fifth app and delivers one key in request order', async () => {
  const apps = ['codex', 'image', 'claude', 'antigravity', 'dsh']
  expect(readRequest(fragment({ apps }), origin)?.req.apps).toEqual(apps)
  expect(readRequest(fragment({ apps: [...apps, 'extra'] }), origin)).toBeNull()
  expect(readRequest(fragment({ apps: ['dsh', 'dsh'] }), origin)).toBeNull()
  const choices = { codex: group(8), image: group(11), claude: group(2, 'anthropic'), antigravity: group(3, 'gemini'), dsh: group(5) }
  groups.mockResolvedValue(choices)
  rows = [row(8), row(11), row(2), row(3), row(5, { id: 7, name: 'selected' }), row(5)]
  const items = await collect(apps)
  expect(items.map((item: { app: string }) => item.app)).toEqual(apps)
  expect(items[4]).toMatchObject({ app: 'dsh', name: 'selected', key: row(5).key })
  expect(list).toHaveBeenCalledTimes(5)
  expect(create).not.toHaveBeenCalled()
  rows = []
  const result = await collect(['dsh'])
  expect(result).toHaveLength(1)
  expect(result[0]).toMatchObject({ app: 'dsh', key: row(5).key })
  expect(create).toHaveBeenCalledOnce()
  expect(create).toHaveBeenCalledWith('group-5', 5, 'auto-' + request.id + '-dsh-5', expect.anything())
})

it('isolates an unbound DSH group and detects an older group response without a fallback', async () => {
  groups.mockResolvedValueOnce({ codex: group(8), dsh: null })
  rows = [row(8)]
  const result = await collect(['dsh', 'codex'])
  expect(result[0]).toEqual({ app: 'dsh', error: 'NO_GROUP' })
  expect(result[1]).toMatchObject({ app: 'codex', key: row(8).key })
  expect(list).toHaveBeenCalledTimes(1)
  expect(await collect(['dsh'])).toEqual([{ app: 'dsh', error: 'UNSUPPORTED' }])
  expect(list).toHaveBeenCalledTimes(1)
  expect(create).not.toHaveBeenCalled()
})

it('rejects malformed, expired, foreign, repeated and unsolicited requests before lookup', async () => {
  for (const changes of [{ v: 2 }, { id: 'wrong' }, { port: 80 }, { port: 65536 }, { expires: 1 },
    { expires: Date.now() + 3600000 }, { apps: [] }, { apps: ['image', 'image'] }, { automatic: true }, { login_required: false }, { login_required: "true" }]) {
    expect(readRequest(fragment(changes), origin)).toBeNull()
  }
  for (const source of ['https://example.com/', origin + 'wrong', 'http://127.0.0.1:1234/']) {
    expect(readRequest(fragment(), source)).toBeNull()
  }
  expect(enterAutoConnect('', '/', true, true)).toBeNull()
  expect(enterAutoConnect(fragment(), '/login', false, true)).toBeNull()
  await expect(handoff({ ...request, public: Buffer.alloc(65, 4).toString('base64url') }, session)).rejects.toThrow()
  await expect(handoff({ ...request, expires: 1 }, session)).rejects.toThrow()
  expect(groups).not.toHaveBeenCalled()
})

it.each(['/login', '/register', '/email-verify', '/auth/linuxdo/callback', '/auth/callback'])(
  'restores the public request once after %s', path => {
    expect(enterAutoConnect(fragment(), '/', true, false)).toBeNull()
    expect(JSON.parse(sessionStorage.getItem('usegoodai:auto-connect:pending')!)).toEqual({ fragment: fragment(), automatic: true })
    expect(enterAutoConnect('', path, false, true)).toEqual({ req: request, automatic: true })
    expect(enterAutoConnect('', path, false, true)).toBeNull()
    enterAutoConnect(fragment(), '/', true, false)
    expect(enterAutoConnect('', '/', true, true)).toBeNull()
  }
)

it.each([origin, ''])('clears the address and gates handoff on source "%s"', async source => {
  vi.spyOn(document, 'referrer', 'get').mockReturnValue(source)
  const launch = enterAutoConnect(fragment(), '/', true, true)
  const view = mount(AutoConnectView, { props: { launch } })
  expect(router.replace).toHaveBeenCalledWith('/auto-connect')
  await flushPromises()
  if (!source) {
    expect(groups).not.toHaveBeenCalled()
    const button = view.get('button')
    await Promise.all([button.trigger('click'), button.trigger('click')])
  }
  await vi.waitFor(() => expect(replace).toHaveBeenCalledOnce())
  expect(view.text()).toContain('autoConnect.sending')
  expect(view.text()).not.toContain('synthetic')
  expect(await decrypt(replace.mock.calls[0][0])).toEqual([{ app: 'codex', key: row(8).key, name: 'group-8', notice: 'INSUFFICIENT_BALANCE' }])
  expect(groups).toHaveBeenCalledOnce()
  expect(create).toHaveBeenCalledOnce()
})

it('does not hand off a direct visit or a signed-out request', async () => {
  auth.isAuthenticated = false
  for (const launch of [null, readRequest(fragment(), origin)]) {
    const view = mount(AutoConnectView, { props: { launch } })
    await vi.waitFor(() => expect(view.text()).toContain('autoConnect.invalid'))
  }
  expect(groups).not.toHaveBeenCalled()
  expect(replace).not.toHaveBeenCalled()
})

it('uses the selected group and latest eligible key, including quotas and IP lists, with isolated failures', async () => {
  rows = [row(8, { id: 15, status: 'disabled' }), row(8, { id: 13, deleted_at: '2026-01-01' }),
    row(8, { id: 12, expires_at: '2025-01-01' }), row(8, { id: 10, status: 'quota_exhausted', ip_whitelist: ['192.0.2.1'] }),
    row(8, { id: 9, key: 'older_synthetic_key' }), row(4), row(2, { key: 'masked***' })]
  const result = await handoff({ ...request, apps: ['codex', 'image', 'claude', 'antigravity'] }, session, 0)
  expect(result.ipRestricted).toBe(true)
  expect(await decrypt(result.url)).toEqual([
    { app: 'codex', key: row(8).key, name: 'key-8', notice: 'API_KEY_QUOTA_EXHAUSTED' },
    { app: 'image', key: row(11).key, name: 'group-11', notice: 'INSUFFICIENT_BALANCE' },
    { app: 'claude', error: 'NO_KEY' }, { app: 'antigravity', error: 'NO_GROUP' }
  ])
  expect(create).toHaveBeenCalledOnce()
  expect(create).toHaveBeenCalledWith('group-11', 11, 'auto-' + request.id + '-image-11', expect.anything())
  expect(list).toHaveBeenCalledWith(1, 100, { group_id: 8, sort_by: 'created_at', sort_order: 'desc' }, expect.anything())
})

it('reads through disabled pages and never creates after incomplete reads or lost permissions', async () => {
  rows = [...Array.from({ length: 100 }, (_, i) => row(8, { id: 200 - i, status: 'inactive' })), row(8)]
  expect((await collect())[0].key).toBe(row(8).key)
  expect(list).toHaveBeenCalledTimes(2)
  list.mockRejectedValueOnce({ status: 403 })
  expect((await collect())[0].error).toBe('OFFLINE')
  list.mockResolvedValueOnce({ page: 1, page_size: 100, pages: 1, total: 1, items: [] })
  expect((await collect())[0].error).toBe('OFFLINE')
  groups.mockRejectedValueOnce(new Error('offline'))
  expect((await collect())[0].error).toBe('OFFLINE')
  expect((await collect(['unknown']))[0].error).toBe('UNSUPPORTED')
  expect(create).not.toHaveBeenCalled()
})

it.each(['persisted', 'lost', 'replayed', 'refused'])('rechecks uncertain creation (%s) and uses one operation ID', async mode => {
  create.mockImplementationOnce(async () => {
    if (mode === 'refused') throw { status: 403 }
    if (mode !== 'lost') rows.push(row(8))
    if (mode === 'replayed') return { replayed: true, key: { key: 'masked***' } }
    throw { status: 0, code: 'ETIMEDOUT' }
  })
  const [item] = await collect()
  if (mode === 'refused') expect(item.error).toBe('CREATE_FAILED')
  else expect(item.key).toBe(row(8).key)
  expect(list).toHaveBeenCalledTimes(mode === 'refused' ? 1 : 2)
  expect(create).toHaveBeenCalledTimes(mode === 'lost' ? 2 : 1)
  expect(new Set(create.mock.calls.map(call => call[2])).size).toBe(1)
})

it('serializes two tabs before lookup, and never creates without Web Locks', async () => {
  const [a, b] = await Promise.all([collect(), collect()])
  expect(a).toEqual(b)
  expect(create).toHaveBeenCalledOnce()
  vi.stubGlobal('navigator', {})
  expect((await collect())[0].key).toBe(row(8).key)
  rows = []
  expect((await collect())[0].error).toBe('NO_KEY')
  expect(create).toHaveBeenCalledOnce()
})

it('does not create or navigate after the page closes during lookup', async () => {
  let finish!: () => void
  list.mockImplementationOnce(() => new Promise(resolve => {
    finish = () => resolve({ items: [], page: 1, page_size: 100, total: 0, pages: 1 })
  }))
  const view = mount(AutoConnectView, { props: { launch: readRequest(fragment(), origin) } })
  await vi.waitFor(() => expect(list).toHaveBeenCalledOnce())
  view.unmount()
  finish()
  await flushPromises()
  expect(create).not.toHaveBeenCalled()
  expect(replace).not.toHaveBeenCalled()
})

it('does not look up keys for unavailable selected groups', async () => {
  groups.mockResolvedValueOnce({ codex: null, image: null, claude: null, antigravity: null })
  const { url } = await handoff({ ...request, apps: ['codex', 'image'] }, session, 0)
  expect(await decrypt(url)).toEqual([{ app: 'codex', error: 'NO_GROUP' }, { app: 'image', error: 'NO_GROUP' }])
  expect(list).not.toHaveBeenCalled()
  expect(create).not.toHaveBeenCalled()
})

it('stops on a failed recheck and never retries a third time', async () => {
  create.mockRejectedValue({ status: 0, code: 'ERR_NETWORK' })
  expect((await collect())[0].error).toBe('CREATE_FAILED')
  expect(list).toHaveBeenCalledTimes(3)
  expect(create).toHaveBeenCalledTimes(2)
  create.mockClear().mockImplementationOnce(async () => {
    list.mockRejectedValueOnce({ status: 500 })
    return { replayed: true }
  })
  expect((await collect())[0].error).toBe('OFFLINE')
  expect(create).toHaveBeenCalledOnce()
})

it.each([0, 20])('prioritizes actual quota exhaustion even when the key is still active (balance %s)', async balance => {
  rows = [row(8, { quota: 10, quota_used: 10 })]
  const result = await handoff(request, session, balance)
  expect(await decrypt(result.url)).toEqual([
    { app: 'codex', key: row(8).key, name: 'key-8', notice: 'API_KEY_QUOTA_EXHAUSTED' }
  ])
  expect(create).not.toHaveBeenCalled()
  expect(list).toHaveBeenCalledOnce()
})

it('keeps the v1 envelope but assigns separate purposes for a dual-purpose group', async () => {
  groups.mockResolvedValueOnce({ codex: group(8), image: group(8), claude: null, antigravity: null })
  create.mockImplementation(async (name, id, _operation, _opts, purpose) => ({
    key: row(id, { name, id: purpose === 'image' ? 31 : 30, assistant_app: purpose, key: 'synthetic_fixture_' + purpose }), replayed: false
  }))
  const items = await collect(['codex', 'image'])
  expect(items.map((item: { app: string }) => item.app)).toEqual(['codex', 'image'])
  expect(new Set(items.map((item: { key: string }) => item.key)).size).toBe(2)
  expect(list).toHaveBeenCalledTimes(2)
  expect(create).toHaveBeenCalledTimes(2)
})

it('sends an encrypted login notice and restores the same batch through the bridge', async () => {
  const launch = readRequest(fragment({ login_required: true }), origin)!
  expect(useAutoConnectLoginBridge(launch)).toBe(true)
  await vi.waitFor(() => expect(replace).toHaveBeenCalledOnce())
  expect(await decrypt(replace.mock.calls[0][0], true)).toBe('LOGIN_REQUIRED')
  expect(enterAutoConnect('', '/', true, true, true)).toEqual({ ...launch, bridge: true })
  expect(enterAutoConnect('', '/', true, true, true)).toBeNull()
  expect(groups).not.toHaveBeenCalled()
})

it('handles one current-session 401 and ignores superseded and duplicate responses', async () => {
  const launch = readRequest(fragment({ login_required: true }), origin)!
  const attempt = trackAutoConnect(launch)
  const clearSession = vi.fn(() => localStorage.removeItem('auth_token'))
  const access = localStorage.getItem('auth_token')
  expect(handleAutoConnectAuthFailure('previous-session', clearSession)).toBe(true)
  expect(clearSession).not.toHaveBeenCalled()
  expect(attempt.controller.signal.aborted).toBe(false)
  expect(handleAutoConnectAuthFailure(access, clearSession)).toBe(true)
  expect(handleAutoConnectAuthFailure(access, clearSession)).toBe(true)
  expect(clearSession).toHaveBeenCalledOnce()
  expect(attempt.controller.signal.aborted).toBe(true)
  await vi.waitFor(() => expect(replace).toHaveBeenCalledOnce())
  expect(await decrypt(replace.mock.calls[0][0], true)).toBe('LOGIN_REQUIRED')
  expect(enterAutoConnect('', '/login', false, true)).toEqual({ ...launch, bridge: true })
})

it('accepts a registered v2 site only on that site and keeps v1 out of customer sites', () => {
  const site = { tool_site_id: '10', partner_customer: true } as import('@/types').PublicSettings
  const v2 = readRequest(fragment({ v: 2, site_id: '10' }), origin)
  expect(v2).not.toBeNull()
  expect(requestMatchesSite(v2!.req, site)).toBe(true)
  expect(requestMatchesSite(request, site)).toBe(false)
  expect(requestMatchesSite(v2!.req, { ...site, tool_site_id: '11' })).toBe(false)
  expect(readRequest(fragment({ site_id: '10' }), origin)).toBeNull()
  expect(readRequest(fragment({ v: 2, site_id: '10', selected_key_id: '8' }), origin)).toBeNull()
})

it('v2 uses separate durable purposes even when a renamed image key is newer and only image is requested', async () => {
  request = { ...request, v: 2, site_id: '10' }
  groups.mockResolvedValue({ codex: group(8), image: group(8) })
  rows = [
    row(8, { id: 27, name: 'renamed', assistant_app: 'codex' }),
    row(8, { id: 29, name: 'other', assistant_app: 'image', key: 'synthetic_fixture_image' })
  ]
  expect(await collect(['image'])).toEqual([expect.objectContaining({ app: 'image', name: 'other' })])
  const items = await collect(['codex', 'image'])
  expect(items.map((i: { name: string }) => i.name)).toEqual(['renamed', 'other'])
  expect(create).not.toHaveBeenCalled()
})

it('imports a selected DSH row on the registered main site and rechecks its category', async () => {
  const original = row(8, { id: 27, group: { ...group(8), platform: 'openai', display_category: 'domestic' } })
  const link = launchIntent('main', original as unknown as import('@/types').ApiKey, 'dsh')
  expect(link).not.toContain(original.key)
  const intent = new URL(link).searchParams.get('intent')!
  request = { ...request, v: 2, site_id: 'main', selected_key_id: '27', apps: ['dsh'], intent }
  const read = vi.mocked(keysAPI.getById)
  read.mockResolvedValueOnce({ ...original, group: { ...original.group, display_category: 'openai' } } as unknown as import('@/types').ApiKey)
  await expect(collect()).rejects.toThrow('SELECTION_CHANGED')
  read.mockResolvedValueOnce(original as unknown as import('@/types').ApiKey)
  expect(await collect()).toEqual([expect.objectContaining({ app: 'dsh', selected_key_id: '27' })])
  expect(create).not.toHaveBeenCalled()
})

it('v2 imports only the selected owner, row and app, even if a newer group key exists', async () => {
  const original = row(8, { id: 27, group: group(8) })
  const link = launchIntent('10', original as unknown as import('@/types').ApiKey, 'codex')
  expect(link).not.toContain(original.key)
  const intent = new URL(link).searchParams.get('intent')!
  request = { ...request, v: 2, site_id: '10', selected_key_id: '27', intent }
  const read = vi.mocked(keysAPI.getById)
  read.mockResolvedValueOnce({ ...original, user_id: 8 } as unknown as import('@/types').ApiKey)
  await expect(collect()).rejects.toThrow()
  read.mockResolvedValueOnce({ ...original, id: 28 } as unknown as import('@/types').ApiKey)
  await expect(collect()).rejects.toThrow()
  read.mockResolvedValueOnce(original as unknown as import('@/types').ApiKey)
  expect(await collect()).toEqual([expect.objectContaining({ app: 'codex', selected_key_id: '27', name: 'key-8' })])
  await expect(collect()).rejects.toThrow()
  expect(read).toHaveBeenCalledTimes(3)
  expect(groups).not.toHaveBeenCalled()
  expect(list).not.toHaveBeenCalled()
  expect(create).not.toHaveBeenCalled()
})

it('v2 rejects a change of browser account or site before any group, list, or create call', async () => {
  const original = row(8, { id: 27, group: group(8) })
  const url = launchIntent('10', original as unknown as import('@/types').ApiKey, 'codex')
  const intent = new URL(url).searchParams.get('intent')!
  const exact = { ...request, v: 2 as const, site_id: '10', selected_key_id: '27', intent }
  await expect(handoff({ ...exact, site_id: '11' }, session)).rejects.toThrow()
  await expect(handoff(exact, { ...session, accountId: 9 })).rejects.toThrow()
  await expect(handoff({ ...exact, apps: ['image'] }, session)).rejects.toThrow()
  await expect(handoff({ ...exact, selected_key_id: '28' }, session)).rejects.toThrow()
  expect(keysAPI.getById).not.toHaveBeenCalled()
  expect(groups).not.toHaveBeenCalled()
  expect(list).not.toHaveBeenCalled()
  expect(create).not.toHaveBeenCalled()
})

it('lets customers check the original group and row label before any authenticated row read', async () => {
  publicSite.cachedPublicSettings = { tool_site_id: '10', partner_customer: true, site_name: 'Example A' } as import('@/types').PublicSettings
  const selected = row(8, { name: 'Personal alias', group: group(8) })
  const address = launchIntent('10', selected as unknown as import('@/types').ApiKey, 'codex')
  const intent = new URL(address).searchParams.get('intent')
  const launch = readRequest(fragment({ v: 2, site_id: '10', selected_key_id: '8', intent }), origin)
  expect(launch).not.toBeNull()
  const view = mount(AutoConnectView, { props: { launch } })
  await flushPromises()
  expect(view.text()).toContain('Personal alias')
  expect(view.text()).toContain('group-8')
  expect(view.text()).toContain('Example A')
  expect(view.text()).not.toContain(selected.key)
  expect(keysAPI.getById).not.toHaveBeenCalled()
  expect(groups).not.toHaveBeenCalled()
  expect(create).not.toHaveBeenCalled()
  view.unmount()
})

it('stops the affected use when an offer is withdrawn between selection and key listing', async () => {
  rows = [row(8, { group: null }), row(11)]
  const output = await collect(['codex', 'image'])
  expect(output[0]).toMatchObject({ app: 'codex', error: 'OFFLINE' })
  expect(output[0]).not.toHaveProperty('key')
  expect(output[1]).toMatchObject({ app: 'image', name: 'key-11' })
  expect(create).not.toHaveBeenCalled()
})

it('uses the existing account confirmation for a batch opened under another account', async () => {
  publicSite.cachedPublicSettings = { tool_site_id: '10', partner_customer: true, site_name: 'Example A' } as import('@/types').PublicSettings
  startBatch('10', 8)
  const launch = readRequest(fragment({ v: 2, site_id: '10' }), origin)
  expect(launch?.automatic).toBe(true)
  const view = mount(AutoConnectView, { props: { launch } })
  await flushPromises()
  expect(view.text()).toContain('Example A')
  expect(view.text()).toContain('codex')
  expect(view.find('button').exists()).toBe(true)
  expect(groups).not.toHaveBeenCalled()
  expect(create).not.toHaveBeenCalled()
})

it('continues automatically once for the same account that clicked on this registered site', async () => {
  publicSite.cachedPublicSettings = { tool_site_id: '10', partner_customer: true } as import('@/types').PublicSettings
  startBatch('10', 7)
  const launch = readRequest(fragment({ v: 2, site_id: '10' }), origin)
  const view = mount(AutoConnectView, { props: { launch } })
  await vi.waitFor(() => expect(groups).toHaveBeenCalledOnce())
  view.unmount()
  const again = mount(AutoConnectView, { props: { launch } })
  await flushPromises()
  expect(again.find('button').exists()).toBe(true)
  expect(groups).toHaveBeenCalledOnce()
})
