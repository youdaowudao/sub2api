import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import GroupBadge from '@/components/common/GroupBadge.vue'
import PlazaGroupSection from '../PlazaGroupSection.vue'
import PlazaModelPricingTable from '../PlazaModelPricingTable.vue'
import type { ModelPlazaGroup, PlazaModel } from '@/api/modelPlaza'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key
    })
  }
})

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ cachedPublicSettings: null })
}))

function ladderModel(tiers: number): PlazaModel {
  const intervals = Array.from({ length: tiers }, (_, i) => ({
    min_tokens: i * 272000,
    max_tokens: i === tiers - 1 ? null : (i + 1) * 272000,
    tier_label: '',
    input_price: 5e-6,
    output_price: 3e-5,
    cache_write_price: null,
    cache_read_price: null,
    per_request_price: null
  }))
  return {
    name: 'gpt-5.6-sol',
    platform: 'openai',
    pricing: {
      billing_mode: 'token',
      input_price: 5e-6,
      output_price: 3e-5,
      cache_write_price: null,
      cache_read_price: null,
      image_input_price: null,
      image_output_price: null,
      per_request_price: null,
      intervals: []
    },
    official_pricing: {
      input_price: 5e-6,
      output_price: 3e-5,
      cache_write_price: null,
      cache_read_price: null,
      intervals
    }
  }
}

function group(overrides: Partial<ModelPlazaGroup> = {}): ModelPlazaGroup {
  return {
    id: 1,
    name: 'g',
    description: '',
    platform: 'openai',
    subscription_type: 'standard',
    rate_multiplier: 1,
    peak_rate_enabled: false,
    peak_start: '',
    peak_end: '',
    peak_rate_multiplier: 1,
    is_exclusive: false,
    image_rate_independent: false,
    image_rate_multiplier: 1,
    video_rate_independent: false,
    video_rate_multiplier: 1,
    long_context_pricing_enabled: true,
    models: [ladderModel(2)],
    ...overrides
  }
}

function mountSection(g: ModelPlazaGroup) {
  return mount(PlazaGroupSection, {
    props: { group: g },
    global: {
      stubs: {
        GroupBadge: true,
        Icon: true,
        PlazaModelPricingTable: true
      }
    }
  })
}

const NOTE = 'modelPlaza.detail.longContextDisabledNote'

describe('PlazaGroupSection 前台图标与分类', () => {
  it('按 Gemini 分类配色并展示 DeepSeek 图标，价格表仍收到真实平台', () => {
    const wrapper = mountSection(group({
      platform: 'openai',
      display_icon: 'deepseek',
      display_category: 'gemini'
    }))
    const badge = wrapper.getComponent(GroupBadge)
    const table = wrapper.getComponent(PlazaModelPricingTable)

    expect.soft(badge.props('platform')).toBe('gemini')
    expect.soft(badge.props('iconPlatform')).toBe('deepseek')
    expect.soft(table.props('platform')).toBe('openai')
    expect.soft(table.props('accentPlatform')).toBe('gemini')
    expect.soft(wrapper.classes()).toContain('border-blue-500/35')
    expect.soft(wrapper.classes()).not.toContain('border-green-500/35')
  })

  it('国产企业分组保留不含税提示、OpenAI 配色和 Kimi 图标', async () => {
    const wrapper = mountSection(group({
      platform: 'openai',
      display_icon: 'kimi',
      display_category: 'domestic'
    }))
    await wrapper.setProps({ enterprise: true })
    expect(wrapper.getComponent(PlazaModelPricingTable).props('enterprise')).toBe(true)
    expect(wrapper.text()).toContain('enterprise.rateExcludingTax')
    expect(wrapper.getComponent(PlazaModelPricingTable).props('domestic')).toBe(true)
    const badge = wrapper.getComponent(GroupBadge)
    const table = wrapper.getComponent(PlazaModelPricingTable)

    expect.soft(badge.props('platform')).toBe('openai')
    expect.soft(badge.props('iconPlatform')).toBe('kimi')
    expect.soft(table.props('accentPlatform')).toBe('openai')
    expect.soft(wrapper.classes()).toContain('border-green-500/35')
  })
})

describe('PlazaGroupSection 长上下文说明', () => {
  it('keeps ordinary prices visible and labels only the affected video catalog', () => {
    const degraded = mountSection(group({ video_catalog: 'temporarily_unavailable' }))
    expect(degraded.findComponent(PlazaModelPricingTable).exists()).toBe(true)
    expect(degraded.text()).toContain('modelPlaza.video.temporarilyUnavailable')
    const empty = mountSection(group({ video_catalog: 'temporarily_unavailable', models: [] }))
    expect(empty.text()).toContain('modelPlaza.video.temporarilyUnavailable')
    expect(empty.text()).not.toContain('modelPlaza.detail.noModels')
    expect(mountSection(group()).text()).not.toContain('modelPlaza.video.temporarilyUnavailable')
  })

  it('passes video-specific rates to the pricing table', () => {
    const wrapper = mountSection(group({ video_rate_independent: true, video_rate_multiplier: 0 }))
    expect(wrapper.findComponent(PlazaModelPricingTable).props()).toMatchObject({
      videoRateIndependent: true,
      videoRateMultiplier: 0
    })
    wrapper.unmount()
  })
  it('分组关闭阶梯且组内有官方阶梯模型时显示说明', () => {
    const wrapper = mountSection(group({ long_context_pricing_enabled: false }))
    expect(wrapper.text()).toContain(NOTE)
  })

  it('分组开启阶梯时不显示', () => {
    const wrapper = mountSection(group({ long_context_pricing_enabled: true }))
    expect(wrapper.text()).not.toContain(NOTE)
  })

  it('分组关闭但没有官方阶梯模型时不显示', () => {
    const wrapper = mountSection(
      group({ long_context_pricing_enabled: false, models: [ladderModel(1)] })
    )
    expect(wrapper.text()).not.toContain(NOTE)
  })

  it('旧后端缺少开关字段时不显示', () => {
    const g = group()
    delete (g as Partial<ModelPlazaGroup>).long_context_pricing_enabled
    const wrapper = mountSection(g)
    expect(wrapper.text()).not.toContain(NOTE)
  })
})

describe('PlazaGroupSection 高峰配置传递', () => {
  it('分组启用高峰时把窗口描述与倍率传给价格表', () => {
    const wrapper = mountSection(
      group({
        subscription_type: 'subscription',
        peak_rate_enabled: true,
        peak_start: '14:00',
        peak_end: '18:00',
        peak_rate_multiplier: 1.5
      })
    )
    const table = wrapper.findComponent(PlazaModelPricingTable)
    // appStore mock 无 server_utc_offset,窗口描述不带时区标注
    expect(table.props('peakWindow')).toBe('14:00-18:00 ×1.5')
    expect(table.props('peakRateMultiplier')).toBe(1.5)
  })

  it('分组未启用高峰时窗口描述为空串', () => {
    const wrapper = mountSection(group())
    expect(wrapper.findComponent(PlazaModelPricingTable).props('peakWindow')).toBe('')
  })
})
