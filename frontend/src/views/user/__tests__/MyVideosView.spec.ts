import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { nextTick } from 'vue'
import { createI18n } from 'vue-i18n'
import axios, { AxiosError, type AxiosResponse, type InternalAxiosRequestConfig } from 'axios'
import { apiClient } from '@/api/client'
import { userVideoTasksAPI, type UserVideoPage, type UserVideoTask, type VideoStage } from '@/api/userVideoTasks'
import { i18n } from '@/i18n'
import en from '@/i18n/locales/en/common'
import zh from '@/i18n/locales/zh/common'
import MyVideosView from '../MyVideosView.vue'
import enSpecs from '@/i18n/locales/en/videoSpecs'
import zhSpecs from '@/i18n/locales/zh/videoSpecs'

vi.mock('@/stores/auth', () => ({useAuthStore:()=>({isSimpleMode:false})}))


// Use the real table, list/download clients, session interceptor and Blob saver.
// Only the unrelated application shell, clipboard and network transport are isolated.
const { copyToClipboard } = vi.hoisted(() => ({ copyToClipboard: vi.fn() }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard }) }))

const now = 1796000000
const taskId = (n: number) => `video_${n.toString(16).padStart(32, '0')}`
const exactKey = '9007199254740993'
const failureMessage = 'The video was not sent before the queue timeout. The frozen amount was returned. 视频排队超时，未发出，冻结金额已退回。'
function task(n: number, stage: VideoStage = 'generating', patch: Partial<UserVideoTask> = {}): UserVideoTask {
  const completed = stage === 'completed'
  const refunded = stage === 'refunded'
  return {
    id: taskId(n), object: 'video', model: 'video-public', seconds: '5', resolution: '1440p',
    status: completed ? 'completed' : refunded ? 'failed' : stage === 'generating' ? 'in_progress' : 'queued',
    progress: completed ? 100 : stage === 'generating' ? 38 : 0,
    created_at: now - 30, completed_at: completed || refunded ? now - 10 : null,
    error: refunded ? { code: 'not_sent', message: failureMessage } : null,
    api_key_id: '5', api_key_name: 'Current Key', api_key_deleted: false,
    billing_state: completed ? 'charged' : refunded ? 'refunded' : 'held', amount: '0.12345678',
    display_stage: stage, queue_position: stage === 'local_queued' ? 7 : null, can_download: completed,
    retention_state: 'legacy', retention_expires_at: null,
    ...patch,
  }
}
function page(items: UserVideoTask[] = [], nextAfter: string | null = null, serverTime = now): UserVideoPage {
  return { items, has_more: nextAfter !== null, next_after: nextAfter, server_time: serverTime }
}
function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (error: unknown) => void
  const promise = new Promise<T>((yes, no) => { resolve = yes; reject = no })
  return { promise, resolve, reject }
}
function response(config: InternalAxiosRequestConfig, data: unknown, mime = 'application/json', status = 200, headers = {}): AxiosResponse {
  return { config, data, status, statusText: String(status), headers: { 'content-type': mime, ...headers } }
}
function rejected(config: InternalAxiosRequestConfig, status: number, data: unknown, headers = {}) {
  return Promise.reject(new AxiosError('fixture HTTP error', 'ERR_BAD_RESPONSE', config, undefined, response(config, data, 'application/json', status, headers)))
}

const adapter = vi.fn()
const list = vi.fn()
const keys = vi.fn()
const download = vi.fn()
const originalAdapter = apiClient.defaults.adapter
const originalCreateURL = URL.createObjectURL
const originalRevokeURL = URL.revokeObjectURL
const createURL = vi.fn(() => 'blob:my-video-fixture')
const revokeURL = vi.fn()
const saved: { filename: string; href: string }[] = []
const fixtureMP4 = () => new Blob([new Uint8Array([0, 0, 0, 8, 102, 116, 121, 112])], { type: 'video/mp4' })
const selector = (id: string) => `[data-testid="${id}"]`
let wrapper: ReturnType<typeof mountPage> | undefined
let visible = true

function mountPage(locale: 'en' | 'zh' = 'en', mobile = false) {
  i18n.global.locale.value = locale
  if (mobile) vi.spyOn(window, 'matchMedia').mockImplementation(query => ({
    matches: false, media: query, onchange: null,
    addListener: vi.fn(), removeListener: vi.fn(), addEventListener: vi.fn(), removeEventListener: vi.fn(), dispatchEvent: vi.fn(),
  }))
  return mount(MyVideosView, { global: { plugins: [createI18n({ legacy: false, locale, messages: { en:{...en,videoSpecs:enSpecs}, zh:{...zh,videoSpecs:zhSpecs} } })] } })
}
async function open(locale: 'en' | 'zh' = 'en', mobile = false) {
  wrapper = mountPage(locale, mobile)
  await flushPromises()
  return wrapper
}
function params(mock = list, call = -1) {
  const request = mock.mock.calls.at(call)![0] as InternalAxiosRequestConfig
  // The original client adds the user's timezone to all GET requests.
  const { timezone, ...query } = request.params
  expect(typeof timezone).toBe('string')
  return query
}
function row(id: string) { return wrapper!.get(`[data-row-id="${id}"]`) }
function button(id: string) { return wrapper!.get<HTMLButtonElement>(selector(id)) }
async function click(id: string) { await button(id).trigger('click'); await flushPromises() }
async function setVisible(value: boolean) {
  visible = value
  document.dispatchEvent(new Event('visibilitychange'))
  await nextTick()
}
function fakeClock() {
  vi.useFakeTimers({ toFake: ['Date', 'performance', 'setInterval', 'clearInterval', 'setTimeout', 'clearTimeout'] })
}
async function advance(ms: number) { await vi.advanceTimersByTimeAsync(ms); await flushPromises() }

