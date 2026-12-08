import { flushPromises } from '@vue/test-utils'
import { effectScope, ref } from 'vue'
import { expect, it, vi } from 'vitest'
import { useAccountTextBatch } from '../useAccountTextBatch'
import type { Account } from '@/types'
import type { TextProbeResult } from '@/utils/accountTextProbe'

const mock = vi.hoisted(() => ({ probe: vi.fn() }))
vi.mock('@/utils/accountTextProbe', () => ({ probeAccountText: mock.probe }))
it('stops new work while retaining active rows until the original request finishes', async () => {
  let finish!: (value: { status: 'success' }) => void
  mock.probe.mockImplementation(() => new Promise(resolve => { finish = resolve }))
  const scope = effectScope()
  const id = ref<number | undefined>(1)
  const batch = scope.run(() => useAccountTextBatch(() => id.value))!
  const request = batch.run({ id: 1, platform: 'gemini' } as Account, ['a', 'b'], true)
  batch.stop()
  expect(batch.results.value.a.status).toBe('running')
  expect(batch.stopping.value).toBe(true)
  expect(batch.running.value).toBe(true)
  finish({ status: 'success' })
  await request
  expect(mock.probe).toHaveBeenCalledTimes(1)
  expect(batch.results.value.a.status).toBe('success')
  expect(batch.results.value.b.status).toBe('not_started')
  expect(batch.running.value).toBe(false)
  scope.stop()
})

function setupBatch() {
  const scope = effectScope()
  const id = ref<number | undefined>(1)
  const batch = scope.run(() => useAccountTextBatch(() => id.value))!
  const start = (accountId: number) => batch.run({ id: accountId, platform: 'gemini' } as Account, ['a', 'b'], true, 1)
  return { scope, id, batch, start }
}

function controlProbes() {
  mock.probe.mockReset()
  const pending = new Map<string, (result: TextProbeResult) => void>()
  mock.probe.mockImplementation((accountId: number, model: string) =>
    new Promise<TextProbeResult>(resolve => { pending.set(`${accountId}:${model}`, resolve) })
  )
  const finish = (accountId: number, model: string) => {
    const key = `${accountId}:${model}`
    pending.get(key)?.({ status: 'success' })
    pending.delete(key)
  }
  const dispatched = (accountId: number) => mock.probe.mock.calls.filter(call => call[0] === accountId).map(call => call[1])
  return { finish, dispatched }
}

it('admits another account and keeps the first account locked until its own request finishes', async () => {
  const { finish, dispatched } = controlProbes()
  const { scope, id, batch, start } = setupBatch()
  const first = start(1)
  id.value = 2
  const second = start(2)
  try {
    expect(dispatched(2)).toEqual(['a'])
    expect(batch.running.value).toBe(true)
    expect(batch.stopping.value).toBe(false)
    id.value = 1
    void start(1)
    expect(mock.probe).toHaveBeenCalledTimes(2)
    finish(1, 'a')
    await flushPromises()
    expect(dispatched(1)).toEqual(['a'])
    await first
    expect(batch.results.value.b.status).toBe('not_started')
  } finally {
    batch.stop()
    finish(1, 'a')
    finish(2, 'a')
    await flushPromises()
    finish(1, 'b')
    finish(2, 'b')
    await Promise.all([first, second])
    scope.stop()
  }
})

it.each([
  { change: 'switch', next: [2], explicitlyStop: false, continues: false },
  { change: 'clear', next: [undefined], explicitlyStop: false, continues: true },
  { change: 'clear then switch', next: [undefined, 2], explicitlyStop: false, continues: false },
  { change: 'stop with no account selected', next: [undefined], explicitlyStop: true, continues: false }
])('controls the previous account queue on $change', async ({ next, explicitlyStop, continues }) => {
  const { finish, dispatched } = controlProbes()
  const { scope, id, batch, start } = setupBatch()
  const request = start(1)
  try {
    for (const accountId of next) id.value = accountId
    if (explicitlyStop) batch.stop()
    finish(1, 'a')
    await flushPromises()
    expect(dispatched(1)).toEqual(continues ? ['a', 'b'] : ['a'])
    finish(1, 'b')
    await request
    id.value = 1
    expect(batch.results.value.b.status).toBe(continues ? 'success' : 'not_started')
  } finally {
    finish(1, 'b')
    await request
    scope.stop()
  }
})

it('replaces and then extends only the current account results', async () => {
  mock.probe.mockReset().mockResolvedValue({ status: 'success' })
  const { scope, id, batch, start } = setupBatch()
  try {
    await start(1)
    id.value = 2
    batch.results.value = {}
    batch.results.value.x = { status: 'skipped' }
    expect(batch.results.value).toEqual({ x: { status: 'skipped' } })
    id.value = 1
    expect(batch.results.value).toEqual({ a: { status: 'success' }, b: { status: 'success' } })
    id.value = 2
    expect(batch.results.value).toEqual({ x: { status: 'skipped' } })
  } finally {
    scope.stop()
  }
})
