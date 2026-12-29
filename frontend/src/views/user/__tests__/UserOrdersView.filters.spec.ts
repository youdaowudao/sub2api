import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import UserOrdersView from '../UserOrdersView.vue'
import Select from '@/components/common/Select.vue'
import Pagination from '@/components/common/Pagination.vue'

const api = vi.hoisted(() => ({ getMyOrders: vi.fn(), getRefundEligibleProviders: vi.fn() }))
const auth = vi.hoisted(() => ({ user: null as null | { enterprise_id: number; enterprise_role: string } }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/api/payment', () => ({ paymentAPI: api }))
const settings = vi.hoisted(() => ({ partner_customer: false, payment_enabled: true, payment_balance_disabled: false }))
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
  settings.partner_customer = false
  api.getMyOrders.mockResolvedValue({ data: { items: [], total: 100 } })
  api.getRefundEligibleProviders.mockResolvedValue({ data: { provider_instance_ids: [] } })
})

async function openOrders() {
  const wrapper = mount(UserOrdersView, {
    global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' },
      OrderTable: { props: ['orders'], template: '<div><slot v-for="row in orders" name="actions" :row="row" /></div>' },
      BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' }, Icon: true, Pagination: true, RouterLink: { name: 'RouterLink', props: ['to'], template: '<a><slot /></a>' }, teleport: true
    } }
  })
  await flushPromises()
  wrapper.getComponent(Pagination).vm.$emit('update:page', 4)
  await flushPromises()
  return wrapper
}

describe('order status filtering', () => {
  it('shows the site wallet for a company owner’s stock refund', async () => {
    auth.user = { enterprise_id: 17, enterprise_role: 'owner' }
    api.getMyOrders.mockResolvedValue({ data: { items: [{ id: 10, order_type: 'partner_stock', amount: 100, status: 'COMPLETED' }], total: 1 } })
    const wrapper = await openOrders()
    await wrapper.findAll('button').find(button => button.text().includes('payment.orders.requestRefund'))!.trigger('click')
    expect(wrapper.text()).toContain('partner.online.originalWallet')
    expect(wrapper.text()).toContain('¥100.00')
    wrapper.unmount()
  })
  it('keeps company orders accessible when balance recharge is disabled', async () => {
    auth.user = { enterprise_id: 17, enterprise_role: 'member' }
    settings.payment_balance_disabled = true
    const wrapper = await openOrders()
    expect(wrapper.text()).not.toContain('payment.result.backToRecharge')
    expect(api.getMyOrders).toHaveBeenCalled()
  })

  it.each([false, true])('links to the current site ticket form when partner_customer=%s', async partner => {
    settings.partner_customer = partner
    api.getMyOrders.mockResolvedValue({ data: { items: [{ id: 101, status: 'COMPLETED' }], total: 1 } })
    const wrapper = await openOrders()
    const link = wrapper.findComponent({ name: 'RouterLink' })
    expect(link.exists()).toBe(true)
    expect(link.props('to')).toEqual({ path: '/tickets', query: { order: 101 } })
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
