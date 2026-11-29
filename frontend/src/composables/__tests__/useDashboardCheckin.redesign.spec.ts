import { defineComponent, reactive } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { useDashboardCheckin, type DashboardCheckin } from '../useDashboardCheckin'
import type { CheckinDetails, CheckinMonth } from '@/api/checkin'
const { get, records } = vi.hoisted(() => ({get:vi.fn(),records:vi.fn()}))
vi.mock('@/api/checkin',()=>({checkinAPI:{get,records}}))
vi.mock('@/stores/auth',()=>({useAuthStore:()=>({user:{id:1}})}))
const current: CheckinDetails = { enabled:true,status:'available',today:'2026-11-28',seconds_until_reset:3600,registered_month:'2026-09',needs_email:false,needs_captcha:false,today_amount:null,stats:{total_days:2,total_amount:.2,streak:1},month:'2026-11',month_amount:.1,records:[] }
const oct:CheckinMonth={month:'2026-10',month_amount:.1,records:[{date:'2026-10-31',time:'12:00',amount:.1}]}
function deferred<T>() { let resolve!: (value:T)=>void; let reject!: (error:Error)=>void; const promise=new Promise<T>((r,j)=>{resolve=r;reject=j});return {promise,resolve,reject} }
async function fixture() {
  let checkin!:DashboardCheckin
  const wrapper=mount(defineComponent({setup(){checkin=reactive(useDashboardCheckin());return()=>null}}))
  await flushPromises()
  return {wrapper,checkin}
}
beforeEach(()=>{get.mockReset().mockResolvedValue(current);records.mockReset().mockResolvedValue(oct)})
describe('check-in calendar and record cache',()=>{
  it('shares a month request between history and calendar without moving the calendar for ensureMonth',async()=>{
    const {wrapper,checkin}=await fixture()
    const pending=deferred<CheckinMonth>();records.mockReturnValueOnce(pending.promise)
    const fromList=checkin.ensureMonth('2026-10')
    expect(checkin.viewingMonth).toBe('2026-11')
    const fromCalendar=checkin.showMonth('2026-10')
    expect(records).toHaveBeenCalledTimes(1)
    pending.resolve(oct);await Promise.all([fromList,fromCalendar])
    expect(checkin.currentMonth).toEqual(oct)
    await checkin.ensureMonth('2026-10')
    expect(records).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })
  it('retries failed month, and old requests cannot erase newer batches',async()=>{
    const {wrapper,checkin}=await fixture()
    records.mockRejectedValueOnce(new Error('offline'))
    await expect(checkin.ensureMonth('2026-10')).rejects.toThrow('offline')
    const old=deferred<CheckinMonth>(), fresh=deferred<CheckinMonth>()
    records.mockReturnValueOnce(old.promise).mockReturnValueOnce(fresh.promise)
    const oldResult=checkin.ensureMonth('2026-10')
    await checkin.load()
    const newResult=checkin.ensureMonth('2026-10')
    old.reject(new Error('old'))
    expect(await oldResult).toBeNull()
    const same=checkin.ensureMonth('2026-10')
    expect(records).toHaveBeenCalledTimes(3)
    fresh.resolve(oct);await Promise.all([same,newResult])
    expect(checkin.months['2026-10']).toEqual(oct)
    wrapper.unmount()
  })
  it('discards a successful stale response after a new batch has cached the same month',async()=>{
    const {wrapper,checkin}=await fixture()
    const old=deferred<CheckinMonth>();records.mockReturnValueOnce(old.promise)
    const oldResult=checkin.ensureMonth('2026-10')
    await checkin.load()
    await checkin.ensureMonth('2026-10')
    old.resolve({...oct,month_amount:9})
    expect(await oldResult).toBeNull()
    expect(checkin.months['2026-10']).toEqual(oct)
    expect(records).toHaveBeenCalledTimes(2)
    wrapper.unmount()
  })
})
