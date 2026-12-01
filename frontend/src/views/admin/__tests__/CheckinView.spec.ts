import { afterEach,beforeEach,describe,expect,it,vi } from 'vitest'
import { enableAutoUnmount,flushPromises,mount } from '@vue/test-utils'
import CheckinView from '../CheckinView.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import type { CheckinConfig, CheckinRewardPreset } from '@/api/admin/checkin'
import { applyCheckinRewardPreset, checkinRewardMeanRange, checkinRewardPreview, cloneCheckinConfig } from '@/utils/checkinRewardPolicy'
import checkinZh from '@/i18n/locales/zh/admin/checkin'
import checkinEn from '@/i18n/locales/en/admin/checkin'

const { overview, config, save, users, records, ips }=vi.hoisted(()=>({overview:vi.fn(),config:vi.fn(),save:vi.fn(),users:vi.fn(),records:vi.fn(),ips:vi.fn()}))
vi.mock('@/api/admin/checkin',()=>({adminCheckinAPI:{overview,config,saveWithRevision:save,users,records,ips}}))
vi.mock('vue-i18n',async()=>({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n:()=>({t:(key:string,params?:{row?:number})=>
    key === 'admin.checkin.rewardPolicy.thresholdOrder' ? `${key}:${params?.row}` : key,
  }),
}))
const recommended:CheckinRewardPreset={
  veteran_min:.01,veteran_max:.40,reward_policy:{
    enabled:true,base_mean:.02,tiers:[{min_recharge:10,mean:.05},{min_recharge:100,mean:.13},{min_recharge:500,mean:.20}],
    concentration:19,lucky_enabled:false,lucky_probability:3,lucky_min:.30,
  },
}
const settings:CheckinConfig={enabled:false,veteran_threshold:20,veteran_min:.05,veteran_max:.30,newcomer_min:.01,newcomer_max:.05,newcomer_cap:.05,newcomer_after_cap:.01,newcomer_captcha:true,min_account_age_days:1,ip_daily_limit:3,email_verify_enabled:false,email_verify_first:3,email_verify_every:7,email_verify_skip_reserved:true,reward_policy:{...recommended.reward_policy,enabled:false,base_mean:.13,tiers:[{min_recharge:100,mean:.16},{min_recharge:500,mean:.20},{min_recharge:2000,mean:.27}]}}
const period={amount:0,users:0,tiers:{}}
const empty={items:[],total:0,page:1,page_size:20,pages:0}
beforeEach(()=>{
  vi.clearAllMocks()
  overview.mockResolvedValue({today:period,yesterday:period,last_7_days:period,last_30_days:period,all_time:period,email_verifications:0,trend:[],config_snapshot:{config:{...settings},config_valid:true,config_revision:'r1'}})
  config.mockResolvedValue({config:{...settings},config_valid:true,config_revision:'r1',captcha_provider:'turnstile',captcha_available:true,recommended_reward:recommended})
  save.mockImplementation(async(c)=>({config:{...c},config_revision:'r2'}))
  users.mockResolvedValue(empty);records.mockResolvedValue(empty);ips.mockResolvedValue(empty)
})
enableAutoUnmount(afterEach)
async function view(){
  const w=mount(CheckinView,{global:{stubs:{AppLayout:{template:'<div><slot/></div>'},Line:true,DataTable:{props:['columns','data'],emits:['sort'],template:'<div data-testid="table"><div v-for="column in columns" :key="column.key"><slot :name="\'header-\'+column.key" /></div><div v-for="row in data" :key="row.id||row.user_id||row.ip"><slot name="cell-actions" :row="row"/><slot name="cell-ip" :value="row.ip"/></div></div>'},Pagination:true,RouterLink:true,LoadingSpinner:true}}})
  await flushPromises();return w
}
async function settingsView(){
  const w=await view()
  await w.get('[data-testid=checkin-tab-settings]').trigger('click');await flushPromises()
  return w
}
describe('check-in reward preview rules',()=>{
  const active=()=>applyCheckinRewardPreset(cloneCheckinConfig({...settings,veteran_threshold:5}),recommended)
  it('reports the exact feasible whole-cent range, including sub-ten-cent rewards',()=>{
    const c=active()
    expect(checkinRewardMeanRange(c)).toEqual({min:1,max:40})
    c.veteran_min=.05
    expect(checkinRewardMeanRange(c)).toEqual({min:5,max:40})
    c.veteran_min=.01
    c.reward_policy.lucky_enabled=true
    c.reward_policy.lucky_min=100
    expect(checkinRewardMeanRange(c)).toEqual({min:1,max:40})
    c.veteran_min=.41
    expect(checkinRewardMeanRange(c)).toBeNull()
  })
  it.each([
    ['upper impossible', {base_mean:.41}, 'impossibleMean'],
    ['lower impossible', {base_mean:0}, 'impossibleMean'],
    ['precision', {base_mean:.131}, 'invalidTier'],
    ['probability precision', {lucky_probability:3.001}, 'invalidInput'],
    ['probability outside basic limits', {lucky_enabled:false,lucky_probability:101}, 'invalidInput'],
    ['degree below limit', {concentration:1}, 'invalidInput'],
    ['degree above limit', {concentration:101}, 'invalidInput'],
    ['noninteger degree', {concentration:3.5}, 'invalidInput'],
    ['descending mean', {tiers:[{min_recharge:100,mean:.01}]}, 'meanOrder'],
    ['zero threshold', {tiers:[{min_recharge:0,mean:.16}]}, 'thresholdOrder'],
    ['reverse thresholds', {tiers:[{min_recharge:500,mean:.16},{min_recharge:100,mean:.20}]}, 'thresholdOrder'],
    ['invalid threshold precision', {tiers:[{min_recharge:100.001,mean:.16}]}, 'invalidTier'],
    ['too many tiers', {tiers:Array.from({length:20},(_,i)=>({min_recharge:100+i,mean:.16}))}, 'invalidInput'],
  ])('rejects %s',(_label,patch,key)=>{
    const c=active()
    c.reward_policy={...c.reward_policy,...patch}
    const p=checkinRewardPreview(c)
    expect(p.valid).toBe(false)
    expect(!p.valid && p.error.key).toBe(key)
  })
  it('uses the entire reward range and ignores legacy lucky combinations',()=>{
    const c=active()
    c.veteran_min=.07;c.veteran_max=.23
    c.reward_policy={...c.reward_policy,base_mean:.11,tiers:[{min_recharge:100,mean:.18}],concentration:6,lucky_min:.20,lucky_probability:7.5}
    expect(checkinRewardPreview(c)).toEqual({valid:true,meanCents:[11,18]})
    c.reward_policy.lucky_enabled=true;c.reward_policy.lucky_min=100;c.reward_policy.lucky_probability=100
    expect(checkinRewardPreview(c)).toEqual({valid:true,meanCents:[11,18]})
    c.reward_policy.base_mean=.07;c.reward_policy.tiers[0].mean=.23
    expect(checkinRewardPreview(c)).toEqual({valid:true,meanCents:[7,23]})
    c.reward_policy.lucky_probability=0;c.reward_policy.lucky_min=0
    expect(checkinRewardPreview(c)).toEqual({valid:true,meanCents:[7,23]})
    c.reward_policy.enabled=false
    c.veteran_threshold=10000
    expect(checkinRewardPreview(c)).toEqual({valid:true,meanCents:[15]})
    c.veteran_min=.24
    expect(checkinRewardPreview(c)).toMatchObject({valid:false,error:{key:'invalidRange'}})
  })
  it('keeps recent recharge thresholds independent from the historical qualification threshold',()=>{
    const c=active()
    c.veteran_threshold=10000
    expect(checkinRewardPreview(c)).toEqual({valid:true,meanCents:[2,5,13,20]})
    c.reward_policy.tiers[0].min_recharge=.01
    expect(checkinRewardPreview(c)).toEqual({valid:true,meanCents:[2,5,13,20]})
  })
  it('uses the existing currency and describes the recent-payment and static 30-check-in meaning',()=>{
    expect(checkinZh.rewardPolicy.threshold).toBe('最近30天实充金额区间（元）')
    expect(checkinZh.rewardPolicy.enabledHelp).toContain('赠送、兑换码及人工加款不计近期档')
    expect(checkinZh.rewardPolicy.presetHelp).toContain('0.01～0.40元')
    expect(checkinZh.rewardPolicy.presetHelp).not.toContain('仅保留高于')
    expect(checkinZh.rewardPolicy.baseThreshold).toContain('从0开始')
    expect(checkinZh.rewardPolicy.baseThreshold).not.toContain('引用当前老用户门槛')
    expect(checkinZh.rewardPolicy.enabled).toContain('最近30天实充')
    expect(checkinZh.rewardPolicy.enabled).not.toContain('累计充值')
    expect(checkinZh.rewardPolicy.expected30EditHelp).toContain('单次和30天目标金额可双向编辑')
    expect(checkinZh.rewardPolicy.previewHelp).toContain('近期充值档位会变动')
    expect(checkinEn.rewardPolicy.threshold).toContain('last 30 days (¥)')
    expect(checkinEn.rewardPolicy.previewHelp).toContain('all 30 check-ins')
    expect(JSON.stringify({zh:checkinZh.rewardPolicy,en:checkinEn.rewardPolicy})).not.toContain('USD')
  })
})

