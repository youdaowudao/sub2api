import { flushPromises, shallowMount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import UsagePanel from '../UsagePanel.vue'
import Pagination from '@/components/common/Pagination.vue'

const mocks = vi.hoisted(() => ({
  get: vi.fn(),
  replace: vi.fn(),
  query: { tab: 'usage', person: '5', key_id: '11', model: 'past-model' },
}))
vi.mock('@/api/client', () => ({ apiClient: { get: mocks.get } }))
vi.mock('vue-router', () => ({
  useRoute: () => ({ fullPath: '/enterprise?tab=usage&person=5', query: mocks.query }),
  useRouter: () => ({ replace: mocks.replace }),
}))
vi.mock('vue-i18n', async (original) => ({
  ...await original<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key }),
}))

it('keeps a failed page on the previous result and retries with the same cutoff', async () => {
  const cutoff = '2026-12-27T10:00:00Z'
  const person = { id: 5, role: 'member', email: 'member@example.com' }
  const row = { id: 11, name: 'work', status: 'active', requests: 11, cost: 0.001, tokens: 100 }
  const report = {
    name: 'Example', start: '2026-12-27', end: '2026-12-27', cutoff,
    total: row, members: [{ ...row, ...person }], people: [person], keys: [row],
    trend: [], models: [], platforms: [], modelNames: [], groups: [], platformNames: [],
  }
  mocks.get.mockResolvedValueOnce({ data: { report, records: [row] } })
    .mockRejectedValueOnce(new Error('temporary'))
    .mockResolvedValueOnce({ data: { report: null, records: [{ ...row, id: 12 }] } })
  const view = shallowMount(UsagePanel, { props: { period: 'today' } })
  await flushPromises()
  expect(view.text()).toContain('past-model')
  expect(view.text()).toContain('¥0.001')
  const pager = view.getComponent(Pagination)
  pager.vm.$emit('update:page', 2)
  await flushPromises()
  expect(pager.props('page')).toBe(1)
  await view.get('button[role=alert]').trigger('click')
  await flushPromises()
  expect(pager.props('page')).toBe(2)
  expect(mocks.get).toHaveBeenLastCalledWith('/enterprise/usage', {
    params: expect.objectContaining({ cutoff, page: 2, records_only: 1, person: '5', key_id: '11' }),
  })
  await view.get('select[aria-label="enterprise.role"]').setValue('admin')
  expect(mocks.replace).toHaveBeenCalledWith({ query: expect.objectContaining({ role: 'admin', person: undefined, key_id: undefined }) })
  view.unmount()
})
