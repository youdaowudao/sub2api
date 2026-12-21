import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import OpenAIAccountWSProbe from '../OpenAIAccountWSProbe.vue'

vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

function mountProbe() {
  return mount(OpenAIAccountWSProbe, {
    props: { accountId: 42, active: true, connectionDirty: false }
  })
}

function eventStream(...events: Record<string, unknown>[]) {
  return new Response(events.map(event => 'data: ' + JSON.stringify(event) + '\n\n').join(''), {
    headers: { 'Content-Type': 'text/event-stream' }
  })
}

afterEach(() => vi.unstubAllGlobals())

describe('OpenAIAccountWSProbe', () => {
  it('sends one manual request for the saved account and accepts a completion without model text', async () => {
    const fetch = vi.fn().mockResolvedValue(eventStream(
      { type: 'test_start', model: 'actual-model' },
      { type: 'content', text: 'WS handshake succeeded' },
      { type: 'test_complete', success: true }
    ))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountProbe()
    try {
      expect(fetch).not.toHaveBeenCalled()
      await wrapper.get('[data-testid="openai-ws-probe-model"]').setValue('input-model')
      await wrapper.get('[data-testid="openai-ws-probe-start"]').trigger('click')
      await flushPromises()
      expect(fetch).toHaveBeenCalledTimes(1)
      expect(fetch.mock.calls[0][0]).toContain('/admin/accounts/42/test')
      expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({ mode: 'responses_ws', model_id: 'input-model', prompt: '' })
      const result = wrapper.get('[data-testid="openai-ws-probe-result"]')
      expect(result.text()).toContain('admin.accounts.openai.wsProbeSuccess')
      expect(result.text()).toContain('actual-model')
      expect(result.text()).toContain('WS handshake succeeded')
    } finally { wrapper.unmount() }
  })

  it('distinguishes generation errors from handshake-only or incomplete results', async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(eventStream({ type: 'content', text: 'WS handshake succeeded\n' }, { type: 'error', error: 'model unavailable' }))
      .mockResolvedValueOnce(eventStream({ type: 'content', text: 'WS handshake succeeded\n' }))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountProbe()
    try {
      await wrapper.get('[data-testid="openai-ws-probe-start"]').trigger('click')
      await flushPromises()
      expect(JSON.parse(fetch.mock.calls[0][1].body).model_id).toBe('')
      expect(wrapper.text()).toContain('model unavailable')
      expect(wrapper.text()).toContain('admin.accounts.openai.wsProbeFailure')
      expect(wrapper.text()).not.toContain('admin.accounts.openai.wsProbeSuccess')
      await wrapper.get('[data-testid="openai-ws-probe-start"]').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('admin.accounts.openai.wsProbeUnknown')
      expect(wrapper.text()).not.toContain('admin.accounts.openai.wsProbeSuccess')
    } finally { wrapper.unmount() }
  })

  it('does not test unsaved configuration and ignores a response after switching accounts', async () => {
    let finish!: (response: Response) => void
    const fetch = vi.fn().mockImplementation(() => new Promise<Response>(resolve => { finish = resolve }))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountProbe()
    try {
      await wrapper.setProps({ connectionDirty: true })
      expect(wrapper.get('[data-testid="openai-ws-probe-start"]').attributes('disabled')).toBeDefined()
      expect(fetch).not.toHaveBeenCalled()
      await wrapper.setProps({ connectionDirty: false })
      await wrapper.get('[data-testid="openai-ws-probe-start"]').trigger('click')
      expect(fetch).toHaveBeenCalledTimes(1)
      const signal = fetch.mock.calls[0][1].signal as AbortSignal
      await wrapper.setProps({ accountId: 43 })
      expect(signal.aborted).toBe(true)
      finish(eventStream({ type: 'content', text: 'old response' }, { type: 'test_complete', success: true }))
      await flushPromises()
      expect(wrapper.find('[data-testid="openai-ws-probe-result"]').exists()).toBe(false)
    } finally { wrapper.unmount() }
  })
})
