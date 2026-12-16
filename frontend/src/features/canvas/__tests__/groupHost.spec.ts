// @vitest-environment-options {"url":"https://www.usegoodai.com/"}
import { afterAll, afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { startCanvasConnection } from '../connection'
import type { CanvasDataSource, CanvasGroupData, CanvasKey } from '../groupData'
import { startCanvasGroupHost } from '../groupHost'
import { startDirectCanvasBridge } from '../hostEntry'
import { CANVAS_ORIGIN } from '../menu'
import { automaticResult } from '../groupMessages'

const prefix = 'usegoodai:canvas:'
const image = { purpose: 'image', protocol: 'model-list' }
const text = { purpose: 'text', protocol: 'responses', modelId: 'gpt-6.2-sol' }
const syntheticKey: CanvasKey = {
  keyId: '901', name: 'Test key', createdAt: '2026-12-02T00:00:00Z', apiKey: 'fixture-image-901',
  accountId: '7', groupId: '47', active: true, expiresAt: null, quota: 0, quotaUsed: 0, lastUsedAt: null,
}
const syntheticTextKey = { ...syntheticKey, keyId: '902', groupId: '48', apiKey: 'fixture-text-902', lastUsedAt: '2026-09-01T00:00:00Z' }

function mockFixtures() {
  const entries: CanvasGroupData[] = [
    { groupId: '47', groupName: '图像原名', active: true, bindable: true, platform: 'openai', keys: [syntheticKey] },
    { groupId: '48', groupName: '文本原名', active: true, bindable: true, platform: 'openai', keys: [syntheticTextKey] },
    { groupId: '49', groupName: '无资格', active: true, bindable: true, platform: 'openai', keys: [] },
    { groupId: '50', groupName: '失效', active: true, bindable: true, platform: 'openai', keys: [{ ...syntheticTextKey, keyId: '904', groupId: '50', active: false }] },
    { groupId: '51', groupName: '空组', active: true, bindable: true, platform: 'openai', keys: [] },
  ]
  const fixtures = {
    groups: vi.fn<CanvasDataSource['groups']>().mockResolvedValue({ groups: entries, complete: true }),
    keys: vi.fn<CanvasDataSource['keys']>().mockImplementation(async (_account, _signal, scope) =>
      entries.filter(group => scope === true || group.groupId === scope).flatMap(group => group.keys)),
    key: vi.fn<CanvasDataSource['key']>().mockImplementation(async (_account, id) =>
      entries.flatMap(group => group.keys).find(key => key.keyId === id) ?? null),
    create: vi.fn<CanvasDataSource['create']>().mockResolvedValue({ key: null, replayed: false }),
  }
  return { entries, fixtures }
}

type Packet = Record<string, any>
const cleanup: Array<() => void> = []
function createPeer() {
  const postMessage = vi.fn<(packet: Packet, origin: string) => void>()
  const target = { postMessage, closed: false } as unknown as Window
  let readyId = crypto.randomUUID()
  const send = (kind: string, fields: Packet = {}, override: MessageEventInit = {}) => {
    window.dispatchEvent(new MessageEvent('message', {
      origin: CANVAS_ORIGIN, source: target,
      data: { type: prefix + kind, version: 3, readyId, ...fields },
      ...override,
    }))
  }
  const packets = (kind: string) => postMessage.mock.calls.map(([packet]) => packet).filter(packet => packet.type === prefix + kind)
  const last = (kind: string) => packets(kind).at(-1)!
  const ready = () => send('ready', { version: 2 })
  const ack = (kind: string, result: Packet = { ok: true }) => {
    const { requestId } = last(kind)
    send(kind + '-result', { requestId, ...result })
  }
  return { target, postMessage, send, packets, last, ready, ack, readyId: () => readyId, reload: () => { readyId = crypto.randomUUID() } }
}

function embed(automatic = true, enable = true, imageGroupId?: string, watchReload = false, gptGroupIds: string[] = ['48','50','51'], modelId = text.modelId) {
  const { entries, fixtures } = mockFixtures()
  const peer = createPeer()
  const notify = vi.fn()
  let accountId: number | null = 7
  let generation = 1
  let changed: () => void = () => undefined
  const host = startCanvasGroupHost({
    read() {
      const captured = generation
      return accountId !== null ? { accountId, isCurrent: () => captured === generation } : null
    },
    watch(listener) { changed = listener; return () => { changed = () => undefined } },
  }, fixtures, () => ({ imageGroupId: automatic ? imageGroupId : '47', gptGroupIds, modelId }))
  const session = {
    isCurrent: () => true,
    resolve: vi.fn().mockResolvedValue({ accountId: 7, groupId: 47, isCurrent: () => true }),
  }
  const options = automatic ? { restoreOnly: false, watchReload, notify } : undefined
  const attempt = startCanvasConnection(() => peer.target, session, notify, false, {
    negotiate: enable ? (target, readyId) => host.negotiate(target, readyId, options) : undefined,
  })
  cleanup.push(host.dispose, attempt.dispose)
  function login(id: number | null) {
    accountId = id
    generation++
    changed()
  }
  return { ...peer, entries, fixtures, session, notify, login,
    retry: () => host.negotiate(peer.target, peer.readyId(), options) }
}

function scopeOf(packet: Packet) {
  return { accountId: packet.accountId, sessionId: packet.sessionId }
}

function request(kind: string, peer: ReturnType<typeof createPeer>, fields: Packet = {}) {
  const requestId = crypto.randomUUID()
  peer.send(kind, { requestId, ...scopeOf(peer.last('identity')), ...fields })
  return requestId
}

const flush = () => vi.advanceTimersByTimeAsync(0)


// jsdom 24 predates AbortSignal.any. Keep signals in jsdom's EventTarget realm.
const nativeAny = Object.getOwnPropertyDescriptor(AbortSignal, 'any')
beforeAll(() => {
  if (nativeAny) return
  Object.defineProperty(AbortSignal, 'any', { configurable: true, value: (signals: AbortSignal[]) => {
    const controller = new AbortController()
    for (const signal of signals) {
      if (signal.aborted) controller.abort(signal.reason)
      else signal.addEventListener('abort', () => controller.abort(signal.reason), { once: true })
    }
    return controller.signal
  } })
})
afterAll(() => {
  if (!nativeAny) Reflect.deleteProperty(AbortSignal, 'any')
})
beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal('navigator', navigator)
  const locks = Object.getOwnPropertyDescriptor(navigator, 'locks')
  Object.defineProperty(navigator, 'locks', { configurable: true, value: {
    request: (_name: string, _options: unknown, run: () => Promise<unknown>) => run(),
  } })
  cleanup.push(() => { if (locks) Object.defineProperty(navigator, 'locks', locks); else Reflect.deleteProperty(navigator, 'locks') })
})
afterEach(() => {
  while (cleanup.length) cleanup.pop()!()
  localStorage.clear()
  window.history.replaceState(null, '', '/')
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('UseGoodAI v3 host', () => {
  it('waits for the v3 acknowledgement and accepts only the paired window and exact reply', async () => {
    const peer = embed(true, true, '47')
    peer.ready()
    const capability = peer.last('capabilities')
    expect(capability).toEqual({ type: prefix + 'capabilities', version: 3, readyId: peer.readyId(), requestId: expect.any(String) })
    peer.ack('capabilities', { ok: true, apiKey: 'fixture-reply' })
    peer.send('capabilities-result', { requestId: capability.requestId, ok: true }, { origin: 'https://else.example' })
    peer.send('capabilities-result', { requestId: capability.requestId, ok: true }, { source: window })
    peer.send('capabilities-result', { requestId: crypto.randomUUID(), ok: true })
    await vi.advanceTimersByTimeAsync(3_000)
    expect(peer.notify).toHaveBeenLastCalledWith({ stage: 'waiting' })
    expect(peer.packets('identity')).toEqual([])
    peer.ack('capabilities')
    peer.ack('identity', { ok: true, accountId: '7', apiKey: 'fixture-reply' })
    await flush()
    expect(peer.packets('inspect')).toEqual([])
    peer.ack('identity')
    await flush()
    expect(peer.last('inspect')).toMatchObject({ version: 3, imageGroupId: '47' })
    expect(peer.session.resolve).not.toHaveBeenCalled()
  })

  it('allows an explicit retry of timed-out v3 negotiation in the same document', async () => {
    const peer = embed(true, true, '47')
    peer.ready()
    const original = peer.last('capabilities')
    await vi.advanceTimersByTimeAsync(10_000)
    expect(peer.notify).toHaveBeenLastCalledWith({stage:'error',reason:'negotiationTimeout'})
    expect(peer.packets('capabilities')).toHaveLength(1)
    expect(peer.fixtures.create).not.toHaveBeenCalled()
    peer.retry()
    const next = peer.last('capabilities')
    expect(next.readyId).toBe(original.readyId)
    expect(next.requestId).not.toBe(original.requestId)
    peer.send('capabilities-result',{requestId:original.requestId,ok:true})
    expect(peer.packets('identity')).toEqual([])
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    expect(peer.last('inspect')).toMatchObject({version:3})
    expect(peer.session.resolve).not.toHaveBeenCalled()
  })

  it('retires the session on logout, cancels in-flight work and changes accounts directly', async () => {
    const peer = embed(false)
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const first = peer.last('identity')
    let finish!: (snapshot: { groups: CanvasGroupData[]; complete: boolean }) => void
    peer.fixtures.groups.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    request('directory', peer)
    const pending = peer.fixtures.groups.mock.calls[0][1]
    peer.login(null)
    expect(peer.last('identity')).toEqual({ ...first, requestId: expect.any(String), accountId: null, sessionId: null })
    expect(pending.aborted).toBe(true)
    finish({ groups: peer.entries, complete: true })
    await flush()
    expect(peer.packets('directory-result')).toEqual([])
    peer.login(7)
    const second = peer.last('identity')
    expect(second.accountId).toBe('7')
    expect(second.sessionId).not.toBe(first.sessionId)
    peer.ack('identity')
    await flush()
    peer.login(8)
    const third = peer.last('identity')
    expect(third.accountId).toBe('8')
    expect(third.sessionId).not.toBe(second.sessionId)
    expect(peer.packets('identity').map(packet => packet.accountId)).toEqual(['7', null, '7', '8'])
    peer.send('identity-request', { requestId: crypto.randomUUID() })
    expect(peer.last('identity')).toMatchObject({ accountId: '8', sessionId: third.sessionId })
  })

  it.each(['openai', 'composite'])('delivers each automatic group once with a distinct ID, exact route and original name (%s)', async platform => {
    const peer = embed(true, true, '47')
    peer.entries[0].platform = platform
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const inspection = peer.last('inspect')
    const fields = { ...scopeOf(inspection), requestId: inspection.requestId, image: 'never_connected', text: 'never_connected' }
    peer.send('inspected', { ...fields, unexpected: true })
    expect(peer.fixtures.groups).not.toHaveBeenCalled()
    peer.send('inspected', fields)
    peer.send('inspected', fields)
    await flush()
    const delivered = peer.packets('connect-group')
    expect(delivered).toHaveLength(2)
    expect(new Set([inspection.requestId, ...delivered.map(packet => packet.requestId)]).size).toBe(3)
    expect(delivered).toEqual([
      { type: prefix + 'connect-group', version: 3, readyId: peer.readyId(), requestId: expect.any(String),
        ...scopeOf(inspection), inspectionId: inspection.requestId, groupId: '47', groupName: '图像原名', route: image, apiKey: syntheticKey.apiKey },
      { type: prefix + 'connect-group', version: 3, readyId: peer.readyId(), requestId: expect.any(String),
        ...scopeOf(inspection), inspectionId: inspection.requestId, groupId: '48', groupName: '文本原名', route: text, apiKey: syntheticTextKey.apiKey },
    ])
    for (const delivery of delivered) peer.send('group-result', { ...scopeOf(delivery), requestId: delivery.requestId, ok: true })
    await flush()
    expect(peer.notify).toHaveBeenLastCalledWith({ stage: 'done' })
    expect(peer.last('automatic-result')).toEqual({
      type: prefix + 'automatic-result', version: 3, readyId: peer.readyId(), requestId: inspection.requestId,
      ...scopeOf(inspection), stage: 'done',
    })
    expect(peer.fixtures.groups).toHaveBeenCalledOnce()
    expect(peer.fixtures.keys).toHaveBeenCalledOnce()
    expect(peer.fixtures.create).not.toHaveBeenCalled()
    expect(peer.postMessage.mock.calls.every(([, origin]) => origin === CANVAS_ORIGIN)).toBe(true)
  })

  it('skips restored, disabled and unavailable purposes and times out a malformed group result', async () => {
    const peer = embed()
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    let inspection = peer.last('inspect')
    expect(inspection).not.toHaveProperty('imageGroupId')
    peer.send('inspected', { ...scopeOf(inspection), requestId: inspection.requestId, image: 'disabled', text: 'restored' })
    await flush()
    expect(peer.fixtures.groups).not.toHaveBeenCalled()
    expect(peer.notify).toHaveBeenLastCalledWith({ stage: 'existing' })
    expect(peer.last('automatic-result')).toMatchObject({ requestId: inspection.requestId, stage: 'existing' })

    peer.login(7)
    peer.ack('identity')
    await flush()
    inspection = peer.last('inspect')
    peer.send('inspected', { ...scopeOf(inspection), requestId: inspection.requestId, image: 'unavailable', text: 'never_connected' })
    await flush()
    const delivered = peer.last('connect-group')
    peer.send('group-result', { ...scopeOf(delivered), requestId: delivered.requestId, ok: true, apiKey: syntheticTextKey.apiKey })
    await vi.advanceTimersByTimeAsync(30_000)
    expect(peer.notify).toHaveBeenLastCalledWith({ stage: 'error', reason: 'resultTimeout' })
    expect(peer.last('automatic-result')).toMatchObject({ requestId: inspection.requestId, stage: 'error', reason: 'resultTimeout' })
  })

  it.each([
    { imageState: 'restored', textState: 'never_connected', routes: [text] },
    { imageState: 'never_connected', textState: 'never_connected', routes: [image, text] },
    { imageState: 'never_connected', textState: 'restored', routes: [image] },
    { imageState: 'unavailable', textState: 'never_connected', routes: [text] },
  ])('re-pairs a reloaded opener and automatically connects only never_connected purposes ($imageState, $textState)', async ({ imageState, textState, routes }) => {
    const peer = embed(true, true, '47', true)
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const original = peer.last('inspect')
    peer.reload()
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const current = peer.last('inspect')
    expect(current.readyId).not.toBe(original.readyId)
    expect(current.sessionId).not.toBe(original.sessionId)
    peer.send('inspected', { readyId: original.readyId, ...scopeOf(original), requestId: original.requestId, image: 'restored', text: 'never_connected' })
    expect(peer.packets('automatic-result')).toEqual([])
    peer.send('inspected', { ...scopeOf(current), requestId: current.requestId, image: imageState, text: textState })
    await flush()
    const deliveries = peer.packets('connect-group')
    expect(deliveries).toHaveLength(routes.length)
    expect(deliveries.map(packet => packet.route)).toEqual(routes)
    for (const delivery of deliveries) {
      const key = delivery.route.purpose === 'image' ? syntheticKey : syntheticTextKey
      expect(delivery).toMatchObject({ inspectionId: current.requestId, groupId: key.groupId, apiKey: key.apiKey })
      peer.send('group-result', { ...scopeOf(delivery), requestId: delivery.requestId, ok: true })
    }
    await flush()
    expect(peer.packets('automatic-result')).toHaveLength(1)
    expect(peer.last('automatic-result')).toMatchObject({ requestId: current.requestId, stage: 'done' })
    expect(peer.notify).toHaveBeenLastCalledWith({ stage: 'done' })
    expect(peer.fixtures.groups).toHaveBeenCalledOnce()
    expect(peer.fixtures.keys).toHaveBeenCalledOnce()
    expect(peer.fixtures.create).not.toHaveBeenCalled()
  })

  it('treats explicit disconnect as a normal skip and reports unavailable configured text instead of a false success', async () => {
    const peer = embed(true, true, '47')
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    let inspection = peer.last('inspect')
    peer.send('inspected', { ...scopeOf(inspection), requestId: inspection.requestId, image: 'disabled', text: 'disabled' })
    await flush()
    expect(peer.last('automatic-result')).toMatchObject({ requestId: inspection.requestId, stage: 'existing' })
    expect(peer.last('automatic-result')).not.toHaveProperty('reason')
    expect(peer.fixtures.groups).not.toHaveBeenCalled()

    peer.login(7)
    peer.ack('identity')
    await flush()
    inspection = peer.last('inspect')
    peer.send('inspected', { ...scopeOf(inspection), requestId: inspection.requestId, image: 'restored', text: 'unavailable' })
    await flush()
    expect(peer.last('automatic-result')).toMatchObject({
      requestId: inspection.requestId, stage: 'error', reason: 'textConnectionUnavailable',
    })
    expect(peer.fixtures.groups).not.toHaveBeenCalled()
    expect(peer.packets('connect-group')).toEqual([])
  })

  it('terminates a no-delivery automatic failure using only a safe reason and existing retry interval', async () => {
    const peer = embed(true, true, '47')
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const inspection = peer.last('inspect')
    peer.fixtures.groups.mockResolvedValueOnce({ groups: [], complete: true })
    peer.send('inspected', { ...scopeOf(inspection), requestId: inspection.requestId, image: 'restored', text: 'never_connected' })
    await flush()
    expect(peer.packets('connect-group')).toEqual([])
    expect(peer.last('automatic-result')).toEqual({
      type: prefix + 'automatic-result', version: 3, readyId: peer.readyId(), requestId: inspection.requestId,
      ...scopeOf(inspection), stage: 'error', reason: 'textConnectionUnavailable',
    })
    expect(automaticResult('error', 'synthetic raw response', 6)).toEqual({ stage: 'error', reason: 'connectionFailed', retryAfterSeconds: 6 })
    expect(automaticResult('existing', 'synthetic raw response', 6)).toEqual({ stage: 'existing' })
  })

  it('ignores newer Keys in groups that the administrator did not select', async () => {
    const peer = embed(true, true, '47')
    peer.entries[2] = { ...peer.entries[2], keys: [{
      ...syntheticTextKey, groupId: '49', keyId: '903', lastUsedAt: '2026-10-01T00:00:00Z',
    }] }
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const inspection = peer.last('inspect')
    peer.send('inspected', { ...scopeOf(inspection), requestId: inspection.requestId, image: 'restored', text: 'never_connected' })
    await flush()
    expect(peer.last('connect-group')).toMatchObject({ groupId: '48', apiKey: syntheticTextKey.apiKey })
    expect(peer.fixtures.create).not.toHaveBeenCalled()
  })

  it('creates in the first configured available group and uses the configured model', async () => {
    const alternate = 'fixture-alternate-model'
    const peer = embed(true, true, '47', false, ['51','48'], alternate)
    peer.entries[1] = { ...peer.entries[1], keys: [] }
    const created = { ...syntheticTextKey, groupId: '51' }
    peer.fixtures.create.mockResolvedValueOnce({ key: created, replayed: false })
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const inspection = peer.last('inspect')
    peer.send('inspected', { ...scopeOf(inspection), requestId: inspection.requestId, image: 'restored', text: 'never_connected' })
    await flush()
    const route = { purpose: 'text', protocol: 'responses', modelId: alternate }
    expect(peer.last('connect-group')).toMatchObject({ groupId: '51', apiKey: created.apiKey, route })
    expect(peer.fixtures.create).toHaveBeenCalledWith('7', '51', expect.any(AbortSignal), expect.any(String), expect.any(Function), 'text')
    expect(peer.last('connect-group').route).toEqual(route)
  })

  it.each([[['48'], ''], [[], text.modelId]] as [string[], string][])('only connects image if GPT groups or model is empty (%j, %s)', async (ids, model) => {
    const peer = embed(true, true, '47', false, ids, model)
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const inspection = peer.last('inspect')
    peer.send('inspected', { ...scopeOf(inspection), requestId: inspection.requestId, image: 'never_connected', text: 'never_connected' })
    await flush()
    expect(peer.packets('connect-group')).toHaveLength(1)
    expect(peer.last('connect-group')).toMatchObject({ groupId: '47', route: image })
    expect(peer.fixtures.groups).toHaveBeenCalledOnce()
    expect(peer.fixtures.create).not.toHaveBeenCalled()
    request('directory', peer)
    await flush()
    expect(peer.last('directory-result').keys.map((key: { keyId: string }) => key.keyId)).toEqual(['901', '902'])
  })

  it('lists only existing usable Keys regardless of GPT settings and delivers only the confirmed Key', async () => {
    const peer = embed(false, true, undefined, false, [], '')
    const shortKey = { ...syntheticKey, keyId: '905', name: 'Short fixture', apiKey: 'abcd' }
    const manualKey = { ...syntheticTextKey, keyId: '903', groupId: '49', name: 'Manual choice', apiKey: 'fixture-manual-903' }
    peer.entries[0].keys = [syntheticKey, shortKey]
    peer.entries[2].keys = [
      manualKey,
      { ...manualKey, keyId: '906', expiresAt: '2000-01-01T00:00:00Z' },
      { ...manualKey, keyId: '907', quota: 1, quotaUsed: 1 },
      { ...manualKey, keyId: '908', accountId: '8' },
      { ...manualKey, keyId: '909', groupId: '99' },
      { ...manualKey, keyId: '910', groupPlatform: 'anthropic' },
    ]
    peer.entries.push({
      ...peer.entries[2], groupId: '52', active: false,
      keys: [{ ...manualKey, keyId: '911', groupId: '52' }],
    })
    peer.entries.push({
      ...peer.entries[2], groupId: '53', bindable: false,
      keys: [{ ...manualKey, keyId: '912', groupId: '53' }],
    })
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const scope = scopeOf(peer.last('identity'))
    const directory = request('directory', peer)
    await flush()
    expect(peer.last('directory-result')).toEqual({
      type: prefix + 'directory-result', version: 3, readyId: peer.readyId(), requestId: directory, ...scope,
      keys: [
        { keyId: '901', name: 'Test key', groupId: '47', groupName: '图像原名', maskedKey: 'fixtur...-901' },
        { keyId: '905', name: 'Short fixture', groupId: '47', groupName: '图像原名', maskedKey: '***' },
        { keyId: '902', name: 'Test key', groupId: '48', groupName: '文本原名', maskedKey: 'fixtur...-902' },
        { keyId: '903', name: 'Manual choice', groupId: '49', groupName: '无资格', maskedKey: 'fixtur...-903' },
      ],
    })
    expect(peer.fixtures.groups).toHaveBeenCalledOnce()
    expect(peer.fixtures.keys).toHaveBeenCalledWith('7', expect.any(AbortSignal), true, ['47','48','49','50','51'])
    expect(peer.fixtures.key).not.toHaveBeenCalled()
    expect(peer.fixtures.create).not.toHaveBeenCalled()

    const confirm = request('confirm-group', peer, { keyId: '903' })
    await flush()
    expect(peer.last('connect-group')).toEqual({
      type: prefix + 'connect-group', version: 3, readyId: peer.readyId(), requestId: confirm, ...scope,
      keyId: '903', groupId: '49', groupName: '无资格', apiKey: manualKey.apiKey,
    })
    expect(peer.fixtures.groups).toHaveBeenCalledTimes(2)
    expect(peer.fixtures.keys).toHaveBeenCalledOnce()
    expect(peer.fixtures.key).toHaveBeenCalledOnce()
    expect(peer.fixtures.key).toHaveBeenCalledWith('7', '903', expect.any(AbortSignal))
    expect(peer.fixtures.create).not.toHaveBeenCalled()

    for (const [packet] of peer.postMessage.mock.calls) {
      if (packet.type === prefix + 'connect-group') continue
      const encoded = JSON.stringify(packet)
      expect(encoded).not.toContain(syntheticKey.apiKey)
      expect(encoded).not.toContain(syntheticTextKey.apiKey)
      expect(encoded).not.toContain(manualKey.apiKey)
      expect(packet).not.toHaveProperty('apiKey')
    }
  })

  it('returns an empty Key directory without creating or fetching keys when no group is available', async () => {
    const peer = embed(false)
    peer.fixtures.groups.mockResolvedValueOnce({ groups: [], complete: true })
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const directory = request('directory', peer)
    await flush()
    expect(peer.last('directory-result')).toMatchObject({ requestId: directory, keys: [] })
    expect(peer.fixtures.keys).not.toHaveBeenCalled()
    expect(peer.fixtures.create).not.toHaveBeenCalled()
  })

  it('rechecks Key identity, availability and validity on confirmation, rejecting malformed and old create requests', async () => {
    const peer = embed(false)
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    const invalid = [
      { ...syntheticTextKey, accountId: '8' },
      { ...syntheticTextKey, keyId: '999' },
      { ...syntheticTextKey, groupId: '99' },
      { ...syntheticTextKey, active: false },
      { ...syntheticTextKey, expiresAt: '2000-01-01T00:00:00Z' },
      { ...syntheticTextKey, quota: 1, quotaUsed: 1 },
      { ...syntheticTextKey, groupPlatform: 'anthropic' },
      null,
    ]
    for (const row of invalid) {
      peer.fixtures.key.mockResolvedValueOnce(row)
      const confirm = request('confirm-group', peer, { keyId: '902' })
      await flush()
      expect(peer.last('group-error').requestId).toBe(confirm)
    }
    const details = peer.fixtures.key.mock.calls.length
    for (const fields of [{ keyId: '902', groupId: '48' }, { keyId: '902', route: text },
      { create: true, groupId: '51', route: text }, { keyId: '9007199254740992' }]) {
      const invalidConfirm = request('confirm-group', peer, fields)
      await flush()
      expect(peer.last('group-error')).toMatchObject({ requestId: invalidConfirm, code: 'GROUP_UNAVAILABLE' })
    }
    expect(peer.fixtures.key).toHaveBeenCalledTimes(details)
    expect(peer.fixtures.create).not.toHaveBeenCalled()
    expect(peer.packets('connect-group')).toEqual([])
  })

  it('does not deliver a confirmed Key after its detail request is canceled', async () => {
    const peer = embed(false)
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    let resolveDetail!: (key: CanvasKey) => void
    peer.fixtures.key.mockImplementationOnce(() => new Promise(resolve => { resolveDetail = resolve }))
    const confirm = request('confirm-group', peer, { keyId: '902' })
    await flush()
    const signal = peer.fixtures.key.mock.calls[0][2]
    peer.send('cancel', { requestId: confirm, ...scopeOf(peer.last('identity')) })
    resolveDetail(syntheticTextKey)
    await flush()
    expect(signal.aborted).toBe(true)
    expect(peer.packets('connect-group')).toEqual([])
    expect(peer.fixtures.create).not.toHaveBeenCalled()
  })

  it('drops canceled work and returns an error when a manual data operation cannot finish', async () => {
    const peer = embed(false)
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    let respond!: (snapshot: { groups: CanvasGroupData[]; complete: boolean }) => void
    peer.fixtures.groups.mockImplementationOnce(() => new Promise(resolve => { respond = resolve }))
    const requestId = request('directory', peer)
    peer.send('cancel', { requestId, ...scopeOf(peer.last('identity')) })
    respond({ groups: peer.entries, complete: true })
    await flush()
    expect(peer.fixtures.groups.mock.calls[0][1].aborted).toBe(true)
    expect(peer.packets('directory-result')).toEqual([])
    expect(peer.packets('group-error')).toEqual([])

    peer.fixtures.groups.mockImplementationOnce(() => new Promise(() => undefined))
    const next = request('confirm-group', peer, { keyId: '902' })
    await vi.advanceTimersByTimeAsync(30_000)
    expect(peer.last('group-error')).toEqual({
      type: prefix + 'group-error', version: 3, readyId: peer.readyId(), requestId: next,
      ...scopeOf(peer.last('identity')), code: 'HOST_UNAVAILABLE',
    })
  })

  it.each([true, false])('direct bridge retains document and never delivers a key after missing or rejected login (%s)', async hasLogin => {
    const peer = createPeer()
    const { fixtures } = mockFixtures()
    const token = 'fixture.' + btoa(JSON.stringify({ user_id: 7, sid: 'synthetic-session' })) + '.signature'
    vi.stubGlobal('parent', peer.target)
    window.history.replaceState(null, '', '/canvas/bridge')
    if (hasLogin) {
      localStorage.setItem('auth_user', JSON.stringify({ id: 7 }))
      localStorage.setItem('auth_token', token)
    }
    startDirectCanvasBridge(fixtures)
    cleanup.push(() => window.dispatchEvent(new PageTransitionEvent('pagehide')))
    peer.ready()
    peer.ack('capabilities')
    await flush()
    expect(peer.last('identity')).toMatchObject({ accountId: hasLogin ? '7' : null, sessionId: hasLogin ? expect.any(String) : null })
    expect(fixtures.groups).not.toHaveBeenCalled()
    expect(JSON.stringify(peer.last('identity'))).not.toContain(token)
    peer.ack('identity')
    await flush()
    if (hasLogin) {
      fixtures.groups.mockRejectedValueOnce({ status: 401 })
      request('directory', peer)
      await flush()
      expect(peer.last('identity')).toMatchObject({ accountId: null, sessionId: null })
      expect(peer.last('group-error')).toMatchObject({ code: 'LOGIN_REQUIRED' })
      peer.send('identity-request',{requestId:crypto.randomUUID()})
      await flush()
      expect(peer.last('identity')).toMatchObject({ accountId: null, sessionId: null })
    }
    expect(peer.packets('connect-group')).toEqual([])
    expect(peer.packets('inspect')).toEqual([])
    expect(window.location.pathname).toBe('/canvas/bridge')
  })

  it('direct bridge revokes the same identity when a request returns 401 after the local expiry', async () => {
    const peer = createPeer()
    const { fixtures } = mockFixtures()
    const token = 'fixture.' + btoa(JSON.stringify({user_id:7,sid:'synthetic-session'})) + '.signature'
    vi.stubGlobal('parent',peer.target)
    window.history.replaceState(null,'','/canvas/bridge')
    localStorage.setItem('auth_user',JSON.stringify({id:7}))
    localStorage.setItem('auth_token',token)
    localStorage.setItem('token_expires_at',String(Date.now()+1000))
    startDirectCanvasBridge(fixtures)
    cleanup.push(() => window.dispatchEvent(new PageTransitionEvent('pagehide')))
    peer.ready()
    peer.ack('capabilities')
    peer.ack('identity')
    await flush()
    let reject!: (error: unknown) => void
    fixtures.groups.mockImplementationOnce(() => new Promise((_resolve, fail) => {reject=fail}))
    request('directory',peer)
    await vi.advanceTimersByTimeAsync(1001)
    reject({status:401})
    await flush()
    expect(peer.last('group-error')).toMatchObject({code:'LOGIN_REQUIRED'})
    expect(peer.last('identity')).toMatchObject({accountId:null,sessionId:null})
    expect(peer.packets('connect-group')).toEqual([])
  })
})
