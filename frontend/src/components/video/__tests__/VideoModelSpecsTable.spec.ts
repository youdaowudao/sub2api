import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import type { AdminVideoCatalogGroup, VideoCatalogModel, VideoSettingsSource, VideoSuccessSource } from '@/api/videoModels'
import VideoModelSpecsTable from '../VideoModelSpecsTable.vue'
import type { ChannelModelPricing } from '@/api/admin/channels'

const auth=reactive({user:{id:1},isAuthenticated:true,isLoggingOut:false,logoutVersion:0,token:'synthetic'})
vi.mock('@/stores/auth',()=>({useAuthStore:()=>auth}))
const app=reactive({cachedPublicSettings:{quick_import_image_group_id:0} as {quick_import_image_group_id?:number}|null,fetchPublicSettings:vi.fn()})
vi.mock('@/stores/app',()=>({useAppStore:()=>app}))
const api=vi.hoisted(()=>({user:vi.fn(),admin:vi.fn(),saveGroup:vi.fn(),saveSpec:vi.fn(),repairAccounts:vi.fn(),getSource:vi.fn(),refreshSource:vi.fn()}))
vi.mock('@/api/videoModels',()=>({videoModelsAPI:api}))
const settings=vi.hoisted(()=>({updateVideoPriceWarning:vi.fn()}))
vi.mock('@/api/admin/settings',()=>settings)
vi.mock('@/composables/useClipboard',()=>({useClipboard:()=>({copyToClipboard:vi.fn()})}))
vi.mock('vue-i18n',async(importOriginal)=>({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n:()=>({t:(key:string,args?:Record<string,unknown>)=>{
   if(key==='videoSpecs.refCost'||key==='videoSpecs.refPlus')return key+' '+args?.amount
   if(key==='videoSpecs.profitSplit')return key+' '+args?.base+' '+args?.ref
   if(key==='videoSpecs.orderMargin')return key+' '+args?.value
   return key
  }})
}))
enableAutoUnmount(afterEach)

const group={id:7,name:'Group seven',status:'active',sort_order:1}
const fixture=(id:string,rank:number):VideoCatalogModel=>({
  id, video:{protocol:'openai_video_relay',operations:['create'],max_create_body_bytes:1024,
    presentation:{note:'Recommended '+id,rank},
    combinations:[{resolution:'720p',seconds:{min:5,max:10},references:{max_images:0,max_audios:2,min_videos:0},price:{amount:0.53,unit:'per_output_second'}}]},
})
const groupFixture=():AdminVideoCatalogGroup=>({price_warning_margin_percent:50,model_costs:{},issues:[],...group,models:[fixture('video-a',1),fixture('video-b',2)],enabled:true,
 updated_at:'2026-12-02T04:00:00Z',rate_multiplier:1,video_rate_independent:false,price_cards:[],
 presentation:{'video-a':{note:'Recommended video-a',rank:1},'video-b':{rank:2}}})
