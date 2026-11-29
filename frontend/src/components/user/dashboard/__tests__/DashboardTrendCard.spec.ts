import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import DashboardTrendCard from '../DashboardTrendCard.vue'
import DashboardOverview from '../DashboardOverview.vue'
import type { TrendDataPoint } from '@/types'
import type { UserDashboardStats } from '@/api/usage'

const { settings }=vi.hoisted(()=>({settings:{payment_enabled:true,payment_balance_disabled:false,subscription_enabled:true}}))
vi.mock('@/stores/app',()=>({useAppStore:()=>({cachedPublicSettings:settings})}))
vi.mock('vue-i18n',async()=>({...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),useI18n:()=>({t:(key:string)=>key})}))
const one=(actual_cost:number,cost:number):TrendDataPoint=>({date:'2026-11-28',requests:0,input_tokens:0,output_tokens:0,cache_creation_tokens:0,cache_read_tokens:0,total_tokens:0,actual_cost,cost})
const props={startDate:'2026-11-28',endDate:'2026-11-28',granularity:'day' as const,loading:false,error:false}
describe('dashboard trend rendering',()=>{
  it('shows no chart for empty or all-zero data in every mode',async()=>{
    const w=mount(DashboardTrendCard,{props:{...props,trend:[]}})
    expect(w.text()).toContain('dashboard.noDataAvailable');expect(w.find('svg').exists()).toBe(false)
    await w.setProps({trend:[one(0,0)]})
    for(const button of w.findAll('.seg button')){
      await button.trigger('click')
      expect(w.text()).toContain('dashboard.noDataAvailable');expect(w.find('svg').exists()).toBe(false)
    }
    w.unmount()
  })
  it.each([[0,.1],[.1,0],[.1,.2]])('draws both single daily fee points (%s, %s)',async(actual,cost)=>{
    const w=mount(DashboardTrendCard,{props:{...props,trend:[one(actual,cost)]}})
    await w.findAll('.seg button')[2].trigger('click')
    expect(w.text()).not.toContain('dashboard.noDataAvailable')
    const primary=Number(w.get('[data-testid=trend-actual-point]').attributes('cy'))
    const standard=Number(w.get('[data-testid=trend-standard-point]').attributes('cy'))
    expect(Number.isFinite(primary)&&Number.isFinite(standard)).toBe(true)
    if(actual===0)expect(primary).toBeGreaterThan(standard)
    if(cost===0)expect(standard).toBeGreaterThan(primary)
    w.unmount()
  })
  it.each([true,false])('hides the recharge action when balance top-up is disabled (subscription=%s)',subscription=>{
    settings.subscription_enabled=subscription;settings.payment_balance_disabled=true
    const w=mount(DashboardOverview,{props:{stats:{} as UserDashboardStats,balance:0,isSimple:false},global:{stubs:{Icon:true,RouterLink:{props:['to'],template:'<a :href="to"><slot/></a>'}}}})
    expect(w.find('a[href="/purchase"]').exists()).toBe(false)
    w.unmount();settings.payment_balance_disabled=false
    const enabled=mount(DashboardOverview,{props:{stats:{} as UserDashboardStats,balance:0,isSimple:false},global:{stubs:{Icon:true,RouterLink:{props:['to'],template:'<a :href="to"><slot/></a>'}}}})
    expect(enabled.find('a[href="/purchase"]').exists()).toBe(true)
    enabled.unmount()
  })
})
