import { beforeEach, expect, it, vi } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import { useAdminSettingsStore } from '../adminSettings'

const mocks = vi.hoisted(() => ({ getSettings: vi.fn(), getConfig: vi.fn() }))
vi.mock('@/api', () => ({ adminAPI: { settings: { getSettings: mocks.getSettings }, payment: { getConfig: mocks.getConfig } } }))
beforeEach(() => {
  vi.clearAllMocks(); localStorage.clear(); setActivePinia(createPinia())
  mocks.getConfig.mockResolvedValue({ data: { enabled: false } })
})
it('keeps the cached default on failed fetches', async () => {
  localStorage.setItem('cache_hit_rate_default_range_cached', 'yesterday')
  mocks.getSettings.mockRejectedValue(new Error('fixture offline'))
  const store = useAdminSettingsStore(); await store.fetch()
  expect(store.cacheHitRateDefaultRange).toBe('yesterday')
})
it('normalizes invalid fetched and cached values to today', async () => {
  localStorage.setItem('cache_hit_rate_default_range_cached', 'week')
  const store = useAdminSettingsStore(); expect(store.cacheHitRateDefaultRange).toBe('today')
  store.setCacheHitRateDefaultRangeLocal('yesterday')
  mocks.getSettings.mockResolvedValue({ cache_hit_rate_default_range: 'week' }); await store.fetch(true)
  expect(store.cacheHitRateDefaultRange).toBe('today')
  expect(localStorage.getItem('cache_hit_rate_default_range_cached')).toBe('today')
})
it('does not let a fetch started before saving overwrite the saved period', async () => {
  let resolve!: (value: unknown) => void
  mocks.getSettings.mockImplementation(() => new Promise(r => { resolve = r }))
  const store = useAdminSettingsStore(); const fetch = store.fetch()
  store.setCacheHitRateDefaultRangeLocal('yesterday')
  resolve({ cache_hit_rate_default_range: 'today' }); await fetch
  expect(store.cacheHitRateDefaultRange).toBe('yesterday')
  expect(localStorage.getItem('cache_hit_rate_default_range_cached')).toBe('yesterday')
})

it('resolves the account initial cache range while the payment request is pending', async () => {
  let finishPayment!: (value: any) => void
  mocks.getConfig.mockImplementation(() => new Promise(resolve => { finishPayment = resolve }))
  mocks.getSettings.mockResolvedValue({ cache_hit_rate_default_range: 'yesterday' })
  const store = useAdminSettingsStore()
  const fetch = store.fetch()
  expect(await store.resolveInitialAccountCacheRange()).toBe('yesterday')
  expect(store.cacheHitRateDefaultRange).toBe('today')
  expect(store.loaded).toBe(false)
  finishPayment({ data: { enabled: false } })
  await fetch
  expect(store.cacheHitRateDefaultRange).toBe('yesterday')
  expect(mocks.getSettings).toHaveBeenCalledTimes(1)
})

it('uses the latest already-started settings read after payment fails before settings', async () => {
  let oldSettings!: (value: any)=>void
  let newSettings!: (value: any)=>void
  mocks.getSettings.mockImplementationOnce(()=>new Promise(resolve=>{oldSettings=resolve})).mockImplementationOnce(()=>new Promise(resolve=>{newSettings=resolve}))
  mocks.getConfig.mockRejectedValueOnce(new Error('payment unavailable')).mockResolvedValueOnce({data:{enabled:false}})
  const store = useAdminSettingsStore()
  const old = store.fetch()
  const range = store.resolveInitialAccountCacheRange()
  await old
  const next = store.fetch()
  newSettings({cache_hit_rate_default_range:'yesterdayAndToday'})
  expect(await range).toBe('yesterdayAndToday')
  await next
  oldSettings({cache_hit_rate_default_range:'yesterday'})
  await Promise.resolve()
  expect(store.cacheHitRateDefaultRange).toBe('yesterdayAndToday')
  expect(mocks.getSettings).toHaveBeenCalledTimes(2)
})

it('does not wait for a stale settings promise after the range was locally saved', async () => {
  let finish!: (value:any)=>void
  mocks.getSettings.mockImplementation(()=>new Promise(resolve=>{finish=resolve}))
  const store=useAdminSettingsStore()
  const fetch=store.fetch()
  const initial=store.resolveInitialAccountCacheRange()
  store.setCacheHitRateDefaultRangeLocal('yesterday')
  expect(await initial).toBe('yesterday')
  finish({cache_hit_rate_default_range:'today'})
  await fetch
  expect(store.cacheHitRateDefaultRange).toBe('yesterday')
  expect(mocks.getSettings).toHaveBeenCalledTimes(1)
})
