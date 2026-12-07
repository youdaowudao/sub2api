import { effectScope, ref } from 'vue'
import { afterEach, expect, it, vi } from 'vitest'
import { createAccountQuickTestSession } from '../useAccountQuickTestSession'
import type { Account } from '@/types'

const mock = vi.hoisted(() => ({ probe: vi.fn() }))
vi.mock('@/utils/accountTextProbe', () => ({ probeAccountText: mock.probe }))
afterEach(() => vi.clearAllMocks())

it('closes the detail view through its owner without cancelling the request or clearing the target', () => {
  const scope = effectScope()
  const session = scope.run(() => createAccountQuickTestSession(ref({ id: 1, platform: 'gemini' } as Account)))!
  const row = session.recordFor('image', 'gemini-2.5-flash-image')!
  session.openDetailed(row)
  session.detailedBusy(row.session, true)
  session.closeDetailed()
  expect(session.detailShow.value).toBe(false)
  expect(session.detail.value?.key).toBe(row.key)
  expect(session.records[row.key].requestInFlight).toBe(true)
  scope.stop()
})

it('owns pending and completed records after a row disappears, and isolates a real account change', async () => {
  let finish!: (value: { status: 'success'; text: string }) => void
  mock.probe.mockImplementation(() => new Promise(resolve => { finish = resolve }))
  const scope = effectScope()
  const account = ref<Account | null>({ id: 1, platform: 'gemini' } as Account)
  const session = scope.run(() => createAccountQuickTestSession(account))!
  const row = session.recordFor('a', 'a')!
  const running = session.startText(row)
  // Row removal never calls session.dispose or changes the frozen target.
  expect(session.actualInFlight.value).toHaveLength(1)
  finish({ status: 'success', text: 'retained output' })
  await running
  expect(session.records[row.key].result?.text).toBe('retained output')
  account.value = { id: 1, platform: 'gemini' } as Account
  expect(session.records[row.key].result?.status).toBe('success')
  account.value = null
  account.value = { id: 1, platform: 'gemini' } as Account
  expect(session.records[row.key].result?.status).toBe('success')
  account.value = { id: 2, platform: 'gemini' } as Account
  expect(Object.keys(session.records)).toHaveLength(0)
  scope.stop()
})

it('reports only explicit text cancellation and retains received content', async () => {
  let finish!: (value: { status: 'unknown'; text: string; error: string }) => void
  mock.probe.mockImplementation(() => new Promise(resolve => { finish = resolve }))
  const scope = effectScope()
  const session = scope.run(() => createAccountQuickTestSession(ref({ id: 1, platform: 'gemini' } as Account)))!
  const row = session.recordFor('a', 'a')!
  const pending = session.startText(row)
  session.explicitCancel(row.key)
  finish({ status: 'unknown', text: 'retained partial output', error: 'aborted' })
  await pending
  expect(row.result?.error).toBe('admin.accounts.quickTest.cancelled')
  expect(row.result?.text).toBe('retained partial output')
  const ordinary = session.startText(row)
  finish({ status: 'unknown', text: 'partial output', error: 'network lost' })
  await ordinary
  expect(row.result?.error).toBe('network lost')
  scope.stop()
})

it('blocks another alias to an in-flight target without blocking other targets', async () => {
  const finishes: ((value: { status: 'success' }) => void)[] = []
  mock.probe.mockImplementation(() => new Promise(resolve => { finishes.push(resolve) }))
  const scope = effectScope()
  const session = scope.run(() => createAccountQuickTestSession(ref({ id: 1, platform: 'gemini' } as Account)))!
  const first = session.startText(session.recordFor('a', 'target')!)
  await session.startText(session.recordFor('alias', 'target')!)
  const other = session.startText(session.recordFor('other', 'other')!)
  expect(mock.probe).toHaveBeenCalledTimes(2)
  finishes.forEach(finish => finish({ status: 'success' }))
  await Promise.all([first, other])
  scope.stop()
})

it('does not let an old account finally remove the current text cancellation controller', async () => {
  const finishes: ((value: { status: 'unknown' }) => void)[] = [], signals: AbortSignal[] = []
  mock.probe.mockImplementation((_a: unknown, _b: unknown, _c: unknown, _d: unknown, signal: AbortSignal) => {
    signals.push(signal)
    return new Promise(resolve => { finishes.push(resolve) })
  })
  const scope = effectScope(), account = ref({ id: 1, platform: 'gemini' } as Account)
  const session = scope.run(() => createAccountQuickTestSession(account))!
  const old = session.startText(session.recordFor('a', 'a')!)
  account.value = { id: 2, platform: 'gemini' } as Account
  account.value = { id: 1, platform: 'gemini' } as Account
  const row = session.recordFor('a', 'a')!, current = session.startText(row)
  finishes[0]({ status: 'unknown' }); await old
  session.explicitCancel(row.key)
  expect(signals[1].aborted).toBe(true)
  finishes[1]({ status: 'unknown' }); await current
  scope.stop()
})

it('lets another account test the same target without aborting the original request', async () => {
  const finishes: ((value: { status: 'success' }) => void)[] = []
  mock.probe.mockImplementation(() => new Promise(resolve => { finishes.push(resolve) }))
  const scope = effectScope()
  const account = ref({ id: 1, platform: 'gemini' } as Account)
  const session = scope.run(() => createAccountQuickTestSession(account))!
  const first = session.startText(session.recordFor('a', 'target')!)
  let second: Promise<void> | undefined
  try {
    account.value = { id: 2, platform: 'gemini' } as Account
    const signal: AbortSignal = mock.probe.mock.calls[0][4]
    expect(signal.aborted).toBe(false)
    second = session.startText(session.recordFor('a', 'target')!)
    expect(mock.probe.mock.calls.map(call => [call[0], call[1], call[3]])).toEqual([[1, 'a', 'target'], [2, 'a', 'target']])
  } finally {
    finishes.forEach(finish => finish({ status: 'success' }))
    await Promise.all([first, second])
    scope.stop()
  }
})

it('finishes an already sent text request after its scope is disposed', async () => {
  let finish!: (value: { status: 'success' }) => void
  mock.probe.mockImplementation(() => new Promise(resolve => { finish = resolve }))
  const scope = effectScope()
  const account = ref({ id: 1, platform: 'gemini' } as Account)
  const session = scope.run(() => createAccountQuickTestSession(account))!
  const request = session.startText(session.recordFor('a', 'target')!)
  const signal: AbortSignal = mock.probe.mock.calls[0][4]
  scope.stop()
  try {
    expect(signal.aborted).toBe(false)
  } finally {
    finish({ status: 'success' })
    await expect(request).resolves.toBeUndefined()
  }
})
