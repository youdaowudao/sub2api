import { effectScope } from 'vue'
import { expect, it, vi } from 'vitest'
import { useAccountTextBatch } from '../useAccountTextBatch'
import type { Account } from '@/types'

const mock = vi.hoisted(() => ({ probe: vi.fn() }))
vi.mock('@/utils/accountTextProbe', () => ({ probeAccountText: mock.probe }))
it('stops new work while retaining active rows until the original request finishes', async () => {
  let finish!: (value: { status: 'success' }) => void
  mock.probe.mockImplementation(() => new Promise(resolve => { finish = resolve }))
  const scope = effectScope()
  const batch = scope.run(useAccountTextBatch)!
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
