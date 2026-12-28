import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UserOrdersView from '../UserOrdersView.vue'
import Select from '@/components/common/Select.vue'
import Pagination from '@/components/common/Pagination.vue'

const api = vi.hoisted(() => ({ getMyOrders: vi.fn(), getRefundEligibleProviders: vi.fn() }))
const auth = vi.hoisted(() => ({ user: null as null | { enterprise_id: number; enterprise_role: string } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/api/payment', () => ({ paymentAPI: api }))
const settings = vi.hoisted(() => ({ payment_enabled: true, payment_balance_disabled: false }))
vi.mock('@/stores', () => ({ useAppStore: () => ({ showError: vi.fn(), cachedPublicSettings: settings }) }))
vi.mock('vue-router', () => ({ useRouter: () => ({ push: vi.fn() }) }))
vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key })
}))
enableAutoUnmount(afterEach)

beforeEach(() => {
  vi.clearAllMocks()
  auth.user = null
  settings.payment_balance_disabled = false
  api.getMyOrders.mockResolvedValue({ data: { items: [], total: 100 } })
  api.getRefundEligibleProviders.mockResolvedValue({ data: { provider_instance_ids: [] } })
})

async function openOrders() {
  const wrapper = mount(UserOrdersView, {
    global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' },
      OrderTable: true, BaseDialog: true, Icon: true, Pagination: true, teleport: true
    } }
  })
  await flushPromises()
  wrapper.getComponent(Pagination).vm.$emit('update:page', 4)
  await flushPromises()
  return wrapper
}

describe('order status filtering', () => {
  it('keeps company orders accessible when balance recharge is disabled', async () => {
    auth.user = { enterprise_id: 17, enterprise_role: 'member' }
    settings.payment_balance_disabled = true
    const wrapper = await openOrders()
    expect(wrapper.text()).not.toContain('payment.result.backToRecharge')
    expect(api.getMyOrders).toHaveBeenCalled()
  })

  it('loads the first page with the selected status', async () => {
    const wrapper = await openOrders()
    const select = wrapper.getComponent(Select)
    await select.get('button').trigger('click')
    await select.findAll('[role="option"]').find(option => option.text() === 'payment.status.pending')!.trigger('click')
    await flushPromises()
    expect(api.getMyOrders).toHaveBeenLastCalledWith({ page: 1, page_size: 20, status: 'PENDING' })
    expect(wrapper.getComponent(Pagination).props('page')).toBe(1)
    expect(api.getMyOrders).toHaveBeenCalledTimes(3)
  })

  it('keeps the current page on manual refresh', async () => {
    const wrapper = await openOrders()
    await wrapper.get('[title="common.refresh"]').trigger('click')
    await flushPromises()
    expect(api.getMyOrders).toHaveBeenLastCalledWith({ page: 4, page_size: 20, status: undefined })
  })
})


it.each(['member', 'admin'])('shows company payments without exposing refund eligibility to %s', async role => {
  auth.user = { enterprise_id: 17, enterprise_role: role }
  mount(UserOrdersView, { global: { stubs: { AppLayout: { template: '<main><slot /></main>' }, BaseDialog: true, Icon: true } } })
  await flushPromises()
  expect(api.getMyOrders).toHaveBeenCalled()
  expect(api.getRefundEligibleProviders).not.toHaveBeenCalled()
})
