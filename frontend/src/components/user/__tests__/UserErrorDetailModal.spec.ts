import { enableAutoUnmount, flushPromises, mount, RouterLinkStub } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import UserErrorDetailModal from '../UserErrorDetailModal.vue'
import UserErrorRequestsTable from '../UserErrorRequestsTable.vue'

const { getDetail } = vi.hoisted(() => ({ getDetail: vi.fn() }))
vi.mock('@/api/usage', () => ({ getMyErrorDetail: getDetail }))
vi.mock('@/utils/format', () => ({ formatDateTime: (value: string) => value }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
enableAutoUnmount(afterEach)
beforeEach(() => { getDetail.mockReset(); vi.spyOn(console, 'error').mockImplementation(() => {}) })
afterEach(() => vi.restoreAllMocks())
function deferred() {
  let resolve!: (value: unknown) => void
  let reject!: (error: Error) => void
  const promise = new Promise((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}
const detail = (model: string) => ({ model, status_code: 500, category: 'upstream', created_at: '2026-09-20' })
async function open() {
  const wrapper = mount(UserErrorDetailModal, {
    props: { show: false, errorId: 1 },
    global: { stubs: { RouterLink: RouterLinkStub, BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' } } },
  })
  await wrapper.setProps({ show: true })
  return wrapper
}

describe('user error detail requests', () => {
  it('links the selected error to a new ticket only on the main site', async () => {
    getDetail.mockResolvedValue(detail('example'))
    const wrapper = await open()
    await flushPromises()
    expect(wrapper.getComponent(RouterLinkStub).props('to')).toEqual({ path: '/tickets', query: { error: 1 } })
    await wrapper.setProps({ partnerCustomer: true })
    expect(wrapper.findComponent(RouterLinkStub).exists()).toBe(false)
  })
  it('shows the recorded client disconnect messages in the user error list', () => {
    const messages = [
      'Client closed the connection before the request was forwarded 请求已收完，还没转发，客户端就断开了连接。',
      'Client closed the connection while waiting for the response 请求已开始处理，还没拿到结果，客户端就断开了连接。'
    ]
    const wrapper = mount(UserErrorRequestsTable, {
      props: {
        rows: messages.map((message, id) => ({
          id, created_at: '2026-12-22', model: 'test-model', inbound_endpoint: '/responses',
          status_code: 499, category: 'invalid_request', platform: 'openai', message, key_name: 'test-key',
          key_deleted: false
        })),
        total: 2, loading: false, page: 1, pageSize: 10, visibleColumnKeys: ['status', 'category', 'message']
      },
      global: { stubs: { IpGeoBatchToolbar: true, IpGeoCell: true, Pagination: true, UserErrorDetailModal: true } }
    })
    for (const message of messages) expect(wrapper.text()).toContain(message)
    expect(wrapper.text()).toContain('usage.errors.categories.invalid_request')
    expect(wrapper.text()).not.toContain('admin.ops.errorExplanation')
    expect(wrapper.text()).not.toContain('上游')
  })

  it('never renders an administrator diagnostic in the user detail', async () => {
    getDetail.mockResolvedValue({
      ...detail('ordinary-model'), message: 'original user message', error_body: '{"error":"original"}',
      admin_diagnostic: { kind: 'routing_selection', pool: 987654, filtered: { runtime_blocked: 987654 } }
    })
    const wrapper = await open(); await flushPromises()
    expect(wrapper.text()).toContain('original user message')
    expect(wrapper.text()).not.toContain('routing_selection')
    expect(wrapper.text()).not.toContain('987654')
    expect(wrapper.text()).not.toContain('admin.ops.errorExplanation')
  })

  it('keeps the newer detail when an earlier request finishes last', async () => {
    const old = deferred(); const current = deferred()
    getDetail.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const wrapper = await open()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, errorId: 2 })
    current.resolve(detail('current-model')); await flushPromises()
    old.resolve(detail('old-model')); await flushPromises()
    expect(wrapper.text()).toContain('current-model')
    expect(wrapper.text()).not.toContain('old-model')
  })

  it('keeps loading until the current request settles', async () => {
    const old = deferred(); const current = deferred()
    getDetail.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const wrapper = await open()
    await wrapper.setProps({ errorId: 2 })
    old.resolve(detail('old-model')); await flushPromises()
    expect(wrapper.find('.animate-spin').exists()).toBe(true)
    current.resolve(detail('current-model')); await flushPromises()
    expect(wrapper.find('.animate-spin').exists()).toBe(false)
    expect(wrapper.text()).toContain('current-model')
  })

  it('ignores an obsolete failure, including when reopening the same record', async () => {
    const old = deferred()
    getDetail.mockReturnValueOnce(old.promise).mockResolvedValueOnce(detail('current-model'))
    const wrapper = await open()
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true }); await flushPromises()
    old.reject(new Error('obsolete')); await flushPromises()
    expect(wrapper.text()).toContain('current-model')
    expect(wrapper.text()).not.toContain('usage.errors.detail.loadFailed')
  })

  it('still reports a failure for the current record', async () => {
    getDetail.mockRejectedValueOnce(new Error('current failure'))
    const wrapper = await open(); await flushPromises()
    expect(wrapper.text()).toContain('usage.errors.detail.loadFailed')
    expect(wrapper.find('.animate-spin').exists()).toBe(false)
  })
})
