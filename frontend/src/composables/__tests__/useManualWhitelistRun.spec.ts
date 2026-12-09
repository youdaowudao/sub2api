import { effectScope, ref } from 'vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { useManualWhitelistRun, acceptWhitelistControl } from '../useManualWhitelistRun'
import type { ManualWhitelistTestRun } from '@/types'

function run(id: string, terminal = false, cancelled = false): ManualWhitelistTestRun {
  const batch = { run_id: id, models: [], started_at: '2026-12-05', cancelled }
  return { plan: terminal ? null : { enabled: true, batch } as ManualWhitelistTestRun['plan'], result: terminal ? { batch } as ManualWhitelistTestRun['result'] : null, applicable: terminal && !cancelled, remove_models: [] }
}
function deferred<T>() { let resolve!: (v: T) => void; const promise = new Promise<T>(r => { resolve = r }); return { promise, resolve } }
afterEach(() => vi.useRealTimers())
describe('whitelist request ownership', () => {
  it.each([
    ['start', { status: 404 }, 'draftRouteUnavailable'],
    ['retry', { status: 409, reason: 'WHITELIST_TEST_STALE' }, 'draftRetryStale'],
    ['stop', { status: 409, reason: 'WHITELIST_TEST_STALE' }, 'draftStopStale']
  ] as const)('keeps the previous records after a definite draft %s rejection', async (type, error, message) => {
    vi.useFakeTimers()
    const scope = effectScope()
    const previous = run('R1', type !== 'stop')
    const batch = (previous.plan?.batch ?? previous.result?.batch)!
    batch.draft = true
    const api = {
      getWhitelistRun: vi.fn().mockResolvedValue(previous),
      startDraftWhitelistRun: vi.fn().mockRejectedValue(error),
      startWhitelistRun: vi.fn(),
      cancelWhitelistRun: vi.fn().mockRejectedValue(error)
    }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), ref(true), api, key => key.split('.').at(-1)!))!
    try {
      await controller.read()
      await controller.control(type, type === 'start' ? { models: [{ model: 'candidate', preview_protocol: '' }] } : { runId: 'R1' })
      await vi.advanceTimersByTimeAsync(1)
      expect(api.getWhitelistRun).toHaveBeenCalledOnce()
      expect(api.startWhitelistRun).not.toHaveBeenCalled()
      expect(api.startDraftWhitelistRun).toHaveBeenCalledTimes(type === 'stop' ? 0 : 1)
      expect(api.cancelWhitelistRun).toHaveBeenCalledTimes(type === 'stop' ? 1 : 0)
      expect(controller.snapshot.value).toBe(previous)
      expect(type === 'stop' ? controller.stopNotice.value?.message : controller.startNotice.value).toBe(message)
      expect(controller.unknownStart.value).toBeUndefined()
    } finally { scope.stop() }
  })

  it('keeps the intended pending target list separate from subsequent read snapshots', async () => {
    const scope = effectScope(), response = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn(), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(() => response.promise), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), ref(false), api))!
    controller.snapshot.value = { plan: null, result: null, applicable: false, remove_models: [], testable_models: ['a'] }
    const control = controller.control('start')
    controller.snapshot.value = { ...controller.snapshot.value, testable_models: ['b'] }
    expect(controller.startingModels.value).toEqual(['a'])
    response.resolve(run('R1'))
    await control
    expect(controller.startingModels.value).toBeNull()
    scope.stop()
  })
  it('retains the same account snapshot across a temporary null parent value', () => {
    const scope = effectScope(), account = ref<number | undefined>(1)
    const api = { getWhitelistRun: vi.fn(), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(account, ref(false), api))!
    controller.snapshot.value = run('R1', true)
    account.value = undefined
    account.value = 1
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R1')
    account.value = 2
    expect(controller.snapshot.value).toBeNull()
    scope.stop()
  })
  it('keeps a complete terminal or cancelled snapshot in both response orders', () => {
    const active = run('R1'), stopped = run('R1', false, true), done = run('R1', true, true)
    expect(acceptWhitelistControl(done, active, true)).toBe(done)
    expect(acceptWhitelistControl(active, done, true)).toBe(done)
    expect(acceptWhitelistControl(active, stopped, true)).toBe(stopped)
    expect(acceptWhitelistControl(stopped, active, true)).toBe(stopped)
    expect(acceptWhitelistControl(run('R2'), done, true)?.plan?.batch?.run_id).toBe('R2')
  })
  it('does not let an older GET undo stopping, and hide does not erase history', async () => {
    const scope = effectScope(), account = ref<number | undefined>(1), visible = ref(false)
    const get = deferred<ManualWhitelistTestRun>(), stop = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn(() => get.promise), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(), cancelWhitelistRun: vi.fn(() => stop.promise) }
    const controller = scope.run(() => useManualWhitelistRun(account, visible, api))!
    controller.snapshot.value = run('R1')
    visible.value = true
    const read = controller.read()
    const control = controller.control('stop', { runId: 'R1' })
    get.resolve(run('R1'))
    await read
    stop.resolve(run('R1', true, true))
    await control
    visible.value = false
    expect(controller.snapshot.value?.result?.batch?.cancelled).toBe(true)
    scope.stop()
  })
  it('releases a never-resolving read locally and keeps the last result', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false)
    const api = { getWhitelistRun: vi.fn(() => new Promise<ManualWhitelistTestRun>(() => {})), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    controller.snapshot.value = run('R1', true)
    visible.value = true
    const read = controller.read()
    await vi.advanceTimersByTimeAsync(30_001)
    await read
    expect(controller.reading.value).toBe(false)
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R1')
    expect(controller.error.value).toBeTruthy()
    scope.stop()
  })
  it('offers an explicit paid restart only after an unconfirmed start closes and a fresh read finishes', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false)
    const empty = { plan: null, result: null, applicable: false, remove_models: [] }
    const request = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn().mockResolvedValue(empty), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn().mockReturnValueOnce(request.promise).mockResolvedValue(run('R2', true)), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    visible.value = true
    const control = controller.control('start')
    await vi.advanceTimersByTimeAsync(5_001)
    expect(controller.canRead.value).toBe(true)
    await controller.read()
    expect(api.startWhitelistRun).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(25_000)
    await control
    // Calibration is the original single fresh GET; a failed earlier read
    // cannot unlock a duplicate paid start before the local operation closes.
    await vi.advanceTimersByTimeAsync(1)
    expect(controller.explicitRestart.value).toBe(true)
    await controller.control('start')
    expect(api.startWhitelistRun).toHaveBeenCalledTimes(1)
    await controller.control('start', { explicit: true })
    expect(api.startWhitelistRun).toHaveBeenCalledTimes(2)
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R2')
    request.resolve(run('R1'))
    await Promise.resolve()
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R2')
    scope.stop()
  })
  it('restores normal applicability when a fresh read finds a new completed round after a lost start response', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false)
    const request = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn().mockResolvedValue(run('R2', true)), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(() => request.promise), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    controller.snapshot.value = run('R1', true)
    visible.value = true
    const control = controller.control('start')
    await vi.advanceTimersByTimeAsync(30_002)
    await control
    expect(controller.unknownStart.value).toBeUndefined()
    expect(controller.snapshot.value?.applicable).toBe(true)
    expect(api.startWhitelistRun).toHaveBeenCalledTimes(1)
    scope.stop()
  })
  it('does not let a timed-out GET or its finally release a newer GET', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false), old = deferred<ManualWhitelistTestRun>(), fresh = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn().mockReturnValueOnce(old.promise).mockReturnValueOnce(fresh.promise), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    controller.snapshot.value = run('R1', true)
    visible.value = true
    const first = controller.read()
    await vi.advanceTimersByTimeAsync(30_001)
    await first
    const second = controller.read()
    old.resolve(run('old'))
    await Promise.resolve()
    expect(controller.reading.value).toBe(true)
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R1')
    fresh.resolve(run('R2', true))
    await second
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R2')
    scope.stop()
  })
  it('keeps a terminal GET when the same-round start response arrives later', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false), start = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn().mockResolvedValue(run('R2', true)), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(() => start.promise), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    visible.value = true
    const control = controller.control('start')
    await vi.advanceTimersByTimeAsync(5_001)
    await controller.read()
    start.resolve(run('R2'))
    await control
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R2')
    expect(controller.snapshot.value?.plan).toBeNull()
    scope.stop()
  })
  it('does not let an old account control change the new account snapshot or read', async () => {
    const scope = effectScope(), visible = ref(false), account = ref<number | undefined>(1)
    const stop = deferred<ManualWhitelistTestRun>(), read = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn(() => read.promise), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(), cancelWhitelistRun: vi.fn(() => stop.promise) }
    const controller = scope.run(() => useManualWhitelistRun(account, visible, api))!
    controller.snapshot.value = run('R1')
    const control = controller.control('stop', { runId: 'R1' })
    account.value = 2
    visible.value = true
    const reading = controller.read()
    stop.resolve(run('R1', true, true))
    await control
    expect(controller.reading.value).toBe(true)
    read.resolve(run('other-account', true))
    await reading
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('other-account')
    scope.stop()
  })
  it('blocks a new chargeable start during an apply read and discards the read on editing', async () => {
    const scope = effectScope(), visible = ref(false), apply = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn(() => apply.promise), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    controller.snapshot.value = run('R1', true)
    visible.value = true
    const reading = controller.read('apply')
    await controller.control('start')
    expect(api.startWhitelistRun).not.toHaveBeenCalled()
    controller.cancelApply()
    apply.resolve(run('obsolete', true))
    expect(await reading).toBeNull()
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R1')
    expect(controller.applying.value).toBe(false)
    scope.stop()
  })
  it('resumes active polling after five seconds without replaying a slow control', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false), stop = deferred<ManualWhitelistTestRun>()
    const active = run('R1')
    active.plan!.batch!.models = [{ model: 'fixture', status: 'running' }]
    const api = { getWhitelistRun: vi.fn().mockResolvedValue(active), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(), cancelWhitelistRun: vi.fn(() => stop.promise) }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    controller.snapshot.value = active
    visible.value = true
    const control = controller.control('stop', { runId: 'R1' })
    expect(controller.canRead.value).toBe(false) // render caches this computed before the timer
    await vi.advanceTimersByTimeAsync(10_501)
    expect(api.getWhitelistRun).toHaveBeenCalledTimes(1)
    expect(api.cancelWhitelistRun).toHaveBeenCalledTimes(1)
    stop.resolve(run('R1', true, true))
    await control
    scope.stop()
  })
  it('does not add a calibration GET for an immutable same-round terminal result', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false), start = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn().mockResolvedValue(run('R2', true)), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(() => start.promise), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    visible.value = true
    const control = controller.control('start')
    await vi.advanceTimersByTimeAsync(5_001)
    await controller.read()
    start.resolve(run('R2'))
    await control
    await vi.advanceTimersByTimeAsync(60_000)
    expect(api.getWhitelistRun).toHaveBeenCalledTimes(1)
    expect(controller.unknownStart.value).toBeUndefined()
    expect(controller.startNotice.value).toBe('')
    scope.stop()
  })
  it('keeps an intermediary 408 outcome unknown rather than authorizing another paid start', async () => {
    const scope = effectScope(), visible = ref(false)
    const api = { getWhitelistRun: vi.fn(), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn().mockRejectedValue({ status: 408, message: 'Gateway timeout' }), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    await controller.control('start')
    expect(controller.unknownStart.value?.phase).toBe('unknown')
    expect(controller.startNotice.value).toContain('control.unconfirmed')
    expect(controller.startNotice.value).toContain('Gateway timeout')
    await controller.control('start')
    expect(api.startWhitelistRun).toHaveBeenCalledTimes(1)
    scope.stop()
  })
  it('uses its one remaining calibration for a late POST after another new round was read', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false), start = deferred<ManualWhitelistTestRun>()
    const api = { getWhitelistRun: vi.fn().mockResolvedValueOnce(run('R2', true)).mockResolvedValue(run('R3', true)), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(() => start.promise), cancelWhitelistRun: vi.fn() }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    visible.value = true
    const control = controller.control('start')
    await vi.advanceTimersByTimeAsync(5_001)
    await controller.read()
    await vi.advanceTimersByTimeAsync(25_001)
    await control
    expect(controller.unknownStart.value).toBeUndefined()
    expect(api.getWhitelistRun).toHaveBeenCalledTimes(1)
    start.resolve(run('R3', true))
    await vi.advanceTimersByTimeAsync(1)
    expect(api.getWhitelistRun).toHaveBeenCalledTimes(2)
    expect(controller.snapshot.value?.result?.batch?.run_id).toBe('R3')
    scope.stop()
  })
  it('keeps a calibrated active round polling after an explicit control rejection', async () => {
    vi.useFakeTimers()
    const scope = effectScope(), visible = ref(false), active = run('R1')
    active.plan!.batch!.models = [{ model: 'fixture', status: 'running' }]
    const api = { getWhitelistRun: vi.fn().mockResolvedValue(active), startDraftWhitelistRun: vi.fn(), startWhitelistRun: vi.fn(), cancelWhitelistRun: vi.fn().mockRejectedValue({ status: 403, reason: 'WHITELIST_TEST_ADMIN_REQUIRED', message: 'explicit rejection' }) }
    const controller = scope.run(() => useManualWhitelistRun(ref(1), visible, api))!
    controller.snapshot.value = active
    visible.value = true
    await controller.control('stop', { runId: 'R1' })
    expect(controller.known.value).toBe(true)
    expect(controller.error.value).toBe('')
    expect(controller.stopNotice.value).toEqual({ runId: 'R1', message: 'explicit rejection' })
    await vi.advanceTimersByTimeAsync(5_001)
    expect(api.getWhitelistRun).toHaveBeenCalledTimes(1)
    scope.stop()
  })
})
