import { beforeEach, describe, expect, it, vi } from 'vitest'
import { lookupUsers } from '@/api/admin/affiliates'
import { create, getInviter, setInviter } from '@/api/admin/users'

const requests = vi.hoisted(() => ({ get: vi.fn(), post: vi.fn(), put: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: requests }))

beforeEach(() => {
  vi.resetAllMocks()
})

describe('inviter endpoint acknowledgments', () => {
  it('rejects an invalid exact lookup response and accepts a real empty result', async () => {
    requests.get.mockResolvedValueOnce({ data: '<html>Error</html>' }).mockResolvedValueOnce({ data: [] })
    await expect(lookupUsers('42', 'inviter_account')).rejects.toThrow('Invalid inviter lookup response')
    await expect(lookupUsers('42', 'inviter_account')).resolves.toEqual([])
  })

  it('distinguishes a confirmed removal from a missing relationship in the packet', async () => {
    requests.put.mockResolvedValueOnce({ data: {} }).mockResolvedValueOnce({ data: { inviter: null } })
    requests.get.mockResolvedValueOnce({ data: {} })
    await expect(setInviter(18, 42, 0)).rejects.toThrow('Invalid inviter relationship response')
    await expect(setInviter(18, 42, 0)).resolves.toBeNull()
    await expect(getInviter(18)).rejects.toThrow('Invalid inviter relationship response')
  })

  it('requires an account acknowledgment for creation with an inviter', async () => {
    const account = { email: 'new@example.invalid', password: 'sample-password', inviter_id: 42 }
    requests.post.mockResolvedValueOnce({ data: '<html>Error</html>' })
      .mockResolvedValueOnce({ data: { id: 43, email: account.email } })
    await expect(create(account)).rejects.toThrow('Unconfirmed user creation response')
    await expect(create(account)).resolves.toEqual({ id: 43, email: account.email })
  })
})