const button=(wrapper:ReturnType<typeof mount>,label:string)=>wrapper.findAll('button').find(b=>b.text()===label||b.attributes('aria-label')===label)!
beforeEach(()=>{
  vi.clearAllMocks()
  localStorage.removeItem('admin-video-model-group:1');localStorage.removeItem('admin-video-model-group:2')
  app.cachedPublicSettings={quick_import_image_group_id:0}
  app.fetchPublicSettings.mockReset().mockResolvedValue({quick_import_image_group_id:0})
  auth.user.id=1;auth.logoutVersion=0;auth.isAuthenticated=true;auth.isLoggingOut=false
  localStorage.setItem('auth_token','fixture.'+btoa(JSON.stringify({user_id:1,sid:'fixture-session'}))+'.synthetic')
  api.user.mockResolvedValue({groups:[{...group,models:[fixture('video-a',1)]},{...group,id:8,name:'Group eight',models:[fixture('video-c',1)]}]})
  api.admin.mockReset().mockResolvedValue({groups:[group],selected:groupFixture()})
  api.saveGroup.mockResolvedValue({id:7,updated_at:'2026-12-02T04:01:00Z',video_presentation:{'video-a':{note:'Updated',rank:1},'video-b':{rank:2}}})
})
describe('VideoModelSpecsTable',()=>{
  it('asks for verification after interrupted writes and retains the draft without retrying',async()=>{
    const g=groupFixture(),key='720p/5/10/false/per_output_second/'
    g.models[0].official_slots=[{combination_index:0,key}]
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    api.saveGroup.mockRejectedValueOnce({status:0,message:'Network error'})
    const wrapper=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true}}})
    await flushPromises()
    await openManagement(wrapper,'videoSpecs.tabOfficial')
    const amount='[data-testid="video-official-amount"]'
    await wrapper.get(amount).setValue('1')

    await wrapper.get('#video-official-form').trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('videoSpecs.saveInterrupted')
    expect((wrapper.get(amount).element as HTMLInputElement).value).toBe('1')
    expect(api.saveGroup).toHaveBeenCalledTimes(1)
  })
  it('marks supply changes and locks editing if a sale confirmation cannot reload the catalog',async()=>{
    const g=groupFixture()
    g.presentation!['video-a'].success={manual:[],supply:'a'.repeat(64)}
    g.models[0].supply='b'.repeat(64)
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    const wrapper=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true}}})
    await flushPromises()
    expect(wrapper.text()).toContain('videoSpecs.changedSupplyEmpty')
    await button(wrapper,'videoSpecs.pause').trigger('click')
    api.admin.mockResolvedValueOnce({groups:[group],selected:{...g,updated_at:'2026-12-02T04:01:00Z',models:[],video_catalog:'temporarily_unavailable'}})
    await wrapper.findAll('button').filter(b=>b.text()==='videoSpecs.pause').at(-1)!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('videoSpecs.savedUnconfirmed')
    expect(wrapper.text()).not.toContain('videoSpecs.saved ')
    expect(api.saveGroup).toHaveBeenCalledTimes(1)
  })
  it('only pauses after confirmation, then shows the refreshed paused list outside pending',async()=>{
    const wrapper=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true}}})
    await flushPromises()
    await button(wrapper,'videoSpecs.pause').trigger('click')
    expect(api.saveGroup).not.toHaveBeenCalled()
    const updated=groupFixture()
    updated.models.shift()
    updated.updated_at='2026-12-02T04:01:00Z'
    updated.presentation!['video-a'].paused=true
    api.admin.mockResolvedValueOnce({groups:[group],selected:updated})
    await wrapper.findAll('button').filter(b=>b.text()==='videoSpecs.pause').at(-1)!.trigger('click')
    await flushPromises()
    expect(api.saveGroup).toHaveBeenCalledWith(7,{expected_updated_at:'2026-12-02T04:00:00Z',video_sale_patch:{model:'video-a',action:'pause'}},expect.anything())
    expect(wrapper.get('[data-check="paused"] .vm-stat-n').text()).toBe('1')
    expect(wrapper.get('[data-check="config"] .vm-stat-n').text()).toBe('0')
    expect(button(wrapper,'videoSpecs.resume')).toBeTruthy()
    await button(wrapper,'videoSpecs.delist').trigger('click')
    expect(api.saveGroup).toHaveBeenCalledTimes(1)
  })
  it('lets an open sale confirmation complete when an upstream refresh finishes', async () => {
    const site = {host:'upstream.example.test',metric:'success',secret_configured:false} as const
    const initial: VideoSuccessSource = {statistics_url:'',enabled:true,video_stats_sources:[site]}
    let finishRefresh!: (value: VideoSuccessSource) => void
    api.getSource.mockResolvedValueOnce(initial)
    api.refreshSource.mockReturnValueOnce(new Promise(resolve => { finishRefresh = resolve }))
    const wrapper = mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true}}})
    await flushPromises()
    await wrapper.get('[data-test="success-settings"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-test="refresh-stats-site"]').trigger('click')
    await button(wrapper,'videoSpecs.pause').trigger('click')
    finishRefresh({...initial,video_stats_sources:[{...site,last_at:'2026-12-15T01:00:00Z',last_result:'success'}]})
    await flushPromises()
    expect(api.admin).toHaveBeenCalledTimes(1)
    const updated = groupFixture()
    updated.updated_at='2026-12-02T04:01:00Z'
    updated.models.shift()
    updated.presentation!['video-a'].paused=true
    api.admin.mockResolvedValueOnce({groups:[group],selected:updated})
    await wrapper.findAll('button').filter(b=>b.text()==='videoSpecs.pause').at(-1)!.trigger('click')
    await flushPromises()
    expect(api.saveGroup).toHaveBeenCalledWith(7,{expected_updated_at:'2026-12-02T04:00:00Z',video_sale_patch:{model:'video-a',action:'pause'}},expect.anything())
    expect(wrapper.get('[data-check="paused"] .vm-stat-n').text()).toBe('1')
    expect(api.admin).toHaveBeenCalledTimes(2)
  })
  it('places one availability notice above each sale table, never in pending items',async()=>{
    for(const admin of [false,true]){
      const wrapper=mount(VideoModelSpecsTable,{props:{admin},global:{stubs:{Teleport:true}}})
      await flushPromises()
      const notice=admin?'videoSpecs.adminSaleNotice':'videoSpecs.saleNotice'
      expect(wrapper.text().split(notice)).toHaveLength(2)
      const table=wrapper.get('.vm-tablewrap')
      expect(table.element.previousElementSibling?.textContent).toBe(notice)
      if(admin){
        await wrapper.findAll('[role="tab"]').find(b=>b.text().includes('videoSpecs.tabPending'))!.trigger('click')
        expect(wrapper.text()).not.toContain(notice)
      }
      wrapper.unmount()
    }
  })
  it('shows only fresh upstream data, distinguishes acceptance and clears on expiry',async()=>{
    vi.useFakeTimers({toFake:['Date','setTimeout','clearTimeout']})
    try{
      const model=fixture('video-a',1)
      const now=Date.now()
      const time=(offset:number)=>new Date(now+offset).toISOString()
      const row=model.video.combinations[0]
      row.upstream_success={scope:'model',kind:'accepted',percent:92,start:time(-604800000),end:time(0),updated_at:time(0),expires_at:time(1000)}
      model.video.combinations.push({...row,resolution:'480p',upstream_success:{...row.upstream_success,kind:'success',percent:76.42}})
      model.video.combinations.push({...row,resolution:'1080p',upstream_success:{...row.upstream_success,kind:'output',scope:'spec',percent:0,successes:0,requests:3}})
      api.user.mockResolvedValue({groups:[{...group,models:[model]}]})
      const wrapper=mount(VideoModelSpecsTable)
      await flushPromises()
      expect(wrapper.text()).toContain('92%')
      expect(wrapper.text()).toContain('videoSpecs.acceptedRate')
      expect(wrapper.text()).toContain('videoSpecs.successRate 76.42%')
      expect(wrapper.text()).toContain('videoSpecs.outputRate')
      expect(wrapper.text()).toContain('videoSpecs.modelRate')
      expect(wrapper.text()).not.toContain('videoSpecs.noSamples')
      expect(wrapper.text()).toContain('0 / 3')
      await vi.advanceTimersByTimeAsync(1001)
      expect(wrapper.text()).not.toContain('92%')
      expect(wrapper.text()).toContain('videoSpecs.noStats')
      expect(api.user).toHaveBeenCalledTimes(1)
      wrapper.unmount()
    }finally{vi.useRealTimers()}
  })
  it('hides counts in the customer preview while keeping them in the admin table', async () => {
    const selected = groupFixture()
    const combination = selected.models[0].video.combinations[0]
    const now = Date.now()
    const time = (offset: number) => new Date(now + offset).toISOString()
    combination.upstream_success = { scope: 'model', kind: 'output', percent: 0,
      successes: 0, requests: 12, start: time(-604800000), end: time(0), updated_at: time(0), expires_at: time(60000) }
    api.admin.mockResolvedValue({groups:[group], selected})
    const wrapper = mount(VideoModelSpecsTable, {props:{admin:true},global:{stubs:{Teleport:true}}})
    await flushPromises()
    expect(wrapper.text()).toContain('0 / 12')
    await button(wrapper, 'videoSpecs.previewButton').trigger('click')
    const preview = wrapper.get('[role="dialog"]')
    expect(preview.text()).toContain('0%')
    expect(preview.text()).not.toContain('0 / 12')
    expect(wrapper.text()).toContain('0 / 12')
  })
  it('saves manual statistics by model and supply with the current version',async()=>{
    const selected=groupFixture(), model=selected.models[0]
    model.supply='a'.repeat(64)
    model.success_scopes=['720p/5-10/false']
    api.admin.mockResolvedValue({groups:[group],selected})
    const wrapper=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true}}})
    await flushPromises()
    await openManagement(wrapper,'videoSpecs.tabSuccess')
    await button(wrapper,'videoSpecs.addStats').trigger('click')
    const form=wrapper.get('#video-success-form')
    expect(form.find('[data-test="real-only"]').exists()).toBe(false)
    await form.get('input[data-test="percent"]').setValue(92)
    await form.trigger('submit')
    await flushPromises()
    expect(api.saveGroup).toHaveBeenCalledWith(7,{expected_updated_at:'2026-12-02T04:00:00Z',video_presentation_patch:{success:{'video-a':{supply:model.supply,manual:[expect.objectContaining({scope:'model',percent:92})]}}}},expect.anything())
    expect(api.saveGroup.mock.calls[0][1].video_presentation_patch.success['video-a'].manual[0]).not.toHaveProperty('real_only')
    expect(api.admin).toHaveBeenCalledTimes(1)
  })
  it('renders actual model ID, known zero, note and selling price; switches user groups locally',async()=>{
    const wrapper=mount(VideoModelSpecsTable,{global:{stubs:{Teleport:true}}})
    await flushPromises()
    expect(wrapper.text()).toContain('video-a')
    expect(wrapper.text()).toContain('Recommended video-a')
    await wrapper.get('[aria-label="videoSpecs.details"]').trigger('click')
    expect(wrapper.text()).toContain('videoSpecs.images: 0')
    expect(wrapper.text()).toContain('¥0.53')
    expect(wrapper.text()).not.toContain('videoSpecs.editPrice')
    expect(wrapper.find('[data-test="col-reorder"]').exists()).toBe(false)
    await wrapper.get('[data-testid="video-catalog-group"]').setValue('8')
    expect(wrapper.text()).toContain('video-c')
    expect(api.user).toHaveBeenCalledTimes(1)
    expect(api.admin).not.toHaveBeenCalled()
  })
  it('renders an additional reference charge without treating a zero reference price as absent',async()=>{
    const model=fixture('dynamic-video',1)
    model.video!.combinations[0].price.reference_billing_mode='reference_seconds'
    model.video!.combinations[0].price.reference_price_per_second=0
    api.user.mockResolvedValue({groups:[{...group,models:[model]}]})
    const wrapper=mount(VideoModelSpecsTable,{global:{stubs:{Teleport:true}}})
    await flushPromises()
    expect(wrapper.text()).toContain('¥0.53')
    expect(wrapper.text()).toContain('videoSpecs.refPlus')
    expect(wrapper.text()).toContain('videoSpecs.refHold')
  })
  it('keeps each official price and discount with its resolution and discrete duration',async()=>{
    const model=fixture('video-a',1), first=model.video.combinations[0]
    first.seconds={values:[5,10]}
    model.video.combinations.push({...first,resolution:'480p'})
    model.official_comparisons=[
      {combination_index:0,seconds:5,amount:2.65,discount:2},
      {combination_index:0,seconds:10,amount:1.06},
      {combination_index:1,seconds:5,amount:5.3,discount:1},
    ]
    api.user.mockResolvedValueOnce({groups:[{...group,models:[model]}]})
    const wrapper=mount(VideoModelSpecsTable,{global:{stubs:{Teleport:true}}})
    await flushPromises()
    expect(wrapper.findAll('.vm-row')).toHaveLength(1)
    const lines=wrapper.findAll('.vm-quote')
    expect(lines).toHaveLength(4)
    expect(lines[0].text()).toContain('480P')
    expect(lines[0].find('.vm-official-fold').exists()).toBe(true)
    expect(lines[1].text()).toContain('videoSpecs.officialUnavailable')
    expect(lines[2].text()).toContain('720P')
    expect(lines[2].find('.vm-official-fold').exists()).toBe(true)
    expect(lines[3].find('.vm-official').exists()).toBe(true)
    expect(lines[3].find('.vm-official-fold').exists()).toBe(false)
  })
  it('saves the official amount and calculates the discount, reopens their saved values and clears only the chosen tier', async()=>{
    const g=groupFixture(), key='720p/5/10/false/per_output_second/'
    g.models[0].official_slots=[{combination_index:0,key}]
    g.models[0].video.combinations[0].price.amount=.21
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    const values={amount:.4}
    api.saveGroup.mockResolvedValueOnce({id:7,updated_at:'2026-12-02T04:01:00Z',video_presentation:{
      'video-a':{note:'Recommended video-a',rank:1,official_comparisons:{[key]:values}},'video-b':{rank:2},
    }})
    const wrapper=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true,VueDraggable:{template:'<div><slot /></div>'}}}})
    await flushPromises()
    await openManagement(wrapper,'videoSpecs.tabOfficial')
    const amount='[data-testid="video-official-amount"]',discount='[data-testid="video-official-discount"]'
    await wrapper.get(amount).setValue('.')
    expect((wrapper.get(amount).element as HTMLInputElement).value).toBe('.')
    await wrapper.get(amount).setValue('.4')
    expect(wrapper.get('button[form="video-official-form"]').attributes('disabled')).toBeUndefined()
    expect((wrapper.get(discount).element as HTMLInputElement).readOnly).toBe(true)
    expect(wrapper.text()).not.toContain('videoSpecs.officialMismatch')
    await wrapper.get('#video-official-form').trigger('submit')
    await flushPromises()
    expect(api.saveGroup).toHaveBeenNthCalledWith(1,7,{expected_updated_at:'2026-12-02T04:00:00Z',video_presentation_patch:{official_comparisons:{'video-a':{[key]:values}}}},expect.any(Object))
    await openManagement(wrapper,'videoSpecs.tabOfficial')
    expect((wrapper.get(amount).element as HTMLInputElement).value).toBe('0.4')
    expect((wrapper.get(discount).element as HTMLInputElement).value).toBe('5.3')
    await button(wrapper,'videoSpecs.officialClear').trigger('click')
    await wrapper.get('#video-official-form').trigger('submit')
    expect(api.saveGroup).toHaveBeenNthCalledWith(2,7,{expected_updated_at:'2026-12-02T04:01:00Z',video_presentation_patch:{official_comparisons:{'video-a':{[key]:null}}}},expect.any(Object))
    expect(api.admin).toHaveBeenCalledTimes(1)
  })
  it('saves a management note in the same group without reloading catalog',async()=>{
    const wrapper=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true,VueDraggable:{template:'<div><slot /></div>'}}}})
    await flushPromises()
    await button(wrapper,'videoSpecs.manage').trigger('click')
    await button(wrapper,'videoSpecs.tabNote').trigger('click')
    await wrapper.get('textarea').setValue('Updated')
    await wrapper.get('[role="dialog"]').findAll('button').find(b=>b.text()==='common.save')!.trigger('click')
    await flushPromises()
    expect(api.saveGroup).toHaveBeenCalledWith(7,{expected_updated_at:'2026-12-02T04:00:00Z',video_presentation_patch:{notes:{'video-a':'Updated'}}},expect.objectContaining({sessionGuard:expect.any(Function)}))
    await button(wrapper,'videoSpecs.manage').trigger('click')
    await button(wrapper,'videoSpecs.tabNote').trigger('click')
    expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe('Updated')
    expect(api.admin).toHaveBeenCalledTimes(1)
    expect(api.saveSpec).not.toHaveBeenCalled()
  })
  it('reorders in a draft and saves once',async()=>{
    const wrapper=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true,VueDraggable:{template:'<div><slot /></div>'}}}})
    await flushPromises()
    await button(wrapper,'videoSpecs.sort').trigger('click')
    await wrapper.findAll('[aria-label="videoSpecs.down"]')[0].trigger('click')
    expect(api.saveGroup).not.toHaveBeenCalled()
    await button(wrapper,'videoSpecs.saveOrder').trigger('click')
    await flushPromises()
    expect(api.saveGroup).toHaveBeenCalledWith(7,{expected_updated_at:'2026-12-02T04:00:00Z',video_presentation_patch:{order:['video-b','video-a']}},expect.objectContaining({sessionGuard:expect.any(Function)}))
    expect(api.admin).toHaveBeenCalledTimes(1)
  })
})

const sourceFixture=(revision='revision-one'):VideoSettingsSource=>({
  account_id:42,name:'source account',status:'active',base_model:'provider-base',group_ids:[7],
  videos_configured:true,has_settings_object:true,has_valid_route:true,spec_state:'valid',expected_revision:revision,
  defaults:{resolutions:['720p'],min_seconds:5,max_seconds:10,default_seconds:5},
  overrides:{'provider-base':{resolutions:['720p']}},
})
const priceFixture:ChannelModelPricing={id:9,platform:'openai',models:['video-a','video-b'],billing_mode:'video',
  input_price:null,output_price:null,cache_write_price:null,cache_read_price:null,image_input_price:null,image_output_price:null,per_request_price:null,
  time_pricing:null,intervals:[],video_rules:[{resolution:'720p',min_seconds:5,max_seconds:10,price:0.53,unit:'per_second',has_reference_video:false}]}
