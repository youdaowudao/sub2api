import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createI18n } from 'vue-i18n'
import zh from '@/i18n/locales/zh'
import LegalDocumentView from '../LegalDocumentView.vue'

const route = reactive({ params: { documentId: 'terms' } })
const settings = {
  site_name: 'Test',
  site_logo: '',
  login_agreement_updated_at: '2026-12-01',
  login_agreement_documents: [{ id: 'terms', title: '用户协议', content_md: '**协议正文**' }],
}
const appStore = {
  cachedPublicSettings: settings,
  fetchPublicSettings: vi.fn().mockResolvedValue(settings),
}

vi.mock('vue-router', () => ({ useRoute: () => route }))
vi.mock('@/stores/app', () => ({ useAppStore: () => appStore }))
enableAutoUnmount(afterEach)

beforeEach(() => {
  route.params.documentId = 'terms'
  vi.clearAllMocks()
})

async function renderDocument(id: string) {
  route.params.documentId = id
  const wrapper = mount(LegalDocumentView, {
    global: {
      plugins: [createI18n({ legacy: false, locale: 'zh', messages: { zh } })],
      stubs: { RouterLink: true, Icon: true, BrandName: true },
    },
  })
  await flushPromises()
  return wrapper
}

describe('public login agreement document', () => {
  it('renders the configured agreement and its update date', async () => {
    const wrapper = await renderDocument('terms')

    expect(appStore.fetchPublicSettings).toHaveBeenCalledOnce()
    expect(wrapper.find('article').exists()).toBe(true)
    expect(wrapper.get('h1').text()).toBe('用户协议')
    expect(wrapper.get('.legal-document-content strong').text()).toBe('协议正文')
    expect(wrapper.text()).toContain('2026-12-01')
  })

  it('shows the missing-document state for an unconfigured document ID', async () => {
    const wrapper = await renderDocument('missing')

    expect(wrapper.find('article').exists()).toBe(false)
    expect(wrapper.get('h1').text()).toBe('文档不存在')
  })
})
