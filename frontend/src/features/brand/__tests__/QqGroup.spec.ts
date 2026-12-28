import { beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import QqGroupCard from '../components/QqGroupCard.vue'
import QqGroupInline from '../components/QqGroupInline.vue'

const { copyToClipboard } = vi.hoisted(() => ({
  copyToClipboard: vi.fn().mockResolvedValue(true)
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard })
}))

vi.mock('vue-i18n', () => ({
  useI18n: () => ({
    t: (key: string, params?: Record<string, unknown>) =>
      params ? `${key}:${JSON.stringify(params)}` : key
  })
}))

function mountWith(component: typeof QqGroupCard | typeof QqGroupInline) {
  return mount(component, {
    props: { brand: { kind: 'qq_group', label: 'Example contact', account: '12345678', qr_url: '/qr.png', link: 'https://example.org/join', welcome: 'Ask for a demo' } },
    attachTo: document.body,
    global: { stubs: { Icon: true } }
  })
}

describe.each([
  ['QqGroupCard', QqGroupCard],
  ['QqGroupInline', QqGroupInline]
])('%s', (_name, component) => {
  beforeEach(() => {
    copyToClipboard.mockClear()
    document.body.innerHTML = ''
  })

  it('hides an empty site, supports QR-only WeChat, then clears without retaining the dialog', async () => {
    const wrapper = mount(component, { global: { stubs: { Icon: true } }, props: { brand: null } })
    expect(wrapper.text()).toBe('')
    await wrapper.setProps({ brand: { kind: 'wechat', qr_url: '/wx.png' } })
    expect(wrapper.find('img').exists()).toBe(false)
    expect(wrapper.find('[data-testid="qq-copy"]').exists()).toBe(false)
    await wrapper.get('[data-testid="qq-scan"]').trigger('click')
    await flushPromises()
    expect(document.querySelector('[data-testid="qq-qr-image"]')?.getAttribute('src')).toBe('/wx.png')
    expect(document.querySelector('[data-testid="qq-join-link"]')).toBeNull()
    await wrapper.setProps({ brand: {} })
    expect(document.querySelector('[data-testid="qq-dialog"]')).toBeNull()
    expect(wrapper.text()).toBe('')
    wrapper.unmount()
  })

  it('shows only the configured account and copies its precise value', async () => {
    const wrapper = mountWith(component)
    await wrapper.setProps({ brand: { kind: 'qq', account: '000123' } })
    expect(wrapper.find('[data-testid="qq-scan"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="qq-link"]').exists()).toBe(false)
    await wrapper.get('[data-testid="qq-copy"]').trigger('click')
    expect(copyToClipboard).toHaveBeenCalledWith('000123', 'community.copied')
    wrapper.unmount()
  })

  it.each(['qq_group', 'wechat', 'other'] as const)('shows uploaded QR for %s and removes the trigger after clearing', async kind => {
    const wrapper = mountWith(component)
    const qr = 'data:image/png;base64,iVBORw0KGgo='
    await wrapper.setProps({ brand: { kind, qr_url: qr } })
    await wrapper.get('[data-testid="qq-scan"]').trigger('click')
    await flushPromises()
    expect(document.querySelector('[data-testid="qq-qr-image"]')?.getAttribute('src')).toBe(qr)
    await wrapper.setProps({ brand: { kind, label: 'Help', account: 'user' } })
    expect(wrapper.find('[data-testid="qq-scan"]').exists()).toBe(false)
    expect(document.querySelector('[data-testid="qq-dialog"]')).toBeNull()
    await wrapper.setProps({ brand: { kind, account: '   ', label: '  ', qr_url: '  ' } })
    expect(wrapper.text()).toBe('')
    wrapper.unmount()
  })

  it('shows the group number', () => {
    const wrapper = mountWith(component)

    expect(wrapper.text()).toContain('12345678')
    wrapper.unmount()
  })

  it('copies the group number with the copied message', async () => {
    const wrapper = mountWith(component)
    await wrapper.get('[data-testid="qq-copy"]').trigger('click')

    expect(copyToClipboard).toHaveBeenCalledWith('12345678', 'community.copied')
    wrapper.unmount()
  })

  it('opens the QR dialog with the group card image and join link', async () => {
    const wrapper = mountWith(component)
    expect(document.querySelector('[data-testid="qq-dialog"]')).toBeNull()

    await wrapper.get('[data-testid="qq-scan"]').trigger('click')
    await flushPromises()

    const image = document.querySelector('[data-testid="qq-qr-image"]') as HTMLImageElement
    const link = document.querySelector('[data-testid="qq-join-link"]') as HTMLAnchorElement
    expect(image.getAttribute('src')).toBe('/qr.png')
    expect(link.getAttribute('href')).toBe('https://example.org/join')
    expect(link.getAttribute('target')).toBe('_blank')
    expect(link.getAttribute('rel')).toBe('noopener noreferrer')
    expect(document.body.textContent).toContain('Example contact')
    wrapper.unmount()
  })
})

describe('QqGroupInline reward line', () => {
  it('shows the newcomer reward for joining the group', () => {
    const wrapper = mountWith(QqGroupInline)

    expect(wrapper.text()).toContain('Ask for a demo')
    wrapper.unmount()
  })
})
