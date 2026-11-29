import { flushPromises, mount } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'

import AdminPaymentPlansView from '../AdminPaymentPlansView.vue'

const { getPlans, getConfig, getGroups } = vi.hoisted(() => ({
  getPlans: vi.fn(),
  getConfig: vi.fn(),
  getGroups: vi.fn(),
}))

vi.mock('@/api/admin/payment', () => ({
  adminPaymentAPI: {
    getPlans,
    getConfig,
  },
}))

vi.mock('@/api/admin', () => ({
  default: {
    groups: {
      getAllOptions: getGroups,
    },
  },
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key,
    }),
  }
})

const DataTableStub = {
  props: ['data'],
  template: `
    <div>
      <div v-for="row in data" :key="row.id">
        <slot name="cell-price" :value="row.price" :row="row" />
        <slot name="cell-group_id" :value="row.group_id" :row="row" />
      </div>
    </div>
  `,
}

describe('AdminPaymentPlansView', () => {
  beforeEach(() => {
    getGroups.mockResolvedValue([])
    getConfig.mockResolvedValue({ data: {} })
    getPlans.mockResolvedValue({
      data: [
        {
          id: 1,
          name: 'CNY plan',
          group_id: 1,
          price: 499,
          original_price: 599,
          currency: 'CNY',
          validity_days: 30,
          validity_unit: 'day',
          sort_order: 0,
          for_sale: true,
          features: [],
        },
        {
          id: 2,
          name: 'Legacy plan',
          group_id: 1,
          price: 10,
          original_price: 0,
          currency: '',
          validity_days: 30,
          validity_unit: 'day',
          sort_order: 0,
          for_sale: true,
          features: [],
        },
      ],
    })
  })

  it('preserves the bound group ID during delay/failure, then shows the actual option after one retry', async () => {
    vi.clearAllMocks()
    let reject!: (reason:unknown)=>void
    getGroups.mockImplementationOnce(()=>new Promise((_,fail)=>{reject=fail})).mockResolvedValueOnce([
      {id:1,name:'Fixture subscription',platform:'openai',status:'active',subscription_type:'subscription',rate_multiplier:2,daily_limit_usd:12,weekly_limit_usd:null,monthly_limit_usd:55}
    ])
    const wrapper=mount(AdminPaymentPlansView,{global:{plugins:[createPinia()],stubs:{AppLayout:{template:'<div><slot/></div>'},DataTable:DataTableStub,ConfirmDialog:true,GroupBadge:{props:['name'],template:'<span>{{name}}</span>'},Icon:true,PlanEditDialog:true}}})
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('#1')
      expect(wrapper.text()).not.toContain('payment.admin.groupMissing')
      expect(wrapper.findAll('button').find(b=>b.text()==='payment.admin.createPlan')?.attributes('disabled')).toBeDefined()
      reject(new Error('fixture'));await flushPromises()
      expect(wrapper.text()).not.toContain('payment.admin.groupMissing')
      await wrapper.findAll('button').find(b=>b.text().includes('admin.accounts.groupOptionsRetry'))!.trigger('click');await flushPromises()
      expect(wrapper.text()).toContain('Fixture subscription')
      expect(wrapper.findAll('button').find(b=>b.text()==='payment.admin.createPlan')?.attributes('disabled')).toBeUndefined()
      expect(getGroups).toHaveBeenCalledTimes(2)
      expect(getPlans).toHaveBeenCalledTimes(1)
      expect(getConfig).toHaveBeenCalledTimes(1)
    } finally {wrapper.unmount()}
  })

  it('uses the configured currency symbol and keeps legacy prices in USD', async () => {
    const wrapper = mount(AdminPaymentPlansView, {
      global: {
        plugins: [createPinia()],
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          DataTable: DataTableStub,
          ConfirmDialog: true,
          GroupBadge: true,
          Icon: true,
          PlanEditDialog: true,
        },
      },
    })

    await flushPromises()

    expect(wrapper.text()).toContain('¥499.00CNY')
    expect(wrapper.text()).toContain('¥599.00')
    expect(wrapper.text()).toContain('$10.00')
  })
})
