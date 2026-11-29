import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { describe, expect, it, vi } from 'vitest'
import ProfileCheckinRecords from '../ProfileCheckinRecords.vue'
import type { CheckinDetails, CheckinMonth } from '@/api/checkin'
import type { DashboardCheckin } from '@/composables/useDashboardCheckin'
vi.mock('vue-i18n',async()=>({...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),useI18n:()=>({t:(key:string)=>key,locale:{value:'zh'}})}))
const month=(month:string,days:number[]):CheckinMonth=>({month,month_amount:days.length*.1,records:days.map(d=>({date:month+'-'+String(d).padStart(2,'0'),amount:.1,time:'12:00'}))})
function fixture() {
  const nov=month('2026-11',[1,2,3,4,5,6,7,8])
  const oct=month('2026-10',[30,31])
  const details:CheckinDetails={...nov,enabled:true,status:'available',today:'2026-11-28',registered_month:'2026-10',needs_email:false,needs_captcha:false,today_amount:null,seconds_until_reset:100,stats:{total_days:10,total_amount:1,streak:0}}
  const checkin=reactive({details,state:details,loading:false,loadError:false,months:{'2026-11':nov} as Record<string,CheckinMonth>,ensureMonth:vi.fn()})
  const succeed=async()=>{checkin.months={...checkin.months,'2026-10':oct};return oct}
  checkin.ensureMonth.mockImplementation(succeed)
  return {checkin, asProp:checkin as unknown as DashboardCheckin,succeed}
}
describe('profile check-in records',()=>{
  it('does not fetch while hidden, stops on a failed month and retries without partial page rows',async()=>{
    const {checkin,asProp,succeed}=fixture()
    checkin.ensureMonth.mockRejectedValueOnce(new Error('offline'))
    const wrapper=mount(ProfileCheckinRecords,{props:{checkin:asProp,visible:false}})
    await flushPromises()
    expect(checkin.ensureMonth).not.toHaveBeenCalled()
    await wrapper.setProps({visible:true});await flushPromises()
    expect(checkin.ensureMonth).toHaveBeenCalledWith('2026-10')
    expect(wrapper.get('[role=alert]').text()).toContain('checkin.loadFailed')
    expect(wrapper.findAll('.rc-row')).toHaveLength(0)
    checkin.ensureMonth.mockImplementation(succeed)
    await wrapper.get('[role=alert] button').trigger('click');await flushPromises()
    expect(wrapper.findAll('.rc-row')).toHaveLength(8)
    await wrapper.findAll('.pg button')[2].trigger('click');await flushPromises()
    expect(wrapper.findAll('.rc-row')).toHaveLength(2)
    expect(checkin.ensureMonth).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })
  it('does not request when status is loading or the reset is due', async()=>{
    const {checkin,asProp}=fixture()
    checkin.loading=true
    const wrapper=mount(ProfileCheckinRecords,{props:{checkin:asProp,visible:true}})
    await flushPromises()
    expect(checkin.ensureMonth).not.toHaveBeenCalled()
    checkin.details={...checkin.details,seconds_until_reset:0};checkin.state=checkin.details;checkin.loading=false
    await flushPromises()
    expect(checkin.ensureMonth).not.toHaveBeenCalled()
    wrapper.unmount()
  })
  it('displays a complete page after a failed month is loaded through the shared calendar',async()=>{
    const {checkin,asProp,succeed}=fixture()
    checkin.ensureMonth.mockRejectedValueOnce(new Error('offline'))
    const w=mount(ProfileCheckinRecords,{props:{checkin:asProp,visible:true}})
    await flushPromises();expect(w.find('[role=alert]').exists()).toBe(true)
    await succeed();await flushPromises()
    expect(w.find('[role=alert]').exists()).toBe(false)
    expect(w.findAll('.rc-row')).toHaveLength(8)
    expect(checkin.ensureMonth).toHaveBeenCalledTimes(1)
    w.unmount()
  })
  it('shows a just-completed check-in without another month request even after an earlier failure',async()=>{
    const {checkin,asProp}=fixture()
    const nov=month('2026-11',[10,11,12,13,14,15,16]);checkin.months={'2026-11':nov}
    checkin.details={...checkin.details,...nov,stats:{total_days:8,total_amount:.8,streak:0}};checkin.state=checkin.details
    checkin.ensureMonth.mockRejectedValueOnce(new Error('offline'))
    const w=mount(ProfileCheckinRecords,{props:{checkin:asProp,visible:true}})
    await flushPromises();expect(w.find('[role=alert]').exists()).toBe(true)
    const signed={...nov,month_amount:nov.month_amount+.23,records:[...nov.records,{date:'2026-11-28',amount:.23,time:'12:00'}]}
    checkin.months={'2026-11':signed};checkin.details={...checkin.details,...signed,status:'done',today_amount:.23,stats:{total_days:9,total_amount:1.03,streak:1}};checkin.state=checkin.details
    await flushPromises()
    expect(w.find('[role=alert]').exists()).toBe(false)
    expect(w.findAll('.rc-row')).toHaveLength(8)
    expect(w.findAll('.rc-row')[0].text()).toContain('+¥0.23')
    expect(checkin.ensureMonth).toHaveBeenCalledTimes(1)
    w.unmount()
  })
  it.each(['hidden','loading'] as const)('stops after the in-flight month returns while %s',async reason=>{
    const {checkin,asProp}=fixture()
    const nov=month('2026-11',[10]);checkin.months={'2026-11':nov}
    checkin.details={...checkin.details,...nov,registered_month:'2026-09',stats:{total_days:10,total_amount:1,streak:0}};checkin.state=checkin.details
    const oct=month('2026-10',[15]);let finish!:()=>void
    checkin.ensureMonth.mockReturnValueOnce(new Promise<CheckinMonth>(resolve=>{finish=()=>{checkin.months={...checkin.months,'2026-10':oct};resolve(oct)}}))
    const w=mount(ProfileCheckinRecords,{props:{checkin:asProp,visible:true}})
    await flushPromises();expect(checkin.ensureMonth).toHaveBeenCalledWith('2026-10')
    if(reason==='hidden')await w.setProps({visible:false});else checkin.loading=true
    await flushPromises();finish();await flushPromises()
    expect(checkin.ensureMonth).toHaveBeenCalledTimes(1)
    w.unmount()
  })
})
