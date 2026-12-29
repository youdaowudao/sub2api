import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import OpenAIAccountWSProbe from '../OpenAIAccountWSProbe.vue'

vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))

function mountProbe(models?: string[]) {
  return mount(OpenAIAccountWSProbe, {
    props: { accountId: 42, models, active: true, connectionDirty: false }
  })
}

async function typeModel(wrapper: ReturnType<typeof mountProbe>, name: string) {
  const trigger = wrapper.get('[data-testid="openai-ws-probe-model"] button')
  await trigger.trigger('click')
  const search = document.querySelector<HTMLInputElement>('.select-search-input')!
  search.value = name
  search.dispatchEvent(new Event('input', { bubbles: true }))
  await nextTick()
  const option = search.closest('[role="listbox"]')!.querySelector<HTMLElement>('[role="option"]')!
  expect(option.textContent).toContain(name)
  option.click()
  await nextTick()
  expect(trigger.text()).toBe(name)
}

async function runProbe(wrapper: ReturnType<typeof mountProbe>) {
  const button = wrapper.get('[data-testid="openai-ws-probe-start"]')
  await button.trigger('click')
  // The model selector stays disabled until the response stream has finished.
  await vi.waitFor(() => expect(button.text()).toBe('admin.accounts.openai.wsProbeTest'))
}

