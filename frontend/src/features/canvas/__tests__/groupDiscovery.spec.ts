import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { ApiKey, Group } from '@/types'
import { userGroupsAPI } from '@/api/groups'
import { keysAPI } from '@/api/keys'
import { canvasConfig, createCanvasDataSource, type CanvasConfig } from '../groupData'
import { resolveCanvasImage, resolveCanvasText, withCanvasLock } from '../groupDiscovery'

vi.mock('@/api/groups', () => ({ userGroupsAPI: { getAvailable: vi.fn() } }))
vi.mock('@/api/keys', () => ({ keysAPI: { list: vi.fn(), getById: vi.fn(), createWithIdempotency: vi.fn() } }))
const available = vi.mocked(userGroupsAPI.getAvailable)
const list = vi.mocked(keysAPI.list)
const create = vi.mocked(keysAPI.createWithIdempotency)
const detail = vi.mocked(keysAPI.getById)
const modelId = 'configured-text-model'
const config: CanvasConfig = { imageGroupId: '47', gptGroupIds: ['50', '48', '49'], modelId }

function group(id: number, status: Group['status'] = 'active'): Group {
  return { id, name: 'Group ' + id, status, platform: 'openai', sort_order: id } as Group
}
function key(id: number, groupId: number | null, overrides: Partial<ApiKey> = {}): ApiKey {
  return { id, user_id: 7, group_id: groupId, key: 'test-key-' + id, name: 'Key ' + id,
    status: 'active', ip_whitelist: [], ip_blacklist: [], last_used_at: null, last_used_ip: null,
    quota: 0, quota_used: 0, expires_at: null, created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z',
    current_concurrency: 0, rate_limit_5h: 0, rate_limit_1d: 0, rate_limit_7d: 0, usage_5h: 0, usage_1d: 0, usage_7d: 0,
    window_5h_start: null, window_1d_start: null, window_7d_start: null,
    reset_5h_at: null, reset_1d_at: null, reset_7d_at: null,
    group: groupId === null ? undefined : group(groupId),
    ...overrides }
}

let keys: ApiKey[] = []
let groups: Group[] = []
let loggedIn = true
let createdCount = 0
let originalLocks: PropertyDescriptor | undefined
let data: ReturnType<typeof createCanvasDataSource>
function setupKeys() {
  list.mockImplementation(async (page, size, filters) => {
    const rows = filters?.group_id ? keys.filter(key => String(key.group_id) === String(filters.group_id)) : keys
    return { items: rows.slice((page-1)*size, page*size), total: rows.length, page, page_size: size,
      pages: Math.max(1, Math.ceil(rows.length/size)) }
  })
}
function run(cfg = config, retry = false) {
  const signal = new AbortController().signal
  return withCanvasLock('7', signal, async mayCreate => {
    const snapshot = await data.groups('7', signal)
    const allKeys = await data.keys('7', signal, true,
      snapshot.groups.filter(group => cfg.gptGroupIds.includes(group.groupId)).map(group => group.groupId))
    return resolveCanvasText(data, '7', cfg, { ...snapshot, groups: snapshot.groups.map(group => ({
      ...group, keys: allKeys.filter(key => key.groupId === group.groupId),
    })) }, signal, mayCreate, retry, () => loggedIn)
  })
}

beforeEach(() => {
  vi.resetAllMocks()
  keys = []
  groups = [group(47), group(48), group(49), group(50)]
  loggedIn = true
  createdCount = 0
  available.mockImplementation(async () => groups)
  setupKeys()
  create.mockImplementation(async (_name, groupId, _op, opts) => {
    if (!opts.beforeDispatch?.()) throw Error('dispatch rejected')
    createdCount += 1
    const created = key(900 + createdCount, groupId)
    keys.push(created)
    return { key: { ...created, group: undefined }, replayed: false }
  })
  originalLocks = Object.getOwnPropertyDescriptor(navigator, 'locks')
  let tail: Promise<unknown> = Promise.resolve()
  Object.defineProperty(navigator, 'locks', { configurable: true, value: {
    request: (_name: string, _options: unknown, work: () => Promise<unknown>) => {
      const next = tail.then(work)
      tail = next.catch(() => undefined)
      return next
    },
  } })
  data = createCanvasDataSource(() => loggedIn ? { accountId: 7, isCurrent: () => loggedIn } : null)
})
afterEach(() => {
  if (originalLocks) Object.defineProperty(navigator, 'locks', originalLocks)
  else Reflect.deleteProperty(navigator, 'locks')
  localStorage.clear()
  vi.useRealTimers()
})

