import { describe, expect, it } from 'vitest'
import { avatarPresets, defaultAvatar, fnv1a } from '../defaultAvatar'
import { filterRechargeRecords, groupRechargeRecords, rechargeAmount } from '../rechargeRecords'
import { initialProfileTab } from '../profileTabs'
import { canRechargeBalance } from '../balanceRecharge'
import { planCheckinPage, withCheckinRuns } from '../checkinRuns'
import type { CheckinMonth } from '@/api/checkin'
import type { RedeemHistoryItem } from '@/api/redeem'
const record = (date: string) => ({ date, amount: .2, time:'12:00' })
const month = (month: string, dates: string[]): CheckinMonth => ({ month, month_amount: dates.length * .2, records: dates.map(record) })
describe('profile display data', () => {
  it('uses the fixed preset groups, boundary and deterministic ID hash', () => {
    expect(avatarPresets.filter(p=>p.cat==='animal')).toHaveLength(72)
    expect(avatarPresets.filter(p=>p.cat==='male')).toHaveLength(28)
    expect(avatarPresets.filter(p=>p.cat==='female')).toHaveLength(63)
    expect(avatarPresets.every(p=>p.url)).toBe(true)
    expect(defaultAvatar({id:1,created_at:''}).id).toBe('animal-02')
    expect(defaultAvatar({id:2,created_at:'2026-11-28T15:59:59Z'}).id).toBe('animal-02')
    expect([1,2,3].map(id=>fnv1a(String(id)))).toEqual([873244444,923577301,906799682])
    expect([1,2,3].map(id=>defaultAvatar({id,created_at:'2026-11-28T16:00:00Z'}).id)).toEqual([873244444,923577301,906799682].map(h=>'animal-'+String(h%72+1).padStart(2,'0')))
  })
  it('filters and groups only balance records and formats chargebacks', () => {
    const item = (id: number, type: string, used_at: string): RedeemHistoryItem => ({ id,type,used_at,value:id,code:'',status:'used',created_at:used_at,notes:'note' })
    const rows=filterRechargeRecords([item(1,'admin_balance','2026-10-01T12:00:00Z'),item(2,'balance','2026-11-02T12:00:00Z'),item(3,'subscription','2026-11-02T12:00:00Z')])
    expect(rows.map(r=>r.id)).toEqual([2,1])
    expect(groupRechargeRecords(rows,1,1)[0].month).toBe('2026-11')
    expect(groupRechargeRecords(rows,2,1)[0].records[0].id).toBe(1)
    expect(rechargeAmount(-3)).toBe('−¥3.00')
    expect(rechargeAmount(0)).toBe('+¥0.00')
  })
  it('honors explicit valid tabs and payment settings', () => {
    expect(initialProfileTab('notify',true,false)).toBe('notify')
    expect(initialProfileTab('notify',false,false)).toBe('recharge')
    expect(initialProfileTab(undefined,true,undefined)).toBe('checkin')
    expect(initialProfileTab(undefined,true,false)).toBe('recharge')
    expect(canRechargeBalance({payment_balance_disabled:true,subscription_enabled:true})).toBe(false)
    expect(canRechargeBalance({payment_balance_disabled:true,subscription_enabled:false})).toBe(false)
  })
  it('calculates cross-month streak and fetches only enough contiguous months', () => {
    const nov=month('2026-11',['2026-11-01','2026-11-02','2026-11-03','2026-11-04','2026-11-05','2026-11-06','2026-11-07','2026-11-08'])
    const oct=month('2026-10',['2026-10-30','2026-10-31'])
    expect(withCheckinRuns([...nov.records,...oct.records])[0].streak).toBe(10)
    expect(planCheckinPage({'2026-11':nov},'2026-11','2026-10',10,1).next).toBe('2026-10')
    const full={'2026-11':nov,'2026-10':oct}
    expect(planCheckinPage(full,'2026-11','2026-10',10,1).records[0].streak).toBe(10)
    expect(planCheckinPage(full,'2026-11','2026-10',10,2)).toMatchObject({records:expect.arrayContaining([expect.objectContaining({date:'2026-10-30'})]),next:null})
    expect(planCheckinPage({},'2026-11','2026-10',0,1).next).toBeNull()
    expect(planCheckinPage({'2026-11':nov},'2026-11','2026-11',8,1).next).toBeNull()
  })
})