beforeEach(() => {
  localStorage.clear()
  sessionStorage.clear()
  localStorage.setItem('auth_token', 'fixture-access')
  localStorage.setItem('refresh_token', 'fixture-refresh')
  localStorage.setItem('auth_user', JSON.stringify({ id: 7 }))
  localStorage.setItem('token_expires_at', String(Date.now() - 1000))
  visible = true
  vi.spyOn(document, 'hidden', 'get').mockImplementation(() => !visible)
  copyToClipboard.mockReset()
  list.mockReset().mockResolvedValue(page())
  keys.mockReset().mockResolvedValue({ items: [], pages: 1, total: 0, page: 1, page_size: 20 })
  download.mockReset().mockImplementation((config: InternalAxiosRequestConfig) => response(config, fixtureMP4(), 'video/mp4'))
  adapter.mockReset().mockImplementation(async (config: InternalAxiosRequestConfig) => {
    if (config.url === '/user/video-tasks') return response(config, { code: 0, message: 'ok', data: await list(config) })
    if (config.url === '/keys') return response(config, { code: 0, message: 'ok', data: await keys(config) })
    if (config.url?.startsWith('/user/video-tasks/') && config.url.endsWith('/content')) return download(config)
    throw new Error(`Unexpected request: ${config.url}`)
  })
  apiClient.defaults.adapter = adapter
  vi.spyOn(axios, 'post').mockResolvedValue({ data: {
    code: 0, data: { access_token: 'fixture-renewed-access', refresh_token: 'fixture-renewed-refresh', expires_in: 3600, token_type: 'Bearer' },
  } })
  createURL.mockClear()
  revokeURL.mockClear()
  URL.createObjectURL = createURL
  URL.revokeObjectURL = revokeURL
  saved.length = 0
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    saved.push({ filename: this.download, href: this.getAttribute('href') || '' })
  })
})
afterEach(() => {
  wrapper?.unmount()
  wrapper = undefined
  vi.useRealTimers()
  vi.restoreAllMocks()
  apiClient.defaults.adapter = originalAdapter
  URL.createObjectURL = originalCreateURL
  URL.revokeObjectURL = originalRevokeURL
  localStorage.clear()
  sessionStorage.clear()
})

