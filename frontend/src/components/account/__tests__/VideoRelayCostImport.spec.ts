import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { createI18n } from 'vue-i18n'
import { defineComponent, ref } from 'vue'
import OpenAIVideoSettingsField from '../OpenAIVideoSettingsField.vue'
import { defaultOpenAIVideoSettings, type OpenAIVideoSettings } from '../openAIVideoSettings'
import type { VideoPricingPreviewResult, VideoRelayPriceRule, VideoRelayQuoteGroup } from '@/types/videoRelay'
import en from '@/i18n/locales/en/admin/videoRelay'

const { preview } = vi.hoisted(() => ({ preview: vi.fn() }))
vi.mock('@/api/admin/accounts', () => ({ previewVideoPricing: preview }))
enableAutoUnmount(afterEach)

const rule: VideoRelayPriceRule = { resolution: '480p', min_seconds: 5, max_seconds: 30, unit: 'per_item', price: 1.25, has_reference_video: false }
const fixture = (): VideoPricingPreviewResult => ({
  upstream_groups: ['default'], upstream_group: 'default', group_ratio: '1.25',
  conversion_factor: '2', fetched_at: '2026-11-29T12:00:00Z', rows: [
    { model: 'base-a', spec: defaultOpenAIVideoSettings(), old_cost_rules: [], cost_inherited: true,
      segments: [{ resolution: '480p', min_seconds: 5, max_seconds: 30, final_model: 'base-a', unit: 'per_item', upstream_price: '0.5', price: 1.25 }], cost_rules: [rule] },
    { model: 'base-b', spec: defaultOpenAIVideoSettings(), old_cost_rules: [], cost_inherited: false,
      segments: [], reason: 'unsupported_pricing' }
  ]
})

function setup(advanced = true, bulkEnabled = true) {
  const original: OpenAIVideoSettings = {
    ...defaultOpenAIVideoSettings(), cost_rules: [],
    model_overrides: { 'base-b': { cost_rules: [], timing_note: 'samples' }, 'other': { resolutions: ['720p'], default_seconds: 7 } }
  }
  const settings = ref(JSON.parse(JSON.stringify(original)) as OpenAIVideoSettings)
  const base = ref('https://pricing.example.com/tenant/v1')
  const proxy = ref<number | null>(9)
  const enabled = ref(bulkEnabled)
  const quotes = [{id:1,name:'Fixture group',platform:'openai',rate_multiplier:1,video_rate_independent:false,video_rate_multiplier:1,model_pricing:[{models:['public-a','public-b','other-a'],billing_mode:'video',per_request_price:1,intervals:[]}],channel:null}] as unknown as VideoRelayQuoteGroup[]
  const wrapper = mount(defineComponent({
    components: { OpenAIVideoSettingsField },
    setup: () => ({ settings, base, proxy, enabled, advanced, quotes }),
    template: '<OpenAIVideoSettingsField v-model="settings" :advanced="advanced" :quote-groups="quotes" :bulk-enabled="enabled" :pricing-base-url="base" :pricing-proxy-id="proxy" :mappings="[{from:\'public-a\',to:\'base-a\'},{from:\'other-a\',to:\'base-a\'},{from:\'public-b\',to:\'base-b\'}]" />'
  }), { global: { plugins: [createI18n({ legacy: false, locale: 'en', messages: { en: { admin: en, common: { cancel: 'Cancel' } } } })] } })
  return { wrapper, settings, original, base, proxy, enabled }
}

async function open(wrapper: ReturnType<typeof setup>['wrapper']) {
  await wrapper.get('input[data-testid="video-relay-select-model"][value="base-a"]').setValue(true)
  await wrapper.get('input[data-testid="video-relay-select-model"][value="base-b"]').setValue(true)
  await wrapper.get('[data-testid="video-relay-open-cost"]').trigger('click')
  expect(wrapper.get('[data-testid="video-relay-cost-preview"]').attributes('disabled')).toBeDefined()
  await wrapper.get('[data-testid="video-relay-cost-factor"]').setValue('2')
}

