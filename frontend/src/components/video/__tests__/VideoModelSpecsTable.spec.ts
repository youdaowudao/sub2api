import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { reactive } from 'vue'
import type { AdminVideoCatalogGroup, VideoCatalogModel, VideoSettingsSource } from '@/api/videoModels'
import VideoModelSpecsTable from '../VideoModelSpecsTable.vue'
import type { ChannelModelPricing } from '@/api/admin/channels'

const auth=reactive({user:{id:1},isAuthenticated:true,isLoggingOut:false,logoutVersion:0,token:'synthetic'})
vi.mock('@/stores/auth',()=>({useAuthStore:()=>auth}))
const api=vi.hoisted(()=>({user:vi.fn(),admin:vi.fn(),saveGroup:vi.fn(),saveSpec:vi.fn(),repairAccounts:vi.fn()}))
vi.mock('@/api/videoModels',()=>({videoModelsAPI:api}))
vi.mock('@/composables/useClipboard',()=>({useClipboard:()=>({copyToClipboard:vi.fn()})}))
vi.mock('vue-i18n',async(importOriginal)=>({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n:()=>({t:(key:string)=>key})
}))
enableAutoUnmount(afterEach)

const group={id:7,name:'Group seven',status:'active',sort_order:1}
const fixture=(id:string,rank:number):VideoCatalogModel=>({
  id, video:{protocol:'openai_video_relay',operations:['create'],max_create_body_bytes:1024,
    presentation:{note:'Recommended '+id,rank},
    combinations:[{resolution:'720p',seconds:{min:5,max:10},references:{max_images:0,max_audios:2,min_videos:0},price:{amount:0.53,unit:'per_output_second'}}]},
})
const groupFixture=():AdminVideoCatalogGroup=>({...group,models:[fixture('video-a',1),fixture('video-b',2)],enabled:true,
 updated_at:'2026-12-02T04:00:00Z',rate_multiplier:1,video_rate_independent:false,price_cards:[],
 presentation:{'video-a':{note:'Recommended video-a',rank:1},'video-b':{rank:2}}})