describe('My Videos — list, history and Key filters', () => {
  it('defaults to active, distinguishes the three empty states and uses exact deleted Key and task IDs', async () => {
    const historical = task(1, 'refunded', { api_key_id: exactKey, api_key_name: 'Deleted Key', api_key_deleted: true })
    const missing = task(2, 'completed', { api_key_id: '9223372036854775807', api_key_name: '', api_key_deleted: true })
    await open()
    expect(params()).toEqual({ view: 'active', limit: 20 })
    expect(wrapper!.get(selector('videos-empty')).text()).toBe('No videos in progress')
    expect(keys).not.toHaveBeenCalled()
    expect(wrapper!.get(selector('videos-active-hint')).text()).toContain('Only unsettled tasks')
    await click('videos-open-history')
    expect(params()).toEqual({ view: 'all', limit: 20 })
    expect(wrapper!.get(selector('videos-empty')).text()).toBe('No videos yet')
    list.mockResolvedValueOnce(page([historical, missing]))
    await click('videos-refresh')
    expect(row(historical.id).get(selector('video-row-key')).text()).toBe('Deleted Key (Deleted)')
    expect(row(missing.id).get(selector('video-row-key')).text()).toBe('Original Key #9223372036854775807 (deleted or unavailable)')
    await row(historical.id).get('button[aria-label="Copy ID"]').trigger('click')
    expect(copyToClipboard).toHaveBeenCalledWith(historical.id)
    list.mockResolvedValueOnce(page([historical]))
    await row(historical.id).get(selector('video-row-key')).trigger('click')
    await flushPromises()
    expect(params()).toEqual({ view: 'all', limit: 20, api_key_id: exactKey })
    expect(wrapper!.get<HTMLInputElement>(selector('videos-key-id')).element.value).toBe(exactKey)
    expect(wrapper!.find(`[data-row-id="${missing.id}"]`).exists()).toBe(false)
    await wrapper!.get(selector('videos-key-id')).setValue(`  ${missing.api_key_id}  `)
    await wrapper!.get(selector('videos-task-id')).setValue(` ${missing.id} `)
    list.mockResolvedValueOnce(page([missing]))
    await wrapper!.get('form').trigger('submit')
    await flushPromises()
    expect(params()).toEqual({ view: 'all', limit: 20, api_key_id: missing.api_key_id, task_id: missing.id })
    expect(row(missing.id).exists()).toBe(true)
    await click('videos-refresh')
    expect(wrapper!.get(selector('videos-empty')).text()).toBe('No videos match these filters')
    expect(keys).not.toHaveBeenCalled()
  })

  it('only loads Keys on explicit open/search/paging, 20 at a time, and never picks a rounded ID', async () => {
    keys.mockResolvedValueOnce({ pages: 3, page: 1, items: [
      { id: 5, name: 'Current Key', key: 'fixture-private-key-do-not-show' },
      { id: Number(exactKey), name: 'Unsafe numeric Key' },
    ] })
    await open()
    expect(keys).not.toHaveBeenCalled()
    await click('videos-choose-key')
    expect(params(keys)).toEqual({ page: 1, page_size: 20, search: undefined })
    const picker = wrapper!.get(selector('videos-key-picker'))
    expect(picker.text()).toContain('Current Key (#5)')
    expect(picker.text()).toContain('Some Key IDs are too large for automatic selection.')
    expect(picker.text()).not.toContain('Unsafe numeric Key')
    expect(picker.text()).not.toContain('fixture-private-key-do-not-show')
    expect(picker.find(selector('videos-key-option-9007199254740992')).exists()).toBe(false)
    keys.mockResolvedValueOnce({ pages: 3, page: 2, items: [{ id: 8, name: 'Key page two' }] })
    await picker.findAll('button').find(b => b.text() === 'Next')!.trigger('click')
    await flushPromises()
    expect(params(keys)).toEqual({ page: 2, page_size: 20, search: undefined })
    expect(picker.text()).toContain('Key page two')
    expect(picker.text()).not.toContain('Current Key (#5)')
    await picker.get('input').setValue('  archive  ')
    expect(keys).toHaveBeenCalledTimes(2)
    keys.mockResolvedValueOnce({ pages: 1, page: 1, items: [{ id: 9, name: 'archive' }] })
    await picker.get('form').trigger('submit')
    await flushPromises()
    expect(params(keys)).toEqual({ page: 1, page_size: 20, search: 'archive' })
    await click('videos-key-option-9')
    expect(params()).toEqual({ view: 'active', limit: 20, api_key_id: '9' })
    expect(wrapper!.find(selector('videos-key-picker')).exists()).toBe(false)
    await click('videos-refresh')
    expect(keys).toHaveBeenCalledTimes(3)
  })

  it('cannot restore an old Key picker reply after closing and reopening the picker', async () => {
    const obsolete = deferred<unknown>()
    keys.mockReturnValueOnce(obsolete.promise).mockResolvedValueOnce({ pages: 1, items: [{ id: 8, name: 'Fresh Key' }] })
    await open()
    await click('videos-choose-key')
    const oldRequest = keys.mock.calls[0][0]
    await click('videos-choose-key')
    expect(oldRequest.signal.aborted).toBe(true)
    await click('videos-choose-key')
    obsolete.resolve({ pages: 1, items: [{ id: 9, name: 'Obsolete Key' }] })
    await flushPromises()
    const picker = wrapper!.get(selector('videos-key-picker'))
    expect(picker.text()).toContain('Fresh Key')
    expect(picker.text()).not.toContain('Obsolete Key')
    expect(keys).toHaveBeenCalledTimes(2)
    expect(list).toHaveBeenCalledTimes(1)
  })

  it('keeps the snapshot and explains invalid filters and how to recover an invalid cursor', async () => {
    const a = task(1)
    list.mockImplementation((config: InternalAxiosRequestConfig) => {
      if (config.params.api_key_id === '-1') return rejected(config, 400, { message: 'Use a positive Key ID. Key 编号须为正整数。' })
      if (config.params.task_id === 'bad') return rejected(config, 400, { message: 'Use a complete video request ID. 请填写完整的本站视频任务号。' })
      if (config.params.after) return rejected(config, 400, { message: 'Invalid list cursor. Return to the first page and try again. 分页位置无效，请返回第一页再试。' })
      return page([a], a.id)
    })
    await open()
    await wrapper!.get(selector('videos-key-id')).setValue('-1')
    await wrapper!.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper!.get(selector('videos-list-error')).text()).toContain('Use a positive Key ID.')
    expect(row(a.id).exists()).toBe(true)
    await wrapper!.get(selector('videos-key-id')).setValue('')
    await wrapper!.get(selector('videos-task-id')).setValue('bad')
    await wrapper!.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper!.get(selector('videos-list-error')).text()).toContain('Use a complete video request ID.')
    await wrapper!.get(selector('videos-task-id')).setValue('')
    await wrapper!.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper!.find(selector('videos-list-error')).exists()).toBe(false)
    await click('videos-next')
    expect(wrapper!.get(selector('videos-list-error')).text()).toContain('Invalid list cursor.')
    expect(row(a.id).exists()).toBe(true)
    await click('videos-first')
    expect(params()).toEqual({ view: 'active', limit: 20 })
    expect(wrapper!.find(selector('videos-list-error')).exists()).toBe(false)
    expect(button('videos-prev').element.disabled).toBe(true)
  })

  it('uses a previous/next cursor stack and resets it when applying a filter or changing view', async () => {
    const a = task(1), b = task(2), c = task(3)
    list.mockImplementation((config: InternalAxiosRequestConfig) => {
      if (config.params.task_id) return page([a])
      if (config.params.after === a.id) return page([b], b.id)
      if (config.params.after === b.id) return page([c])
      return page([a], a.id)
    })
    await open()
    expect(button('videos-prev').element.disabled).toBe(true)
    await click('videos-next')
    expect(params()).toEqual({ view: 'active', limit: 20, after: a.id })
    expect(row(b.id).exists()).toBe(true)
    await click('videos-next')
    expect(params()).toEqual({ view: 'active', limit: 20, after: b.id })
    expect(row(c.id).exists()).toBe(true)
    expect(button('videos-next').element.disabled).toBe(true)
    await click('videos-prev')
    expect(params()).toEqual({ view: 'active', limit: 20, after: a.id })
    await click('videos-prev')
    expect(params()).toEqual({ view: 'active', limit: 20 })
    expect(button('videos-prev').element.disabled).toBe(true)
    await click('videos-next')
    await wrapper!.get(selector('videos-task-id')).setValue(a.id)
    await wrapper!.get('form').trigger('submit')
    await flushPromises()
    expect(params()).toEqual({ view: 'active', limit: 20, task_id: a.id })
    expect(button('videos-prev').element.disabled).toBe(true)
    expect(button('videos-next').element.disabled).toBe(true)
    await wrapper!.findAll('button').find(b => b.text() === 'Reset')!.trigger('click')
    await flushPromises()
    await click('videos-next')
    await click('videos-all')
    expect(params()).toEqual({ view: 'all', limit: 20 })
    expect(button('videos-prev').element.disabled).toBe(true)
  })
})