describe('video cost import in the original account settings', () => {
  beforeEach(() => { preview.mockReset() })

  it('is explicit, limits the request to selected draft rows, previews and applies only selected costs', async () => {
    const { wrapper, settings, original } = setup()
    expect(preview).not.toHaveBeenCalled()
    await open(wrapper)
    expect(preview).not.toHaveBeenCalled()
    preview.mockResolvedValue(fixture())
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    expect(preview).toHaveBeenCalledTimes(1)
    expect(preview.mock.calls[0][0]).toEqual({
      base_url: 'https://pricing.example.com/tenant/v1', proxy_id: 9, models: ['base-a', 'base-b'],
      openai_videos: { ...defaultOpenAIVideoSettings(), cost_rules: [], model_overrides: { 'base-a': {}, 'base-b': original.model_overrides!['base-b'] } },
      conversion_factor: '2'
    })
    expect(settings.value).toEqual(original)
    expect(wrapper.get('[data-testid="video-relay-cost-result"]').text()).toContain('0.5 × 1.25 × 2 = 1.25')
    expect(wrapper.findAll('[data-testid="video-relay-cost-candidate"]')).toHaveLength(1)
    expect(wrapper.get('[data-testid="video-relay-cost-apply"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="video-relay-cost-candidate"]').setValue(true)
    await wrapper.get('[data-testid="video-relay-cost-apply"]').trigger('click')
    expect(settings.value).toEqual({ ...original, model_overrides: { ...original.model_overrides, 'base-a': { cost_rules: [rule] } } })
    expect(preview).toHaveBeenCalledTimes(1)
  })

  it.each([
    ['__v_raw', '0'],
    ['__v_isReactive', '0.15']
  ])('shows the published quote for the actual model %s', async (model, price) => {
    const { wrapper } = setup()
    const result = fixture()
    result.rows![0].segments![0].final_model = model
    result.upstream_reference_video_prices = { [model]: { '480p': price } }
    preview.mockResolvedValue(result)
    await open(wrapper)
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    expect(preview).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[data-testid="video-relay-reference-price"]').text()).toContain(
      `Public upstream reference video price: ${price} per reference video second (before conversion)`
    )
    expect(wrapper.get('[data-testid="video-relay-reference-price-note"]').text()).toContain('not the actual bill')
  })

  it('preserves a previewed reference rule including explicit zero',async()=>{
    const { wrapper, settings }=setup()
    const refRule:VideoRelayPriceRule={...rule,has_reference_video:true,reference_billing_mode:'reference_seconds',reference_price:0}
    const result=fixture()
    result.rows![0].cost_rules=[rule,refRule]
    preview.mockResolvedValue(result)
    await open(wrapper)
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="video-relay-cost-result"]').text()).toContain('Price per billed reference second (CNY): 0')
    await wrapper.get('[data-testid="video-relay-cost-candidate"]').setValue(true)
    await wrapper.get('[data-testid="video-relay-cost-apply"]').trigger('click')
    expect(settings.value.model_overrides!['base-a'].cost_rules).toEqual([rule,refRule])
  })

  it.each([true, false])('preserves the original cost candidate when the quote map is empty: %s', async hasMap => {
    const { wrapper, settings, original } = setup()
    const result = fixture()
    if (hasMap) result.upstream_reference_video_prices = {}
    preview.mockResolvedValue(result)
    await open(wrapper)
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    if (hasMap) {
      expect(wrapper.get('[data-testid="video-relay-reference-price"]').text()).toContain('No separate upstream price')
    } else {
      expect(wrapper.find('[data-testid="video-relay-reference-price"]').exists()).toBe(false)
      expect(wrapper.get('[data-testid="video-relay-reference-price-note"]').text()).toContain('This preview did not return reference video prices')
    }
    await wrapper.get('[data-testid="video-relay-cost-candidate"]').setValue(true)
    await wrapper.get('[data-testid="video-relay-cost-apply"]').trigger('click')
    expect(settings.value).toEqual({ ...original, model_overrides: { ...original.model_overrides, 'base-a': { cost_rules: [rule] } } })
  })

  it('cancels an in-flight request and discards late responses when the base, proxy or draft changes', async () => {
    const { wrapper, settings, original, proxy } = setup()
    await open(wrapper)
    let resolve!: (result: VideoPricingPreviewResult) => void
    preview.mockReturnValue(new Promise<VideoPricingPreviewResult>(r => { resolve = r }))
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    expect(wrapper.get('[data-testid="video-relay-cost-preview"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    expect(preview).toHaveBeenCalledTimes(1)
    proxy.value = 10
    await flushPromises()
    expect(preview.mock.calls[0][1].aborted).toBe(true)
    resolve({ ...fixture(), upstream_reference_video_prices: { 'base-a': { '480p': '0.15' } } })
    await flushPromises()
    expect(wrapper.find('[data-testid="video-relay-cost-result"]').exists()).toBe(false)
    expect(wrapper.get('[role="alert"]').text()).toContain('configuration has changed')
    expect(settings.value).toEqual(original)
    preview.mockResolvedValue(fixture())
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="video-relay-cost-candidate"]').setValue(true)
    settings.value.max_seconds = 40
    await flushPromises()
    expect(wrapper.find('[data-testid="video-relay-cost-apply"]').exists()).toBe(false)
    expect(settings.value.model_overrides).toEqual(original.model_overrides)
  })

  it('requires a new click for group selection and preserves the draft on upstream errors or closing', async () => {
    const { wrapper, settings, original, enabled } = setup()
    await open(wrapper)
    preview.mockResolvedValue({ ...fixture(), upstream_groups: ['one', 'two'], reason: 'group_selection_required', rows: [] })
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="video-relay-cost-group-options"]').setValue('two')
    expect(preview).toHaveBeenCalledTimes(1)
    preview.mockRejectedValue({ reason: 'VIDEO_PRICING_NOT_PUBLIC', message: 'raw upstream body' })
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    expect(preview.mock.calls[1][0].upstream_group).toBe('two')
    expect(wrapper.get('[role="alert"]').text()).toContain('not publicly readable')
    expect(wrapper.text()).not.toContain('raw upstream body')
    enabled.value = false
    await flushPromises()
    expect(wrapper.find('[data-testid="video-relay-cost-import"]').exists()).toBe(false)
    expect(settings.value).toEqual(original)
  })

  it('selects every existing exact row and opens the specification panel', async () => {
    const { wrapper, settings, original } = setup()
    const boxes = () => wrapper.findAll<HTMLInputElement>('[data-testid="video-relay-select-model"]')
    expect(boxes().map(box => box.element.value)).toEqual(['base-a', 'base-b', 'other'])
    await wrapper.get('[data-testid="video-relay-select-all"]').trigger('click')
    expect(boxes().every(box => box.element.checked)).toBe(true)
    expect(wrapper.get('[data-testid="video-relay-open-bulk"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('[data-testid="video-relay-open-bulk"]').trigger('click')
    expect(wrapper.find('[data-testid="video-relay-bulk-editor"]').exists()).toBe(true)
    expect(settings.value).toEqual(original)
    expect(preview).not.toHaveBeenCalled()
  })

  it('keeps the reference format, limits and actual true cost rules out of public capability guessing', async () => {
    const { wrapper, settings } = setup()
    settings.value.reference_format = 'arrays'
    settings.value.status_identity = 'path_bound'
    settings.value.reference_upstream_limits = { video_total_le_output: true }
    settings.value.reference_limits = { max_images:1,max_videos:1,max_audios:0,max_total:2,allow_first_frame:false,allow_last_frame:false,allow_image_base64:false,image_base64_max_bytes:0,base64_total_max_bytes:0,allow_audio_only:false,require_image_or_video:false,reference_resolutions:['480p'] }
    const row = settings.value.model_overrides!['base-b']
    row.reference_format = 'single_video_url'
    row.reference_limits = { ...settings.value.reference_limits, max_images:0, max_total:1, require_image_or_video:true }
    row.reference_upstream_limits = { video_max_seconds: 8 }
    row.cost_rules = [{ ...rule, has_reference_video: true }]
    await open(wrapper)
    const result=fixture()
    const trueCost={...rule,has_reference_video:true}
    result.rows![1].cost_rules=[trueCost,rule]
    result.rows![1].segments=[{resolution:'480p',min_seconds:5,max_seconds:30,final_model:'base-b',unit:'per_item',price:1.25}]
    preview.mockResolvedValue(result)
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    const payload = preview.mock.calls[0][0].openai_videos
    expect(payload.reference_format).toBeUndefined()
    expect(payload.status_identity).toBeUndefined()
    expect(payload.model_overrides['base-b'].status_identity).toBeUndefined()
    expect(payload.reference_upstream_limits).toBeUndefined()
    expect(payload.reference_limits).toBeUndefined()
    expect(payload.model_overrides['base-b'].reference_upstream_limits).toBeUndefined()
    expect(payload.model_overrides['base-b'].reference_limits).toBeUndefined()
    expect(payload.model_overrides['base-b'].reference_format).toBeUndefined()
    expect(payload.model_overrides['base-b'].cost_rules[0].has_reference_video).toBe(true)
    await wrapper.findAll('[data-testid="video-relay-cost-candidate"]')[1].setValue(true)
    await wrapper.get('[data-testid="video-relay-cost-apply"]').trigger('click')
    expect(settings.value.status_identity).toBe('path_bound')
    expect(settings.value.reference_upstream_limits).toEqual({ video_total_le_output: true })
    expect(settings.value.reference_limits?.max_videos).toBe(1)
    expect(settings.value.model_overrides!['base-b'].reference_limits?.max_images).toBe(0)
    expect(settings.value.model_overrides!['base-b'].reference_format).toBe('single_video_url')
    expect(settings.value.model_overrides!['base-b'].reference_upstream_limits).toEqual({video_max_seconds:8})
    expect(settings.value.model_overrides!['base-b'].cost_rules).toEqual([trueCost,rule])
    expect(settings.value.model_overrides!['base-b'].cost_rules?.[0].has_reference_video).toBe(true)
  })

  it('does not offer the new actions for simple mode or when the form is not eligible', () => {
    expect(setup(false).wrapper.find('[data-testid="video-relay-bulk-tools"]').exists()).toBe(false)
    expect(setup(true, false).wrapper.find('[data-testid="video-relay-bulk-tools"]').exists()).toBe(false)
    expect(preview).not.toHaveBeenCalled()
  })
})
