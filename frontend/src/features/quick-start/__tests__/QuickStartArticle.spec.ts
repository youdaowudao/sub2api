import { afterEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import QuickStartArticle from '../components/QuickStartArticle.vue'

const settings = { doc_url: 'https://guide.example/', codex_scripts: 'https://files.example/codex/' }
describe('built-in quick start article', () => {
  it('removes unconfigured links and never builds commands from a partner guide', async () => {
    const wrapper = mount(QuickStartArticle)
    expect(wrapper.html()).not.toMatch(/SITE_INSTALL_BASE|usegoodai|irm |curl -|iex|restore\.ps1/i)
    await wrapper.setProps({ settings: { ...settings, partner_customer: true } as import('@/types').PublicSettings })
    expect(wrapper.html()).not.toMatch(/SITE_INSTALL_BASE|usegoodai|irm |curl -|iex|restore\.ps1/i)
    expect(wrapper.find('a[href="https://guide.example/clients/codex"]').exists()).toBe(true)
  })
  it('keeps ordinary documentation links separate from shell commands', async () => {
    const wrapper = mount(QuickStartArticle)
    for (const codex_scripts of [undefined, '', 'http://docs.example/', 'https://cdn.example/[missing]/',
      'https://cdn.example/run;exit/', 'https://cdn.example/$env:HOME/', 'https://cdn.example/%zz/']) {
      await wrapper.setProps({ settings: { doc_url: settings.doc_url, codex_scripts } as import('@/types').PublicSettings })
      expect(wrapper.find('#windows-command').exists()).toBe(false)
      expect(wrapper.text()).not.toMatch(/Ctrl\+C|粘贴已复制的命令|移除中转配置|SITE_INSTALL_BASE/)
      expect(wrapper.find('a[href="https://guide.example/clients/codex"]').exists()).toBe(true)
    }
  })
  it.each(['https://cdn.example/Codex%20Setup/', 'https://cdn.example/安装包/'])(
    'uses the configured HTTPS script directory after URL encoding (%s)', codex_scripts => {
      const wrapper = mount(QuickStartArticle, {
        props: { settings: { ...settings, codex_scripts } as import('@/types').PublicSettings }
      })
      const install = new URL(codex_scripts).href
      expect(wrapper.get<HTMLTextAreaElement>('#windows-command').element.value).toBe('irm ' + install + 'codex.ps1 | iex')
      expect(wrapper.text()).toContain(install + 'codex-restore.sh')
      wrapper.unmount()
    }
  )
  afterEach(() => { document.body.innerHTML = ''; vi.restoreAllMocks() })
  it('renders seven unique markers, one read-only command and packaged images with secure links', () => {
    const wrapper = mount(QuickStartArticle, { props: { settings: settings as import('@/types').PublicSettings } })
    for (const id of ['windows-step', 'windows-run', 'windows-command', 'codex-test', 'models', 'problems', 'support']) expect(wrapper.findAll(`[data-onboarding="${id}"]`)).toHaveLength(1)
    const commands = wrapper.findAll('textarea')
    expect(commands).toHaveLength(1)
    expect(wrapper.get<HTMLTextAreaElement>('#windows-command').element.value).toBe('irm https://files.example/codex/codex.ps1 | iex')
    expect(wrapper.text()).toContain('https://files.example/codex/codex-restore.sh')
    expect(wrapper.text()).not.toContain('https://guide.example/install')
    expect(commands[0].attributes('id')).toBe('windows-command')
    expect(commands[0].attributes()).toMatchObject({ readonly: '', rows: '2' })
    expect(commands[0].element.closest('[data-onboarding="windows-command"]')).not.toBeNull()
    expect(wrapper.findAll('button')).toHaveLength(0)
    expect(wrapper.get('.s2o-quick-start').element.tagName).toBe('DIV')
    expect(wrapper.findAll('img')).toHaveLength(3)
    for (const image of wrapper.findAll('img')) expect(image.attributes('src')).not.toMatch(/^\/images\//)
    const link = wrapper.findAll('a').find(link => link.attributes('href') === 'https://guide.example/clients/codex')!
    expect(link.attributes()).toMatchObject({ target: '_blank', rel: 'noopener noreferrer' })
    expect(wrapper.text()).not.toContain('title: 快速开始')
    wrapper.unmount()
  })
  it('selects the entire command on double click and permits manual copy', async () => {
    const wrapper = mount(QuickStartArticle, { props: { settings: settings as import('@/types').PublicSettings }, attachTo: document.body })
    const input = wrapper.get<HTMLTextAreaElement>('#windows-command')
    input.element.focus(); input.element.setSelectionRange(2, 5)
    await input.trigger('dblclick')
    expect(input.element.selectionStart).toBe(0); expect(input.element.selectionEnd).toBe(input.element.value.length)
    const copyEvent = new Event('copy', { bubbles: true, cancelable: true })
    expect(input.element.dispatchEvent(copyEvent)).toBe(true)
    expect(wrapper.text()).toContain('双击命令行选中整条命令 → Ctrl+C 复制。')
    wrapper.unmount()
  })
})
