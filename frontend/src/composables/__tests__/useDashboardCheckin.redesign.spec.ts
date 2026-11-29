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

describe('registration wait countdown',()=>{
  it('waits while hidden and does not repeatedly ask when the same eligibility date is returned',async()=>{
    vi.useFakeTimers({toFake:['setTimeout','clearTimeout','setInterval','clearInterval','performance']})
    const visibility=vi.spyOn(document,'visibilityState','get').mockReturnValue('hidden')
    try {
      const waiting={...current,status:'too_new' as const,available_at:'2026-11-28T12:00:00Z',min_account_age_days:1,seconds_until_available:2}
      get.mockResolvedValue(waiting)
      const {wrapper,checkin}=await fixture()
      await vi.advanceTimersByTimeAsync(3000);expect(get).toHaveBeenCalledTimes(1)
      visibility.mockReturnValue('visible');document.dispatchEvent(new Event('visibilitychange'));await flushPromises()
      expect(get).toHaveBeenCalledTimes(2);expect(checkin.details?.status).toBe('too_new')
      await vi.advanceTimersByTimeAsync(5000);expect(get).toHaveBeenCalledTimes(2)
      wrapper.unmount()
    }finally{visibility.mockRestore();vi.useRealTimers()}
  })
  it('allows an in-flight explicit read to finish before the one expiry confirmation',async()=>{
    vi.useFakeTimers({toFake:['setTimeout','clearTimeout','setInterval','clearInterval','performance']})
    try {
      const waiting={...current,status:'too_new' as const,available_at:'2026-11-28T12:00:00Z',min_account_age_days:1,seconds_until_available:2}
      get.mockResolvedValueOnce(waiting)
      const {wrapper,checkin}=await fixture()
      const request=deferred<CheckinDetails>();get.mockReturnValueOnce(request.promise)
      const explicit=checkin.load();await vi.advanceTimersByTimeAsync(3000)
      expect(get).toHaveBeenCalledTimes(2)
      request.resolve(waiting);await explicit;await flushPromises()
      expect(get).toHaveBeenCalledTimes(3);expect(checkin.details?.status).toBe('available')
      await vi.advanceTimersByTimeAsync(3000);expect(get).toHaveBeenCalledTimes(3)
      wrapper.unmount()
    }finally{vi.useRealTimers()}
  })
  it('updates locally and only fetches once at expiry',async()=>{
    vi.useFakeTimers({toFake:['setTimeout','clearTimeout','setInterval','clearInterval','performance']})
    try {
      get.mockResolvedValueOnce({...current,status:'too_new',available_at:'2026-11-28T12:00:00Z',min_account_age_days:1,seconds_until_available:3})
      const {wrapper,checkin}=await fixture()
      expect(checkin.waitingTime).toBe('00:00:03')
      await vi.advanceTimersByTimeAsync(2000)
      expect(get).toHaveBeenCalledTimes(1);expect(checkin.waitingTime).toBe('00:00:01')
      await vi.advanceTimersByTimeAsync(1000);await flushPromises()
      expect(get).toHaveBeenCalledTimes(2);expect(checkin.details?.status).toBe('available')
      await vi.advanceTimersByTimeAsync(3000);expect(get).toHaveBeenCalledTimes(2)
      wrapper.unmount()
    }finally{vi.useRealTimers()}
  })
})