describe('My Videos — refresh lifecycle', () => {
  it('uses server time and monotonic seconds and refreshes a visible held page only once each minute', async () => {
    fakeClock()
    // Wall clock is deliberately unrelated to the server snapshot.
    vi.setSystemTime(new Date('2001-01-01T00:00:00Z'))
    const running = task(1, 'local_queued')
    list.mockResolvedValue(page([running]))
    await open()
    expect(row(running.id).get(selector('video-elapsed')).text()).toBe('Elapsed: 0:00:30')
    const updated = wrapper!.get(selector('videos-updated')).text()
    await advance(2000)
    expect(row(running.id).get(selector('video-elapsed')).text()).toBe('Elapsed: 0:00:32')
    vi.setSystemTime(new Date('2099-01-01T00:00:00Z'))
    await advance(57000)
    expect(list).toHaveBeenCalledTimes(1)
    expect(row(running.id).get(selector('video-elapsed')).text()).toBe('Elapsed: 0:01:29')
    expect(wrapper!.get(selector('videos-updated')).text()).toBe(updated)
    list.mockResolvedValueOnce(page([task(1, 'accepted')], null, now + 60))
    await advance(1000)
    expect(list).toHaveBeenCalledTimes(2)
    expect(params()).toEqual({ view: 'active', limit: 20 })
    expect(row(running.id).get(selector('video-stage')).text()).toBe('Accepted, waiting to generate')
    expect(wrapper!.get(selector('videos-updated')).text()).not.toBe(updated)
    expect(keys).not.toHaveBeenCalled()
    expect(download).not.toHaveBeenCalled()
    await advance(59000)
    expect(list).toHaveBeenCalledTimes(2)
    await advance(1000)
    expect(list).toHaveBeenCalledTimes(3)
  })

  it('stops while hidden and on a page without held rows, and does not make catch-up requests', async () => {
    fakeClock()
    const running = task(1)
    const complete = task(2, 'completed')
    list.mockImplementation((config: InternalAxiosRequestConfig) => config.params.after ? page([complete]) : page([running], running.id))
    await open()
    await click('videos-all')
    await setVisible(false)
    await advance(180000)
    expect(list).toHaveBeenCalledTimes(2)
    await setVisible(true)
    expect(list).toHaveBeenCalledTimes(2)
    await advance(59000)
    expect(list).toHaveBeenCalledTimes(2)
    await advance(1000)
    expect(list).toHaveBeenCalledTimes(3)
    await click('videos-next')
    expect(params()).toEqual({ view: 'all', limit: 20, after: running.id })
    expect(row(complete.id).get(selector('video-elapsed')).text()).toBe('Total elapsed: 0:00:20')
    await advance(180000)
    expect(list).toHaveBeenCalledTimes(4)
    expect(row(complete.id).get(selector('video-elapsed')).text()).toBe('Total elapsed: 0:00:20')
    await click('videos-refresh')
    expect(list).toHaveBeenCalledTimes(5)
  })

  it('shows exact maximum, charged and refunded amounts from the new billing object', async () => {
    const completed = task(22, 'completed', { billing: {state:'charged',maximum_amount:'999999999999.12345678',charged_amount:'999999999999.12345677',refunded_amount:'0.00000001',basis:'fixed',reference_seconds:null} })
    list.mockResolvedValue(page([completed]))
    await open()
    const value = row(completed.id).get(selector('video-amount')).text()
    expect(value).toContain('Maximum frozen $999999999999.12345678')
    expect(value).toContain('Actual charge $999999999999.12345677')
    expect(value).toContain('Refunded $0.00000001')
  })

  it('distinguishes verified seconds, fee estimates and a safe fallback without exposing cost', async () => {
    const billing={state:'charged',maximum_amount:'5.00000000',charged_amount:'3.00000000',refunded_amount:'2.00000000',basis:'reference_seconds',reference_seconds:'2.5'}
    const measured=task(23,'completed',{billing})
    const estimated=task(24,'completed',{billing:{...billing,basis:'baseline_diff',reference_seconds:null}})
    const fallback=task(25,'completed',{billing:{...billing,basis:'base_fallback',charged_amount:'0.00000000',refunded_amount:'5.00000000',reference_seconds:null}})
    list.mockResolvedValue(page([measured,estimated,fallback]));await open()
    expect(row(measured.id).get(selector('video-amount')).text()).toContain('Verified total reference duration: 2.5s')
    const approx=row(estimated.id).get(selector('video-amount')).text()
    expect(approx).toContain('not a measured duration')
    expect(approx).not.toContain('Verified total reference duration')
    expect(row(fallback.id).get(selector('video-amount')).text()).toContain('Settled at the shown amount')
    expect(row(fallback.id).get(selector('video-amount')).text()).toContain('Actual charge $0.00000000')
  })

  it('keeps the last good snapshot on refresh failure, does not stack slow requests and recovers at the next minute', async () => {
    fakeClock()
    const running = task(1, 'local_queued')
    list.mockResolvedValue(page([running]))
    await open()
    const updated = wrapper!.get(selector('videos-updated')).text()
    const waiting = deferred<UserVideoPage>()
    list.mockReturnValueOnce(waiting.promise)
    await advance(60000)
    expect(list).toHaveBeenCalledTimes(2)
    expect(button('videos-refresh').element.disabled).toBe(true)
    await advance(120000)
    expect(list).toHaveBeenCalledTimes(2)
    waiting.reject(new Error('offline'))
    await flushPromises()
    expect(wrapper!.get(selector('videos-stale')).text()).toBe('Data has not been updated. Refresh to try again.')
    expect(wrapper!.get(selector('videos-updated')).text()).toBe(updated)
    expect(row(running.id).get(selector('video-queue')).text()).toBe('Local queue position: 7')
    expect(row(running.id).get(selector('video-amount')).text()).toBe('Frozen $0.12345678')
    expect(wrapper!.find(selector('videos-empty')).exists()).toBe(false)
    expect(button('videos-refresh').element.disabled).toBe(false)
    list.mockResolvedValueOnce(page([]))
    await advance(59000)
    expect(list).toHaveBeenCalledTimes(2)
    await advance(1000)
    expect(list).toHaveBeenCalledTimes(3)
    expect(wrapper!.find(selector('videos-stale')).exists()).toBe(false)
    expect(wrapper!.get(selector('videos-empty')).text()).toBe('No videos in progress')
    await advance(180000)
    expect(list).toHaveBeenCalledTimes(3)
  })

  it.each(['success', 'failure'])('ignores an obsolete %s even if the request ignores cancellation', async outcome => {
    const old = deferred<UserVideoPage>()
    const newer = deferred<UserVideoPage>()
    const requests = vi.spyOn(userVideoTasksAPI, 'list').mockReturnValueOnce(old.promise).mockReturnValueOnce(newer.promise)
    await open()
    const previousSignal = requests.mock.calls[0][1]
    await click('videos-all')
    expect(previousSignal.aborted).toBe(true)
    expect(requests.mock.calls[1][0]).toEqual({ view: 'all', limit: 20 })
    const fresh = task(2, 'completed')
    newer.resolve(page([fresh]))
    await flushPromises()
    if (outcome === 'success') old.resolve(page([task(1)], taskId(1)))
    else old.reject(new Error('offline'))
    await flushPromises()
    expect(row(fresh.id).exists()).toBe(true)
    expect(wrapper!.find(`[data-row-id="${taskId(1)}"]`).exists()).toBe(false)
    expect(wrapper!.find(selector('videos-stale')).exists()).toBe(false)
    expect(button('videos-next').element.disabled).toBe(true)
  })

  it('cannot finish the current loading state when an obsolete request finishes first', async () => {
    const old = deferred<UserVideoPage>()
    const newer = deferred<UserVideoPage>()
    vi.spyOn(userVideoTasksAPI, 'list').mockReturnValueOnce(old.promise).mockReturnValueOnce(newer.promise)
    await open()
    await click('videos-all')
    old.resolve(page([task(1)]))
    await flushPromises()
    expect(button('videos-refresh').element.disabled).toBe(true)
    expect(wrapper!.find(selector('video-request-id')).exists()).toBe(false)
    newer.resolve(page([task(2, 'completed')]))
    await flushPromises()
    expect(row(taskId(2)).exists()).toBe(true)
    expect(button('videos-refresh').element.disabled).toBe(false)
  })

  it('aborts pending list, Key and download requests on unmount, without saving a late file or polling again', async () => {
    fakeClock()
    const complete = task(2, 'completed')
    list.mockResolvedValueOnce(page([task(1)])).mockResolvedValueOnce(page([task(1), complete]))
    await open()
    await click('videos-all')
    const pendingKeys = deferred<unknown>()
    const pendingList = deferred<UserVideoPage>()
    const pendingDownload = deferred<AxiosResponse>()
    keys.mockReturnValueOnce(pendingKeys.promise)
    list.mockReturnValueOnce(pendingList.promise)
    download.mockReturnValueOnce(pendingDownload.promise)
    await click('videos-choose-key')
    await click('video-download')
    await click('videos-refresh')
    const listRequest = list.mock.calls.at(-1)![0]
    const keyRequest = keys.mock.calls.at(-1)![0]
    const downloadRequest = download.mock.calls.at(-1)![0]
    wrapper!.unmount()
    wrapper = undefined
    for (const req of [listRequest, keyRequest, downloadRequest]) expect(req.signal.aborted).toBe(true)
    pendingKeys.resolve({ items: [], pages: 1 })
    pendingList.resolve(page([task(3)]))
    pendingDownload.resolve(response(downloadRequest, fixtureMP4(), 'video/mp4'))
    await flushPromises()
    await setVisible(false)
    await setVisible(true)
    await advance(180000)
    expect(list).toHaveBeenCalledTimes(3)
    expect(keys).toHaveBeenCalledTimes(1)
    expect(download).toHaveBeenCalledTimes(1)
    expect(createURL).not.toHaveBeenCalled()
  })
})

