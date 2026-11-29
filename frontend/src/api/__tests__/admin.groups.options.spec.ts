import { beforeEach, expect, it, vi } from 'vitest'
import { getAllOptions, listOptions, getAll, list } from '../admin/groups'
const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../client', () => ({ apiClient: { get } }))
beforeEach(() => get.mockReset())
it('requests only the intended selector view and preserves the original routes', async () => {
  const group = { id: 7, name: 'test', description: '', platform: 'openai', status: 'active', account_count: 3, long_context_pricing_enabled: true, daily_limit_usd: 7 }
  get.mockResolvedValueOnce({ data: [group] })
  expect(await getAllOptions({ withAccountCount: true })).toEqual([group])
  expect(get).toHaveBeenLastCalledWith('/admin/groups/all', { params: { view: 'options', with_account_count: true } })
  get.mockResolvedValueOnce({ data: [] })
  await getAllOptions({ includeInactive: true })
  expect(get).toHaveBeenLastCalledWith('/admin/groups/all', { params: { view: 'options', include_inactive: true } })
  get.mockResolvedValueOnce({ data: { items: [group], total: 1200, page: 1, pages: 2 } })
  expect((await listOptions(1, 1000)).total).toBe(1200)
  expect(get).toHaveBeenLastCalledWith('/admin/groups', { params: { view: 'options', page: 1, page_size: 1000 } })
  get.mockResolvedValue({ data: [] })
  await getAll()
  expect(get).toHaveBeenLastCalledWith('/admin/groups/all', { params: undefined })
  await list()
  expect(get.mock.lastCall?.[1].params).not.toHaveProperty('view')
})
