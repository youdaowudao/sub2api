import { afterEach, expect, it, vi } from 'vitest'
import { probeAccountText } from '../accountTextProbe'
vi.mock('@/api/client', () => ({ buildApiUrl: (value: string) => value }))
afterEach(() => vi.unstubAllGlobals())

it('classifies only the local unsent machine code as incomplete while preserving the ordinary error rule', async () => {
  const response = (code?: string) => new Response('data: ' + JSON.stringify({ type: 'error', error: 'local client capacity exhausted', code }) + '\n\n')
  const fetch = vi.fn().mockResolvedValueOnce(response('local_test_pool_unavailable')).mockResolvedValueOnce(response())
  vi.stubGlobal('fetch', fetch)
  const unsent = await probeAccountText(1, 'a', undefined, undefined, undefined, 10)
  expect(unsent.status).toBe('unknown')
  expect(JSON.parse(fetch.mock.calls[0][1].body).test_concurrency).toBe(10)
  const ordinary = await probeAccountText(1, 'a', undefined, undefined)
  expect(ordinary.status).toBe('failure')
  expect(JSON.parse(fetch.mock.calls[1][1].body)).not.toHaveProperty('test_concurrency')
})