describe('My Videos — stages, exact amounts and download permission', () => {
  it.each(['en','zh'] as const)('shows pending fee check and no download (%s)',async(locale)=>{
    const pending=task(1,'generating',{can_download:false,progress:100,billing:{state:'reconciling',maximum_amount:'0.50000000',charged_amount:null,refunded_amount:null,basis:null,reference_seconds:null}})
    list.mockResolvedValueOnce(page([pending]))
    await open(locale)
    expect(row(pending.id).get(selector('video-stage')).text()).toBe(locale==='en'?'Checking final fee':'费用核对中')
    expect(row(pending.id).get(selector('video-amount')).text()).toContain('0.50000000')
    expect(row(pending.id).find(selector('video-download')).exists()).toBe(false)
  })
  it.each([{ locale: 'en' as const, mobile: false }, { locale: 'zh' as const, mobile: true }])('renders every stage and only downloadable completed rows ($locale)', async ({ locale, mobile }) => {
    const stages: VideoStage[] = ['local_queued', 'local_timeout', 'not_sent_processing', 'confirming', 'accepted', 'generating', 'completed', 'refunded']
    const labels = locale === 'en'
      ? ['Queued locally', 'Queue timed out, refund pending', 'Not sent, processing', 'Confirming submission', 'Accepted, waiting to generate', 'Generating', 'Completed', 'Failed, refunded']
      : ['本站排队中', '排队已超时，等待退款确认', '未发出，正在处理', '提交待确认', '已受理，等待生成', '生成中', '已完成', '已失败，已退回']
    const tasks = stages.map((stage, n) => task(n + 1, stage))
    tasks[1].amount = '0.00000000'
    tasks[6].amount = '9007199254740992.12345678'
    tasks[7].amount = '0.00000001'
    const completedWithoutFile = task(9, 'completed', { can_download: false })
    list.mockResolvedValueOnce(page(tasks.filter(t => t.billing_state === 'held'))).mockResolvedValueOnce(page([...tasks, completedWithoutFile]))
    await open(locale, mobile)
    await click('videos-all')
    for (const [n, t] of tasks.entries()) {
      const current = row(t.id)
      expect(current.get(selector('video-stage')).text()).toBe(labels[n])
      expect(current.find(selector('video-queue')).exists()).toBe(t.display_stage === 'local_queued')
      expect(current.find(selector('video-download')).exists()).toBe(t.display_stage === 'completed')
      expect(current.find(selector('video-failure')).exists()).toBe(t.display_stage === 'refunded')
      expect(current.text()).toContain(locale === 'en' ? 'Created:' : '创建:')
      expect(current.text().includes(locale === 'en' ? 'Settled:' : '结算:')).toBe(t.completed_at !== null)
      expect(current.text()).toContain('video-public')
      expect(current.text()).toContain('5s · 1440p')
    }
    const billing = locale === 'en' ? ['Frozen', 'Charged', 'Refunded'] : ['冻结', '实扣', '已退回']
    expect(row(tasks[1].id).get(selector('video-amount')).text()).toBe(`${billing[0]} $0.00000000`)
    expect(row(tasks[6].id).get(selector('video-amount')).text()).toBe(`${billing[1]} $9007199254740992.12345678`)
    expect(row(tasks[7].id).get(selector('video-amount')).text()).toBe(`${billing[2]} $0.00000001`)
    expect(row(tasks[7].id).get(selector('video-failure')).text()).toBe(failureMessage)
    expect(row(tasks[0].id).get(selector('video-queue')).text()).toBe(locale === 'en' ? 'Local queue position: 7' : '本站等待第 7 位')
    expect(row(tasks[5].id).text()).toContain(locale === 'en' ? 'Progress: 38%' : '进度：38%')
    expect(row(completedWithoutFile.id).find(selector('video-download')).exists()).toBe(false)
    expect(wrapper!.findAll(selector('video-download'))).toHaveLength(1)
    expect(row(tasks[6].id).text()).toContain(locale === 'en' ? 'Download promptly' : '请尽快下载')
  })
})

