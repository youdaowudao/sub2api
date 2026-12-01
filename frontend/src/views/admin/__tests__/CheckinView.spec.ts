import { afterEach,beforeEach,describe,expect,it,vi } from 'vitest'
import { enableAutoUnmount,flushPromises,mount } from '@vue/test-utils'
import CheckinView from '../CheckinView.vue'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import type { CheckinConfig, CheckinRewardPreset } from '@/api/admin/checkin'
import { applyCheckinRewardPreset, checkinRewardMeanRange, checkinRewardPreview, cloneCheckinConfig } from '@/utils/checkinRewardPolicy'

const { overview, config, save, users, records, ips }=vi.hoisted(()=>({overview:vi.fn(),config:vi.fn(),save:vi.fn(),users:vi.fn(),records:vi.fn(),ips:vi.fn()}))
vi.mock('@/api/admin/checkin',()=>({adminCheckinAPI:{overview,config,saveWithRevision:save,users,records,ips}}))
vi.mock('vue-i18n',async()=>({...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),useI18n:()=>({t:(k:string)=>k})}))
const recommended:CheckinRewardPreset={
  veteran_min:.10,veteran_max:.40,reward_policy:{
    enabled:true,base_mean:.13,tiers:[{min_recharge:100,mean:.16},{min_recharge:500,mean:.20},{min_recharge:2000,mean:.27}],
    concentration:19,lucky_enabled:false,lucky_probability:3,lucky_min:.30,
  },
}
const settings:CheckinConfig={enabled:false,veteran_threshold:20,veteran_min:.05,veteran_max:.30,newcomer_min:.01,newcomer_max:.05,newcomer_cap:.05,newcomer_after_cap:.01,newcomer_captcha:true,min_account_age_days:1,ip_daily_limit:3,email_verify_enabled:false,email_verify_first:3,email_verify_every:7,email_verify_skip_reserved:true,reward_policy:{...recommended.reward_policy,enabled:false}}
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
    expect(checkinRewardMeanRange(c)).toEqual({min:10,max:40})
    c.veteran_min=.01
    expect(checkinRewardMeanRange(c)).toEqual({min:1,max:40})
    c.reward_policy.lucky_enabled=true
    c.reward_policy.lucky_min=100
    expect(checkinRewardMeanRange(c)).toEqual({min:1,max:40})
    c.veteran_min=.41
    expect(checkinRewardMeanRange(c)).toBeNull()
  })
  it.each([
    ['upper impossible', {base_mean:.41}, 'impossibleMean'],
    ['lower impossible', {base_mean:.09}, 'impossibleMean'],
    ['precision', {base_mean:.131}, 'invalidTier'],
    ['probability precision', {lucky_probability:3.001}, 'invalidInput'],
    ['probability outside basic limits', {lucky_enabled:false,lucky_probability:101}, 'invalidInput'],
    ['degree below limit', {concentration:1}, 'invalidInput'],
    ['degree above limit', {concentration:101}, 'invalidInput'],
    ['noninteger degree', {concentration:3.5}, 'invalidInput'],
    ['descending mean', {tiers:[{min_recharge:100,mean:.12}]}, 'meanOrder'],
    ['equal threshold', {tiers:[{min_recharge:5,mean:.16}]}, 'thresholdOrder'],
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
    expect(row(w,0).get('[data-testid=checkin-reward-base-threshold]').text()).toBe(String(threshold))
    expect(w.get('[data-testid=checkin-reward-policy]').findAll('th[data-column-key]').map(cell=>cell.attributes('data-column-key'))).toEqual(['recharge','mean','expected30','actions'])
    expect(expected30(w,0)).toBe(3.90)
    const expectedTiers=recommended.reward_policy.tiers.filter(t=>t.min_recharge>threshold)
    expect(w.findAll('[data-testid^="checkin-reward-row-"]')).toHaveLength(1+expectedTiers.length)
    expectedTiers.forEach((tier,i)=>expect(expected30(w,i+1)).toBe(Number((tier.mean*30).toFixed(2))))
    expect(save).not.toHaveBeenCalled()
    expect(config).toHaveBeenCalledTimes(1)
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,veteran_threshold:threshold,veteran_min:.10,veteran_max:.40,reward_policy:{...recommended.reward_policy,tiers:expectedTiers}},'r1')
  })
  it('updates draft expectations and preserves saved policy when a shared switch is saved',async()=>{
    const w=await open(5)
    expect(w.get('[data-testid=checkin-reward-uniform-mean]').text()).toBe('0.175')
    expect(w.get('[data-testid=checkin-reward-uniform-30]').text()).toBe('5.25')
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('0.14')
    expect(expected30(w,0)).toBe(4.20)
    await w.get('[data-testid=checkin-newcomer-captcha-toggle] button').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,veteran_threshold:5,newcomer_captcha:false},'r1')
    expect(expected30(w,0)).toBe(4.20)
    expect(w.findAll('[role=status]').map(item=>item.text())).toEqual(['admin.checkin.rewardPolicy.savedToggle','admin.checkin.rewardPolicy.savedToggle'])
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,veteran_threshold:5,newcomer_captcha:false,veteran_min:.1,veteran_max:.4,reward_policy:{...recommended.reward_policy,base_mean:.14}},'r2')
    expect(w.findAll('[role=status]').map(item=>item.text())).toEqual(['admin.checkin.saved','admin.checkin.saved'])
  })
  it('rejects impossible means and threshold conflicts, retains parameter values when disabled',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('0.09')
    expect(w.get('[data-testid=checkin-reward-error]').text()).toContain('admin.checkin.rewardPolicy.impossibleMean')
    expect(row(w,0).get('[data-testid=checkin-reward-error]').text()).toContain('impossibleMean')
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([2.7,4.8,6,8.1])
    save.mockRejectedValueOnce({message:'unachievable average',metadata:{field:'reward_policy.base_mean'}})
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(w.get('[data-testid=checkin-save-error]').text()).toContain('reward_policy.base_mean')
    expect((row(w,0).get('[data-testid=checkin-reward-mean]').element as HTMLInputElement).valueAsNumber).toBe(.09)
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([2.7,4.8,6,8.1])
    // The failed full save must not replace the persisted snapshot.
    await w.get('[data-testid=checkin-newcomer-captcha-toggle] button').trigger('click');await flushPromises()
    expect(save).toHaveBeenLastCalledWith({...settings,enabled:true,veteran_threshold:5,newcomer_captcha:false},'r1')
    expect((row(w,0).get('[data-testid=checkin-reward-mean]').element as HTMLInputElement).valueAsNumber).toBe(.09)
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('0.13')
    await field(w,'veteran_threshold').setValue('100')
    expect(w.get('[data-testid=checkin-reward-error]').text()).toContain('admin.checkin.rewardPolicy.thresholdOrder')
    expect(w.findAll('[data-testid^="checkin-reward-row-"]')).toHaveLength(4)
    await w.get('[data-testid=checkin-reward-enabled]').setValue(false)
    expect(w.get('[data-testid=checkin-reward-uniform-mean]').text()).toBe('0.25')
    expect(w.get('[data-testid=checkin-reward-uniform-30]').text()).toBe('7.50')
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save.mock.calls.at(-1)?.[0].reward_policy).toEqual({...recommended.reward_policy,enabled:false})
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
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([3.9,4.8,6,12.3])
    await field(w,'veteran_max').setValue('0.05')
    expect(w.get('[data-testid=checkin-reward-error]').text()).toContain('invalidRange')
    expect([0,1,2,3].map(i=>expected30(w,i))).toEqual([3.9,4.8,6,12.3])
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
      expect([1,2,3].map(i=>expected30(w,i))).toEqual([4.8,6,8.1])
    }
    await mean.setValue('0.13')
    expect(w.find('[data-testid=checkin-reward-error]').exists()).toBe(false)
    expect(expected30(w,0)).toBe(3.9)
  })
  it('edits the 30-day target in exact whole-cent increments without rounding or auto-saving',async()=>{
    const w=await open(5)
    await w.get('[data-testid=checkin-reward-preset]').trigger('click')
    const expected=row(w,2).get('[data-testid=checkin-reward-expected-30]')
    const mean=row(w,2).get('[data-testid=checkin-reward-mean]').element as HTMLInputElement
    await expected.setValue('6.60')
    expect(mean.valueAsNumber).toBe(.22)
    expect(expected30(w,2)).toBe(6.6)
    await expected.setValue('6.61')
    expect(mean.valueAsNumber).toBe(.22)
    expect(expected30(w,2)).toBe(6.6)
    expect(row(w,2).text()).toContain('invalidExpected30')
    expect(save).not.toHaveBeenCalled()
    await row(w,2).get('[data-testid=checkin-reward-mean]').setValue('0.23')
    expect(expected30(w,2)).toBe(6.9)
    expect(row(w,2).text()).not.toContain('invalidExpected30')
    await w.get('[data-testid=checkin-save]').trigger('click');await flushPromises()
    expect(save.mock.calls.at(-1)?.[0].reward_policy.tiers[1].mean).toBe(.23)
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
    await row(w,0).get('[data-testid=checkin-reward-mean]').setValue('0.10')
    expect(expected30(w,0)).toBe(3.00)
    await w.get('[data-testid=checkin-reward-add-tier]').trigger('click')
    expect(w.findAll('[data-testid^="checkin-reward-row-"]')).toHaveLength(5)
    await row(w,4).get('[data-testid=checkin-reward-remove-tier]').trigger('click')
    expect(w.findAll('[data-testid^="checkin-reward-row-"]')).toHaveLength(4)
    expect(save).not.toHaveBeenCalled()
    expect(recommended.reward_policy.base_mean).toBe(.13)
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
