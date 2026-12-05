import { enableAutoUnmount, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it } from 'vitest'
import { createI18n } from 'vue-i18n'
import PricingEntryCard from '../PricingEntryCard.vue'
import VideoPriceWarnings from '../VideoPriceWarnings.vue'
import VideoPriceRulesField from '../VideoPriceRulesField.vue'
import { createDefaultTimePricingForm,type PricingFormEntry } from '../types'
import type { VideoRelayPriceRule } from '@/types/videoRelay'
import en from '@/i18n/locales/en/admin/videoRelay'
import channels from '@/i18n/locales/en/admin/channels'

enableAutoUnmount(afterEach)
const i18n=()=>createI18n({legacy:false,locale:'en',messages:{en:{admin:{...en,...channels},common:{delete:'Delete',close:'Close'}}}})
function createEntry():PricingFormEntry {
  return {models:[],billing_mode:'video',input_price:null,output_price:null,cache_write_price:null,cache_read_price:null,image_input_price:null,image_output_price:null,per_request_price:0.48,intervals:[],time_pricing:createDefaultTimePricingForm()}
}
describe('video rule pricing',()=>{
  it('switches only the group price style and clears hidden legacy prices',async()=>{
    const wrapper=mount(PricingEntryCard,{props:{entry:createEntry(),platform:'openai',customerVideoPricing:true,enableVideoRules:true},global:{plugins:[i18n()],stubs:{Select:true,ModelTagInput:true}}})
    const mode=wrapper.findAll('select').find(s=>s.find('option[value="rules"]').exists())!
    await mode.setValue('rules')
    const updated=wrapper.emitted('update')!.at(-1)![0] as PricingFormEntry
    expect(updated.per_request_price).toBeNull()
    expect(updated.intervals).toEqual([])
    expect(updated.video_rules).toHaveLength(1)
    await wrapper.setProps({entry:updated})
    const rows=wrapper.getComponent(VideoPriceRulesField)
    await rows.find('input[step="any"]').setValue('7.2')
    expect(updated.video_rules![0].price).toBe(7.2)
    await mode.setValue('legacy')
    const old=wrapper.emitted('update')!.at(-1)![0] as PricingFormEntry
    expect(old.video_rules).toBeUndefined()
    expect(old.per_request_price).toBeNull()
    await wrapper.setProps({entry:createEntry(),enableVideoRules:false})
    expect(wrapper.find('option[value="rules"]').exists()).toBe(false)
  })
  it('allows dynamic drafts, preserves explicit zero and clears on removal of reference condition', async()=>{
    const row:VideoRelayPriceRule={resolution:'720p',min_seconds:5,max_seconds:10,unit:'per_second',price:0.53,has_reference_video:true,reference_billing_mode:'reference_seconds',reference_price:0}
    const wrapper=mount(VideoPriceRulesField,{props:{modelValue:[row]},global:{plugins:[i18n()]}})
    const mode=wrapper.findAll('select').find(s=>s.find('option[value="reference_seconds"]').exists())!
    expect(mode.attributes('disabled')).toBeUndefined()
    expect(wrapper.text()).toContain('Base output price plus reference seconds')
    await wrapper.find('input[step="any"]').setValue('0.55')
    expect(row.reference_price).toBe(0)
    expect(row.reference_billing_mode).toBe('reference_seconds')
    await wrapper.get('input[type="checkbox"]').setValue(false)
    expect(row).not.toHaveProperty('reference_price')
    expect(row).not.toHaveProperty('reference_billing_mode')
  })
  it('retains warning details and distinguishes incomplete comparison and replay',async()=>{
    const wrapper=mount(VideoPriceWarnings,{props:{warnings:[{reason:'below_threshold',account_name:'Video A',group_name:'Group B',model:'m',resolution:'720p',min_seconds:5,max_seconds:5,selling_amount:0.7,cost_amount:0.6,selling_unit:'per_second',cost_unit:'per_item'},{reason:'comparison_unavailable'}],replayed:true},global:{plugins:[i18n()]}})
    expect(wrapper.text()).toContain('below the estimated cost × (1 + margin warning line)')
    expect(wrapper.text()).toContain('could not be compared')
    expect(wrapper.text()).toContain('repeated submission')
    expect(wrapper.text()).toContain('Video A')
    await wrapper.get('button').trigger('click')
    expect(wrapper.emitted('close')).toHaveLength(1)
  })
})

describe('bounded video price warnings',()=>{
  it('shows the exact merged warning total, truncation and reason counts',()=>{
    const wrapper=mount(VideoPriceWarnings,{props:{warnings:[{reason:'missing_information',count:2,missing_reasons:{missing_price:2,missing_cost:2},account_name:'Video A'}],total:202,truncated:true},global:{plugins:[i18n()]}})
    expect(wrapper.text()).toContain('202 warnings')
    expect(wrapper.text()).toContain('prioritizing low prices')
    expect(wrapper.text()).toContain('A comparable selling price is missing.')
    expect(wrapper.text()).toContain('A comparable cost is missing.')
  })
})