describe('My Videos — retention', () => {
  it('uses a single local deadline for completed-only pages, without refreshing or promising unstored files', async () => {
    fakeClock()
    const stored = task(1, 'completed', { retention_state: 'stored', retention_expires_at: now + 2, file_size_bytes: 1024 })
    const pending = task(2, 'completed', { retention_state: 'pending', retention_expires_at: now + 4 })
    const failed = task(3, 'completed', { retention_state: 'failed', retention_expires_at: now + 10 })
    const expired = task(4, 'completed', { retention_state: 'expired', retention_expires_at: now - 1, can_download: false })
    const legacy = task(5, 'completed')
    list.mockResolvedValue(page([stored, pending, failed, expired, legacy]))
    await open()
    expect(row(stored.id).get(selector('video-retention')).text()).toContain('Stored by this site until')
    expect(row(stored.id).get(selector('video-file-size')).text()).toContain('1 KB')
    for (const video of [pending, failed]) expect(row(video.id).get(selector('video-retention')).text()).toBe('Not stored by this site; the original provider may expire earlier')
    expect(row(expired.id).get(selector('video-retention')).text()).toBe('Retention period ended')
    expect(row(expired.id).find(selector('video-download')).exists()).toBe(false)
    expect(row(legacy.id).get(selector('video-retention')).text()).toContain('Download promptly')
    const originalCalls = list.mock.calls.length
    await advance(1999)
    expect(row(stored.id).find(selector('video-download')).exists()).toBe(true)
    await advance(1)
    expect(row(stored.id).find(selector('video-download')).exists()).toBe(false)
    expect(row(stored.id).find(selector('video-file-size')).exists()).toBe(false)
    expect(row(stored.id).get(selector('video-retention')).text()).toBe('Retention period ended')
    expect(row(pending.id).find(selector('video-download')).exists()).toBe(true)
    await advance(2000)
    expect(row(pending.id).find(selector('video-download')).exists()).toBe(false)
    await setVisible(false)
    await advance(6000)
    await setVisible(true)
    expect(row(failed.id).find(selector('video-download')).exists()).toBe(false)
    expect(row(legacy.id).find(selector('video-download')).exists()).toBe(true)
    expect(list).toHaveBeenCalledTimes(originalCalls)
    expect(download).not.toHaveBeenCalled()
  })

  it('uses the existing held-row tick to expire managed videos and preserves the cancellation of an in-flight download', async () => {
    fakeClock()
    const stored = task(1, 'completed', { retention_state: 'stored', retention_expires_at: now + 2 })
    list.mockResolvedValue(page([stored, task(2)]))
    await open()
    const pending = deferred<AxiosResponse>()
    download.mockReturnValueOnce(pending.promise)
    await click('video-download')
    await advance(2000)
    expect(row(stored.id).get(selector('video-retention')).text()).toBe('Retention period ended')
    expect(row(stored.id).find(selector('video-cancel-download')).exists()).toBe(true)
    expect(row(stored.id).find(selector('video-download')).exists()).toBe(false)
    expect(list).toHaveBeenCalledTimes(1)
    const request = download.mock.calls[0][0]
    await click('video-cancel-download')
    pending.resolve(response(request, fixtureMP4(), 'video/mp4'))
    await flushPromises()
    expect(request.signal.aborted).toBe(true)
    expect(saved).toHaveLength(0)
  })

  it('maps a server-authoritative 410 to the safe retention message and removes the download action', async () => {
    const stored = task(1, 'completed', { retention_state: 'stored', retention_expires_at: now + 60 })
    list.mockResolvedValue(page([stored]))
    await open('zh')
    download.mockImplementationOnce(config => rejected(config, 410, new Blob(['private fixture error'], { type: 'application/json' })))
    await click('video-download')
    expect(wrapper!.get(selector('videos-download-error')).text()).toBe('视频已超过7天保留期。')
    expect(row(stored.id).get(selector('video-retention')).text()).toBe('已超过7天保留期')
    expect(row(stored.id).find(selector('video-download')).exists()).toBe(false)
    expect(wrapper!.text()).not.toContain('private fixture error')
    expect(saved).toHaveLength(0)
    expect(axios.post).not.toHaveBeenCalled()
    expect(list).toHaveBeenCalledTimes(1)
  })
})

