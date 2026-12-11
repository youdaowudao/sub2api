import { beforeEach, describe, expect, it, vi } from 'vitest'
import { getById } from '../admin/accounts'

const { get } = vi.hoisted(() => ({ get: vi.fn() }))
vi.mock('../client', () => ({ apiClient: { get } }))

describe('account detail key suffix selection', () => {
  beforeEach(() => get.mockReset().mockResolvedValue({ data: { id: 42 } }))

  it('preserves unmodified ordinary and video detail requests', async () => {
    await getById(42)
    expect(get).toHaveBeenLastCalledWith('/admin/accounts/42')
    await getById(42, true)
    expect(get).toHaveBeenLastCalledWith('/admin/accounts/42', { params: { include_video_pricing_comparison: true } })
  })

  it('selects the suffix on the same existing detail request', async () => {
    const detail = { id: 42, api_key_suffix: 'a8F2' }
    get.mockResolvedValue({ data: detail })
    await expect(getById(42, false, true)).resolves.toEqual(detail)
    expect(get).toHaveBeenLastCalledWith('/admin/accounts/42', { params: { include_api_key_suffix: 1 } })
    await expect(getById(42, true, true)).resolves.toEqual(detail)
    expect(get).toHaveBeenLastCalledWith('/admin/accounts/42', { params: { include_video_pricing_comparison: true, include_api_key_suffix: 1 } })
    expect(get).toHaveBeenCalledTimes(2)
  })
})
