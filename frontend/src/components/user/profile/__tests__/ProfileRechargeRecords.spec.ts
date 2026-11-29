import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import ProfileRechargeRecords from '../ProfileRechargeRecords.vue'
const { getHistory }=vi.hoisted(()=>({getHistory:vi.fn()}))
vi.mock('@/api/redeem',()=>({redeemAPI:{getHistory}}))
vi.mock('vue-i18n',async()=>({...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),useI18n:()=>({t:(key:string)=>key})}))
describe('profile recharge history',()=>{
  it('loads only once, distinguishes failure from zero and retries with filtered records',async()=>{
    getHistory.mockReset().mockRejectedValueOnce(Error('offline')).mockResolvedValueOnce({items:[
      {id:1,type:'balance',value:10,notes:'',used_at:'2026-11-28T08:00:00Z'},
      {id:2,type:'admin_balance',value:-2,notes:'adjustment',used_at:'2026-11-27T08:00:00Z'},
      {id:3,type:'subscription',value:50,notes:'excluded',used_at:'2026-11-26T08:00:00Z'}
    ]})
    const w=mount(ProfileRechargeRecords)
    await flushPromises()
    expect(getHistory).toHaveBeenCalledWith(1,100)
    expect(w.get('[role=alert]').text()).toContain('redeem.historyLoadFailed')
    expect(w.emitted('count')).toEqual([[null]])
    await w.get('[role=alert] button').trigger('click')
    await flushPromises()
    expect(getHistory).toHaveBeenCalledTimes(2)
    expect(w.emitted('count')?.at(-1)).toEqual([2])
    expect(w.findAll('.rc-row')).toHaveLength(2)
    expect(w.text()).toContain('−¥2.00')
    expect(w.text()).toContain('adjustment')
    expect(w.text()).not.toContain('excluded')
    w.unmount()
  })
})
