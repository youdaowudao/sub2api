import { describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import AdminOrdersView from '@/views/admin/orders/AdminOrdersView.vue'
import { adminPaymentAPI } from '@/api/admin/payment'
import type { PaymentOrder } from '@/types/payment'
import AdminOrderDetail from '../AdminOrderDetail.vue'
import AdminOrderTable from '../AdminOrderTable.vue'
import AdminRefundDialog from '../AdminRefundDialog.vue'
import OrderTable from '@/components/payment/OrderTable.vue'

vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))
vi.mock('@/api/admin/payment', () => {
  const adminPaymentAPI = { getOrders: vi.fn(), retryRecharge: vi.fn() }
  return { adminPaymentAPI, default: adminPaymentAPI }
})

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
    }),
  }
})

const BaseDialogStub = {
  props: ['show'],
  template: '<div v-if="show"><slot /><slot name="footer" /></div>',
}

const DataTableStub = {
  props: ['data'],
  template: `
    <div>
      <div v-for="row in data" :key="row.id">
        <slot name="cell-pay_amount" :value="row.pay_amount" :row="row" />
      </div>
    </div>
  `,
}

function orderFactory(overrides: Partial<PaymentOrder> = {}): PaymentOrder {
  return {
    id: 1,
    user_id: 10,
    amount: 100,
    pay_amount: 108,
    currency: 'USD',
    fee_rate: 8,
    payment_type: 'stripe',
    out_trade_no: 'sub2_202606250001',
    status: 'COMPLETED',
    order_type: 'subscription',
    created_at: '2026-06-25T10:00:00Z',
    expires_at: '2026-06-25T10:30:00Z',
    refund_amount: 25,
    ...overrides,
  }
}

describe('admin order currency display', () => {
  it('uses order currency for paid/base/fee amounts and USD for credited/refund amounts', () => {
    const wrapper = mount(AdminOrderDetail, {
      props: {
        show: true,
        order: orderFactory({ currency: 'CNY' }),
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
        },
      },
    })

    const text = wrapper.text()
    expect(text).toContain('¥100.00')
    expect(text).toContain('¥8.00')
    expect(text).toContain('¥108.00')
    expect(text).toContain('$100.00')
    expect(text).toContain('$25.00')
  })

  it('uses order currency for pay_amount and USD for refundable balance amounts', () => {
    const wrapper = mount(AdminRefundDialog, {
      props: {
        show: true,
        order: orderFactory({
          currency: 'USD',
          status: 'PARTIALLY_REFUNDED',
          refund_amount: 20,
        }),
        userBalance: 200,
      },
      global: {
        stubs: {
          BaseDialog: BaseDialogStub,
        },
      },
    })

    const text = wrapper.text()
    expect(text).toContain('$108.00')
    expect(text).toContain('$100.00')
    expect(text).toContain('$20.00')
    expect(text).toContain('$80.00')
    expect(text).toContain('$200.00')
  })

  it('retries interrupted bank orders by their existing IDs', async () => {
    const row = { payment_type: 'enterprise_bank', order_type: 'balance' as const, paid_at: '2026-12-27T10:00:00Z' }
    const items = [
      orderFactory({ ...row, id: 1, status: 'PAID' }),
      orderFactory({ ...row, id: 2, status: 'RECHARGING' }),
      orderFactory({ ...row, id: 3, status: 'FAILED' }),
      orderFactory({ ...row, id: 4, status: 'COMPLETED' }),
      orderFactory({ ...row, id: 5, payment_type: 'alipay', status: 'PAID' }),
    ]
    vi.mocked(adminPaymentAPI.getOrders).mockResolvedValue({ data: { items, total: 5 } } as Awaited<ReturnType<typeof adminPaymentAPI.getOrders>>)
    const view = mount(AdminOrdersView, { global: { stubs: {
      AppLayout: { template: '<div><slot /></div>' }, Select: true, Pagination: true, BaseDialog: true,
      AdminRefundDialog: true, Icon: true, RouterLink: true,
      OrderTable: { props: ['orders'], template: '<div><div v-for="row in orders" :key="row.id"><slot name="actions" :row="row" /></div></div>' },
    } } })
    await flushPromises()
    const retries = view.findAll('button').filter(button => button.text() === 'payment.admin.retry')
    expect(retries).toHaveLength(3)
    for (const button of retries) await button.trigger('click')
    expect(vi.mocked(adminPaymentAPI.retryRecharge).mock.calls).toEqual([[1], [2], [3]])
    view.unmount()
  })

  it('shows a bank transfer and its balance credit in yuan', () => {
    const wrapper = mount(OrderTable, {
      props: {
        orders: [orderFactory({ payment_type: 'enterprise_bank', order_type: 'balance', currency: 'CNY', amount: 10000, pay_amount: 12500, fee_rate: 0 })],
        loading: false, showUser: true,
      },
      global: { stubs: { DataTable: DataTableStub, OrderStatusBadge: true } },
    })
    expect(wrapper.text()).toContain('¥12500.00')
    expect(wrapper.text()).toContain('¥10000.00')
    wrapper.unmount()
  })

  it('renders payment currency consistently in the shared order table', () => {
    const wrapper = mount(OrderTable, {
      props: {
        orders: [
          orderFactory({ id: 1, currency: 'USD', amount: 100, pay_amount: 108 }),
          orderFactory({ id: 2, currency: 'CNY', amount: 100, pay_amount: 108 }),
        ],
        loading: false,
        showUser: true,
      },
      global: {
        stubs: {
          DataTable: DataTableStub,
          OrderStatusBadge: true,
        },
      },
    })

    const text = wrapper.text()
    expect(text).toContain('$108.00')
    expect(text).toContain('¥108.00')
    expect(text).toContain('$100.00')
  })

  it('renders payment currency consistently in the admin order table', () => {
    const wrapper = mount(AdminOrderTable, {
      props: {
        orders: [
          orderFactory({ id: 1, currency: 'USD', amount: 100, pay_amount: 108 }),
          orderFactory({ id: 2, currency: 'CNY', amount: 100, pay_amount: 108 }),
        ],
        loading: false,
        page: 1,
        pageSize: 20,
        total: 2,
      },
      global: {
        stubs: {
          DataTable: DataTableStub,
          Icon: true,
          Pagination: true,
          Select: true,
        },
      },
    })

    const text = wrapper.text()
    expect(text).toContain('$108.00')
    expect(text).toContain('¥108.00')
    expect(text).toContain('$100.00')
  })
})
