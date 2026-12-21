import { describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import UpstreamRequestIdHeaderField from '../UpstreamRequestIdHeaderField.vue'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) =>
        params?.platform ? `${key}:${String(params.platform)}` : key,
    }),
  }
})

function mountField(props: { platform?: string; type?: string; modelValue?: string; detection?: Record<string, unknown>; recheckPending?: boolean }) {
  return mount(UpstreamRequestIdHeaderField, {
    props,
    global: {
      stubs: { Teleport: true },
    },
  })
}

describe('UpstreamRequestIdHeaderField', () => {
  it('lists relay and official header examples for API key accounts', () => {
    const wrapper = mountField({ platform: 'openai', type: 'apikey' })
    const text = wrapper.text()

    expect(text).toContain('admin.accounts.upstreamRequestIdHeaderHelp.intro')
    expect(text).toContain('admin.accounts.upstreamRequestIdHeaderHelp.examplesTitle')
    expect(text).toContain('X-Client-Request-ID')
    expect(text).toContain('admin.accounts.upstreamRequestIdHeaderHelp.sub2apiNote')
    expect(text).toContain('X-Oneapi-Request-Id')
    expect(text).toContain('admin.accounts.upstreamRequestIdHeaderHelp.official:OpenAI')
    expect(text).toContain('x-request-id')
  })

  it('lists only the official header for accounts that connect to the platform directly', () => {
    const wrapper = mountField({ platform: 'anthropic', type: 'oauth' })
    const text = wrapper.text()

    expect(text).toContain('admin.accounts.upstreamRequestIdHeaderHelp.official:Anthropic')
    expect(text).toContain('request-id')
    expect(text).not.toContain('X-Client-Request-ID')
    expect(text).not.toContain('X-Oneapi-Request-Id')
  })

  it('omits the examples section when no header is known for the platform', () => {
    const wrapper = mountField({ platform: 'kimi', type: 'oauth' })
    const text = wrapper.text()

    expect(text).toContain('admin.accounts.upstreamRequestIdHeaderHelp.intro')
    expect(text).not.toContain('admin.accounts.upstreamRequestIdHeaderHelp.examplesTitle')
    expect(wrapper.findAll('code')).toHaveLength(0)
  })

  it('shows a persistent warning and emits a single recheck action in the edit field', async () => {
    const wrapper = mountField({
      modelValue: 'X-Request-ID',
      detection: { checked: true, header: 'X-Request-ID', warning: 'manual_mismatch', observed_header: 'X-Oneapi-Request-Id' }
    })
    expect(wrapper.get('[data-testid="upstream-request-id-warning"]').text()).toContain('manual_mismatch')
    await wrapper.get('[data-testid="upstream-request-id-recheck"]').trigger('click')
    expect(wrapper.emitted('recheck')).toHaveLength(1)
    await wrapper.setProps({ recheckPending: true })
    expect(wrapper.find('[data-testid="upstream-request-id-warning"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('admin.accounts.upstreamRequestIdDetection.pending')
  })

  it('binds the header name through v-model', async () => {
    const wrapper = mountField({ platform: 'openai', type: 'apikey', modelValue: 'X-Request-ID' })
    const input = wrapper.get('[data-testid="upstream-request-id-header"]')
    expect((input.element as HTMLInputElement).value).toBe('X-Request-ID')

    await input.setValue('X-Oneapi-Request-Id')
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual(['X-Oneapi-Request-Id'])
  })
})
