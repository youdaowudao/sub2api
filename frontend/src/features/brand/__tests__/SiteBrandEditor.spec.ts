import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import { defineComponent, ref } from 'vue'
import SiteBrandEditor from '../components/SiteBrandEditor.vue'

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: vi.fn() })
}))

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/components/common/BaseDialog.vue', () => ({ default: { template: '<div />' } }))

function editor() {
  const Form = defineComponent({
    components: { SiteBrandEditor },
    setup() {
      return { brand: ref({}) }
    },
    template: '<SiteBrandEditor v-model="brand" />'
  })
  return mount(Form, { global: { stubs: { Icon: true } } })
}

describe('published site branding', () => {
  it('switches public contact type without retaining group content and previews both layouts', async () => {
    const wrapper = editor()
    expect(wrapper.find('[data-testid="qq-card"]').exists()).toBe(false)
    await wrapper.get('[data-testid="brand-signup"]').setValue('Signup text')
    await wrapper.get('[data-testid="brand-kind"]').setValue('qq_group')
    await wrapper.get('[data-testid="brand-account"]').setValue('123456')
    await wrapper.get('[data-testid="brand-qr_url"]').setValue('/group.png')
    await wrapper.get('[data-testid="brand-link"]').setValue('https://example.org/group')
    await wrapper.get('[data-testid="brand-reward"]').setValue('Demo reward')
    expect(wrapper.get('[data-testid="qq-card"]').text()).toContain('123456')
    expect(wrapper.get('[data-testid="qq-link"]').attributes('href')).toBe('https://example.org/group')
    expect(wrapper.get('[data-testid="qq-scan"]').exists()).toBe(true)
    await wrapper.get('[data-testid="brand-kind"]').setValue('wechat')
    expect(wrapper.find('[data-testid="qq-card"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('Demo reward')
    expect(wrapper.text()).toContain('Signup text')
    await wrapper.get('[data-testid="brand-qr_url"]').setValue('/wechat.png')
    expect(wrapper.get('[data-testid="qq-card"]').text()).toContain('community.wechat')
    expect(wrapper.find('[data-testid="qq-link"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="qq-copy"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="brand-group_file_url"]').exists()).toBe(false)
    await wrapper.findAll('button').find(b => b.text() === 'community.mobile')!.trigger('click')
    expect(wrapper.find('[data-testid="qq-inline"]').exists()).toBe(true)
    expect(wrapper.find('img[src="/brand/qq-penguin.png"]').exists()).toBe(false)
    await wrapper.findAll('button').find(b => b.text() === 'community.clear')!.trigger('click')
    expect(wrapper.find('[data-testid="qq-inline"]').exists()).toBe(false)
    expect(wrapper.text()).not.toContain('Signup text')
    wrapper.unmount()
  })

  it('only renders text and valid links for custom contacts', async () => {
    const wrapper = editor()
    await wrapper.get('[data-testid="brand-kind"]').setValue('other')
    await wrapper.get('[data-testid="brand-label"]').setValue('Forum')
    await wrapper.get('[data-testid="brand-link"]').setValue('javascript:alert(1)')
    expect(wrapper.find('[data-testid="qq-card"]').exists()).toBe(false)
    await wrapper.get('[data-testid="brand-account"]').setValue('<b>Support</b>')
    expect(wrapper.get('[data-testid="qq-card"]').text()).toContain('<b>Support</b>')
    expect(wrapper.find('[data-testid="qq-card"] b').exists()).toBe(false)
    expect(wrapper.find('[data-testid="qq-link"]').exists()).toBe(false)
    await wrapper.get('[data-testid="brand-account"]').setValue('  ')
    expect(wrapper.find('[data-testid="qq-card"]').exists()).toBe(false)
    wrapper.unmount()
  })
})