describe('production data adapter and ordered GPT selection', () => {
  it('reads the real public settings and preserves administrator order, ignoring the image overlap', () => {
    expect(canvasConfig({ quick_import_image_group_id: 47, quick_import_gpt_group_ids: [50, 48, 47, 49], quick_import_text_model_id: modelId }))
      .toEqual(config)
    expect(canvasConfig({ quick_import_image_group_id: 47 })).toEqual({ imageGroupId: '47', gptGroupIds: [], modelId: undefined })
  })

  it('uses administrator order, then most recently used key; never sorts by global group order or prices', async () => {
    keys = [key(1,48,{last_used_at:'2026-11-22T00:00:00Z'}), key(2,50), key(3,50,{last_used_at:'2026-10-01T00:00:00Z'}), key(4,50,{last_used_at:'2026-10-01T00:00:00Z'}), key(5,47), key(6,null)]
    expect(await run()).toMatchObject({ group: { groupId: '50' }, key: { keyId: '4' } })
    expect(create).not.toHaveBeenCalled()
    expect(available).toHaveBeenCalledOnce()
    expect(list).toHaveBeenCalledOnce()
  })

  it('uses sub-millisecond last-used precision independently of key ID and timezone offset', async () => {
    keys = [key(1,50,{last_used_at:'2026-11-22T12:00:00.123900Z'}),
      key(2,50,{last_used_at:'2026-11-22T21:00:00.123100+09:00'}),key(3,50)]
    expect(await run()).toMatchObject({key:{keyId:'1'}})
    expect(create).not.toHaveBeenCalled()
  })

  it('does not disqualify an otherwise usable key because its saved name is whitespace', async () => {
    keys = [key(1,50,{name:'  '})]
    expect(await run()).toMatchObject({key:{keyId:'1',name:'#1'}})
    expect(create).not.toHaveBeenCalled()
  })

  it('skips unbound, inactive, disabled, expired, and quota exhausted keys using real DTO fields', async () => {
    groups = [group(47), group(50,'inactive'), group(48), group(49)]
    keys = [key(1,50,{group:group(50,'inactive')}), key(2,48,{status:'disabled' as ApiKey['status']}), key(3,48,{status:'expired'}), key(4,48,{expires_at:'2000-01-01T00:00:00Z'}), key(5,48,{status:'quota_exhausted'}), key(6,48,{quota:1,quota_used:1}),key(7,null),key(8,49)]
    expect(await run()).toMatchObject({ group: { groupId: '49' }, key: { keyId: '8' } })
    expect(create).not.toHaveBeenCalled()
  })

  it('skips an unavailable or not-bindable group even if a key record still refers to it', async () => {
    groups = [group(47),group(48)]
    keys = [key(1,50),key(2,48)]
    expect(await run()).toMatchObject({ group: { groupId: '48' } })
  })

  it('creates with the existing idempotent API in the first available configured group if all keys are unusable', async () => {
    groups = [group(47),group(48),group(49)]
    keys = [key(2,48,{status:'inactive'}),key(3,49,{quota:1,quota_used:1})]
    expect(await run()).toMatchObject({ group: { groupId: '48' }, key: { keyId: '901' } })
    expect(create).toHaveBeenCalledWith('GPT 文本',48,expect.stringMatching(/^[a-f0-9-]{36}$/),expect.any(Object))
    expect(createdCount).toBe(1)
  })

  it('two overlapping attempts create only one key and use it in both', async () => {
    const both = await Promise.all([run(), run()])
    expect(both.map(x => x?.key.keyId)).toEqual(['901','901'])
    expect(createdCount).toBe(1)
  })

  it('does not create without a complete confirmed key snapshot, or if the returned owner differs', async () => {
    keys = [key(1,50,{user_id:8})]
    await expect(run()).rejects.toThrow('Invalid key scope')
    list.mockResolvedValueOnce({ items: [], page: 1, page_size: 100, pages: 2, total: 101 })
    await expect(run()).rejects.toThrow('Incomplete key list')
    expect(create).not.toHaveBeenCalled()
  })

  it('retains a usable key on the second page instead of concluding the ordered groups are empty', async () => {
    keys = [...Array.from({length:100}, (_,i) => key(i+1,50,{status:'expired'})), key(101,48)]
    expect(await run()).toMatchObject({ group:{groupId:'48'}, key:{keyId:'101'} })
    expect(list.mock.calls.map(([page]) => page)).toEqual([1,2])
    expect(create).not.toHaveBeenCalled()
  })

  it.each([
    {group_id: undefined}, {status:undefined}, {quota:undefined}, {quota_used:undefined},
    {last_used_at:undefined}, {expires_at:undefined}, {group:undefined},
    {group:group(50,'inactive')}, {group:group(48)},
  ])('rejects incomplete or contradictory key fields %j without creating', async (overrides) => {
    keys = [key(1,50,overrides)]
    await expect(run()).rejects.toThrow(/Invalid key/)
    expect(create).not.toHaveBeenCalled()
  })

  it('rejects unknown group status instead of creating in a lower priority group', async () => {
    groups = [{ ...group(50), status: undefined } as unknown as Group, group(48)]
    await expect(run()).rejects.toThrow('Invalid group')
    expect(create).not.toHaveBeenCalled()
  })

  it('does not create without a valid selected text model or selected group', async () => {
    expect(await run({...config, modelId: ''})).toBeUndefined()
    expect(await run({...config, gptGroupIds: []})).toBeUndefined()
    expect(create).not.toHaveBeenCalled()
  })

  it('never creates without Web Locks, but may reuse an existing key', async () => {
    Reflect.deleteProperty(navigator, 'locks')
    await expect(run()).rejects.toMatchObject({kind:'createInKeys'})
    keys = [key(1,50)]
    expect(await run()).toMatchObject({key:{keyId:'1'}})
    expect(create).not.toHaveBeenCalled()
  })

  it('reuses an existing key even if lock acquisition itself is unavailable, without creating', async () => {
    Object.defineProperty(navigator,'locks',{configurable:true,value:{
      request:vi.fn().mockRejectedValue(new DOMException('Lock unavailable','SecurityError')),
    }})
    keys=[key(1,50)]
    expect(await run()).toMatchObject({key:{keyId:'1'}})
    keys=[]
    await expect(run()).rejects.toMatchObject({kind:'createInKeys'})
    expect(create).not.toHaveBeenCalled()
  })

  it('does not change group or idempotency number when result is uncertain; retries only explicitly', async () => {
    create.mockImplementationOnce(async (_n,_g,_o,opts)=>{expect(opts.beforeDispatch?.()).toBe(true);throw {status:500}})
    await expect(run()).rejects.toMatchObject({kind:'creationUncertain'})
    const first = create.mock.calls[0]
    await expect(run({...config,gptGroupIds:['48','50']},false)).rejects.toMatchObject({kind:'creationUncertain'})
    expect(create).toHaveBeenCalledTimes(1)
    expect(await run({...config,gptGroupIds:['48','50']},true)).toMatchObject({group:{groupId:'50'}})
    expect(create.mock.calls[1].slice(1,3)).toEqual(first.slice(1,3))
  })

  it('reads back the current key rather than delivering a replay response', async () => {
    const current = key(81,50)
    create.mockImplementationOnce(async (_n,_g,_o,opts) => {
      expect(opts.beforeDispatch?.()).toBe(true)
      keys.push(current)
      return { key: key(80,50,{key:'old-redacted'}), replayed: true }
    })
    expect(await run()).toMatchObject({key:{keyId:'81',apiKey:current.key}})
    expect(list.mock.calls[1][2]).toMatchObject({group_id:'50'})
  })

  it('does not resend an operation beyond its safety window or during Retry-After', async () => {
    vi.useFakeTimers()
    create.mockImplementationOnce(async (_n,_g,_o,opts)=>{expect(opts.beforeDispatch?.()).toBe(true);throw {status:500,retry_after_seconds:10}})
    await expect(run()).rejects.toMatchObject({kind:'creationUncertain'})
    await expect(run(config,true)).rejects.toMatchObject({kind:'creationUncertain'})
    vi.advanceTimersByTime(121_000)
    await expect(run(config,true)).rejects.toMatchObject({kind:'creationUncertain'})
    expect(create).toHaveBeenCalledTimes(1)
  })

  it('rechecks the 120-second window immediately before dispatch, including a delayed retry', async () => {
    vi.useFakeTimers()
    create.mockImplementationOnce(async (_n,_g,_o,opts) => {
      expect(opts.beforeDispatch?.()).toBe(true)
      throw {status:500}
    })
    await expect(run()).rejects.toMatchObject({kind:'creationUncertain'})
    create.mockImplementationOnce(async (_n,_g,_o,opts) => {
      vi.advanceTimersByTime(121_000)
      expect(opts.beforeDispatch?.()).toBe(false)
      throw Error('dispatch rejected')
    })
    await expect(run(config,true)).rejects.toMatchObject({kind:'creationUncertain'})
    expect(createdCount).toBe(0)
    expect(create.mock.calls[1][2]).toBe(create.mock.calls[0][2])
    await expect(run(config,true)).rejects.toMatchObject({kind:'creationUncertain'})
    expect(create).toHaveBeenCalledTimes(2)
  })

  it('reports known creation rejections and preserves the Retry-After on an already uncertain operation', async () => {
    vi.useFakeTimers()
    create.mockImplementationOnce(async (_n,_g,_o,opts) => {
      expect(opts.beforeDispatch?.()).toBe(true)
      throw { status:429, code:'RATE_LIMITED', retry_after_seconds:8 }
    })
    await expect(run()).rejects.toMatchObject({kind:'rateLimited',retryAfterSeconds:8})
    create.mockImplementationOnce(async (_n,_g,_o,opts) => {
      expect(opts.beforeDispatch?.()).toBe(true)
      throw {status:500}
    })
    await expect(run()).rejects.toMatchObject({kind:'creationUncertain'})
    const pendingId = create.mock.calls[1][2]
    create.mockImplementationOnce(async (_n,_g,_o,opts) => {
      expect(opts.beforeDispatch?.()).toBe(true)
      throw {status:429,code:'RATE_LIMITED',retry_after_seconds:8}
    })
    await expect(run(config,true)).rejects.toMatchObject({kind:'creationUncertain',retryAfterSeconds:8})
    await expect(run(config,true)).rejects.toMatchObject({kind:'creationUncertain',retryAfterSeconds:8})
    expect(create).toHaveBeenCalledTimes(3)
    vi.advanceTimersByTime(8_000)
    expect(await run(config,true)).toMatchObject({group:{groupId:'50'}})
    expect(create.mock.calls.slice(2).map(([, ,op]) => op)).toEqual([pendingId,pendingId])
  })

  it('recognizes a configured composite image group without creating a second key', async () => {
    const signal = new AbortController().signal
    groups = [{ ...group(47), platform: 'composite' }]
    keys = [key(3, 47, { group: groups[0] })]
    const snapshot = await data.groups('7', signal)
    const imageKeys = await data.keys('7', signal, '47')
    const selected = await resolveCanvasImage(data, '7', config,
      { ...snapshot, groups: snapshot.groups.map(g => ({ ...g, keys: imageKeys })) }, signal, true, false, () => true)
    expect(selected?.key.keyId).toBe('3')
    expect(create).not.toHaveBeenCalled()
  })

  it('keeps the existing image behavior: invalid keys do not create, and creation without a lock is refused', async () => {
    const signal = new AbortController().signal
    const imageGroup = (await data.groups('7',signal)).groups.find(group=>group.groupId==='47')!
    keys = [key(1,47,{status:'expired'})]
    const imageKeys = await data.keys('7',signal,'47')
    await expect(resolveCanvasImage(data,'7',config,{complete:true,groups:[{...imageGroup,keys:imageKeys}]},
      signal,true,false,()=>true)).rejects.toMatchObject({kind:'noUsableKeys'})
    await expect(resolveCanvasImage(data,'7',config,{complete:true,groups:[imageGroup]},
      signal,false,false,()=>true)).rejects.toMatchObject({kind:'createInKeys'})
    expect(create).not.toHaveBeenCalled()
  })

  it('reads all pages of the caller-owned Key directory with actual group IDs and rechecks selected detail', async () => {
    const signal = new AbortController().signal
    expect((await data.groups('7',signal)).groups.map(g=>g.groupId)).toEqual(['47','48','49','50'])
    expect(list).not.toHaveBeenCalled()
    keys = [
      ...Array.from({length:100}, (_,i) => key(i+1,50)),
      key(101,49), key(102,null), key(103,99),
    ]
    const directory = await data.keys('7', signal, true, ['47','48','49','50'])
    expect(directory).toHaveLength(101)
    expect(directory.at(-1)).toMatchObject({keyId:'101', groupId:'49'})
    expect(list.mock.calls.map(([page])=>page)).toEqual([1,2])
    detail.mockResolvedValueOnce(key(2,49,{user_id:8}))
    await expect(data.key('7','2',signal)).rejects.toThrow('Invalid key scope')
    detail.mockResolvedValueOnce(key(3,49))
    expect(await data.key('7','2',signal)).toBeNull()
    detail.mockResolvedValueOnce(key(2,null))
    expect(await data.key('7','2',signal)).toBeNull()
    detail.mockResolvedValueOnce(key(2,49,{group:group(48)}))
    await expect(data.key('7','2',signal)).rejects.toThrow('Invalid key record')
    detail.mockResolvedValueOnce(key(2,49))
    expect(await data.key('7','2',signal)).toMatchObject({keyId:'2', groupId:'49', accountId:'7'})
    expect(create).not.toHaveBeenCalled()
  })
})