function configuredGroup(revision='revision-one'){
  const g=groupFixture()
  g.price_cards=[priceFixture]
  g.models[0].source={price_card_index:0,accounts:[sourceFixture(revision)]}
  return g
}
function renderAdmin(){
  return mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{
    Teleport:true,BaseDialog:{props:['show'],template:'<div v-if="show" role="dialog"><slot /><slot name="footer" /></div>'},
    VueDraggable:{template:'<div><slot /></div>'}
  }}})
}
describe('admin video group preference',()=>{
  const preferenceKey='admin-video-model-group:1'
  const groupRefs=[group,{...group,id:8,name:'Image group'},{...group,id:9,name:'Other video group'}]
  const response=(id=7)=>({groups:groupRefs,selected:{...groupFixture(),...groupRefs.find(g=>g.id===id)!}})
  const requestedGroups=()=>api.admin.mock.calls.map(([id])=>id)
  const selectedGroup=(w:ReturnType<typeof mount>)=>(w.get('[data-testid="video-catalog-group"]').element as HTMLSelectElement).value
  beforeEach(()=>{
    app.cachedPublicSettings={quick_import_image_group_id:8}
    api.admin.mockImplementation(async(id?:number)=>response(id))
  })
  it('opens the configured image group directly without loading the first group or saving an automatic choice',async()=>{
    const w=renderAdmin();await flushPromises()
    expect(requestedGroups()).toEqual([8]);expect(selectedGroup(w)).toBe('8')
    expect(app.fetchPublicSettings).not.toHaveBeenCalled();expect(localStorage.getItem(preferenceKey)).toBeNull()
  })
  it('follows a changed site default when the administrator has not made a manual choice',async()=>{
    const w=renderAdmin();await flushPromises();w.unmount()
    app.cachedPublicSettings={quick_import_image_group_id:9}
    const again=renderAdmin();await flushPromises()
    expect(selectedGroup(again)).toBe('9');expect(requestedGroups()).toEqual([8,9])
    expect(localStorage.getItem(preferenceKey)).toBeNull()
  })
  it('remembers a successful manual selection across refresh and remount',async()=>{
    const w=renderAdmin();await flushPromises()
    await w.get('[data-testid="video-catalog-group"]').setValue('9');await flushPromises()
    expect(localStorage.getItem(preferenceKey)).toBe('9')
    await button(w,'common.refresh').trigger('click');await flushPromises()
    expect(selectedGroup(w)).toBe('9');w.unmount()
    const again=renderAdmin();await flushPromises()
    expect(selectedGroup(again)).toBe('9');expect(requestedGroups()).toEqual([8,9,9,9])
  })
  it('keeps preferences separate for each administrator',async()=>{
    localStorage.setItem(preferenceKey,'9')
    const w=renderAdmin();await flushPromises();expect(selectedGroup(w)).toBe('9');w.unmount()
    auth.user.id=2
    localStorage.setItem('auth_token','fixture.'+btoa(JSON.stringify({user_id:2,sid:'fixture-session-two'}))+'.synthetic')
    const other=renderAdmin();await flushPromises()
    expect(selectedGroup(other)).toBe('8');expect(requestedGroups()).toEqual([9,8])
    expect(localStorage.getItem(preferenceKey)).toBe('9')
  })
  it('removes a deleted remembered group and falls back to the configured group',async()=>{
    localStorage.setItem(preferenceKey,'9')
    api.admin.mockRejectedValueOnce({status:404,code:404,reason:'GROUP_NOT_FOUND'})
    const w=renderAdmin();await flushPromises()
    expect(selectedGroup(w)).toBe('8');expect(requestedGroups()).toEqual([9,8])
    expect(localStorage.getItem(preferenceKey)).toBeNull();expect(w.text()).not.toContain('videoSpecs.loadFailed')
  })
  it('bounds fallback to the original default when both preferred groups have disappeared',async()=>{
    localStorage.setItem(preferenceKey,'9')
    api.admin.mockRejectedValueOnce({status:404,code:404,reason:'GROUP_NOT_FOUND'}).mockRejectedValueOnce({status:404,code:404,reason:'GROUP_NOT_FOUND'})
    const w=renderAdmin();await flushPromises()
    expect(requestedGroups()).toEqual([9,8,undefined]);expect(selectedGroup(w)).toBe('7')
  })
  it('does not retry the same missing remembered and configured group twice',async()=>{
    localStorage.setItem(preferenceKey,'8')
    api.admin.mockRejectedValueOnce({status:404,code:404,reason:'GROUP_NOT_FOUND'})
    const w=renderAdmin();await flushPromises()
    expect(requestedGroups()).toEqual([8,undefined]);expect(selectedGroup(w)).toBe('7')
  })
  it.each([{status:0,code:'ERR_NETWORK'},{status:403,code:403,reason:'FORBIDDEN'},{status:500,code:500,reason:'SERVER_ERROR'},{status:404,code:404,reason:'OTHER_NOT_FOUND'}])('does not fall back or erase preferences on $code',async(error)=>{
    localStorage.setItem(preferenceKey,'9');api.admin.mockRejectedValueOnce(error)
    const w=renderAdmin();await flushPromises()
    expect(requestedGroups()).toEqual([9]);expect(localStorage.getItem(preferenceKey)).toBe('9')
    expect(w.text()).toContain(error.status===403?'videoSpecs.forbidden':'videoSpecs.loadFailed')
  })
  it('does not remember a failed manual change or silently choose a different group',async()=>{
    localStorage.setItem(preferenceKey,'8')
    const w=renderAdmin();await flushPromises()
    api.admin.mockRejectedValueOnce({status:404,code:404,reason:'GROUP_NOT_FOUND'})
    await w.get('[data-testid="video-catalog-group"]').setValue('9');await flushPromises()
    expect(requestedGroups()).toEqual([8,9]);expect(localStorage.getItem(preferenceKey)).toBe('8')
    expect(w.text()).toContain('videoSpecs.loadFailed')
  })
  it('waits for the existing public settings loader when the cache is not ready',async()=>{
    app.cachedPublicSettings=null
    let finish!:(value:{quick_import_image_group_id:number})=>void
    app.fetchPublicSettings.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}))
    const w=renderAdmin();await flushPromises();expect(api.admin).not.toHaveBeenCalled()
    finish({quick_import_image_group_id:8});await flushPromises()
    expect(requestedGroups()).toEqual([8]);expect(selectedGroup(w)).toBe('8')
  })
  it('does not start a catalog request after leaving while public settings are loading',async()=>{
    app.cachedPublicSettings=null
    let finish!:(value:{quick_import_image_group_id:number})=>void
    app.fetchPublicSettings.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}))
    const w=renderAdmin();await flushPromises();w.unmount()
    finish({quick_import_image_group_id:8});await flushPromises()
    expect(api.admin).not.toHaveBeenCalled();expect(localStorage.getItem(preferenceKey)).toBeNull()
  })
  it('stops missing-group fallback at the unmount microtask boundary',async()=>{
    localStorage.setItem(preferenceKey,'9');app.cachedPublicSettings=null
    let fail!:(reason:unknown)=>void
    api.admin.mockImplementationOnce(()=>new Promise((_resolve,reject)=>{fail=reject}))
    const w=renderAdmin();await flushPromises()
    fail({status:404,code:404,reason:'GROUP_NOT_FOUND'})
    queueMicrotask(()=>w.unmount());await flushPromises()
    expect(localStorage.getItem(preferenceKey)).toBe('9')
    expect(app.fetchPublicSettings).not.toHaveBeenCalled();expect(requestedGroups()).toEqual([9])
  })
  it('does not save a selection at the unmount microtask boundary',async()=>{
    const w=mount(VideoModelSpecsTable,{props:{admin:true},attrs:{onVnodeUpdated:()=>{
      const select=w.get('[data-testid="video-catalog-group"]').element as HTMLSelectElement
      if(select.value==='9'&&!select.disabled)w.unmount()
    }},global:{stubs:{Teleport:true,VueDraggable:{template:'<div><slot /></div>'}}}})
    await flushPromises()
    let finish!:(value:ReturnType<typeof response>)=>void
    api.admin.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}))
    await w.get('[data-testid="video-catalog-group"]').setValue('9')
    finish(response(9));await flushPromises()
    expect(localStorage.getItem(preferenceKey)).toBeNull()
  })
  it.each(['broken','-1','1.5','9007199254740992'])('ignores invalid saved group %s',async(value)=>{
    localStorage.setItem(preferenceKey,value)
    const w=renderAdmin();await flushPromises()
    expect(requestedGroups()).toEqual([8]);expect(selectedGroup(w)).toBe('8')
  })
  it.each([0,-1])('retains the original default when the image group setting is %s',async(id)=>{
    app.cachedPublicSettings={quick_import_image_group_id:id}
    const w=renderAdmin();await flushPromises()
    expect(requestedGroups()).toEqual([undefined]);expect(selectedGroup(w)).toBe('7')
  })
  it('still loads and switches when browser preference storage is unavailable',async()=>{
    const originalGet=localStorage.getItem.bind(localStorage),originalSet=localStorage.setItem.bind(localStorage)
    const get=vi.spyOn(localStorage,'getItem').mockImplementation(key=>{
      if(key===preferenceKey)throw new Error('Storage unavailable')
      return originalGet(key)
    })
    const set=vi.spyOn(localStorage,'setItem').mockImplementation((key,value)=>{
      if(key===preferenceKey)throw new Error('Storage unavailable')
      originalSet(key,value)
    })
    try{
      const w=renderAdmin();await flushPromises()
      await w.get('[data-testid="video-catalog-group"]').setValue('9');await flushPromises()
      expect(requestedGroups()).toEqual([8,9]);expect(selectedGroup(w)).toBe('9')
      expect(w.text()).not.toContain('videoSpecs.loadFailed')
    }finally{get.mockRestore();set.mockRestore()}
  })
  it('does not persist a manual selection after the administrator changes during loading',async()=>{
    const w=renderAdmin();await flushPromises()
    let finish!:(value:ReturnType<typeof response>)=>void
    api.admin.mockImplementationOnce(()=>new Promise(resolve=>{finish=resolve}))
    await w.get('[data-testid="video-catalog-group"]').setValue('9')
    auth.user.id=2;await flushPromises();finish(response(9));await flushPromises()
    expect(localStorage.getItem(preferenceKey)).toBeNull();expect(localStorage.getItem('admin-video-model-group:2')).toBeNull()
    expect(w.text()).toContain('videoSpecs.identityChanged')
  })
  it('leaves the user catalog independent of administrator preferences and site default',async()=>{
    localStorage.setItem(preferenceKey,'9')
    const w=mount(VideoModelSpecsTable);await flushPromises()
    expect(selectedGroup(w)).toBe('7');expect(api.admin).not.toHaveBeenCalled()
    expect(app.fetchPublicSettings).not.toHaveBeenCalled()
  })
})
describe('real video configuration editor',()=>{
  it('edits the selected actual price card, strips metadata, retains draft on error and refreshes once on success',async()=>{
    const g=configuredGroup()
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    const updated=configuredGroup();updated.updated_at='2026-12-02T04:01:00Z'
    api.admin.mockResolvedValueOnce({groups:[group],selected:updated})
    api.saveGroup.mockRejectedValueOnce({message:'Conflict, retry',status:409})
    const wrapper=renderAdmin();await flushPromises()
    await button(wrapper,'videoSpecs.manage').trigger('click')
    const form=wrapper.get('#video-price-form')
    expect(form.find('[data-testid="reasoning-effort-multipliers"]').exists()).toBe(false)
    expect(form.text()).not.toContain('costRules')
    const fields=form.findAll('[data-testid="video-price-rules"] input[type="number"]')
    expect(fields).toHaveLength(3)
    await fields[2].setValue('0.8')
    await form.trigger('submit');await flushPromises()
    expect(form.text()).toContain('Conflict, retry')
    expect((fields[2].element as HTMLInputElement).value).toBe('0.8')
    expect(api.admin).toHaveBeenCalledTimes(1)
    let resolve!: (value:unknown)=>void
    api.saveGroup.mockImplementationOnce(()=>new Promise(r=>{resolve=r}))
    await form.trigger('submit');await flushPromises()
    expect(form.get('fieldset').attributes('disabled')).toBeDefined()
    resolve({id:7,updated_at:'2026-12-02T04:01:00Z'});await flushPromises()
    const body=api.saveGroup.mock.calls[1][1]
    expect(body.expected_updated_at).toBe(g.updated_at)
    expect(body.model_pricing_patch.upsert[0]).toMatchObject({models:['video-a'],platform:'openai',billing_mode:'video',video_rules:[{price:0.8}]})
    expect(body.model_pricing_patch.upsert[0]).not.toHaveProperty('id')
    expect(api.admin).toHaveBeenCalledTimes(2)
    expect(wrapper.find('#video-price-form').exists()).toBe(false)
  })
  it('uses the selected actual mapped model and keeps stale refresh from reopening old spec',async()=>{
    const g=configuredGroup()
    api.admin.mockResolvedValue({groups:[group],selected:g})
    api.saveSpec.mockResolvedValue({account_id:42,updated_at:'2026-12-02T04:01:00Z',current_spec:{resolutions:['1080p']},expected_revision:'revision-two'})
    const wrapper=renderAdmin();await flushPromises()
    await button(wrapper,'videoSpecs.manage').trigger('click')
    await button(wrapper,'videoSpecs.tabSpec').trigger('click')
    const form=wrapper.get('#video-spec-form')
    expect(form.text()).not.toContain('costRules')
    expect(form.find('[data-testid="video-timing-values"]').exists()).toBe(false)
    const input=form.findAll('input').find(i=>(i.element as HTMLInputElement).value==='720p')!
    await input.setValue('1080p');await input.trigger('change')
    const confirm=vi.spyOn(window,'confirm').mockReturnValue(false)
    await form.get('[data-testid="video-spec-target"]').setValue('defaults')
    expect((form.get('[data-testid="video-spec-target"]').element as HTMLSelectElement).value).toBe('override')
    expect((input.element as HTMLInputElement).value).toBe('1080p')
    confirm.mockRestore()
    await form.trigger('submit');await flushPromises();expect(api.saveSpec).not.toHaveBeenCalled();await button(wrapper,'videoSpecs.backToEdit').trigger('click');await flushPromises();expect(api.saveSpec).not.toHaveBeenCalled();await form.trigger('submit');await flushPromises();await button(wrapper,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
    expect(api.saveSpec).toHaveBeenCalledWith(42,{group_id:7,expected_group_ids:[7],target:'override',base_model:'provider-base',expected_revision:'revision-one',spec:{resolutions:['1080p']}},expect.objectContaining({sessionGuard:expect.any(Function)}))
    expect(api.admin).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('videoSpecs.savedUnconfirmed')
    expect(button(wrapper,'videoSpecs.manage').attributes('disabled')).toBeDefined()
  })
  it('opens repair on existing invalid specifications without a second account read or cost widgets',async()=>{
    const invalid:VideoSettingsSource={...sourceFixture(),base_model:undefined,spec_state:'invalid',
      defaults:{...sourceFixture().defaults,reference_limits:{max_images:2,max_videos:0,max_audios:0,max_total:2,allow_first_frame:false,allow_last_frame:false,allow_image_base64:false,image_base64_max_bytes:0,base64_total_max_bytes:0,allow_audio_only:false,require_image_or_video:false,reference_resolutions:null} as unknown as NonNullable<VideoSettingsSource['defaults']['reference_limits']>}}
    const g=groupFixture();g.models=[]
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    api.repairAccounts.mockResolvedValue({accounts:[invalid],has_more:false})
    api.saveSpec.mockResolvedValue({account_id:42,expected_revision:'revision-two',current_spec:{}})
    const wrapper=renderAdmin();await flushPromises()
    await button(wrapper,'videoSpecs.repairSpec').trigger('click');await flushPromises()
    const form=wrapper.get('#video-spec-form')
    expect(form.text()).toContain('videoSpecs.invalidSpec')
    expect(form.text()).not.toContain('costRules')
    expect(form.find('[data-testid="video-reference-max_images"]').exists()).toBe(true)
    expect(api.repairAccounts).toHaveBeenCalledTimes(1)
    expect(api.admin).toHaveBeenCalledTimes(1)
    // Correct the previously missing reference setting before saving.
    await form.get('[data-testid="video-reference-max_images"]').setValue('1')
    await form.trigger('submit');await flushPromises();await button(wrapper,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
    expect(api.saveSpec.mock.calls[0][1]).toMatchObject({group_id:7,target:'defaults',expected_revision:'revision-one'})
  })
  it('does not classify a temporarily unavailable catalog as downlisted',async()=>{
    const g=groupFixture();g.models=[];g.video_catalog='temporarily_unavailable'
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    const wrapper=renderAdmin();await flushPromises()
    expect(wrapper.find('.vm-issue').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('videoSpecs.clearNote')
  })
  it('discards old identity data and separately reports permission failure',async()=>{
    const wrapper=renderAdmin();await flushPromises()
    await button(wrapper,'videoSpecs.manage').trigger('click')
    await button(wrapper,'videoSpecs.tabNote').trigger('click')
    await wrapper.get('textarea').setValue('Old identity draft')
    auth.user.id=2;await flushPromises()
    expect(wrapper.text()).not.toContain('video-a')
    expect(wrapper.text()).toContain('videoSpecs.identityChanged')
    expect(api.saveGroup).not.toHaveBeenCalled()
    auth.user.id=1;await flushPromises()
    api.admin.mockRejectedValueOnce({status:403})
    await button(wrapper,'common.refresh').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('videoSpecs.forbidden')
  })
})

describe('legacy repair while other models remain available',()=>{
  it('saves FIT H3 for the selected model only and reloads the saved format', async () => {
    const g = configuredGroup()
    const account = g.models[0].source!.accounts[0]
    const model = 'minimax H3-self'
    account.base_models = ['provider-base', model]
    const spec = {
      resolutions: ['480p', '768p'], min_seconds: 5, default_seconds: 5, max_seconds: 15,
      reference_limits: {
        max_images: 9, max_total: 9, max_videos: 0, max_audios: 0, reference_resolutions: ['480p', '768p'],
        allow_first_frame: false, allow_last_frame: false, allow_image_base64: false, allow_audio_only: false,
        base64_total_max_bytes: 0, image_base64_max_bytes: 0, require_image_or_video: false
      }
    }
    account.overrides[model] = spec
    const saved = { ...spec, reference_format: 'fit_h3' as const }
    const after = structuredClone(g)
    const updated = after.models[0].source!.accounts[0]
    updated.expected_revision = 'revision-two'
    updated.overrides[model] = saved
    api.admin.mockResolvedValueOnce({groups:[group], selected:g}).mockResolvedValueOnce({groups:[group], selected:after})
    api.saveSpec.mockResolvedValueOnce({account_id:42, expected_revision:'revision-two', current_spec:saved})
    const wrapper = renderAdmin()
    await flushPromises()
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true)
    try {
      const open = async () => {
        await button(wrapper, 'videoSpecs.repairSpec').trigger('click')
        await wrapper.get('[data-testid="video-spec-target"]').setValue('override')
        await wrapper.get('[data-testid="video-spec-base"]').setValue(model)
        return wrapper.get<HTMLSelectElement>('[data-testid="video-model-reference-format"]')
      }
      const format = await open()
      expect(format.element.value).toBe('')
      await format.setValue('fit_h3')
      await wrapper.get('#video-spec-form').trigger('submit')
      await flushPromises();await button(wrapper,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
      expect(api.saveSpec.mock.calls[0][1]).toEqual({
        group_id:7, expected_group_ids:[7], target:'override', base_model:model, expected_revision:'revision-one', spec:saved
      })
      expect((await open()).element.value).toBe('fit_h3')
      expect(api.saveGroup).not.toHaveBeenCalled()
      expect(account.overrides[model]).toEqual(spec)
    } finally {
      confirm.mockRestore()
    }
  })
  it('repairs a mapped but not offered model with explicit single source settings, preserving other models and price cards',async()=>{
    const g=configuredGroup()
    const a=g.models[0].source!.accounts[0]
    a.base_models=['provider-base','future-provider']
    a.defaults.reference_format='frame_and_references'
    const limits={max_images:0,max_videos:1,max_audios:0,max_total:1,allow_first_frame:false,allow_last_frame:false,allow_image_base64:false,image_base64_max_bytes:0,base64_total_max_bytes:0,allow_audio_only:false,require_image_or_video:true,reference_resolutions:['720p']}
    const savedSpec={reference_format:'single_video_url' as const,reference_limits:limits}
    const after=structuredClone(g)
    after.models[0].source!.accounts[0].expected_revision='revision-two'
    after.models[0].source!.accounts[0].overrides['future-provider']=savedSpec
    const inherited=structuredClone(after)
    inherited.models[0].source!.accounts[0].expected_revision='revision-three'
    delete inherited.models[0].source!.accounts[0].overrides['future-provider']
    api.admin.mockResolvedValueOnce({groups:[group],selected:g}).mockResolvedValueOnce({groups:[group],selected:after}).mockResolvedValueOnce({groups:[group],selected:inherited})
    const invalidMessage='单段源视频必须恰好允许一段视频且不能混用其他素材，本次未保存，请核对素材设置'
    api.saveSpec.mockRejectedValueOnce({message:invalidMessage,status:400})
      .mockResolvedValueOnce({account_id:42,expected_revision:'revision-two',current_spec:savedSpec})
      .mockResolvedValueOnce({account_id:42,expected_revision:'revision-three',current_spec:{}})
    const wrapper=renderAdmin();await flushPromises()
    const confirm=vi.spyOn(window,'confirm').mockReturnValue(true)
    try {
      const openMapped=async()=>{
        await button(wrapper,'videoSpecs.repairSpec').trigger('click')
        const form=wrapper.get('#video-spec-form')
        const rootFormat=form.findAll<HTMLSelectElement>('select').find(s=>s.findAll('option').some(o=>o.element.value==='arrays'))!
        expect(rootFormat.element.value).toBe('frame_and_references')
        expect(rootFormat.findAll('option').map(o=>o.element.value)).toEqual(['arrays','frame_and_references'])
        expect(form.find('[data-testid="video-model-reference-format"]').exists()).toBe(false)
        await form.get('[data-testid="video-spec-target"]').setValue('override')
        expect(form.find('datalist option[value="future-provider"]').exists()).toBe(true)
        await form.get('[data-testid="video-spec-base"]').setValue('future-provider')
        expect(api.repairAccounts).not.toHaveBeenCalled()
        return form
      }
      const form=await openMapped()
      const format=form.get<HTMLSelectElement>('[data-testid="video-model-reference-format"]')
      expect(format.element.value).toBe('')
      await format.setValue('single_video_url')
      await form.trigger('submit');await flushPromises();await button(wrapper,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
      expect(api.saveSpec.mock.calls[0][1]).toEqual({group_id:7,expected_group_ids:[7],target:'override',base_model:'future-provider',expected_revision:'revision-one',spec:{reference_format:'single_video_url'}})
      expect(form.get('[role="alert"]').text()).toContain(invalidMessage)
      expect(format.element.value).toBe('single_video_url')
      expect(api.admin).toHaveBeenCalledTimes(1)
      await form.get('[data-testid="video-reference-custom"]').setValue(true)
      await form.get('[data-testid="video-reference-max_images"]').setValue(0)
      await form.get('[data-testid="video-reference-max_videos"]').setValue(1)
      await form.get('[data-testid="video-reference-require_image_or_video"]').setValue(true)
      await form.trigger('submit');await flushPromises();await button(wrapper,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
      expect(api.saveSpec.mock.calls[1][1]).toEqual({group_id:7,expected_group_ids:[7],target:'override',base_model:'future-provider',expected_revision:'revision-one',spec:savedSpec})
      expect(api.admin).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).not.toContain('videoSpecs.savedUnconfirmed')
      const reopened=await openMapped()
      expect(reopened.get<HTMLSelectElement>('[data-testid="video-model-reference-format"]').element.value).toBe('single_video_url')
      expect(reopened.get<HTMLInputElement>('[data-testid="video-reference-max_videos"]').element.value).toBe('1')
      await reopened.get('[data-testid="video-model-reference-format"]').setValue('')
      expect(reopened.get<HTMLInputElement>('[data-testid="video-reference-max_videos"]').element.value).toBe('1')
      expect(reopened.get<HTMLInputElement>('[data-testid="video-reference-custom"]').element.checked).toBe(true)
      await reopened.get('[data-testid="video-reference-custom"]').setValue(false)
      await reopened.trigger('submit');await flushPromises();await button(wrapper,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
      expect(api.saveSpec.mock.calls[2][1]).toEqual({group_id:7,expected_group_ids:[7],target:'override',base_model:'future-provider',expected_revision:'revision-two',spec:{}})
      expect(api.repairAccounts).not.toHaveBeenCalled()
      expect(api.saveGroup).not.toHaveBeenCalled()
      expect(a.overrides).toEqual({'provider-base':{resolutions:['720p']}})
      expect(a.defaults.reference_format).toBe('frame_and_references')
      expect(g.price_cards).toEqual([priceFixture])
    } finally { confirm.mockRestore() }
  })
  it('can select another mapped model on the already loaded account without a repair GET',async()=>{
    const g=configuredGroup()
    const a=g.models[0].source!.accounts[0]
    a.base_models=['provider-base','provider-other']
    a.overrides['provider-other']={resolutions:['480p']}
    api.admin.mockResolvedValue({groups:[group],selected:g})
    api.saveSpec.mockResolvedValue({account_id:42,expected_revision:'revision-two',current_spec:{resolutions:['480p']}})
    const wrapper=renderAdmin();await flushPromises()
    const confirm=vi.spyOn(window,'confirm').mockReturnValue(true)
    await button(wrapper,'videoSpecs.repairSpec').trigger('click')
    const form=wrapper.get('#video-spec-form')
    await form.get('[data-testid="video-spec-target"]').setValue('override')
    const base=form.get('[data-testid="video-spec-base"]')
    expect(base.attributes('readonly')).toBeUndefined()
    await base.setValue('provider-other')
    await form.trigger('submit');await flushPromises();await button(wrapper,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
    confirm.mockRestore()
    expect(api.saveSpec.mock.calls[0][1]).toMatchObject({group_id:7,expected_group_ids:[7],target:'override',base_model:'provider-other',spec:{resolutions:['480p']}})
    expect(api.repairAccounts).not.toHaveBeenCalled()
  })
  it('does not crash or display a false price when a historical card has no model list',async()=>{
    const g=groupFixture();g.models=[]
    g.price_cards=[{...priceFixture,models:null as unknown as string[],video_rules:undefined,intervals:[{min_tokens:0,max_tokens:null,tier_label:'720p',input_price:0.1,output_price:null,cache_write_price:null,cache_read_price:null,input_multiplier:null,output_multiplier:null,cache_write_multiplier:null,cache_read_multiplier:null,per_request_price:null,sort_order:1}]}]
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    api.repairAccounts.mockResolvedValue({accounts:[sourceFixture()],has_more:false})
    const wrapper=renderAdmin();await flushPromises()
    expect(wrapper.text()).toContain('videoSpecs.invalidCardHint')
    expect(wrapper.text()).not.toContain('¥null')
    expect(wrapper.text()).not.toContain('videoSpecs.editPrice')
    await button(wrapper,'videoSpecs.repairSpec').trigger('click');await flushPromises()
    expect(wrapper.find('#video-spec-form').exists()).toBe(true)
  })
})

describe('shared administrator column layout integration', () => {
  it('keeps multiple combinations aligned while the actual shared column controls reorder whole columns', async () => {
    const g = configuredGroup()
    const model = g.models[0]
    model.video.combinations.push({
      resolution: '1080p', seconds: { min: 8, max: 15 },
      references: { min_videos: 1, max_videos: 2 },
      price: { amount: 1.25, unit: 'per_item' },
    })
    api.admin.mockResolvedValueOnce({ groups: [group], selected: g })
    const wrapper = renderAdmin()
    await flushPromises()
    const keys = (selector: string) => wrapper.findAll(selector).map(cell => cell.attributes('data-col-key'))
    const original = ['spec', 'mode', 'official', 'price', 'discount', 'cost', 'profit']
    const rows = wrapper.findAll('tbody')[0].findAll('tr.vm-row')
    expect(rows).toHaveLength(2)
    expect(keys('thead th')).toEqual(original)
    for (const row of rows) expect(row.findAll('td').map(cell => cell.attributes('data-col-key'))).toEqual(original)
    expect(wrapper.findAll('tbody')[0].get('tr.vm-model td').attributes('colspan')).toBe('7')
    expect(rows[1].get('[data-col-key="price"]').text()).toContain('¥1.25')
    expect(wrapper.findAll('thead [data-test="col-resizer"]')).toHaveLength(7)
    await wrapper.get('thead [data-col-key="mode"] [data-test="col-reorder"]').trigger('keydown.right')
    const rearranged = ['spec', 'official', 'mode', 'price', 'discount', 'cost', 'profit']
    expect(keys('thead th')).toEqual(rearranged)
    for (const row of wrapper.findAll('tbody')[0].findAll('tr.vm-row')) {
      expect(row.findAll('td').map(cell => cell.attributes('data-col-key'))).toEqual(rearranged)
      expect(row.get('[data-col-key="spec"]').classes()).toContain('vm-c-spec')
      expect(row.get('[data-col-key="mode"]').attributes('data-label')).toBe('videoSpecs.colMode')
      expect(row.get('[data-col-key="price"]').attributes('data-label')).toBe('videoSpecs.colPrice')
      expect(row.get('[data-col-key="cost"]').attributes('data-label')).toBe('videoSpecs.colCost')
      expect(row.get('[data-col-key="profit"]').attributes('data-label')).toBe('videoSpecs.colProfit')
    }
    expect(wrapper.findAll('tbody')[0].findAll('tr.vm-row')[1].get('[data-col-key="spec"]').text()).toContain('1080P')
    expect(api.saveGroup).not.toHaveBeenCalled()
    expect(api.admin).toHaveBeenCalledTimes(1)
  })
})

const lineCost=(id:number,margin:number|null,ref:number|null=null)=>({account_id:id,cost:{unit:'per_output_second' as const,min:.2,max:.2},margin_percent:margin,reference_margin_percent:ref,reference_cost_per_second:ref===null?null:.1})
function costedGroup(){
 const g=configuredGroup();g.models=g.models.slice(0,1)
 g.model_costs={'video-a':{lines:[{account_id:42,account_name:'Supply A',base_model:'provider-base',cost_rules:priceFixture.video_rules!,reference_upstream_limits:null}],combinations:[[lineCost(42,40)]]}}
 return g
}
async function openManagement(wrapper:ReturnType<typeof mount>,tab='videoSpecs.tabNote'){
 await button(wrapper,'videoSpecs.manage').trigger('click');await button(wrapper,tab).trigger('click')
}
describe('specified display and management contracts A6–A10 A13',()=>{
 it('keeps differing and unknown material counts in details and explains mismatched-duration prices',async()=>{
  const model=fixture('paired',1),no=model.video.combinations[0]
  no.references.max_images=2
  const ref=structuredClone(no);ref.references.min_videos=1;ref.references.max_images=1;delete ref.references.max_audios;ref.references.max_videos=1
  model.video.combinations.push(ref)
  api.user.mockResolvedValueOnce({groups:[{...group,models:[model]}]})
  const w=mount(VideoModelSpecsTable);await flushPromises()
  expect(w.find('.vm-mat-img').exists()).toBe(false);expect(w.find('.vm-mat-aud').exists()).toBe(false)
  await w.get('[aria-label="videoSpecs.details"]').trigger('click')
  expect(w.get('.vm-detail').text()).toContain('videoSpecs.images: 2')
  expect(w.get('.vm-detail').text()).toContain('videoSpecs.images: 1')
  expect(w.get('.vm-detail').text()).toContain('videoSpecs.audios: videoSpecs.unknown')
  expect(w.get('.vm-detail').text()).toContain('videoSpecs.bodyLimit')
  await w.get('input').setValue('no-match')
  expect(w.find('[data-testid="video-specs-table"]').exists()).toBe(false)
  expect(w.text()).toContain('videoSpecs.noMatch')
 })
 it('renders one worst-line profit and split, details titles and matching cost cells',async()=>{
  const g=costedGroup(),c=g.models[0].video.combinations[0]
  c.references.min_videos=1;c.price.reference_billing_mode='reference_seconds';c.price.reference_price_per_second=.2
  g.model_costs['video-a'].combinations=[[lineCost(42,80,200),{...lineCost(43,300,40),cost:{unit:'per_output_second',min:.4,max:.4},reference_cost_per_second:.15}]]
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  const row=w.get('tr.vm-row')
  expect(row.classes()).toContain('vm-warn')
  expect(row.get('[data-col-key="cost"]').text()).toContain('¥0.40')
  expect(row.get('[data-col-key="cost"]').text()).toContain('videoSpecs.refCost ¥0.15')
  expect(row.findAll('.vm-pct b').map(b=>b.text())).toEqual(['+40.0%'])
  expect(row.get('.vm-profit .vm-sub').text()).toBe('videoSpecs.profitSplit +300% +40%')
  expect(row.get('.vm-profit .vm-sub').classes()).toEqual(['vm-sub'])
  expect(row.get('.vm-bar i').attributes('style')).toContain('40%')
  await row.get('[aria-label="videoSpecs.details"]').trigger('click')
  expect(w.get('.vm-detail h4').text()).toBe('720P · videoSpecs.withVideo')
  await w.get('input[placeholder="videoSpecs.adminSearch"]').setValue('Supply A')
  expect(w.find('.vm-detail').exists()).toBe(false)
  expect(w.find('tr.vm-row').exists()).toBe(true)
 })
 it.each([['missing','costMissing','/admin/accounts?account_id=42'],['uncovered','costUncovered','/admin/accounts?account_id=42'],['invalid','costBad','/admin/accounts?account_id=42'],['ambiguous','costAmbiguous','/admin/channels']] as const)('shows %s with no profit number and the correct repair link',async(reason,key,path)=>{
  const g=costedGroup()
  g.model_costs['video-a'].combinations=[[{...lineCost(42,999),cost:null,cost_reason:reason}]]
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  expect(w.get('.vm-cost-miss').text()).toContain('videoSpecs.'+key)
  expect(w.get('.vm-cost-miss router-link').attributes('to')).toBe(path)
  expect(w.get('.vm-profit b').text()).toBe('—')
  expect(w.get('.vm-profit').text()).not.toContain('999')
  expect(w.find('tr.vm-warn').exists()).toBe(false)
  expect(w.find('tr.vm-bad').exists()).toBe(false)
 })
 it.each([[40,'var(--warn)'],[50,'var(--ok)'],[null,'var(--tx2)']] as const)('colors low statistics for %s',async(margin,color)=>{
  const g=costedGroup()
  g.model_costs['video-a'].combinations=[[margin===null?{...lineCost(42,999),cost:null}:lineCost(42,margin)]]
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  expect(w.get('[data-check="profit"]').get('.vm-stat-n').attributes('style')).toContain(color)
  expect(w.get('[data-check="profit"]').get('.vm-stat-n').text()).toBe(margin===40?'1':'0')
 })
 it('validates and saves the global line once, recolors immediately and does not reload',async()=>{
  const g=costedGroup();api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  settings.updateVideoPriceWarning.mockResolvedValue({margin_percent:20})
  const w=renderAdmin();await flushPromises()
  const input=w.get('[aria-label="videoSpecs.lineTitle"]'),save=w.get('.vm-limit button')
  expect(w.get('tr.vm-row').classes()).toContain('vm-warn')
  for(const value of ['-1','1001','1.5','']){
   await input.setValue(value);expect(input.attributes('aria-invalid')).toBe('true');expect(save.attributes('disabled')).toBeDefined();expect(w.text()).toContain('videoSpecs.lineInvalid')
  }
  await input.setValue('20');await save.trigger('click');await flushPromises()
  expect(settings.updateVideoPriceWarning).toHaveBeenCalledWith(20,expect.objectContaining({sessionGuard:expect.any(Function)}))
  expect(api.admin).toHaveBeenCalledTimes(1)
  expect(w.get('tr.vm-row').classes()).not.toContain('vm-warn')
  expect(w.text()).toContain('videoSpecs.lineSaved')
 })
 it('switches management tabs only after confirming actual changes; read-only close is clean',async()=>{
  api.admin.mockResolvedValueOnce({groups:[group],selected:costedGroup()})
  const confirm=vi.spyOn(window,'confirm').mockReturnValue(false)
  try {
   const w=renderAdmin();await flushPromises();await openManagement(w)
   expect(confirm).not.toHaveBeenCalled()
   await w.get('textarea').setValue('Changed')
   await button(w,'videoSpecs.tabLines').trigger('click')
   expect(confirm).toHaveBeenCalledTimes(1);expect(w.find('textarea').exists()).toBe(true)
   confirm.mockReturnValue(true)
   await button(w,'videoSpecs.tabLines').trigger('click')
   expect(w.text()).toContain('videoSpecs.linesHint')
   expect(w.find('textarea').exists()).toBe(false)
   confirm.mockClear()
   await button(w,'common.close').trigger('click')
   expect(confirm).not.toHaveBeenCalled();expect(w.find('.vm-tabs').exists()).toBe(false)
  } finally { confirm.mockRestore() }
 })
 it('keeps a failed management note inside the dialog and retains its draft',async()=>{
  api.saveGroup.mockRejectedValueOnce({message:'Note save failed',status:409})
  const w=renderAdmin();await flushPromises();await openManagement(w)
  await w.get('textarea').setValue('Retained draft')
  await w.get('[role="dialog"]').findAll('button').find(b=>b.text()==='common.save')!.trigger('click');await flushPromises()
  expect(w.get('.vm textarea').element).toHaveProperty('value','Retained draft')
  expect(w.get('[role="dialog"] [role="alert"]').text()).toBe('videoSpecs.conflict Note save failed')
  expect(api.saveGroup).toHaveBeenCalledTimes(1)
  expect(api.admin).toHaveBeenCalledTimes(1)
 })
 it('keeps unavailable maintenance distinct, preserves disabled notes and deletes with the observed version',async()=>{
  const g=configuredGroup();g.models=[];g.enabled=false
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  expect(w.text()).toContain('videoSpecs.kindDisabled');expect(w.text()).toContain('videoSpecs.kindStaleNote')
  expect(w.findAll('tr.vm-issue td')).toHaveLength(w.findAll('tr.vm-issue').length*4)
  expect(w.findAll('tr.vm-issue .vm-ops').length).toBe(w.findAll('tr.vm-issue').length)
  await button(w,'videoSpecs.removeModel').trigger('click')
  expect(w.text()).toContain('videoSpecs.deleteMessagePartial')
  await button(w,'videoSpecs.deleteConfirm').trigger('click');await flushPromises()
  expect(api.saveGroup).toHaveBeenCalledWith(7,{expected_updated_at:'2026-12-02T04:00:00Z',model_pricing_patch:{remove:[{platform:'openai',models:['video-a']}]}},expect.objectContaining({sessionGuard:expect.any(Function)}))
  expect(w.text()).not.toContain('videoSpecs.deleteMessagePartial')
 })
 it('renders every enabled pending kind with its specified actions and no shadowed edit',async()=>{
  const g=configuredGroup();g.models=[];g.presentation={stale:{note:'Old note'}}
  g.price_cards=[{...priceFixture,models:['m']},{...priceFixture,models:['wild*']},{...priceFixture,models:[]},{...priceFixture,models:['covered']}]
  g.issues=[
   {kind:'no_route',model:'m',price_card_index:0,lines:[],sources:[]},
   {kind:'missing_price',model:'missing',price_card_index:-1,lines:[{account_id:42,account_name:'Supply',base_model:'base'}],sources:[]},
   {kind:'no_sellable',model:'no-sell',price_card_index:0,lines:[],sources:[sourceFixture()]},
   {kind:'restricted',restriction:'allowlist',model:'limited',price_card_index:0,lines:[],sources:[]},
   {kind:'restricted',restriction:'channel',model:'channel',price_card_index:0,lines:[],sources:[]},
   {kind:'shadowed',model:'covered',price_card_index:3,lines:[],sources:[]},
   {kind:'no_route',model:'invalid-filtered',price_card_index:2,lines:[],sources:[]}
  ]
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  expect(w.findAll('tr.vm-issue')).toHaveLength(9)
  const row=(model:string)=>w.findAll('tr.vm-issue').find(r=>r.get('.vm-issue-id').text()===model)!
  expect(row('covered').findAll('button')).toHaveLength(0)
  expect(row('limited').text()).toContain('videoSpecs.editPrice')
  expect(row('channel').text()).toContain('videoSpecs.editPrice')
  expect(w.text()).toContain('videoSpecs.hintUnverifiable');expect(w.text()).toContain('videoSpecs.invalidCardHint')
  expect(w.text()).not.toContain('invalid-filtered')
  await row('missing').get('button').trigger('click')
  expect(w.get('#video-price-form input').element).toHaveProperty('value','missing')
 })
 it('shows only the pending tab during a failed catalog and confirms a saved account found only in issues',async()=>{
  const g=configuredGroup();g.models=[];g.video_catalog='temporarily_unavailable';g.price_cards.push({...priceFixture,models:[]})
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  let w=renderAdmin();await flushPromises()
  expect(w.text()).toContain('videoSpecs.kindUnchecked');expect(w.text()).toContain('videoSpecs.invalidCard')
  expect(w.text()).not.toContain('videoSpecs.tabOnSale');expect(w.find('.vm-stats').exists()).toBe(false);w.unmount()
  const fresh=configuredGroup();fresh.models=[];fresh.issues=[{kind:'no_sellable',model:'video-a',price_card_index:0,lines:[],sources:[sourceFixture()]}]
  const after=structuredClone(fresh);after.issues[0].sources[0].expected_revision='revision-two'
  api.admin.mockResolvedValueOnce({groups:[group],selected:fresh}).mockResolvedValueOnce({groups:[group],selected:after})
  api.saveSpec.mockResolvedValueOnce({account_id:42,expected_revision:'revision-two'})
  w=renderAdmin();await flushPromises()
  await button(w,'videoSpecs.fixSpec').trigger('click')
  await w.get('#video-spec-form').trigger('submit');await flushPromises();await button(w,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
  expect(w.text()).not.toContain('videoSpecs.savedUnconfirmed')
  expect(w.text()).toContain('videoSpecs.saved')
 })
})

describe('remaining cell boundaries A6 A7',()=>{
 it('renders the other-duration explanation only for overlapping modes',async()=>{
  const model=fixture('tiered',1),ref=structuredClone(model.video.combinations[0])
  ref.references.min_videos=1;ref.seconds={min:8,max:15};ref.references.max_videos=1
  model.video.combinations.push(ref)
  api.user.mockResolvedValueOnce({groups:[{...group,models:[model]}]})
  const w=mount(VideoModelSpecsTable);await flushPromises()
  expect(w.findAll('.vm-na span').map(n=>n.text())).toEqual(['videoSpecs.otherRows','videoSpecs.otherRows'])
  w.unmount()
  ref.seconds={min:20,max:25}
  api.user.mockResolvedValueOnce({groups:[{...group,models:[model]}]})
  const other=mount(VideoModelSpecsTable);await flushPromises()
  expect(other.text()).not.toContain('videoSpecs.otherRows')
  expect(other.text()).toContain('videoSpecs.refRequired')
  expect(other.text()).toContain('videoSpecs.refNotInRange')
 })
 it('shows differences only for matching single-unit costs, including L=0 bars',async()=>{
  const g=costedGroup();g.price_warning_margin_percent=0
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  let w=renderAdmin();await flushPromises()
  expect(w.get('.vm-profit .vm-sub').text()).toBe('videoSpecs.diffPerSecond')
  expect(w.get('.vm-bar i').attributes('style')).toContain('100%')
  w.unmount()
  g.model_costs['video-a'].combinations[0][0].cost!.max=.3
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  w=renderAdmin();await flushPromises()
  expect(w.find('.vm-profit .vm-sub').exists()).toBe(false)
 })
})

describe('reviewed branch and interaction coverage',()=>{
 it('distinguishes an admin search with no matches from an empty catalog',async()=>{
  const w=renderAdmin();await flushPromises()
  await w.get('input[placeholder="videoSpecs.adminSearch"]').setValue('absent model')
  expect(w.get('.vm-empty').text()).toBe('videoSpecs.noMatch')
  expect(w.find('[data-testid="video-specs-table"]').exists()).toBe(false)
 })
 it('hides every cost and profit number and the low count when the cost read fails',async()=>{
  const g=costedGroup();g.cost_unavailable=true
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  expect(w.get('[data-check="profit"]').get('.vm-stat-n').text()).toBe('—')
  expect(w.get('[data-check="profit"]').text()).toContain('videoSpecs.costUnavailable')
  expect(w.get('[data-col-key="cost"] .vm-na b').text()).toBe('—')
  expect(w.get('.vm-profit b').text()).toBe('—')
  expect(w.find('.vm-profit .vm-sub').exists()).toBe(false)
  expect(w.find('.vm-cost-miss').exists()).toBe(false)
  expect(w.get('tr.vm-row').text()).toContain('¥0.53')
  expect(w.get('tr.vm-row').text()).not.toContain('¥0.20')
 })
 it.each([
  ['no_route','kindNoRoute','descNoRoute',['deleteCard','editPrice','pause','delist'],[]],
  ['missing_price','kindMissingPrice','descMissingPrice',['addPrice'],[['goAccount','/admin/accounts?account_id=42']]],
  ['no_sellable','kindNoSellable','descNoSellable',['editPrice','fixSpec','pause','delist'],[]],
  ['allowlist','kindRestricted','descAllowlist',['editPrice','pause','delist'],[['goGroups','/admin/groups']]],
  ['channel','kindRestricted','descChannel',['editPrice','pause','delist'],[['goChannels','/admin/channels']]],
  ['shadowed','kindShadowed','descShadowed',[],[['goGroups','/admin/groups']]],
  ['unverifiable','kindUnverifiable','descUnverifiable',['editPrice'],[['goGroups','/admin/groups']]],
  ['invalid','kindUnverifiable','invalidCard',['repairSpec'],[]],
  ['stale_note','kindStaleNote','descStaleNote',['clearNote'],[]],
  ['disabled','kindDisabled','descDisabled',['editPrice','deleteCard'],[]],
  ['unchecked','kindUnchecked','descUnchecked',['editPrice','deleteCard'],[]],
 ] as const)('checks every specified label, description and action for %s',async(kind,label,desc,ops,links)=>{
  const g=groupFixture();g.models=[];g.presentation={};g.price_cards=[{...priceFixture,models:[kind==='unverifiable'?'wild*':'m']}]
  if(kind==='disabled')g.enabled=false
  else if(kind==='unchecked')g.video_catalog='temporarily_unavailable'
  else if(kind==='invalid')g.price_cards[0].models=[]
  else if(kind==='stale_note'){g.price_cards=[];g.presentation={m:{note:'Stale text'}}}
  else if(kind!=='unverifiable')g.issues=[{kind:kind==='allowlist'||kind==='channel'?'restricted':kind,restriction:kind==='allowlist'||kind==='channel'?kind:undefined,model:'m',price_card_index:kind==='missing_price'?-1:0,lines:[{account_id:42,account_name:'Supply',base_model:'base'}],sources:[sourceFixture()]}]
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  const row=w.get('tr.vm-issue')
  expect(row.get('.vm-kind').text()).toBe('videoSpecs.'+label)
  expect(row.get('.vm-issue-desc').text().startsWith('videoSpecs.'+desc)).toBe(true)
  expect(row.findAll('.vm-ops button').map(b=>b.text())).toEqual(ops.map(o=>'videoSpecs.'+o))
  expect(row.findAll('.vm-ops router-link').map(a=>[a.text(),a.attributes('to')])).toEqual(links.map(([text,to])=>['videoSpecs.'+text,to]))
  if(kind==='stale_note'){
   api.saveGroup.mockResolvedValueOnce({id:7,updated_at:'2026-12-02T04:01:00Z',video_presentation:{}})
   expect(row.get('small').text()).toBe('Stale text')
   await row.get('button').trigger('click');await flushPromises()
   expect(api.saveGroup).toHaveBeenCalledWith(7,{expected_updated_at:'2026-12-02T04:00:00Z',video_presentation_patch:{notes:{m:''}}},expect.objectContaining({sessionGuard:expect.any(Function)}))
   expect(w.find('tr.vm-issue').exists()).toBe(false);expect(api.admin).toHaveBeenCalledTimes(1)
  }
 })
 it('submits a standalone new price, retains leave confirmation and has no management tabs',async()=>{
  const g=groupFixture(),after=groupFixture();after.updated_at='2026-12-02T04:01:00Z'
  api.admin.mockResolvedValueOnce({groups:[group],selected:g}).mockResolvedValueOnce({groups:[group],selected:after})
  const confirm=vi.spyOn(window,'confirm').mockReturnValue(false)
  try{
   const w=renderAdmin();await flushPromises();await button(w,'videoSpecs.addPrice').trigger('click')
   expect(w.find('.vm-tabs').exists()).toBe(false)
   const form=w.get('#video-price-form')
   await form.get('input[maxlength="100"]').setValue('new-video')
   await form.findAll('[data-testid="video-price-rules"] input[type="number"]')[2].setValue('.8')
   await button(w,'common.cancel').trigger('click')
   expect(confirm).toHaveBeenCalledTimes(1);expect(w.find('#video-price-form').exists()).toBe(true)
   await form.trigger('submit');await flushPromises()
   expect(api.saveGroup.mock.calls[0][1]).toMatchObject({expected_updated_at:g.updated_at,model_pricing_patch:{create_only:true,upsert:[{models:['new-video'],video_rules:[{price:.8}]}]}})
   expect(w.find('#video-price-form').exists()).toBe(false)
  }finally{confirm.mockRestore()}
 })
 it('guards changed price and spec snapshots on tab switches',async()=>{
  api.admin.mockResolvedValueOnce({groups:[group],selected:costedGroup()})
  const confirm=vi.spyOn(window,'confirm').mockReturnValue(false)
  try{
   const w=renderAdmin();await flushPromises();await button(w,'videoSpecs.manage').trigger('click')
   await w.get('#video-price-form').findAll('[data-testid="video-price-rules"] input[type="number"]')[2].setValue('.9')
   await button(w,'videoSpecs.tabSpec').trigger('click')
   expect(confirm).toHaveBeenCalledTimes(1);expect(w.find('#video-price-form').exists()).toBe(true)
   confirm.mockReturnValue(true);await button(w,'videoSpecs.tabSpec').trigger('click')
   confirm.mockClear();confirm.mockReturnValue(false)
   const field=w.get('#video-spec-form').findAll('input').find(i=>(i.element as HTMLInputElement).value==='720p')!
   await field.setValue('1080p');await field.trigger('change')
   await button(w,'videoSpecs.tabLines').trigger('click')
   expect(confirm).toHaveBeenCalledTimes(1);expect(w.find('#video-spec-form').exists()).toBe(true)
   expect(api.saveGroup).not.toHaveBeenCalled();expect(api.saveSpec).not.toHaveBeenCalled()
  }finally{confirm.mockRestore()}
 })
})

describe('video price presentation (RMB and reference semantics)',()=>{
  const realID='seedance2.0(原生过真人/9图3视频3音频/5-15秒/480P、720P/按秒)'
  it('shows fixed reference included, source video included and pause separately; does not change IDs',async()=>{
    const real=fixture(realID,1), fixed=fixture('fixed-reference',2), source=fixture('omni-fast-v2v',3)
    const ordinary=fixed.video.combinations[0]
    fixed.video.combinations.push({...ordinary,references:{min_videos:1,max_videos:3}})
    Object.assign(real.video,{sale_notices:[{resolution:'480p',with_video:true,seconds:{min:5,max:15}}]})
    source.video.combinations=[{...source.video.combinations[0],seconds:{values:[5,10]},references:{min_videos:1,max_videos:1,single_video_url_required:true},price:{unit:'per_item',amount:1.95}}]
    api.user.mockResolvedValue({groups:[{...group,models:[real,fixed,source]}]})
    const w=mount(VideoModelSpecsTable,{global:{stubs:{Teleport:true}}});await flushPromises()
    const groups=w.findAll('tbody')
    expect(groups[0].text()).toContain('480P ·')
    expect(groups[1].text()).toContain('videoSpecs.referenceIncluded')
    expect(groups[1].text()).not.toContain('videoSpecs.sourceVideoIncluded')
    expect(groups[2].text()).toContain('videoSpecs.sourceVideoIncluded')
    expect(groups[2].text()).toContain('videoSpecs.requiredLink')
    expect(groups[2].text()).toContain('¥1.95')
    expect(groups[2].text()).not.toContain('videoSpecs.referenceIncluded')
    expect(w.text()).not.toContain('$0.53')
    expect(api.user).toHaveBeenCalledTimes(1)
  })
  it('labels a negative component separately from the positive bounded whole order',async()=>{
    const model=fixture(realID,1)
    model.video.combinations=[{resolution:'720p',seconds:{min:5,max:15},references:{min_videos:1,max_videos:3,upstream_duration_limits:{video_total_max_seconds:15}},price:{unit:'per_output_second',amount:.9,reference_billing_mode:'reference_seconds',reference_price_per_second:.095}}]
    const selected=groupFixture()
    selected.models=[model]
    selected.model_costs={[realID]:{lines:[],combinations:[[{account_id:558,cost:{unit:'per_output_second',min:.5,max:.5},margin_percent:80,reference_cost_per_second:.2,reference_margin_percent:-52.5}]]}}
    api.admin.mockResolvedValue({groups:[group],selected})
    const w=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true,RouterLink:true}}});await flushPromises()
    expect(w.text()).toContain('videoSpecs.componentMargin')
    expect(w.text()).toContain('videoSpecs.orderMargin 7.7%')
    expect(w.text()).toContain('videoSpecs.refPlus ¥0.095')
    expect(w.text()).not.toContain('videoSpecs.paused')
    expect(w.find('tr.vm-bad').exists()).toBe(true)
    expect(api.admin).toHaveBeenCalledTimes(1)
  })
})

describe('video operations spreadsheet',()=>{
 it('pastes into the displayed column order and saves the original semantic fields',async()=>{
  const w=renderAdmin();await flushPromises()
  await button(w,'videoSpecs.sheet').trigger('click')
  await w.get('th[data-column-key="variant"] .col-reorder').trigger('keydown',{key:'ArrowLeft'})
  expect(w.findAll('tbody tr:first-child [data-field-index]').map(cell=>cell.attributes('data-field-index'))).toEqual(['1','0','2'])
  await w.get('[data-cell="0,1"]').trigger('paste',{clipboardData:{getData:()=>'Mini\tSeedance\tOne'}})
  await button(w,'videoSpecs.sheetReview').trigger('click')
  await button(w,'videoSpecs.confirmChange').trigger('click');await flushPromises()
  expect(api.saveGroup.mock.calls[0][1].video_presentation_patch).toEqual({
   categories:{'video-a':{family:'Seedance',variant:'Mini'}},notes:{'video-a':'One'}
  })
 })
 it('pastes by visible IDs, rejects overflow atomically, undoes and submits one reviewed patch',async()=>{
  const w=renderAdmin();await flushPromises()
  await button(w,'videoSpecs.sheet').trigger('click')
  const first=w.get('[data-cell="0,0"]')
  const paste=(text:string)=>first.trigger('paste',{clipboardData:{getData:()=>text}})
  await paste('Seedance\tMini\tOne\nGrok\tPro\tTwo\nOverflow')
  expect(w.text()).toContain('videoSpecs.sheetInvalid')
  expect((first.element as HTMLInputElement).value).toBe('')
  await paste('Seedance\tMini\tOne\nGrok\tPro\tTwo')
  expect((w.get('[data-cell="1,2"]').element as HTMLInputElement).value).toBe('Two')
  await button(w,'videoSpecs.sheetReset').trigger('click')
  expect((first.element as HTMLInputElement).value).toBe('')
  await paste('Seedance\tMini\tOne\nGrok\tPro\tTwo')
  await button(w,'videoSpecs.sheetReview').trigger('click')
  expect(api.saveGroup).not.toHaveBeenCalled()
  expect(w.text()).toContain('video-b')
  await button(w,'videoSpecs.confirmChange').trigger('click');await flushPromises()
  expect(api.saveGroup).toHaveBeenCalledTimes(1)
  expect(api.saveGroup.mock.calls[0][1]).toEqual({expected_updated_at:'2026-12-02T04:00:00Z',video_presentation_patch:{
   categories:{'video-a':{family:'Seedance',variant:'Mini'},'video-b':{family:'Grok',variant:'Pro'}},notes:{'video-a':'One','video-b':'Two'}
  }})
  expect(api.saveSpec).not.toHaveBeenCalled()
  await button(w,'videoSpecs.previewButton').trigger('click')
  expect(w.get('[role="dialog"]').text()).toContain('video-a')
  expect(w.get('[role="dialog"]').text()).not.toContain('videoSpecs.colCost')
 })
 it('suspends only the selected discrete duration, explicitly sending false',async()=>{
  const g=configuredGroup()
  g.models[0].video.combinations[0].seconds={values:[10,20,30,40,50,60]}
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  await w.findAll('tbody')[0].findAll('details button').at(-1)!.trigger('click')
  expect(api.saveGroup).not.toHaveBeenCalled()
  await w.findAll('button').filter(b=>b.text()==='videoSpecs.pause').at(-1)!.trigger('click')
  expect(api.saveGroup.mock.calls[0][1].video_sale_patch).toEqual({model:'video-a',action:'pause',spec:{resolution:'720p',min_seconds:60,max_seconds:60,with_video:false}})
 })
 it('keeps a shared price card out of paste and edits only the selected account cost',async()=>{
  const g=configuredGroup()
  g.models[0].source!.accounts[0].base_models=['provider-base']
  g.model_costs['video-a']={lines:[{account_id:42,account_name:'source account',base_model:'provider-base',cost_rules:structuredClone(priceFixture.video_rules!),reference_upstream_limits:null,expected_cost_revision:'v1'}],combinations:[[]]}
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  const w=renderAdmin();await flushPromises()
  await button(w,'videoSpecs.sheet').trigger('click')
  await button(w,'videoSpecs.tabPrice').trigger('click')
  expect(w.find('[data-cell="0,0"]').exists()).toBe(false)
  w.unmount()
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  api.saveSpec.mockResolvedValueOnce({expected_cost_revision:'v2'})
  const edit=renderAdmin();await flushPromises()
  await openManagement(edit,'videoSpecs.tabLines')
  const cost=edit.get('#video-cost-form')
  await cost.findAll('input[type="number"]').at(-1)!.setValue('.32')
  await cost.trigger('submit')
  expect(api.saveSpec).not.toHaveBeenCalled()
  await button(edit,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
  expect(api.saveSpec.mock.calls[0][1]).toEqual({target:'cost_override',group_id:7,base_model:'provider-base',expected_group_ids:[7],expected_revision:'revision-one',expected_cost_revision:'v1',cost_rules:[{...priceFixture.video_rules![0],price:.32}]})
  expect(api.saveGroup).not.toHaveBeenCalled()
  expect(edit.text()).toContain('videoSpecs.savedUnconfirmed')
 })
 it.each([['1080p',30,2.62,22.36,5.9],['480p',12,.208,1.41,7.4]] as const)('keeps real reference seconds when included at %s',async(res,max,price,amount,discount)=>{
  const g=configuredGroup(),m=g.models[0],c=m.video.combinations[0]
  c.seconds={min:5,max};c.resolution=res;c.price.amount=price;c.references={min_videos:1,max_videos:3}
  const key=[res,5,max,true,'per_output_second',''].join('/')
  m.official_slots=[{key,combination_index:0}]
  const example={output_seconds:5,reference_seconds:5,aspect_ratio:'16:9',amount}
  api.admin.mockResolvedValueOnce({groups:[group],selected:g})
  api.saveGroup.mockResolvedValueOnce({id:7,updated_at:'v2',video_presentation:{'video-a':{official_comparisons:{[key]:{examples:[example]}}}}})
  const w=renderAdmin();await flushPromises()
  await openManagement(w,'videoSpecs.tabOfficial')
  const form=w.get('#video-official-form')
  await form.get('select').setValue('examples')
  const inputs=form.findAll('input[type="number"]')
  expect(inputs[1].attributes('disabled')).toBeUndefined()
  await inputs[1].setValue(5)
  await form.get('input[type="text"]').setValue('16:9')
  await inputs[2].setValue(amount)
  await form.trigger('submit');await flushPromises()
  expect(api.saveGroup.mock.calls[0][1].video_presentation_patch.official_comparisons['video-a'][key]).toEqual({examples:[example]})
  expect(m.official_contexts?.[0].examples?.[0].discount).toBe(discount)
  expect(c.price.reference_price_per_second).toBeUndefined()
  expect(api.saveSpec).not.toHaveBeenCalled()
 })
})

it('retains maintenance access and previews a removed upstream mapping before resuming',async()=>{
 const g=configuredGroup(),m=g.models[0],a=m.source!.accounts[0]
 g.models=[];g.paused_models=[m];g.before_pause={[m.id]:m.video.combinations}
 g.presentation![m.id].paused_specs=[{resolution:'720p',min_seconds:5,max_seconds:10,with_video:false}]
 a.defaults.max_seconds=30
 a.overrides['provider-base']={models_by_seconds:{'30':'muse-video-30s'}}
 api.admin.mockResolvedValueOnce({groups:[group],selected:g})
 const w=renderAdmin();await flushPromises()
 expect(w.text()).not.toContain('videoSpecs.kindStaleNote')
 await openManagement(w,'videoSpecs.tabSpec')
 const input=w.get('textarea[placeholder="5=video-5s"]')
 expect((input.element as HTMLTextAreaElement).value).toBe('30=muse-video-30s')
 await input.setValue('')
 expect(w.text()).toContain('30s · provider-base → muse-video-30s')
 expect(w.text()).toContain('5–30s · provider-base → provider-base (videoSpecs.useBase)')
 await w.get('#video-spec-form').trigger('submit');await flushPromises()
 await button(w,'videoSpecs.backToEdit').trigger('click');await flushPromises()
 expect(api.saveSpec).not.toHaveBeenCalled()
 expect(api.saveGroup).not.toHaveBeenCalled()
 expect(a.overrides['provider-base'].models_by_seconds).toEqual({'30':'muse-video-30s'})
})

it('previews the filtered default mapping for models that still allow 30 seconds',async()=>{
 const g=configuredGroup(),a=g.models[0].source!.accounts[0]
 a.defaults.max_seconds=30
 a.defaults.models_by_seconds={'30':'muse-video-30s'}
 a.overrides['provider-base']={max_seconds:30}
 api.admin.mockResolvedValueOnce({groups:[group],selected:g})
 const w=renderAdmin();await flushPromises()
 await openManagement(w,'videoSpecs.tabSpec')
 const form=w.get('#video-spec-form')
 const confirm=vi.spyOn(window,'confirm').mockReturnValue(true)
 try{await form.get('[data-testid="video-spec-target"]').setValue('defaults')}finally{confirm.mockRestore()}
 const max=form.findAll('input[type="number"]').find(input=>(input.element as HTMLInputElement).value==='30')!
 await max.setValue('10')
 expect(w.text()).toContain('videoSpecs.beforeSwitch · 30s · provider-base → muse-video-30s')
 expect(w.text()).toContain('videoSpecs.afterSwitch · 5–30s · provider-base → provider-base (videoSpecs.useBase)')
 await form.trigger('submit');await flushPromises()
 await button(w,'videoSpecs.backToEdit').trigger('click');await flushPromises()
 expect(api.saveSpec).not.toHaveBeenCalled()
 expect(a.defaults.models_by_seconds).toEqual({'30':'muse-video-30s'})
 api.saveSpec.mockResolvedValueOnce({expected_revision:'revision-two'})
 await form.trigger('submit');await flushPromises()
 await button(w,'videoSpecs.confirmImpact').trigger('click');await flushPromises()
 expect(api.saveSpec.mock.calls[0][1].spec.models_by_seconds).toEqual({})
})

it('discards duration drafts when repair pagination reuses the first index on another account',async()=>{
 const g=groupFixture();g.models=[]
 api.admin.mockResolvedValueOnce({groups:[group],selected:g})
 const first={...sourceFixture(),base_model:undefined}
 const second={...first,account_id:81,name:'other',defaults:{...first.defaults,default_seconds:8}}
 api.repairAccounts.mockResolvedValueOnce({accounts:[first],has_more:true}).mockResolvedValueOnce({accounts:[second],has_more:false})
 const w=renderAdmin();await flushPromises()
 await button(w,'videoSpecs.repairSpec').trigger('click');await flushPromises()
 const mode=()=>w.findAll('#video-spec-form select').find(el=>el.find('option[value="discrete"]').exists())!
 const durations=()=>w.get('[placeholder="5, 10, 15"]')
 await mode().setValue('discrete')
 await durations().setValue('5,10')
 await mode().setValue('range')
 const confirm=vi.spyOn(window,'confirm').mockReturnValue(true)
 try{await button(w,'myVideos.next').trigger('click');await flushPromises()}finally{confirm.mockRestore()}
 expect(w.get('#video-spec-form').text()).toContain('#81')
 await mode().setValue('discrete')
 expect((durations().element as HTMLInputElement).value).toBe('8')
 expect(api.saveSpec).not.toHaveBeenCalled()
})
