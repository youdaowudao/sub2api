import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import AccountQuickModelTest from '../AccountQuickModelTest.vue'
import GeminiFallbackPanel from '../GeminiFallbackPanel.vue'
import type { Account } from '@/types'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/api/client', () => ({ buildApiUrl: (url: string) => '/api/v1' + url }))
vi.mock('@/components/admin/account/AccountTestModal.vue', () => ({ default: { template: '<div />' } }))

const account = {
  id: 553, platform: 'gemini', type: 'apikey', status: 'active', schedulable: true,
  credentials: { model_mapping: { flash: 'A', 'other-*': 'B' }, gemini_model_fallbacks: { flash: { enabled: true, targets: ['B','C','D'], revision: 'v1' } } },
  extra: {}, gemini_fallback_runtime: { flash: 'D' },
} as unknown as Account

function events(model: string, success: boolean) {
  return new Response([
    'data: ' + JSON.stringify({ type: 'test_start', model }),
    'data: ' + JSON.stringify(success ? { type: 'test_complete', success: true } : { type: 'error', error: 'No available channel' }),
  ].join('\n\n') + '\n\n')
}

afterEach(() => vi.unstubAllGlobals())

describe('inline saved model test', () => {
  it('tests each exact target concurrently and displays results only in its own row', async () => {
    const resolvers: Array<(r: Response) => void> = []
    const fetchMock = vi.fn((_url: string, _init: RequestInit) => new Promise<Response>(resolve => resolvers.push(resolve)))
    vi.stubGlobal('fetch', fetchMock)
    const a = mount(AccountQuickModelTest, { props: { account, mappingKey:'flash', target:'A' } })
    const b = mount(AccountQuickModelTest, { props: { account, mappingKey:'flash', target:'B' } })
    expect(a.find('[data-testid="quick-model-test-success"]').exists()).toBe(false)
    expect(a.find('details').exists()).toBe(false)
    await a.get('button').trigger('click')
    await b.get('button').trigger('click')
    expect(fetchMock).toHaveBeenCalledTimes(2)
    expect(JSON.parse(String(fetchMock.mock.calls[0][1].body))).toEqual({ model_id:'flash', mapping_target:'A' })
    expect(JSON.parse(String(fetchMock.mock.calls[1][1].body))).toEqual({ model_id:'flash', mapping_target:'B' })
    resolvers[1](events('B',true)); await flushPromises()
    expect(b.find('[data-testid="quick-model-test-success"]').exists()).toBe(true)
    expect(a.find('[data-testid="quick-model-test-success"]').exists()).toBe(false)
    resolvers[0](events('A',false)); await flushPromises()
    expect(a.find('details').text()).toContain('No available channel')
    expect(b.find('details').exists()).toBe(false)
    a.unmount(); b.unmount()
  })

  it('does not claim success for incomplete streams or stale result after model edit', async () => {
    let resolve!: (r: Response) => void
    const fetchMock = vi.fn(() => new Promise<Response>(r => {resolve=r}))
    vi.stubGlobal('fetch', fetchMock)
    const w = mount(AccountQuickModelTest, { props: { account, mappingKey:'flash', target:'A' } })
    await w.get('button').trigger('click')
    await w.setProps({ target:'B' })
    resolve(events('A',true)); await flushPromises()
    expect(w.find('[data-testid="quick-model-test-success"]').exists()).toBe(false)
    await w.get('button').trigger('click')
    resolve(new Response('data: {"type":"test_start","model":"B"}\n\n')); await flushPromises()
    expect(w.find('details').exists()).toBe(true)
    w.unmount()
  })

  it('does not send an OpenAI speech target through the text test', async () => {
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    const speechAccount = { ...account, platform: 'openai', credentials: { model_mapping: { voice: 'muse-tts' } } } as Account
    const w = mount(AccountQuickModelTest, { props: { account: speechAccount, mappingKey: 'voice', target: 'muse-tts' } })
    expect(w.get('button').attributes('disabled')).toBeDefined()
    expect(w.get('button').attributes('title')).toBe('admin.accounts.quickTest.unsupported')
    await w.get('button').trigger('click')
    expect(fetchMock).not.toHaveBeenCalled()
    w.unmount()
  })

  it('blocks unsaved targets but supports a fixed destination of a wildcard source', async () => {
    const w=mount(AccountQuickModelTest,{props:{account,mappingKey:'other-*',target:'B'}})
    expect(w.get('button').attributes('disabled')).toBeUndefined()
    await w.setProps({target:'unsaved'})
    expect(w.get('button').attributes('disabled')).toBeDefined()
    w.unmount()
  })
})

describe('fallback row editor', () => {
  it('moves a backup to the first position without changing its public key', async () => {
    const w=mount(GeminiFallbackPanel,{props:{account,mappingKey:'flash',primary:'A',modelValue:{enabled:true,targets:['B','C','D']},active:true,connectionDirty:false}})
    const rows=w.findAll('button[aria-label="admin.accounts.quickTest.moveUp"]')
    await rows[1].trigger('click')
    expect(w.emitted('update:primary')?.at(-1)).toEqual(['B'])
    expect(w.emitted('update:modelValue')?.at(-1)).toEqual([{enabled:true,targets:['A','C','D']}])
    w.unmount()
  })
})
