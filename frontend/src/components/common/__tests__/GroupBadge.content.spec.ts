import { mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import GroupBadge from '../GroupBadge.vue'

vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key }),
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ cachedPublicSettings: { server_utc_offset: 8 } }),
}))

describe('GroupBadge complete content', () => {
  it('retains the full name without replacing the caller subscription tooltip', () => {
    const name = 'Gemini 分组【缓存率70–80%】🤖🚀' + 'LongUnbrokenName'.repeat(8)
    const wrapper = mount(GroupBadge, {
      props: { name, platform: 'gemini', rateMultiplier: 1 },
      attrs: { title: 'Expires on 2100-12-31', 'aria-label': 'Subscription group' },
    })
    expect(wrapper.attributes('title')).toBe('Expires on 2100-12-31')
    expect(wrapper.attributes('aria-label')).toBe('Subscription group')
    expect(wrapper.findAll('[title]').some(node => node.attributes('title') === name)).toBe(true)
    expect(wrapper.text()).toContain(name)
  })

  it('keeps both rates and the peak window readable when a user discount applies', () => {
    const wrapper = mount(GroupBadge, {
      props: {
        name: 'Discounted group', platform: 'openai', rateMultiplier: 2,
        userRateMultiplier: 0.8, peakRateEnabled: true,
        peakStart: '09:00', peakEnd: '18:00', peakRateMultiplier: 3,
      },
    })
    expect(wrapper.get('.line-through').text()).toBe('2x')
    expect(wrapper.text()).toContain('0.8x')
    expect(wrapper.text()).toContain('09:00')
    expect(wrapper.text()).toContain('18:00')
    expect(wrapper.findAll('[title]').some(node => {
      const title = node.attributes('title') ?? ''
      return title.includes('2x') && title.includes('0.8x')
    })).toBe(true)
    expect(wrapper.emitted()).toEqual({})
  })

  it('keeps name-only option badges free of duplicate rate and peak labels', () => {
    const wrapper = mount(GroupBadge, {
      props: {
        name: 'Name only', platform: 'openai', showRate: false,
        rateMultiplier: 2, userRateMultiplier: 0.8,
        peakRateEnabled: true, peakStart: '09:00', peakEnd: '18:00',
      },
    })
    expect(wrapper.text()).toBe('Name only')
  })

  it('retains the original expired subscription state and caller expiry title', () => {
    const wrapper = mount(GroupBadge, {
      props: { name: 'Expired subscription', platform: 'openai', subscriptionType: 'subscription', daysRemaining: 0 },
      attrs: { title: 'Expired on 2026-12-01' },
    })
    expect(wrapper.text()).toContain('admin.users.expired')
    expect(wrapper.attributes('title')).toBe('Expired on 2026-12-01')
  })
})