const button=(wrapper:ReturnType<typeof mount>,label:string)=>wrapper.findAll('button').find(b=>b.text()===label)!
beforeEach(()=>{
  vi.clearAllMocks()
  auth.user.id=1;auth.logoutVersion=0;auth.isAuthenticated=true;auth.isLoggingOut=false
  localStorage.setItem('auth_token','fixture.'+btoa(JSON.stringify({user_id:1,sid:'fixture-session'}))+'.synthetic')
  api.user.mockResolvedValue({groups:[{...group,models:[fixture('video-a',1)]},{...group,id:8,name:'Group eight',models:[fixture('video-c',1)]}]})
  api.admin.mockResolvedValue({groups:[group],selected:groupFixture()})
  api.saveGroup.mockResolvedValue({id:7,updated_at:'2026-12-02T04:01:00Z',video_presentation:{'video-a':{note:'Updated',rank:1},'video-b':{rank:2}}})
})
describe('VideoModelSpecsTable',()=>{
  it('renders actual model ID, known zero, note and selling price; switches user groups locally',async()=>{
    const wrapper=mount(VideoModelSpecsTable,{global:{stubs:{Teleport:true}}})
    await flushPromises()
    expect(wrapper.text()).toContain('video-a')
    expect(wrapper.text()).toContain('Recommended video-a')
    expect(wrapper.text()).toContain('videoSpecs.images 0')
    expect(wrapper.text()).toContain('$0.53')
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
    expect(wrapper.text()).toContain('$0.53')
    expect(wrapper.text()).toContain('modelPlaza.video.referenceAdditional')
  })
  it('saves inline note in the same group without reloading catalog',async()=>{
    const wrapper=mount(VideoModelSpecsTable,{props:{admin:true},global:{stubs:{Teleport:true,VueDraggable:{template:'<div><slot /></div>'}}}})
    await flushPromises()
    await button(wrapper,'videoSpecs.editNote').trigger('click')
    await wrapper.get('textarea').setValue('Updated')
    await button(wrapper,'common.save').trigger('click')
    await flushPromises()
    expect(api.saveGroup).toHaveBeenCalledWith(7,{expected_updated_at:'2026-12-02T04:00:00Z',video_presentation_patch:{notes:{'video-a':'Updated'}}},expect.objectContaining({sessionGuard:expect.any(Function)}))
    expect(wrapper.text()).toContain('Updated')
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
    Teleport:true,BaseDialog:{props:['show'],template:'<div v-if="show"><slot /><slot name="footer" /></div>'},
    VueDraggable:{template:'<div><slot /></div>'}
  }}})
}
describe('real video configuration editor',()=>{
  it('edits the selected actual price card, strips metadata, retains draft on error and refreshes once on success',async()=>{
    const g=configuredGroup()
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    const updated=configuredGroup();updated.updated_at='2026-12-02T04:01:00Z'
    api.admin.mockResolvedValueOnce({groups:[group],selected:updated})
    api.saveGroup.mockRejectedValueOnce({message:'Conflict, retry',status:409})
    const wrapper=renderAdmin();await flushPromises()
    await button(wrapper,'videoSpecs.editPrice').trigger('click')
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
    await button(wrapper,'videoSpecs.editSpec').trigger('click')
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
    await form.trigger('submit');await flushPromises()
    expect(api.saveSpec).toHaveBeenCalledWith(42,{group_id:7,target:'override',base_model:'provider-base',expected_revision:'revision-one',spec:{resolutions:['1080p']}},expect.objectContaining({sessionGuard:expect.any(Function)}))
    expect(api.admin).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('videoSpecs.savedUnconfirmed')
    expect(button(wrapper,'videoSpecs.editSpec').attributes('disabled')).toBeDefined()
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
    await form.trigger('submit');await flushPromises()
    expect(api.saveSpec.mock.calls[0][1]).toMatchObject({group_id:7,target:'defaults',expected_revision:'revision-one'})
  })
  it('does not classify a temporarily unavailable catalog as downlisted',async()=>{
    const g=groupFixture();g.models=[];g.video_catalog='temporarily_unavailable'
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    const wrapper=renderAdmin();await flushPromises()
    expect(wrapper.text()).not.toContain('videoSpecs.pendingNotes')
    expect(wrapper.text()).not.toContain('videoSpecs.clearNote')
  })
  it('discards old identity data and separately reports permission failure',async()=>{
    const wrapper=renderAdmin();await flushPromises()
    await button(wrapper,'videoSpecs.editNote').trigger('click')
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
      await form.trigger('submit');await flushPromises()
      expect(api.saveSpec.mock.calls[0][1]).toEqual({group_id:7,target:'override',base_model:'future-provider',expected_revision:'revision-one',spec:{reference_format:'single_video_url'}})
      expect(form.get('[role="alert"]').text()).toContain(invalidMessage)
      expect(format.element.value).toBe('single_video_url')
      expect(api.admin).toHaveBeenCalledTimes(1)
      await form.get('[data-testid="video-reference-custom"]').setValue(true)
      await form.get('[data-testid="video-reference-max_images"]').setValue(0)
      await form.get('[data-testid="video-reference-max_videos"]').setValue(1)
      await form.get('[data-testid="video-reference-require_image_or_video"]').setValue(true)
      await form.trigger('submit');await flushPromises()
      expect(api.saveSpec.mock.calls[1][1]).toEqual({group_id:7,target:'override',base_model:'future-provider',expected_revision:'revision-one',spec:savedSpec})
      expect(api.admin).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).not.toContain('videoSpecs.savedUnconfirmed')
      const reopened=await openMapped()
      expect(reopened.get<HTMLSelectElement>('[data-testid="video-model-reference-format"]').element.value).toBe('single_video_url')
      expect(reopened.get<HTMLInputElement>('[data-testid="video-reference-max_videos"]').element.value).toBe('1')
      await reopened.get('[data-testid="video-model-reference-format"]').setValue('')
      expect(reopened.get<HTMLInputElement>('[data-testid="video-reference-max_videos"]').element.value).toBe('1')
      expect(reopened.get<HTMLInputElement>('[data-testid="video-reference-custom"]').element.checked).toBe(true)
      await reopened.get('[data-testid="video-reference-custom"]').setValue(false)
      await reopened.trigger('submit');await flushPromises()
      expect(api.saveSpec.mock.calls[2][1]).toEqual({group_id:7,target:'override',base_model:'future-provider',expected_revision:'revision-two',spec:{}})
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
    await form.trigger('submit');await flushPromises()
    confirm.mockRestore()
    expect(api.saveSpec.mock.calls[0][1]).toMatchObject({group_id:7,target:'override',base_model:'provider-other',spec:{resolutions:['480p']}})
    expect(api.repairAccounts).not.toHaveBeenCalled()
  })
  it('does not crash or display a false price when a historical card has no model list',async()=>{
    const g=groupFixture();g.models=[]
    g.price_cards=[{...priceFixture,models:null as unknown as string[],video_rules:undefined,intervals:[{min_tokens:0,max_tokens:null,tier_label:'720p',input_price:0.1,output_price:null,cache_write_price:null,cache_read_price:null,input_multiplier:null,output_multiplier:null,cache_write_multiplier:null,cache_read_multiplier:null,per_request_price:null,sort_order:1}]}]
    api.admin.mockResolvedValueOnce({groups:[group],selected:g})
    api.repairAccounts.mockResolvedValue({accounts:[sourceFixture()],has_more:false})
    const wrapper=renderAdmin();await flushPromises()
    expect(wrapper.text()).toContain('videoSpecs.invalidCardHint')
    expect(wrapper.text()).not.toContain('$null')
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
    const original = ['model', 'output', 'references', 'selling', 'actions']
    const rows = wrapper.findAll('tbody')[0].findAll('tr')
    expect(rows).toHaveLength(2)
    expect(keys('thead th')).toEqual(original)
    for (const row of rows) {
      expect(row.findAll('th,td').map(cell => cell.attributes('data-col-key'))).toEqual(original)
    }
    expect(rows[0].find('[data-col-key="model"]').text()).toContain('Recommended video-a')
    expect(rows[1].find('[data-col-key="model"]').text()).toBe('')
    expect(rows[1].find('[data-col-key="actions"]').text()).toBe('')
    expect(rows[1].find('[data-col-key="selling"]').text()).toContain('$1.25')
    expect(wrapper.findAll('thead [data-test="col-resizer"]')).toHaveLength(5)
    await wrapper.get('thead [data-col-key="output"] [data-test="col-reorder"]').trigger('keydown.right')
    const rearranged = ['model', 'references', 'output', 'selling', 'actions']
    expect(keys('thead th')).toEqual(rearranged)
    for (const row of wrapper.findAll('tbody')[0].findAll('tr')) {
      expect(row.findAll('th,td').map(cell => cell.attributes('data-col-key'))).toEqual(rearranged)
      expect(row.find('[data-col-key="output"]').classes()).toContain('spec-output')
      expect(row.find('[data-col-key="references"]').classes()).toContain('spec-material')
      expect(row.find('[data-col-key="selling"]').classes()).toContain('spec-selling')
    }
    expect(wrapper.findAll('tbody')[0].findAll('tr')[1].find('[data-col-key="output"]').text()).toContain('1080p')
    expect(api.saveGroup).not.toHaveBeenCalled()
    expect(api.admin).toHaveBeenCalledTimes(1)
  })
})