describe('My Videos — authenticated Blob download', () => {
  const completed = task(1, 'completed')
  async function history(items = [completed]) {
    list.mockResolvedValueOnce(page()).mockResolvedValueOnce(page(items))
    await open()
    await click('videos-all')
  }

  it('uses one original authenticated request, saves the exact Blob and local filename once, then revokes the URL', async () => {
    await history([completed, task(2, 'completed')])
    const pending = deferred<AxiosResponse>()
    download.mockReturnValueOnce(pending.promise)
    await row(completed.id).get(selector('video-download')).trigger('click')
    await flushPromises()
    const other = row(taskId(2)).get<HTMLButtonElement>(selector('video-download'))
    expect(other.element.disabled).toBe(true)
    await other.trigger('click')
    expect(download).toHaveBeenCalledTimes(1)
    const request = download.mock.calls[0][0] as InternalAxiosRequestConfig
    expect(request.url).toBe(`/user/video-tasks/${completed.id}/content`)
    expect(request.responseType).toBe('blob')
    expect(request.timeout).toBe(0)
    expect(request.headers.get('Authorization')).toBe('Bearer fixture-access')
    expect(request.headers.get('X-User-UI-Request')).toBe('1')
    expect(request.headers.get('Range')).toBeUndefined()
    expect(Object.keys(request.params)).toEqual(['timezone'])
    expect(apiClient.defaults.timeout).toBe(30000)
    const file = fixtureMP4()
    pending.resolve(response(request, file, 'video/mp4'))
    await flushPromises()
    expect(createURL).toHaveBeenCalledTimes(1)
    expect(createURL).toHaveBeenCalledWith(file)
    expect(saved).toEqual([{ filename: `${completed.id}.mp4`, href: 'blob:my-video-fixture' }])
    expect(revokeURL).toHaveBeenCalledTimes(1)
    expect(revokeURL).toHaveBeenCalledWith('blob:my-video-fixture')
    expect(wrapper!.find(selector('video-cancel-download')).exists()).toBe(false)
    expect(other.element.disabled).toBe(false)
    expect(axios.post).not.toHaveBeenCalled()
  })

  it('cancels an in-flight download and does not save a late success or show a spurious error', async () => {
    await history()
    const pending = deferred<AxiosResponse>()
    download.mockReturnValueOnce(pending.promise)
    await click('video-download')
    const req = download.mock.calls[0][0]
    await click('video-cancel-download')
    expect(req.signal.aborted).toBe(true)
    pending.resolve(response(req, fixtureMP4(), 'video/mp4'))
    await flushPromises()
    expect(download).toHaveBeenCalledTimes(1)
    expect(createURL).not.toHaveBeenCalled()
    expect(saved).toHaveLength(0)
    expect(wrapper!.find(selector('videos-download-error')).exists()).toBe(false)
    expect(button('video-download').element.disabled).toBe(false)
  })

  it.each([
    [404, 'Video request not found.', {}],
    [409, 'This video cannot be downloaded in its current state. Check the task status.', {}],
    [416, 'Invalid download range. Start the download again.', {}],
    [502, 'The video is unavailable from the original provider. Try again later; it may no longer be retrievable if this persists.', {}],
    [503, 'The video service is temporarily unavailable. Try again later.', {}],
    [429, 'Too many requests or download connections. Try again in 17 seconds.', { 'retry-after': '17' }],
    [429, 'Too many requests or download connections. Try again later.', {}],
    [500, 'The download did not finish. Please try again.', {}],
  ])('maps HTTP %s to its safe message without saving the error Blob or renewing the session', async (status, message, headers) => {
    await history()
    download.mockImplementationOnce(config => rejected(config, status as number, new Blob(['fixture private provider error'], { type: 'application/json' }), headers as object))
    await click('video-download')
    expect(wrapper!.get(selector('videos-download-error')).text()).toBe(message)
    expect(wrapper!.text()).not.toContain('fixture private provider error')
    expect(createURL).not.toHaveBeenCalled()
    expect(saved).toHaveLength(0)
    expect(download).toHaveBeenCalledTimes(1)
    expect(button('video-download').element.disabled).toBe(false)
    expect(axios.post).not.toHaveBeenCalled()
    expect(localStorage.getItem('auth_token')).toBe('fixture-access')
    expect(localStorage.getItem('refresh_token')).toBe('fixture-refresh')
    expect(sessionStorage.getItem('auth_expired')).toBeNull()
  })

  it.each([
    ['HTML response', 200, 'text/html', new Blob(['<html>fixture error</html>'], { type: 'text/html' })],
    ['JSON response', 200, 'application/json', new Blob(['{"message":"fixture error"}'], { type: 'application/json' })],
    ['unexpected partial content', 206, 'video/mp4', fixtureMP4()],
    ['empty video', 200, 'video/mp4', new Blob([], { type: 'video/mp4' })],
  ])('does not save a %s, even if transport resolves successfully', async (_label, status, mime, body) => {
    await history()
    download.mockImplementationOnce(config => response(config, body, mime as string, status as number))
    await click('video-download')
    expect(wrapper!.get(selector('videos-download-error')).text()).toBe('The download did not finish. Please try again.')
    expect(createURL).not.toHaveBeenCalled()
    expect(saved).toHaveLength(0)
    expect(download).toHaveBeenCalledTimes(1)
  })

  it('reports a network failure without retrying or saving a file', async () => {
    await history()
    download.mockRejectedValueOnce(new AxiosError('fixture network error', 'ERR_NETWORK'))
    await click('video-download')
    expect(wrapper!.get(selector('videos-download-error')).text()).toBe('The download did not finish. Please try again.')
    expect(download).toHaveBeenCalledTimes(1)
    expect(createURL).not.toHaveBeenCalled()
  })

  it('a genuine client-facing JWT 401 uses the original refresh interceptor and saves only the successful retry', async () => {
    await history()
    let firstAuthorization: unknown
    download.mockImplementationOnce(config => {
      firstAuthorization = config.headers.get('Authorization')
      return rejected(config, 401, new Blob(['{"reason":"TOKEN_EXPIRED"}'], { type: 'application/json' }))
    })
    await click('video-download')
    expect(axios.post).toHaveBeenCalledTimes(1)
    expect(axios.post).toHaveBeenCalledWith(expect.stringContaining('/auth/refresh'), { refresh_token: 'fixture-refresh' }, expect.any(Object))
    expect(download).toHaveBeenCalledTimes(2)
    expect(firstAuthorization).toBe('Bearer fixture-access')
    const retry = download.mock.calls[1][0] as InternalAxiosRequestConfig
    expect(retry.url).toBe(`/user/video-tasks/${completed.id}/content`)
    expect(retry.responseType).toBe('blob')
    expect(retry.timeout).toBe(0)
    expect(retry.headers.get('Authorization')).toBe('Bearer fixture-renewed-access')
    expect(localStorage.getItem('auth_token')).toBe('fixture-renewed-access')
    expect(localStorage.getItem('refresh_token')).toBe('fixture-renewed-refresh')
    expect(sessionStorage.getItem('auth_expired')).toBeNull()
    expect(saved).toHaveLength(1)
    expect(createURL).toHaveBeenCalledTimes(1)
    expect(wrapper!.find(selector('videos-download-error')).exists()).toBe(false)
  })
})
