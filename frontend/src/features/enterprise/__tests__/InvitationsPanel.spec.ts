import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import InvitationsPanel from '../InvitationsPanel.vue'

const mocks = vi.hoisted(() => ({
  invitations: vi.fn(),
  create: vi.fn(),
  copy: vi.fn(),
}))

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: mocks.copy }) }))
vi.mock('@/utils/format', () => ({ formatDateTimeToMinute: (date: string) => date }))
vi.mock('@/api/client', () => ({ apiClient: {
  get: async (_path: string, request: { params: { page: number, page_size: number } }) => ({
    data: await mocks.invitations(request.params.page, request.params.page_size),
  }),
  post: async (_path: string, body: unknown) => ({ data: await mocks.create(body) }),
} }))

const link = { id: 12, code: 'fixture', max_uses: 3, used: 0, expires_at: '2100-01-01T00:00:00Z', state: 'active' }
const list = { defaults: { uses: 3, hours: 24 }, items: [], total: 11 }

async function openPanel() {
  const wrapper = mount(InvitationsPanel, {
    global: {
      stubs: {
        ConfirmDialog: true,
        Pagination: { emits: ['update:page'], template: '<button @click="$emit(\'update:page\', 2)">Next</button>' },
      },
    },
  })
  await flushPromises()
  const click = async (label: string) => {
    const button = wrapper.findAll('button').find(item => item.text() === label)
    expect(button).toBeDefined()
    await button!.trigger('click')
    await flushPromises()
  }
  return { wrapper, click }
}

describe('Enterprise invitation creation', () => {
  beforeEach(() => { vi.resetAllMocks() })

  it('keeps the created link available if returning to page one fails, and retries only the list', async () => {
    mocks.invitations.mockResolvedValueOnce(list).mockResolvedValueOnce(list)
      .mockRejectedValueOnce(new Error('List unavailable'))
      .mockResolvedValueOnce({ ...list, items: [link], total: 12 })
    mocks.create.mockResolvedValue(link)
    mocks.copy.mockResolvedValue(true)
    const { wrapper, click } = await openPanel()
    await click('Next')
    expect(mocks.invitations).toHaveBeenLastCalledWith(2, 10)
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('enterprise.createdRefreshFailed')
    expect(wrapper.find('form').exists()).toBe(false)
    await click('enterprise.copy')
    expect(mocks.copy).toHaveBeenCalledWith(expect.stringContaining('/register#enterprise=fixture'), 'enterprise.copied')
    await click('enterprise.retry')
    expect(mocks.invitations).toHaveBeenLastCalledWith(1, 10)
    expect(mocks.create).toHaveBeenCalledTimes(1)
    expect(mocks.create).toHaveBeenCalledWith({ uses: 3, hours: 24 })
    expect(wrapper.find('[role=alert]').exists()).toBe(false)
    expect(wrapper.get('form').exists()).toBe(true)
    wrapper.unmount()
  })

  it('reports an ordinary page failure separately from earlier link creation', async () => {
    mocks.invitations.mockResolvedValueOnce(list).mockRejectedValueOnce(new Error('Page unavailable'))
    mocks.create.mockResolvedValue(link)
    const { wrapper, click } = await openPanel()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('enterprise.copy')
    await click('Next')
    expect(wrapper.get('[role=alert]').text()).toContain('enterprise.failed')
    expect(wrapper.text()).not.toContain('enterprise.copy')
    expect(mocks.invitations).toHaveBeenLastCalledWith(2, 10)
    wrapper.unmount()
  })
})