function eventStream(...events: Record<string, unknown>[]) {
  return new Response(events.map(event => 'data: ' + JSON.stringify(event) + '\n\n').join(''), {
    headers: { 'Content-Type': 'text/event-stream' }
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
  // The previous Select can still be leaving its teleported dropdown.
  document.body.innerHTML = ''
})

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
      await typeModel(wrapper, 'input-model')
      await runProbe(wrapper)
      expect(fetch).toHaveBeenCalledTimes(1)
      expect(fetch.mock.calls[0][0]).toContain('/admin/accounts/42/test')
      expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({ mode: 'responses_ws', model_id: 'input-model', prompt: '' })
      const result = wrapper.get('[data-testid="openai-ws-probe-result"]')
      expect(result.text()).toContain('admin.accounts.openai.wsProbeSuccess')
      expect(result.text()).toContain('actual-model')
      expect(result.text()).toContain('WS handshake succeeded')
    } finally { wrapper.unmount() }
  })

  it('defaults to the newest whitelisted version and follows whitelist or account changes', async () => {
    const fetch = vi.fn().mockImplementation(async () => eventStream({ type: 'test_complete', success: true }))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountProbe(['gpt-oss-120b', 'gpt-5.4', 'gpt-6.2-sol', 'gpt-6.2-astra', 'gpt-6'])
    const testedModel = async () => {
      const index = fetch.mock.calls.length
      await runProbe(wrapper)
      expect(fetch).toHaveBeenCalledTimes(index + 1)
      return JSON.parse(fetch.mock.calls[index][1].body).model_id
    }
    try {
      expect(await testedModel()).toBe('gpt-6.2-sol')
      await wrapper.setProps({ models: ['gpt-6.2-sol', 'gpt-6.10-sol', 'gpt-6.9-sol'] })
      expect(await testedModel()).toBe('gpt-6.10-sol')
      await typeModel(wrapper, 'manual-model')
      expect(await testedModel()).toBe('manual-model')
      await wrapper.setProps({ accountId: 43, models: ['gpt-5.5'] })
      expect(await testedModel()).toBe('gpt-5.5')
    } finally { wrapper.unmount() }
  })

  it('distinguishes generation errors from handshake-only or incomplete results', async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(eventStream({ type: 'content', text: 'WS handshake succeeded\n' }, { type: 'error', error: 'model unavailable' }))
      .mockResolvedValueOnce(eventStream({ type: 'content', text: 'WS handshake succeeded\n' }))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountProbe()
    try {
      await runProbe(wrapper)
      expect(JSON.parse(fetch.mock.calls[0][1].body).model_id).toBe('')
      expect(wrapper.text()).toContain('model unavailable')
      expect(wrapper.text()).toContain('admin.accounts.openai.wsProbeFailure')
      expect(wrapper.text()).not.toContain('admin.accounts.openai.wsProbeSuccess')
      await runProbe(wrapper)
      expect(wrapper.text()).toContain('admin.accounts.openai.wsProbeUnknown')
      expect(wrapper.text()).not.toContain('admin.accounts.openai.wsProbeSuccess')
    } finally { wrapper.unmount() }
  })

  it('shows the direct handshake declaration, negotiation, quotas and generation observations', async () => {
    const fetch = vi.fn().mockResolvedValue(eventStream(
      { type: 'test_start', model: 'sent-model' },
      { type: 'ws_probe_handshake', data: {
        connected: true, http_status: 101, elapsed_ms: 34, max_message_bytes: 134217728,
        compression: 'permessage-deflate', subprotocol: 'responses-v2', request_id: 'req***123',
        rate_limits: { codex: { primary_used_percent: 0 }, requests: { limit: 50, remaining: 12 }, credit_balance: 3.25 }
      } },
      { type: 'content', text: 'WS 握手成功\n' },
      { type: 'ws_probe_generation', data: {
        elapsed_ms: 96, reported_model: 'reported-model', usage: { input_tokens: 4, output_tokens: 2 },
        codex_rate_limits: { metered_limit: 'codex', codex: { secondary_used_percent: 5.5 }, has_credits: false }
      } },
      { type: 'test_complete', success: true }
    ))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountProbe()
    try {
      await runProbe(wrapper)
      const result = wrapper.get('[data-testid="openai-ws-probe-result"]').text()
      for (const value of ['wsProbeSuccess', 'wsProbeHandshakeSuccess', '101', '128 MiB', 'wsProbeMaxMessageHint', '34 ms', '96 ms', 'permessage-deflate', 'responses-v2', 'req***123', 'wsProbeHandshakeRates', 'wsProbePrimaryUsed0%', '3.25', 'reported-model', 'wsProbeCodexRates', '5.5%', 'common.no']) {
        expect(result).toContain(value)
      }
      expect(fetch).toHaveBeenCalledTimes(1)
    } finally { wrapper.unmount() }
  })

  it('keeps a successful handshake visible on generation close and distinguishes unknown declarations', async () => {
    const fetch = vi.fn()
      .mockResolvedValueOnce(eventStream(
        { type: 'ws_probe_handshake', data: { connected: true, http_status: 101, elapsed_ms: 12, max_message_bytes: 67108864 } },
        { type: 'content', text: 'WS 握手成功\n' },
        { type: 'ws_probe_generation', data: { elapsed_ms: 40, close_code: 1009, close_reason: 'message too large' } },
        { type: 'error', error: 'WS generation failed' }
      ))
      .mockResolvedValueOnce(eventStream(
        { type: 'ws_probe_handshake', data: { connected: true, http_status: 101, elapsed_ms: 10 } },
        { type: 'content', text: 'WS 握手成功\n' },
        { type: 'ws_probe_generation', data: { elapsed_ms: 30 } }
      ))
      .mockResolvedValueOnce(eventStream(
        { type: 'ws_probe_handshake', data: { connected: false, http_status: 429, elapsed_ms: 8, rate_limits: { retry_after_seconds: 42 } } },
        { type: 'error', error: 'HTTP 429' }
      ))
    vi.stubGlobal('fetch', fetch)
    const wrapper = mountProbe()
    try {
      const readResult = async () => {
        await runProbe(wrapper)
        return wrapper.get('[data-testid="openai-ws-probe-result"]').text()
      }
      const failedGeneration = await readResult()
      expect(failedGeneration).toContain('wsProbeFailure')
      expect(failedGeneration).toContain('wsProbeHandshakeSuccess')
      expect(failedGeneration).toContain('64 MiB')
      expect(failedGeneration).toContain('1009')
      expect(failedGeneration).toContain('message too large')
      const unknown = await readResult()
      expect(unknown).toContain('wsProbeUnknown')
      expect(unknown).toContain('wsProbeHandshakeSuccess')
      expect(unknown).toContain('wsProbeMaxMessage')
      expect(unknown).toContain('wsProbeUnknownValue')
      expect(unknown).not.toContain('64 MiB')
      const failedHandshake = await readResult()
      expect(failedHandshake).toContain('wsProbeHandshakeFailure')
      expect(failedHandshake).toContain('429')
      expect(failedHandshake).toContain('42 s')
      expect(failedHandshake).not.toContain('wsProbeGeneration')
      expect(failedHandshake).not.toContain('wsProbeMaxMessage')
      expect(fetch).toHaveBeenCalledTimes(3)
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