describe('check-in reward policy',()=>{
  const field=(w:Awaited<ReturnType<typeof settingsView>>,key:string)=>w.get('[data-testid=checkin-field-'+key+']')
  const row=(w:Awaited<ReturnType<typeof settingsView>>,i:number)=>w.get('[data-testid=checkin-reward-row-'+i+']')
  const expected30=(w:Awaited<ReturnType<typeof settingsView>>,i:number)=>(row(w,i).get('[data-testid=checkin-reward-expected-30]').element as HTMLInputElement).valueAsNumber
  const open=async(threshold:number)=>{
    config.mockResolvedValueOnce({config:{...settings,enabled:true,veteran_threshold:threshold},config_valid:true,config_revision:'r1',captcha_provider:'turnstile',captcha_available:true,recommended_reward:recommended})
    return settingsView()
  }
  it.each([5,10,20,100,500,2000,2500])('applies the preset without changing the existing threshold %s',async(threshold)=>{
    const w=await open(threshold)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    expect((field(w,'veteran_threshold').element as HTMLInputElement).valueAsNumber).toBe(threshold)
    expect(row(w,0).get('[data-testid=checkin-reward-base-threshold]').text()).toBe('0')
    expect(w.get('[data-testid=checkin-reward-policy]').findAll('th[data-column-key]').map(cell=>cell.attributes('data-column-key'))).toEqual(['recharge','mean','expected30','actions'])
    expect(expected30(w,0)).toBe(.60)
    const expectedTiers=recommended.reward_policy.tiers
    expect(w.findAll('[data-testid^="checkin-reward-row-"]')).toHaveLength(1+expectedTiers.length)
    expectedTiers.forEach((tier,i)=>expect(expected30(w,i+1)).toBe(Number((tier.mean*30).toFixed(2))))
    expect(save).not.toHaveBeenCalled()
    expect(config).toHaveBeenCalledTimes(1)
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,veteran_threshold:threshold,veteran_min:.01,veteran_max:.40,reward_policy:{...recommended.reward_policy,tiers:expectedTiers}},'r1')
  })
  it('renders the recent recharge, editable boundary and 30-check-in explanations',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    const editor=w.get('[data-testid=checkin-reward-policy]')
    const key=(name:string)=>'admin.checkin.rewardPolicy.'+name
    expect(editor.get('th[data-column-key=recharge]').text()).toBe(key('threshold'))
    expect(row(w,0).text()).toContain(key('baseThreshold'))
    expect(row(w,0).get('label').text()).toBe(key('baseUpperLabel'))
    const toggleLabel=editor.get('[data-testid=checkin-reward-enabled]').element.closest('label')
    const toggleText=Array.from(toggleLabel?.querySelectorAll('span > span') ?? [], item=>item.textContent?.trim())
    expect(toggleText).toEqual([key('enabled'),key('enabledHelp')])
    const helpText=editor.findAll('p').map(item=>item.text())
    expect(helpText).toEqual(expect.arrayContaining(['presetHelp','expected30EditHelp','previewHelp'].map(key)))
  })
  it('updates draft expectations and preserves saved policy when a shared switch is saved',async()=>{
    const w=await open(5)
    expect(w.get('[data-testid=checkin-reward-uniform-mean]').text()).toBe('0.175')
    expect(w.get('[data-testid=checkin-reward-uniform-30]').text()).toBe('5.25')
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('0.03')
    expect(expected30(w,0)).toBe(.90)
    await w.get('[data-testid=checkin-newcomer-captcha-toggle] button').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,veteran_threshold:5,newcomer_captcha:false},'r1')
    expect(expected30(w,0)).toBe(.90)
    expect(w.findAll('[role=status]').map(item=>item.text())).toEqual(['admin.checkin.rewardPolicy.savedToggle','admin.checkin.rewardPolicy.savedToggle'])
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,veteran_threshold:5,newcomer_captcha:false,veteran_min:.01,veteran_max:.4,reward_policy:{...recommended.reward_policy,base_mean:.03}},'r2')
    expect(w.findAll('[role=status]').map(item=>item.text())).toEqual(['admin.checkin.saved','admin.checkin.saved'])
  })
  it('rejects impossible means and threshold conflicts, retains parameter values when disabled',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('0')
    expect(w.get('[data-testid=checkin-reward-error]').text()).toContain('admin.checkin.rewardPolicy.impossibleMean')
    expect(row(w,0).get('[data-testid=checkin-reward-error]').text()).toContain('impossibleMean')
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([0,1.5,3.9,6])
    save.mockRejectedValueOnce({message:'unachievable average',metadata:{field:'reward_policy.base_mean'}})
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(w.get('[data-testid=checkin-save-error]').text()).toContain('reward_policy.base_mean')
    expect((row(w,0).get('[data-testid=checkin-reward-mean]').element as HTMLInputElement).valueAsNumber).toBe(0)
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([0,1.5,3.9,6])
    // The failed full save must not replace the persisted snapshot.
    await w.get('[data-testid=checkin-newcomer-captcha-toggle] button').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,veteran_threshold:5,newcomer_captcha:false},'r1')
    expect((row(w,0).get('[data-testid=checkin-reward-mean]').element as HTMLInputElement).valueAsNumber).toBe(0)
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('0.02')
    await field(w,'veteran_threshold').setValue('100')
    expect(w.find('[data-testid=checkin-reward-error]').exists()).toBe(false)
    await row(w,1).get('[data-testid=checkin-reward-threshold]').setValue('100')
    expect(row(w,2).get('[data-testid=checkin-reward-boundary-error]').text()).toContain('thresholdOrder')
    expect(w.findAll('[data-testid^="checkin-reward-row-"]')).toHaveLength(4)
    await w.get('[data-testid=checkin-reward-enabled]').setValue(false)
    expect(w.get('[data-testid=checkin-reward-uniform-mean]').text()).toBe('0.205')
    expect(w.get('[data-testid=checkin-reward-uniform-30]').text()).toBe('6.15')
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save.mock.calls.at(-1)?.[0].reward_policy).toEqual({...recommended.reward_policy,enabled:false,tiers:[{...recommended.reward_policy.tiers[0],min_recharge:100},...recommended.reward_policy.tiers.slice(1)]})
    expect(w.find('[data-testid=checkin-save-error]').exists()).toBe(false)
  })
  it('allows .30 and .40 and keeps all targets visible with a genuine range error',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    await row(w,3).get('[data-testid=checkin-reward-mean]').setValue('0.29')
    expect(expected30(w,3)).toBe(8.7)
    expect(w.find('[data-testid=checkin-reward-error]').exists()).toBe(false)
    await row(w,3).get('[data-testid=checkin-reward-mean]').setValue('0.30')
    expect(expected30(w,3)).toBe(9)
    expect(w.find('[data-testid=checkin-reward-error]').exists()).toBe(false)
    await row(w,3).get('[data-testid=checkin-reward-mean]').setValue('0.40')
    expect(expected30(w,3)).toBe(12)
    expect(w.find('[data-testid=checkin-reward-error]').exists()).toBe(false)
    await row(w,3).get('[data-testid=checkin-reward-mean]').setValue('0.41')
    expect(row(w,3).get('[data-testid=checkin-reward-error]').text()).toContain('impossibleMean')
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([.6,1.5,3.9,12.3])
    await field(w,'veteran_max').setValue('0')
    expect(w.get('[data-testid=checkin-reward-error]').text()).toContain('invalidRange')
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([.6,1.5,3.9,12.3])
    expect(save).not.toHaveBeenCalled()
  })
  it('reports invalid or empty first-tier amounts on that row only',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    const mean=row(w,0).get('[data-testid=checkin-reward-mean]')
    for(const value of ['0.131','']){
      await mean.setValue(value)
      expect(row(w,0).get('[data-testid=checkin-reward-error]').text()).toContain('invalidTier')
      expect(expected30(w,0)).toBeNaN()
      expect(row(w,0).get('[data-testid=checkin-reward-expected-30-error]').text()).toContain('expected30Unavailable')
      expect([1,2,3].map(i=>expected30(w,i))).toEqual([1.5,3.9,6])
    }
    await mean.setValue('0.02')
    expect(w.find('[data-testid=checkin-reward-error]').exists()).toBe(false)
    expect(expected30(w,0)).toBe(.6)
  })
  it('edits every recent recharge boundary independently of the veteran threshold',async()=>{
    const w=await open(2500)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    const baseUpper=row(w,0).get('[data-testid=checkin-reward-base-upper]')
    const threshold=(i:number)=>row(w,i).get('[data-testid=checkin-reward-threshold]')
    const value=(input:ReturnType<typeof threshold>)=>(input.element as HTMLInputElement).valueAsNumber
    expect(value(baseUpper)).toBe(10)
    await baseUpper.setValue('20')
    expect(value(threshold(1))).toBe(20)
    await threshold(1).setValue('0.01')
    expect(value(baseUpper)).toBe(.01)
    expect((field(w,'veteran_threshold').element as HTMLInputElement).valueAsNumber).toBe(2500)
    await threshold(2).setValue('')
    expect(row(w,1).text()).toContain('boundaryPending')
    expect(row(w,2).get('[data-testid=checkin-reward-boundary-error]').text()).toContain('invalidBoundary')
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([.6,1.5,3.9,6])
    const orderError=(i:number)=>row(w,i).get('[data-testid=checkin-reward-boundary-error]').text()
    const orderMessage=(tier:number)=>`admin.checkin.rewardPolicy.thresholdOrder:${tier} admin.checkin.rewardPolicy.notSaved`
    for(const invalid of ['0.01','0']){
      await threshold(2).setValue(invalid)
      expect([orderError(1),orderError(2)]).toEqual([orderMessage(3),orderMessage(3)])
      expect(row(w,1).text()).not.toContain('admin.checkin.rewardPolicy.until')
      expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([.6,1.5,3.9,6])
    }
    await threshold(2).setValue('100')
    await threshold(3).setValue('600')
    expect(w.find('[data-testid=checkin-reward-boundary-error]').exists()).toBe(false)
    await baseUpper.setValue('0')
    expect([orderError(0),orderError(1)]).toEqual([orderMessage(2),orderMessage(2)])
    await baseUpper.setValue('15')
    expect(value(threshold(1))).toBe(15)
    expect(save).not.toHaveBeenCalled()
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save.mock.calls.at(-1)?.[0].reward_policy.tiers.map((tier:{min_recharge:number})=>tier.min_recharge)).toEqual([15,100,600])
  })
  it('explains every uncomputable row and still shows actual uniform expectation when off',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('')
    await row(w,2).get('[data-testid=checkin-reward-mean]').setValue('0.131')
    for(const i of [0,2]){
      expect(expected30(w,i)).toBeNaN()
      expect(row(w,i).get('[data-testid=checkin-reward-expected-30-error]').text()).toContain('expected30Unavailable')
    }
    expect([1,3].map(i=>expected30(w,i))).toEqual([1.5,6])
    const expected=row(w,2).get('[data-testid=checkin-reward-expected-30]')
    await expected.setValue('3.90')
    expect(expected30(w,2)).toBe(3.9)
    expect(row(w,2).find('[data-testid=checkin-reward-expected-30-error]').exists()).toBe(false)
    await w.get('[data-testid=checkin-reward-enabled]').setValue(false)
    expect(row(w,0).text()).toContain('tierInactive')
    expect(w.get('[data-testid=checkin-reward-uniform-30]').text()).toBe('6.15')
    await field(w,'veteran_max').setValue('0')
    expect(w.find('[data-testid=checkin-reward-uniform-30]').exists()).toBe(false)
    expect(w.get('[data-testid=checkin-reward-uniform-unavailable]').text()).toContain('uniformUnavailable')
  })
  it('keeps a single base tier covering all veterans and derives the next boundary from zero',async()=>{
    const w=await open(5000)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    for(const i of [3,2,1])await row(w,i).get('[data-testid=checkin-reward-remove-tier]').trigger('click')
    expect(row(w,0).text()).toContain('baseAll')
    expect(row(w,0).find('[data-testid=checkin-reward-base-upper]').exists()).toBe(false)
    expect(expected30(w,0)).toBe(.6)
    await w.get('[data-testid=checkin-reward-add-tier]').trigger('click')
    expect((row(w,0).get('[data-testid=checkin-reward-base-upper]').element as HTMLInputElement).valueAsNumber).toBe(100)
    expect((row(w,1).get('[data-testid=checkin-reward-threshold]').element as HTMLInputElement).valueAsNumber).toBe(100)
    expect(w.find('[data-testid=checkin-reward-boundary-error]').exists()).toBe(false)
    expect(save).not.toHaveBeenCalled()
  })
  it('edits the 30-day target in exact whole-cent increments without rounding or auto-saving',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    const expected=row(w,2).get('[data-testid=checkin-reward-expected-30]')
    const mean=row(w,2).get('[data-testid=checkin-reward-mean]').element as HTMLInputElement
    await expected.setValue('4.80')
    expect(mean.valueAsNumber).toBe(.16)
    expect(expected30(w,2)).toBe(4.8)
    await expected.setValue('4.81')
    expect(mean.valueAsNumber).toBe(.16)
    expect(expected30(w,2)).toBe(4.8)
    expect(row(w,2).text()).toContain('invalidExpected30')
    expect(save).not.toHaveBeenCalled()
    await row(w,2).get('[data-testid=checkin-reward-mean]').setValue('0.17')
    expect(expected30(w,2)).toBe(5.1)
    expect(row(w,2).text()).not.toContain('invalidExpected30')
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save.mock.calls.at(-1)?.[0].reward_policy.tiers[1].mean).toBe(.17)
  })
  it('retains a decimal in progress instead of rewriting 0.0 to 0 during typing',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    const minimum=field(w,'veteran_min')
    const input=minimum.element as HTMLInputElement
    input.value='0.0'
    await minimum.trigger('input')
    expect(input.value).toBe('0.0')
    input.value='0.01'
    await minimum.trigger('input')
    expect(input.valueAsNumber).toBe(.01)
    const firstMean=row(w,0).get('[data-testid=checkin-reward-mean]')
    const mean=firstMean.element as HTMLInputElement
    mean.value='0.0'
    await firstMean.trigger('input')
    expect(mean.value).toBe('0.0')
    mean.value='0.01'
    await firstMean.trigger('input')
    expect(mean.valueAsNumber).toBe(.01)
    expect(expected30(w,0)).toBe(.3)
    expect(w.find('[data-testid=checkin-reward-error]').exists()).toBe(false)
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save.mock.calls.at(-1)?.[0]).toMatchObject({veteran_min:.01,reward_policy:{base_mean:.01}})
  })
  it('removes lucky controls, adds and deletes tiers without requests or changing defaults',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    expect(w.find('[data-testid=checkin-reward-lucky-enabled]').exists()).toBe(false)
    expect(w.find('[data-testid=checkin-reward-lucky-probability]').exists()).toBe(false)
    expect(w.find('[data-testid=checkin-reward-lucky-min]').exists()).toBe(false)
    expect(w.get('[data-testid=checkin-reward-concentration]').exists()).toBe(true)
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('0.03')
    expect(expected30(w,0)).toBe(.90)
    await w.get('[data-testid=checkin-reward-add-tier]').trigger('click')
    expect(w.findAll('[data-testid^="checkin-reward-row-"]')).toHaveLength(5)
    await row(w,4).get('[data-testid=checkin-reward-remove-tier]').trigger('click')
    expect(w.findAll('[data-testid^="checkin-reward-row-"]')).toHaveLength(4)
    expect(save).not.toHaveBeenCalled()
    expect(recommended.reward_policy.base_mean).toBe(.02)
    expect(recommended.reward_policy.tiers).toHaveLength(3)
  })
})

