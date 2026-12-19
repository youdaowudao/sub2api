import { mount, enableAutoUnmount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import { ref, defineComponent } from 'vue'
import OpenAIVideoSettingsField from '../OpenAIVideoSettingsField.vue'
import { collectVideoRelayQuoteCandidates, channelAllowsVideoQuote } from '../videoRelayQuoteCandidates'
import VideoRelayAdvancedSettings from '../VideoRelayAdvancedSettings.vue'
import type { VideoRelayQuoteGroup } from '@/types/videoRelay'
import { defaultOpenAIVideoSettings, readOpenAIVideoSettings, videoRelaySettingsPayload, type OpenAIVideoSettings, type VideoRelayModelOverride } from '../openAIVideoSettings'
import en from '@/i18n/locales/en/admin/videoRelay'

enableAutoUnmount(afterEach)
const videoGroup = (models: string[]): VideoRelayQuoteGroup => ({id:1,name:'Fixture group',platform:'openai',rate_multiplier:1,video_rate_independent:false,video_rate_multiplier:1,model_pricing:[{models,billing_mode:'video',per_request_price:0.7,intervals:[]}],channel:null} as unknown as VideoRelayQuoteGroup)
const i18n = () => createI18n({ legacy:false,locale:'en',messages:{en:{admin:en,common:{delete:'Delete',all:'All'}}}})

describe('video relay account settings',()=>{
  it('uses one exact provider override, keeps empty and zero through a detached edit',async()=>{
    const initial:OpenAIVideoSettings={...defaultOpenAIVideoSettings(),cost_rules:[{resolution:'',min_seconds:5,max_seconds:10,unit:'per_item',price:0,has_reference_video:false}],model_overrides:{
      'provider-video':{allowed_seconds:[],models_by_seconds:{},cost_rules:[],expected_minutes:null,longest_observed_minutes:null,timing_note:''}
    }}
    const settings=ref(readOpenAIVideoSettings(initial))
    const wrapper=mount(defineComponent({
      components:{OpenAIVideoSettingsField},
      setup:()=>({settings}),
      template:'<OpenAIVideoSettingsField v-model="settings" :mappings="[{from:\'a\',to:\'provider-video\'},{from:\'b\',to:\'provider-video\'}]" />'
    }),{global:{plugins:[i18n()]}})
    expect(wrapper.text().match(/provider-video/g)).toHaveLength(1)
    expect(settings.value.model_overrides?.['provider-video']).toEqual(initial.model_overrides?.['provider-video'])
    expect(settings.value.cost_rules?.[0].price).toBe(0)
    const custom=wrapper.find('input[placeholder="1440p / 4k"]')
    await custom.setValue('4k')
    await custom.trigger('change')
    expect(settings.value.resolutions).toContain('2160p')
    expect(initial.resolutions).toEqual(['480p'])
    expect(wrapper.text()).toContain('Estimated time')
    await wrapper.findAll('button').find(b=>b.text()==='Remove override')!.trigger('click')
    expect(settings.value.model_overrides?.['provider-video']).toBeUndefined()
  })
  it('selects and clears the account root query protocol without creating a model override', async()=>{
    const settings = ref(defaultOpenAIVideoSettings())
    const wrapper=mount(defineComponent({
      components:{OpenAIVideoSettingsField},
      setup:()=>({settings,quotes:[videoGroup(['public-video'])]}),
      template:`<OpenAIVideoSettingsField v-model="settings" :quote-groups="quotes" :mappings="[{from:'public-video',to:'provider-video'}]" />`
    }),{global:{plugins:[i18n()]}})
    const select=wrapper.get<HTMLSelectElement>('[data-testid="video-status-identity"]')
    expect(select.element.value).toBe('strict')
    expect(wrapper.text()).toContain('Query identifier protocol')
    expect(wrapper.text()).toContain('Match returned task ID (default)')
    expect(wrapper.text()).toContain('Query by original submission ID; record other IDs only')
    expect(wrapper.text()).toContain('unfinished tasks on this account')
    expect(settings.value).not.toHaveProperty('status_identity')
    await select.setValue('path_bound')
    expect(settings.value.status_identity).toBe('path_bound')
    expect(videoRelaySettingsPayload(settings.value, true).status_identity).toBe('path_bound')
    await wrapper.findAll('button').find(b=>b.text()==='Edit model settings')!.trigger('click')
    expect(settings.value.model_overrides?.['provider-video']).toEqual({})
    expect(wrapper.findAll('[data-testid="video-status-identity"]')).toHaveLength(1)
    await select.setValue('strict')
    expect(settings.value).not.toHaveProperty('status_identity')
    expect(videoRelaySettingsPayload(settings.value, true)).not.toHaveProperty('status_identity')
  })
  it('reads only the recognized opt-in and leaves previous advanced values intact',()=>{
    const existing = {...defaultOpenAIVideoSettings(), status_identity: 'path_bound', allowed_seconds: [5, 10]}
    expect(readOpenAIVideoSettings(existing)).toEqual(existing)
    expect(videoRelaySettingsPayload(readOpenAIVideoSettings(existing), true)).toEqual(existing)
    for (const status_identity of [undefined, 'strict', null, 'unknown', 1]) {
      const draft = readOpenAIVideoSettings({...existing, status_identity})
      expect(draft).not.toHaveProperty('status_identity')
      expect(draft.allowed_seconds).toEqual([5, 10])
    }
    expect(videoRelaySettingsPayload({...defaultOpenAIVideoSettings(), status_identity: 'strict'}, true)).not.toHaveProperty('status_identity')
  })
  it('hides advanced input in simple mode without changing visible existing fields',()=>{
    const settings=readOpenAIVideoSettings({...defaultOpenAIVideoSettings(),resolutions:['1440p'],status_identity:'path_bound',model_overrides:{base:{reference_format:'single_video_url'}}})
    const wrapper=mount(OpenAIVideoSettingsField,{props:{modelValue:settings,advanced:false},global:{plugins:[i18n()]}})
    expect(wrapper.find('[data-testid="video-price-rules"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="video-reference-limits"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="video-reference-format"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="video-model-reference-format"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="video-status-identity"]').exists()).toBe(false)
    expect(settings.status_identity).toBe('path_bound')
    expect(settings.model_overrides?.base.reference_format).toBe('single_video_url')
    expect(videoRelaySettingsPayload(settings, false)).toEqual({
      resolutions: ['1440p'], min_seconds: 5, max_seconds: 30, default_seconds: 5
    })
    expect(wrapper.find('[data-testid="openai-video-resolution-1440p"]').exists()).toBe(true)
    expect(wrapper.text()).not.toContain('Model-specific video settings')
  })
})

describe('video relay model classification',()=>{
  it('only derives video base rows from the effective public price card, retains explicit overrides and selected unavailable rows', async()=>{
    const settings=ref<OpenAIVideoSettings>({...defaultOpenAIVideoSettings(),model_overrides:{'existing-override':{max_seconds:40}}})
    const group=videoGroup(['public-*'])
    group.model_pricing.unshift({models:['public-image'],billing_mode:'per_request',per_request_price:0.4} as any)
    group.channel={id:3,mapping:{openai:{'public-a':'alias-a','public-b':'alias-b'}},pricing:[],restrict_models:false,billing_model_source:'requested'}
    const quotes=ref<VideoRelayQuoteGroup[]>([group])
    const complete=ref(true)
    const mappings=[{from:'alias-a',to:'base-a'},{from:'alias-b',to:'base-b'},{from:'public-image',to:'ordinary-image'},{from:'ordinary-text',to:'ordinary-text'}]
    const wrapper=mount(defineComponent({components:{OpenAIVideoSettingsField},setup:()=>({settings,quotes,complete,mappings}),template:`<OpenAIVideoSettingsField v-model="settings" :quote-groups="quotes" :quote-groups-complete="complete" :mappings="mappings" bulk-enabled />`}),{global:{plugins:[i18n()]}})
    const names=()=>wrapper.findAll<HTMLInputElement>('[data-testid="video-relay-select-model"]').map(row=>row.element.value)
    expect(names()).toEqual(['base-a','base-b','existing-override'])
    expect(wrapper.text()).not.toContain('Associated selling prices')
    expect(wrapper.text()).not.toContain('关联分组售价')
    expect(wrapper.text()).not.toContain('ordinary-image')
    expect(wrapper.text()).not.toContain('ordinary-text')
    expect(wrapper.text()).toContain('No matching currently offered video pricing card')
    await wrapper.get('[data-testid="video-relay-select-all"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-open-bulk"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-bulk-preview"]').trigger('click')
    complete.value=false
    quotes.value=[]
    await wrapper.vm.$nextTick()
    expect(names()).toEqual(['existing-override','base-a','base-b'])
    expect(wrapper.findAll<HTMLInputElement>('[data-testid="video-relay-select-model"]').every(row=>row.element.checked)).toBe(true)
    expect(wrapper.find('[data-testid="video-relay-bulk-apply"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="video-relay-open-bulk"]').attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('Pricing could not be fully checked')
    quotes.value=[group]
    complete.value=true
    await wrapper.vm.$nextTick()
    expect(wrapper.get('[data-testid="video-relay-open-bulk"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('input[placeholder="Exact provider model name"]').setValue('future-base')
    await wrapper.findAll('button').filter(b=>b.text()==='Edit model settings').at(-1)!.trigger('click')
    expect(settings.value.model_overrides?.['future-base']).toEqual({})
  })
  it('uses first matching wildcard price and labels only ambiguous channel/dynamic video regions as unverified',()=>{
    const group=videoGroup(['video-*'])
    group.model_pricing.unshift({models:['video-paid-*','video-image'],billing_mode:'token'} as any)
    group.channel={id:3,mapping:{openai:{'video-*':'base-a','video-overlap-*':'base-b','unrelated-*':'ordinary'}},pricing:[],restrict_models:false,billing_model_source:'requested'}
    const [candidates] = collectVideoRelayQuoteCandidates([group], [], [])
    expect(candidates.unknown).toEqual(['video-overlap-*'])
    expect(candidates.concrete).toEqual([{name:'video-*',base:'base-a',card:group.model_pricing[1],restricted:false}])
  })
  it('assigns the real public price card to each mapped base row',()=>{
    const group={
      id:1,name:'Group A',platform:'openai',rate_multiplier:1,video_rate_independent:false,video_rate_multiplier:1,
      model_pricing:[
        {models:['public-a'],billing_mode:'video',video_rules:[{resolution:'720p',min_seconds:5,max_seconds:10,unit:'per_item',price:0.7,has_reference_video:true}]},
        {models:['public-b'],billing_mode:'video',video_rules:[{resolution:'720p',min_seconds:5,max_seconds:10,unit:'per_item',price:0.9,has_reference_video:false}]},
      ],
      channel:null
    } as unknown as VideoRelayQuoteGroup
    const mappings=[{from:'public-a',to:'base-a'},{from:'public-b',to:'base-b'}]
    const [candidates] = collectVideoRelayQuoteCandidates([group], mappings, [])
    expect(candidates.concrete).toEqual([
      {name:'public-a',base:'base-a',card:group.model_pricing[0],restricted:false},
      {name:'public-b',base:'base-b',card:group.model_pricing[1],restricted:false},
    ])
    expect(candidates.concrete[0].card.video_rules?.[0].has_reference_video).toBe(true)
    expect(candidates.concrete[1].card.video_rules?.[0].has_reference_video).toBe(false)
  })
})

describe('video relay channel restriction sources and timing readback',()=>{
  it('uses requested, mapped/response/default, or actual upstream names for restrictions',()=>{
    const base={
      id:1,name:'Group A',platform:'openai',rate_multiplier:1,video_rate_independent:false,video_rate_multiplier:1,
      model_pricing:[{models:['public-a'],billing_mode:'video',video_rules:[{resolution:'720p',min_seconds:5,max_seconds:10,unit:'per_item',price:0.7,has_reference_video:false}]}],
      channel:{id:3,mapping:{openai:{'public-a':'channel-a'}},restrict_models:true,pricing:[{platform:'openai',models:['channel-a']}],billing_model_source:'response_model'}
    } as unknown as VideoRelayQuoteGroup
    for(const source of ['response_model','channel_mapped','','requested','upstream']){
      const group={...base,channel:{...base.channel!,billing_model_source:source}}
      const [candidates] = collectVideoRelayQuoteCandidates([group], [{from:'channel-a',to:'base-a'}], [])
      expect(candidates.concrete).toHaveLength(1)
      expect(candidates.concrete[0]).toMatchObject({name:'public-a',base:'base-a',restricted:source==='requested'||source==='upstream'})
    }
    const group={...base,channel:{...base.channel!,billing_model_source:'upstream',pricing:[{platform:'openai',models:['base-a']}]}}
    const [candidates] = collectVideoRelayQuoteCandidates([group], [{from:'channel-a',to:'base-a'}], [])
    expect(candidates.concrete[0].restricted).toBe(false)
    expect(channelAllowsVideoQuote(group,'base-a')).toBe(true)
    expect(channelAllowsVideoQuote(group,'other-upstream')).toBe(false)
  })
  it('renders inherited values, explicit values and explicit clear after re-opening saved settings',async()=>{
    const defaults={...defaultOpenAIVideoSettings(),expected_minutes:2,longest_observed_minutes:6,timing_note:'fixture samples'}
    const row=ref<VideoRelayModelOverride>({})
    const wrapper=mount(defineComponent({components:{VideoRelayAdvancedSettings},setup:()=>({row,defaults}),template:'<VideoRelayAdvancedSettings v-model="row" :defaults="defaults" />'}),{global:{plugins:[i18n()]}})
    expect(wrapper.text()).toContain('Inherited: 2')
    expect(wrapper.text()).toContain('Inherited: 6')
    expect(wrapper.text()).toContain('Inherited: fixture samples')
    const custom=wrapper.findAll('label').find(label=>label.text().includes('Override estimated waiting information'))!
    await custom.get('input').setValue(true)
    expect(wrapper.text()).toContain('Explicit: 2')
    await wrapper.findAll('button').find(button=>button.text()==='Clear waiting information')!.trigger('click')
    expect(row.value).toMatchObject({expected_minutes:null,longest_observed_minutes:null,timing_note:''})
    expect(wrapper.text()).toContain('Not filled')
    const saved=readOpenAIVideoSettings({...defaults,model_overrides:{base:row.value}})
    const reopened=mount(VideoRelayAdvancedSettings,{props:{modelValue:saved.model_overrides!.base,defaults:saved},global:{plugins:[i18n()]}})
    expect(reopened.text()).toContain('Not filled')
    expect(reopened.text()).not.toContain('Inherited: 2')
    expect(reopened.text()).not.toContain('Inherited: fixture samples')
  })
})

describe('reference material settings',()=>{
  it('keeps FIT H3 on one model across save and reopen without changing defaults or prices', async () => {
    const initial: OpenAIVideoSettings = {
      ...defaultOpenAIVideoSettings(),
      model_overrides: {
        'minimax H3-self': { resolutions: ['480p', '768p'], max_seconds: 15, cost_rules: [] },
        wan: { max_seconds: 30 }
      }
    }
    const settings = ref(readOpenAIVideoSettings(initial))
    const render = () => mount(defineComponent({
      components: { OpenAIVideoSettingsField },
      setup: () => ({ settings }),
      template: '<OpenAIVideoSettingsField v-model="settings" />'
    }), { global: { plugins: [i18n()] } })
    const wrapper = render()
    const selector = '[data-testid="video-model-reference-format"]'
    await wrapper.findAll(selector)[0].setValue('fit_h3')
    expect(wrapper.text()).toContain('9 image links')
    expect(settings.value.model_overrides?.['minimax H3-self']).toEqual({
      ...initial.model_overrides!['minimax H3-self'], reference_format: 'fit_h3'
    })
    const limits = wrapper.findAll('[data-testid="video-reference-limits"]')[1]
    await limits.get('[data-testid="video-reference-custom"]').setValue(true)
    await limits.get('[data-testid="video-reference-max_images"]').setValue(9)
    await limits.get('[data-testid="video-reference-max_total"]').setValue(9)
    const saved = videoRelaySettingsPayload(settings.value, true)
    expect(saved.model_overrides?.['minimax H3-self'].reference_limits).toMatchObject({
      max_images: 9, max_total: 9, reference_resolutions: ['480p', '768p']
    })
    wrapper.unmount()
    settings.value = readOpenAIVideoSettings(saved)
    const reopened = render()
    const [h3, wan] = reopened.findAll<HTMLSelectElement>(selector)
    expect(h3.element.value).toBe('fit_h3')
    expect(wan.element.value).toBe('')
    await h3.setValue('')
    expect(settings.value.model_overrides?.['minimax H3-self']).not.toHaveProperty('reference_format')
    await reopened.findAll('[data-testid="video-reference-limits"]')[1].get('[data-testid="video-reference-custom"]').setValue(false)
    expect(settings.value).toEqual(initial)
  })
  it('selects a model-only single source, edits explicit limits and restores inheritance independently',async()=>{
    const initial:OpenAIVideoSettings={...defaultOpenAIVideoSettings(),reference_format:'frame_and_references',model_overrides:{base:{},other:{max_seconds:10}}}
    const settings=ref(readOpenAIVideoSettings(initial))
    const render=()=>mount(defineComponent({components:{OpenAIVideoSettingsField},setup:()=>({settings}),template:'<OpenAIVideoSettingsField v-model="settings" />'}),{global:{plugins:[i18n()]}})
    const wrapper=render()
    const root=wrapper.get('[data-testid="video-reference-format"]')
    expect(root.findAll('option').map(o=>o.element.value)).toEqual(['arrays','frame_and_references'])
    const select=wrapper.findAll<HTMLSelectElement>('[data-testid="video-model-reference-format"]')[0]
    expect(select.findAll('option').map(o=>o.element.value)).toEqual(['','arrays','frame_and_references','single_video_url','fit_h3'])
    await select.setValue('single_video_url')
    // Selecting a protocol does not manufacture limits or change inherited fields.
    expect(settings.value.model_overrides?.base).toEqual({reference_format:'single_video_url'})
    expect(wrapper.text()).toContain('Single source video must allow exactly one video and no other materials')
    const limits=wrapper.findAll('[data-testid="video-reference-limits"]')[1]
    await limits.get('[data-testid="video-reference-custom"]').setValue(true)
    await limits.get('[data-testid="video-reference-max_images"]').setValue(0)
    await limits.get('[data-testid="video-reference-max_videos"]').setValue(1)
    await limits.get('[data-testid="video-reference-require_image_or_video"]').setValue(true)
    const explicit={max_images:0,max_videos:1,max_audios:0,max_total:1,allow_first_frame:false,allow_last_frame:false,allow_image_base64:false,image_base64_max_bytes:0,base64_total_max_bytes:0,allow_audio_only:false,require_image_or_video:true,reference_resolutions:['480p']}
    const saved=JSON.parse(JSON.stringify(videoRelaySettingsPayload(settings.value,true)))
    expect(saved).toEqual({...initial,model_overrides:{base:{reference_format:'single_video_url',reference_limits:explicit},other:initial.model_overrides!.other}})
    expect(initial.model_overrides?.base).toEqual({})
    wrapper.unmount()
    settings.value=readOpenAIVideoSettings(saved)
    const reopened=render()
    const selected=reopened.findAll<HTMLSelectElement>('[data-testid="video-model-reference-format"]')[0]
    expect(selected.element.value).toBe('single_video_url')
    expect(reopened.findAll<HTMLSelectElement>('[data-testid="video-model-reference-format"]')[1].element.value).toBe('')
    await selected.setValue('')
    expect(settings.value.model_overrides?.base).toEqual({reference_limits:explicit})
    await reopened.findAll('[data-testid="video-reference-limits"]')[1].get('[data-testid="video-reference-custom"]').setValue(false)
    expect(settings.value).toEqual(initial)
  })
  it('sets general arrays and extended capabilities for one model under a frames account', async () => {
    const initial: OpenAIVideoSettings = {...defaultOpenAIVideoSettings(), reference_format:'frame_and_references', model_overrides:{old:{},next:{}}}
    const settings = ref(readOpenAIVideoSettings(initial))
    const wrapper = mount(defineComponent({components:{OpenAIVideoSettingsField},setup:()=>({settings}),template:'<OpenAIVideoSettingsField v-model="settings" />'}),{global:{plugins:[i18n()]}})
    await wrapper.findAll<HTMLSelectElement>('[data-testid="video-model-reference-format"]')[1].setValue('arrays')
    const limits = wrapper.findAll('[data-testid="video-reference-limits"]')[2]
    await limits.get('[data-testid="video-reference-custom"]').setValue(true)
    for (const key of ['allow_first_frame','allow_last_frame','allow_frames_with_references','allow_last_frame_without_first','count_frames_as_images','allow_previous_video','allow_mute_voice']) {
      await limits.get(`[data-testid="video-reference-${key}"]`).setValue(true)
    }
    await limits.get('[data-testid="video-reference-max_total"]').setValue(5)
    const saved = readOpenAIVideoSettings(videoRelaySettingsPayload(settings.value,true))
    expect(saved.reference_format).toBe('frame_and_references')
    expect(saved.model_overrides?.old).toEqual({})
    expect(saved.model_overrides?.next).toMatchObject({reference_format:'arrays',reference_limits:{allow_frames_with_references:true,allow_last_frame_without_first:true,count_frames_as_images:true,allow_previous_video:true,allow_mute_voice:true,max_total:5}})
    await limits.get('[data-testid="video-reference-allow_mute_voice"]').setValue(false)
    expect(settings.value.model_overrides?.next.reference_limits).not.toHaveProperty('allow_mute_voice')
  })
  it('saves a complete inherited block, explicit frame-only override and format, then reopens without dropping metadata',async()=>{
    const settings=ref<OpenAIVideoSettings>({...defaultOpenAIVideoSettings(),model_overrides:{base:{}}})
    const wrapper=mount(defineComponent({components:{OpenAIVideoSettingsField},setup:()=>({settings}),template:'<OpenAIVideoSettingsField v-model="settings" />'}),{global:{plugins:[i18n()]}})
    await wrapper.get('[data-testid="video-reference-format"]').setValue('frame_and_references')
    const entries=wrapper.findAll('[data-testid="video-reference-limits"]')
    await entries[0].get('[data-testid="video-reference-custom"]').setValue(true)
    expect(settings.value.reference_limits?.max_images).toBe(1)
    await entries[1].get('[data-testid="video-reference-custom"]').setValue(true)
    await entries[1].get('[data-testid="video-reference-max_images"]').setValue(0)
    await entries[1].get('[data-testid="video-reference-allow_first_frame"]').setValue(true)
    expect(settings.value.model_overrides?.base.reference_limits).toMatchObject({max_images:0,allow_first_frame:true,max_total:1,reference_resolutions:['480p']})
    expect(settings.value.reference_limits?.max_images).toBe(1)
    const metadata=entries[1].get('[data-testid="video-reference-upstream"]')
    await metadata.get('input[type="checkbox"]').setValue(true)
    await metadata.get('input[type="number"]').setValue(3)
    await metadata.get('select').setValue('true')
    expect(settings.value.model_overrides?.base.reference_upstream_limits).toMatchObject({video_min_seconds:3,video_total_le_output:true})
    const reopened=readOpenAIVideoSettings(JSON.parse(JSON.stringify(settings.value)))
    expect(reopened.reference_format).toBe('frame_and_references')
    expect(reopened.model_overrides?.base.reference_limits).toEqual(settings.value.model_overrides?.base.reference_limits)
    expect(reopened.model_overrides?.base.reference_upstream_limits).toEqual(settings.value.model_overrides?.base.reference_upstream_limits)
    await entries[1].get('[data-testid="video-reference-custom"]').setValue(false)
    expect(settings.value.model_overrides?.base.reference_limits).toBeUndefined()
  })
})

it('retains the full continuous range and independent discrete draft when switching back',async()=>{
 const row=ref({...defaultOpenAIVideoSettings(),min_seconds:5,max_seconds:30,default_seconds:5,models_by_seconds:{'30':'muse-video-30s'}})
 const w=mount(defineComponent({components:{VideoRelayAdvancedSettings},setup:()=>({row}),template:'<VideoRelayAdvancedSettings v-model="row" spec-only />'}),{global:{plugins:[i18n()]}})
 await w.get('select').setValue('discrete')
 await w.get('[placeholder="5, 10, 15"]').setValue('5,10')
 expect(row.value.max_seconds).toBe(10)
 await w.get('select').setValue('range')
 expect(row.value.max_seconds).toBe(30)
 expect(row.value.models_by_seconds['30']).toBe('muse-video-30s')
 await w.get('select').setValue('discrete')
 expect(row.value.allowed_seconds).toEqual([5,10])
})

it('keeps inherited defaults distinct from explicit duration overrides for each mode',async()=>{
 const defaults={...defaultOpenAIVideoSettings(),min_seconds:5,max_seconds:30,default_seconds:5}
 const row=ref<VideoRelayModelOverride>({max_seconds:30,allowed_seconds:[]})
 const w=mount(defineComponent({components:{VideoRelayAdvancedSettings},setup:()=>({row,defaults}),template:'<VideoRelayAdvancedSettings v-model="row" :defaults="defaults" spec-only />'}),{global:{plugins:[i18n()]}})
 await w.get('select').setValue('discrete')
 await w.get('[placeholder="5, 10, 15"]').setValue('10,20')
 row.value.default_seconds=10
 await w.get('select').setValue('range')
 expect(row.value).toEqual({max_seconds:30,allowed_seconds:[]})
 expect(Object.hasOwn(row.value,'default_seconds')).toBe(false)
 await w.get('select').setValue('discrete')
 expect(row.value).toEqual({max_seconds:30,allowed_seconds:[10,20],default_seconds:10})
})

it('offers a newly selected Composite group only when it has a relay rule card', () => {
  const legacy = { ...videoGroup(['legacy-model']), id: 2, platform: 'composite' }
  const relay = {
    ...videoGroup(['public-model']),
    id: 3,
    platform: 'composite',
    model_pricing: [{
      ...videoGroup(['public-model']).model_pricing[0],
      platform: 'openai',
      video_rules: [{ resolution: '720p', min_seconds: 5, max_seconds: 10, unit: 'per_item', price: 0.7, has_reference_video: false }],
    }],
  }
  const [legacyCandidates, relayCandidates] = collectVideoRelayQuoteCandidates(
    [legacy, relay], [{ from: 'public-model', to: 'base-model' }], [],
  )
  expect(legacyCandidates.concrete).toEqual([])
  expect(relayCandidates.concrete).toEqual([
    { name: 'public-model', base: 'base-model', card: relay.model_pricing[0], restricted: false },
  ])
})