describe('check-in management',()=>{
  it('greys all descendants, preserves values and toggles only appropriate descendants',async()=>{
    const w=await settingsView()
    const field=(key:string)=>w.get('[data-testid=checkin-field-'+key+']')
    expect(w.get('[data-testid=checkin-reward-enabled]').attributes('disabled')).toBeDefined()
    for(const key of Object.keys(settings).filter(k=>k!=='enabled'&&k!=='newcomer_captcha'&&k!=='reward_policy'))expect(field(key).attributes('disabled')).toBeDefined()
    await w.get('[data-testid=checkin-activity-toggle] button').trigger('click');await flushPromises()
    expect(field('veteran_threshold').attributes('disabled')).toBeUndefined()
    expect(w.get('[data-testid=checkin-reward-enabled]').attributes('disabled')).toBeUndefined()
    expect(field('email_verify_enabled').attributes('disabled')).toBeUndefined()
    expect(field('email_verify_first').attributes('disabled')).toBeDefined()
    expect(field('email_verify_every').attributes('disabled')).toBeDefined()
    expect(field('email_verify_skip_reserved').attributes('disabled')).toBeDefined()
    await field('email_verify_enabled').setValue(true)
    await field('email_verify_first').setValue('11')
    await field('email_verify_enabled').setValue(false)
    expect(field('email_verify_first').attributes('disabled')).toBeDefined()
    expect((field('email_verify_first').element as HTMLInputElement).value).toBe('11')
    await w.get('[data-testid=checkin-activity-toggle] button').trigger('click');await flushPromises()
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,email_verify_first:11},'r2')
  })
  it('saves only the shared toggle and keeps an unsaved threshold draft',async()=>{
    config.mockResolvedValueOnce({config:{...settings,enabled:true},config_valid:true,config_revision:'r1',captcha_provider:'turnstile',captcha_available:true,recommended_reward:recommended})
    const w=await settingsView()
    await w.get('[data-testid=checkin-field-veteran_threshold]').setValue('5')
    await w.get('[data-testid=checkin-newcomer-captcha-toggle] button').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,newcomer_captcha:false},'r1')
    expect((w.get('[data-testid=checkin-field-veteran_threshold]').element as HTMLInputElement).value).toBe('5')
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,newcomer_captcha:false,veteran_threshold:5},'r2')
  })
  it('prevents the first settings load from racing a saved activity toggle',async()=>{
    const w=await view()
    let resolve!: (v:{config:CheckinConfig,config_revision:string})=>void
    save.mockReturnValueOnce(new Promise(r=>{resolve=r}))
    await w.get('[data-testid=checkin-activity-toggle] button').trigger('click')
    expect(w.get('[data-testid=checkin-tab-settings]').attributes('disabled')).toBeDefined()
    await w.get('[data-testid=checkin-tab-settings]').trigger('click');expect(config).not.toHaveBeenCalled()
    resolve({config:{...settings,enabled:true},config_revision:'r2'});await flushPromises()
    config.mockResolvedValueOnce({config:{...settings,enabled:true},config_valid:true,config_revision:'r2',captcha_provider:'turnstile',captcha_available:true,recommended_reward:recommended})
    await w.get('[data-testid=checkin-tab-settings]').trigger('click');await flushPromises()
    expect(w.get('[data-testid=checkin-field-veteran_threshold]').attributes('disabled')).toBeUndefined()
    expect(config).toHaveBeenCalledTimes(1)
  })
  it('retains invalid input and displays the server field and reason; successful save clears error',async()=>{
    config.mockResolvedValueOnce({config:{...settings,enabled:true},config_valid:false,config_revision:'r1',captcha_provider:'',captcha_available:false})
    const w=await settingsView()
    expect(w.get('[data-testid=checkin-config-invalid]').exists()).toBe(true)
    expect(w.text()).toContain('admin.checkin.captchaUnavailable')
    const field=w.get('[data-testid=checkin-field-veteran_min]')
    await field.setValue('100.01')
    save.mockRejectedValueOnce({reason:'CHECKIN_CONFIG_INVALID',metadata:{field:'veteran_min'},message:'must be between 0 and 100'})
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(w.get('[data-testid=checkin-save-error]').text()).toContain('veteran_min')
    expect(w.get('[data-testid=checkin-save-error]').text()).toContain('must be between 0 and 100')
    expect((field.element as HTMLInputElement).value).toBe('100.01')
    await field.setValue('0.05')
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(w.find('[data-testid=checkin-config-invalid]').exists()).toBe(false)
    expect(w.find('[data-testid=checkin-save-error]').exists()).toBe(false)
    expect(w.text()).toContain('admin.checkin.saved')
  })
  it('loads tabs on demand and retains filters when switching tabs',async()=>{
    const w=await view();expect(overview).toHaveBeenCalledWith(30);expect(config).not.toHaveBeenCalled()
    await w.get('[data-testid=checkin-tab-users]').trigger('click');await flushPromises()
    expect(users).toHaveBeenCalledWith(expect.objectContaining({page:1,sort:'total_amount',order:'desc'}))
    await w.get('form input').setValue('someone@example.com');await w.get('form').trigger('submit');await flushPromises()
    expect(users).toHaveBeenLastCalledWith(expect.objectContaining({search:'someone@example.com'}))
    await w.get('[data-testid=checkin-tab-ips]').trigger('click');await flushPromises()
    expect(ips).toHaveBeenCalledWith(expect.objectContaining({min_users:2}))
    await w.get('[data-testid=checkin-tab-users]').trigger('click');await flushPromises()
    expect((w.get('form input').element as HTMLInputElement).value).toBe('someone@example.com')
    expect(users).toHaveBeenCalledTimes(2)
  })
  it('sorts record and IP statistics on the loaded page without further reads', async()=>{
    records.mockResolvedValue({...empty,items:[{id:1,amount:.2},{id:2,amount:1.5}],total:30,pages:2})
    ips.mockResolvedValue({...empty,items:[{ip:'1.1.1.1',users:2},{ip:'2.2.2.2',users:8}],total:30,pages:2})
    const w=await view()
    await w.get('[data-testid=checkin-tab-records]').trigger('click');await flushPromises()
    await w.get('button[aria-label="admin.checkin.amount (admin.sort.currentPage)"]').trigger('click')
    expect(w.getComponent(DataTable).props('data').map((row:any)=>row.id)).toEqual([2,1])
    expect(records).toHaveBeenCalledTimes(1)
    await w.get('[data-testid=checkin-tab-ips]').trigger('click');await flushPromises()
    await w.get('button[aria-label="admin.checkin.usersCount (admin.sort.currentPage)"]').trigger('click')
    expect(w.getComponent(DataTable).props('data').map((row:any)=>row.ip)).toEqual(['2.2.2.2','1.1.1.1'])
    expect(ips).toHaveBeenCalledTimes(1)
  })
  it('sends sort and pagination parameters and opens filtered record tabs',async()=>{
    const row={user_id:101,email:'a@example.test',total_amount:.23}
    users.mockResolvedValue({...empty,items:[row],total:45,pages:3})
    const w=await view()
    await w.get('[data-testid=checkin-tab-users]').trigger('click');await flushPromises()
    w.getComponent(DataTable).vm.$emit('sort','shared_ip_users','asc');await flushPromises()
    expect(users).toHaveBeenLastCalledWith(expect.objectContaining({sort:'shared_ip_users',order:'asc',page:1}))
    w.getComponent(Pagination).vm.$emit('update:page',2);await flushPromises()
    expect(users).toHaveBeenLastCalledWith(expect.objectContaining({page:2,sort:'shared_ip_users'}))
    w.getComponent(Pagination).vm.$emit('update:pageSize',10);await flushPromises()
    expect(users).toHaveBeenLastCalledWith(expect.objectContaining({page:1,page_size:10}))
    const detail=w.findAll('button').find(b=>b.text()==='admin.checkin.viewRecords')
    expect(detail).toBeDefined();await detail!.trigger('click');await flushPromises()
    expect(records).toHaveBeenLastCalledWith(expect.objectContaining({search:'#101',ip:''}))
  })
  it('retains invalid date inputs so the administrator can correct them after an error',async()=>{
    const w=await view()
    await w.get('[data-testid=checkin-tab-records]').trigger('click');await flushPromises()
    const dates=w.findAll('input[type=date]')
    await dates[0].setValue('2026-11-26');await dates[1].setValue('2026-11-25')
    records.mockRejectedValueOnce({message:'起始日期不能晚于结束日期'})
    await w.get('form').trigger('submit');await flushPromises()
    expect(w.text()).toContain('起始日期不能晚于结束日期')
    expect((w.findAll('input[type=date]')[0].element as HTMLInputElement).value).toBe('2026-11-26')
    await w.findAll('input[type=date]')[1].setValue('2026-11-27')
    await w.get('form').trigger('submit');await flushPromises()
    expect(records).toHaveBeenLastCalledWith(expect.objectContaining({date_from:'2026-11-26',date_to:'2026-11-27'}))
    expect(w.text()).not.toContain('admin.checkin.loadFailed')
  })
  it('invalidates cached user statistics after settings are saved but preserves filters',async()=>{
    const w=await view()
    await w.get('[data-testid=checkin-tab-users]').trigger('click');await flushPromises()
    await w.get('form input').setValue('user@example.test');await w.get('form').trigger('submit');await flushPromises()
    const before=users.mock.calls.length
    await w.get('[data-testid=checkin-tab-settings]').trigger('click');await flushPromises()
    await w.get('[data-testid=checkin-activity-toggle] button').trigger('click');await flushPromises()
    await w.get('[data-testid=checkin-tab-users]').trigger('click');await flushPromises()
    expect(users).toHaveBeenCalledTimes(before+1)
    expect(users).toHaveBeenLastCalledWith(expect.objectContaining({search:'user@example.test'}))
  })
  it('does not let an older user-list response overwrite a post-save reload',async()=>{
    let resolveOld!: (value:object)=>void
    users.mockReturnValueOnce(new Promise(resolve=>{resolveOld=resolve}))
    const w=await view()
    await w.get('[data-testid=checkin-tab-users]').trigger('click');await flushPromises()
    await w.get('[data-testid=checkin-tab-settings]').trigger('click');await flushPromises()
    let resolveSave!: (value:{config:CheckinConfig;config_revision:string})=>void
    save.mockReturnValueOnce(new Promise(resolve=>{resolveSave=resolve}))
    await w.get('[data-testid=checkin-activity-toggle] button').trigger('click');await flushPromises()
    await w.get('[data-testid=checkin-tab-users]').trigger('click')
    const fresh={user_id:102,email:'fresh@example.test',tier:'veteran'}
    users.mockResolvedValueOnce({...empty,items:[fresh],total:1})
    resolveSave({config:{...settings,enabled:true},config_revision:'r2'});await flushPromises()
    expect(users).toHaveBeenCalledTimes(2)
    resolveOld({...empty,items:[{user_id:101,email:'old@example.test'}],total:1});await flushPromises()
    expect(w.getComponent(DataTable).props('data')).toEqual([fresh])
  })
  it('retries a failed loading state',async()=>{
    users.mockRejectedValueOnce(new Error('offline'))
    const w=await view();await w.get('[data-testid=checkin-tab-users]').trigger('click');await flushPromises()
    expect(w.text()).toContain('admin.checkin.loadFailed')
    await w.get('[role=alert] button').trigger('click');await flushPromises()
    expect(users).toHaveBeenCalledTimes(2);expect(w.text()).not.toContain('admin.checkin.loadFailed')
  })
})
