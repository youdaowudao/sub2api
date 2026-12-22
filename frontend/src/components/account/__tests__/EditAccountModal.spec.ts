import { exerciseErrorCodeChoices } from './errorCodeChoices'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent } from 'vue'
import untouchedTestFixture from '../../../../../backend/internal/repository/testdata/whitelist_edit_untouched.json'
import rawEditCases from '../../../../../backend/internal/repository/testdata/whitelist_edit_cases.json'
import AccountQuickModelTest from '../AccountQuickModelTest.vue'
import GeminiFallbackPanel from '../GeminiFallbackPanel.vue'
import { flushPromises, mount } from '@vue/test-utils'
import { formatDateTime } from '@/utils/format'
import accountsEN from '@/i18n/locales/en/admin/accounts'
import accountsZH from '@/i18n/locales/zh/admin/accounts'
import {
  BUILTIN_PLATFORM_CATALOG,
  resetPlatformCatalog,
  setPlatformCatalog
} from '@/constants/platformCatalog'

type EditPayloadCase = { name: string; platform: string; type: string; credentials: Record<string, unknown>; extra: Record<string, unknown>; payload: { credentials: Record<string, unknown>; extra: Record<string, unknown>; preserve_model_mapping?: boolean }; action?: { selector?: string; value?: string; click?: boolean; text?: string } | null }
const editCases = rawEditCases as EditPayloadCase[]

const { updateAccountMock, checkMixedChannelRiskMock, previewUpstreamGroup, authIsSimpleMode, getWhitelistRun, startWhitelistRun, startDraftWhitelistRun, cancelWhitelistRun, syncUpstreamModels, translateFixture } = vi.hoisted(() => ({
  updateAccountMock: vi.fn(),
  previewUpstreamGroup: vi.fn(),
  checkMixedChannelRiskMock: vi.fn(),
  authIsSimpleMode: { value: true },
  getWhitelistRun: vi.fn(),
  startWhitelistRun: vi.fn(),
  startDraftWhitelistRun: vi.fn(),
  cancelWhitelistRun: vi.fn(),
  syncUpstreamModels: vi.fn(),
  translateFixture: vi.fn<(key: string, params?: Record<string, unknown>) => string | undefined>()
}))

const clipboardCopy = vi.hoisted(() => vi.fn())
vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: clipboardCopy })
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    showError: vi.fn(),
    showSuccess: vi.fn(),
    showInfo: vi.fn()
  })
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => ({
    isAdmin: true,
    get isSimpleMode() {
      return authIsSimpleMode.value
    }
  })
}))

vi.mock('@/api/admin', () => ({
  adminAPI: {
    accounts: {
      update: updateAccountMock,
      previewUpstreamGroup,
      checkMixedChannelRisk: checkMixedChannelRiskMock
    },
    settings: {
      getWebSearchEmulationConfig: vi.fn().mockResolvedValue({ enabled: false, providers: [] }),
      getSettings: vi.fn().mockResolvedValue({})
    },
    scheduledTests: { getWhitelistRun, startWhitelistRun, startDraftWhitelistRun, cancelWhitelistRun },
    tlsFingerprintProfiles: {
      list: vi.fn().mockResolvedValue([])
    }
  }
}))

vi.mock('@/api/admin/accounts', () => ({
  accountsAPI: { syncUpstreamModels },
  getAntigravityDefaultModelMapping: vi.fn(),
  previewVideoPricing: vi.fn()
}))

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string, params?: Record<string, unknown>) => {
        const translated = translateFixture(key, params)
        if (translated) return translated
        switch (key) {
          case 'admin.accounts.batchTest.finishingCount': return `${key}:${params?.count}`
          case 'admin.accounts.batchTest.startedAt': return `${key} ${params?.time}`
          case 'admin.accounts.batchTest.outcomeCounts': return `${key} ${params?.unknown}`
          default: return key
        }
      }
    })
  }
})

import EditAccountModal from '../EditAccountModal.vue'
import OpenAIVideoSettingsField from '../OpenAIVideoSettingsField.vue'
import { previewVideoPricing } from '@/api/admin/accounts'

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: {
    show: {
      type: Boolean,
      default: false
    }
  },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
})

const ModelWhitelistSelectorStub = defineComponent({
  name: 'ModelWhitelistSelector',
  props: {
    modelMappings: { type: Array, default: () => [] },
    modelValue: {
      type: Array,
      default: () => []
    }
  },
  emits: ['update:modelValue'],
  template: `
    <div>
      <slot name="header-actions" />
      <button
        type="button"
        data-testid="rewrite-to-snapshot"
        @click="$emit('update:modelValue', ['gpt-5.2-2025-12-11'])"
      >
        rewrite
      </button>
      <span data-testid="model-whitelist-value">
        {{ Array.isArray(modelValue) ? modelValue.join(',') : '' }}
      </span>
      <div v-for="model in modelValue" :key="model" :data-whitelist-row="model">
        <slot name="model-actions" :model="model" />
      </div>
    </div>
  `
})

const SelectStub = defineComponent({
  name: 'SelectStub',
  props: {
    modelValue: {
      type: [String, Number, Boolean, null],
      default: ''
    },
    options: {
      type: Array,
      default: () => []
    }
  },
  emits: ['update:modelValue'],
  template: `
    <select
      v-bind="$attrs"
      :value="modelValue"
      @change="$emit('update:modelValue', $event.target.value)"
    >
      <option v-for="option in options" :key="option.value" :value="option.value">
        {{ option.label }}
      </option>
    </select>
  `
})

const GroupSelectorStub = defineComponent({
  name: 'GroupSelector',
  props: {
    modelValue: {
      type: Array,
      default: () => []
    }
  },
  emits: ['update:modelValue'],
  template: `
    <div data-testid="group-selector">
      <button
        type="button"
        data-testid="set-shadow-group"
        @click="$emit('update:modelValue', [7])"
      >
        group
      </button>
    </div>
  `
})

function buildAccount() {
  return {
    id: 1,
    name: 'OpenAI Key',
    notes: '',
    platform: 'openai',
    type: 'apikey',
    credentials: {
      api_key: 'sk-test',
      base_url: 'https://api.openai.com',
      model_mapping: {
        'gpt-5.2': 'gpt-5.2'
      }
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildOpenAISparkShadowAccount() {
  const account = buildAccount()
  return {
    ...account,
    id: 4,
    name: 'OpenAI Spark Shadow',
    type: 'oauth',
    parent_account_id: 1,
    credentials: {
      access_token: 'parent-access-token',
      refresh_token: 'parent-refresh-token',
      api_key: 'sk-parent',
      base_url: 'https://api.openai.com',
      model_mapping: {
        'gpt-5.3-codex-spark': 'gpt-5.3-codex-spark'
      },
      compact_model_mapping: {
        'gpt-5.3-codex-spark': 'gpt-5.3-codex-spark-compact'
      }
    },
    group_ids: []
  } as any
}

function buildVertexAccount() {
  return {
    id: 2,
    name: 'Vertex SA',
    notes: '',
    platform: 'gemini',
    type: 'service_account',
    credentials: {
      service_account_json: '{"type":"service_account","client_email":"sa@example.iam.gserviceaccount.com","private_key":"-----BEGIN PRIVATE KEY-----\\nMIIE\\n-----END PRIVATE KEY-----\\n"}',
      project_id: 'demo-project',
      client_email: 'sa@example.iam.gserviceaccount.com',
      location: 'us-central1',
      tier_id: 'vertex'
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildAntigravityAccount(projectId = 'configured-project') {
  return {
    id: 3,
    name: 'Antigravity OAuth',
    notes: '',
    platform: 'antigravity',
    type: 'oauth',
    credentials: {
      antigravity_project_id: projectId,
      model_mapping: {
        'gemini-2.5-flash': 'gemini-2.5-flash'
      }
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildGrokOAuthAccount() {
  return {
    id: 5,
    name: 'Grok OAuth',
    notes: '',
    platform: 'grok',
    type: 'oauth',
    credentials: {
      refresh_token: 'grok-rt',
      base_url: 'https://api.x.ai/v1',
      model_mapping: {
        'grok-latest': 'grok-4.3'
      }
    },
    extra: {},
    proxy_id: null,
    concurrency: 1,
    priority: 1,
    rate_multiplier: 1,
    status: 'active',
    group_ids: [],
    expires_at: null,
    auto_pause_on_expired: false
  } as any
}

function buildGrokAPIKeyAccount() {
  return {
    ...buildAccount(),
    id: 6,
    name: 'Grok API Key',
    platform: 'grok',
    credentials: {},
    credentials_status: { has_api_key: true },
    concurrency: 2
  } as any
}

function buildOpenAISetupTokenAccount() {
  return {
    ...buildAccount(),
    type: 'setup-token',
    extra: {
      openai_oauth_responses_websockets_v2_mode: 'ctx_pool',
      openai_oauth_responses_websockets_v2_enabled: true
    }
  } as any
}

function buildOpenAIOAuthParentAccount() {
  return {
    ...buildAccount(),
    id: 7,
    name: 'OpenAI OAuth Parent',
    type: 'oauth',
    parent_account_id: null,
    credentials: { access_token: 'oauth-token' },
    extra: {}
  } as any
}

async function confirmVideoImpact(wrapper: ReturnType<typeof mountModal>) {
  const dialog=wrapper.findAllComponents({name:'ConfirmDialog'}).find(d=>d.props('show')&&d.props('confirmText')==='videoSpecs.confirmImpact')
  expect(dialog?.props('message')).toContain('videoSpecs.impactWarning')
  dialog!.vm.$emit('confirm')
  await flushPromises()
}
function mountModal(account = buildAccount(), renderGroupSelector = false, renderWhitelistSelector = false, apiKeySuffix?: string) {
  return mount(EditAccountModal, {
    props: {
      show: true,
      account,
      apiKeySuffix,
      proxies: [],
      groups: []
    },
    global: {
      stubs: {
        BaseDialog: BaseDialogStub,
        Select: SelectStub,
        Icon: true,
        ProxySelector: true,
        GroupSelector: renderGroupSelector ? false : GroupSelectorStub,
        ModelWhitelistSelector: renderWhitelistSelector ? false : ModelWhitelistSelectorStub
      }
    }
  })
}

describe('EditAccountModal', () => {
  it('places the direct WS test in the existing OpenAI WS mode section only', async () => {
    const wrapper = mountModal()
    try {
      await flushPromises()
      expect(wrapper.find('[data-testid="openai-ws-probe-start"]').exists()).toBe(true)
      const select = wrapper.get('[data-testid="edit-openai-ws-mode-select"]')
      expect(select.element.closest('.border-t')?.querySelector('[data-testid="openai-ws-probe-start"]')).not.toBeNull()
      for (const account of [
        { ...buildAccount(), platform: 'anthropic' },
        { ...buildAccount(), extra: { synthetic_ui_test: true } },
        { ...buildAccount(), extra: { openai_alpha_search_mode: 'only' } },
        { ...buildAccount(), credentials: { ...buildAccount().credentials, openai_capabilities: ['embeddings'] } }
      ]) {
        await wrapper.setProps({ account })
        await flushPromises()
        expect(wrapper.find('[data-testid="openai-ws-probe-start"]').exists()).toBe(false)
      }
    } finally { wrapper.unmount() }
  })

  it('offers only the saved whitelist text models for the direct WS test, newest first', async () => {
    const account = buildAccount()
    const wrapper = mountModal({ ...account, credentials: { ...account.credentials, model_mapping: {
      'gpt-5.4': 'gpt-5.4', 'gpt-image-2': 'gpt-image-2', 'gpt-6.2-sol': 'gpt-6.2-sol', 'gpt-*': 'gpt-5.4', alias: 'gpt-5.4', draw: 'gpt-image-2'
    } } })
    try {
      await flushPromises()
      const select = wrapper.get<HTMLSelectElement>('[data-testid="openai-ws-probe-model"]')
      expect(select.element.value).toBe('gpt-6.2-sol')
      expect(select.findAll('option').map(option => option.element.value)).toEqual(['gpt-6.2-sol', 'gpt-5.4', 'alias'])
    } finally { wrapper.unmount() }
  })

  beforeEach(() => {
    authIsSimpleMode.value = true
  })

  afterEach(() => vi.useRealTimers())

  it.each([
    ['newapi', 'other', false],
    ['newapi', 'auto', null],
    ['auto', 'newapi', true],
    ['newapi', 'newapi', undefined],
  ])('sends only changed upstream type (%s to %s)', async (initial, next, expected) => {
    const account = buildAccount()
    account.extra.upstream_newapi_detected = account.credentials.base_url
    if (initial === 'newapi') account.extra.upstream_newapi_manual = true
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    try {
      await flushPromises()
      const selection = wrapper.get<HTMLSelectElement>('[data-testid="upstream-newapi-type"]')
      expect(selection.element.value).toBe(initial)
      await selection.setValue(next)
      await wrapper.get('#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      const extra = updateAccountMock.mock.calls[0][1].extra
      expect(extra).not.toHaveProperty('upstream_newapi_detected')
      if (expected === undefined) expect(extra).not.toHaveProperty('upstream_newapi_manual')
      else expect(extra.upstream_newapi_manual).toBe(expected)
    } finally {
      wrapper.unmount()
    }
  })

  it('only sends explicitly edited account effort rules and preserves drafts on failure', async () => {
    const account = buildAccount()
    account.extra.openai_reasoning_effort_mappings = [{ from: 'disabled', to: 'high' }]
    updateAccountMock.mockReset().mockRejectedValue(new Error('save failed'))
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()
    const fields = wrapper.getComponent({ name: 'ReasoningEffortPolicyFields' })
    expect(fields.props('accountOnly')).toBe(true)
    expect(fields.props('mappings')[0].pairs[0].from).toBe('disabled')
    expect(wrapper.find('#edit-account-reasoning-max-effort').exists()).toBe(false)
    const save = async () => {
      await wrapper.get('#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      return updateAccountMock.mock.calls.at(-1)?.[1].extra
    }
    expect(await save()).not.toHaveProperty('openai_reasoning_effort_mappings')
    const row = fields.props('mappings')[0]
    fields.vm.$emit('update:mappings', [{ ...row, pairs: [{ ...row.pairs[0], to: 'medium' }] }])
    await flushPromises()
    expect((await save()).openai_reasoning_effort_mappings).toEqual([{ from: 'disabled', to: 'medium' }])
    expect(fields.props('mappings')[0].pairs[0].to).toBe('medium')
    fields.vm.$emit('update:mappings', [])
    await flushPromises()
    expect((await save()).openai_reasoning_effort_mappings).toEqual([])
    expect(account.extra.openai_reasoning_effort_mappings[0].to).toBe('high')
    wrapper.unmount()
  })
  it('warns about all codes on an enabled empty filter without confirming unselected codes', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()
    await wrapper.get('button[aria-label="admin.accounts.customErrorCodes"]').trigger('click')
    await exerciseErrorCodeChoices(wrapper)
    await wrapper.get('#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.calls[0][1].credentials).toMatchObject({
      custom_error_codes_enabled: true, custom_error_codes: []
    })
    wrapper.unmount()
  })

  it.each(['apikey', 'upstream'])('displays and copies only the saved key suffix for %s', async (kind) => {
    const account = { ...buildAccount(), type: kind, credentials_status: { has_api_key: true } }
    account.credentials = { base_url: 'https://fixture.example' }
    clipboardCopy.mockReset().mockResolvedValue(true)
    updateAccountMock.mockClear()
    const wrapper = mountModal(account, false, false, 'a8F2')
    try {
      const row = wrapper.get('[data-testid="current-api-key-suffix"]')
      expect(row.text()).toContain('************a8F2')
      expect(row.get('button').attributes('type')).toBe('button')
      await row.get('button').trigger('click')
      expect(clipboardCopy).toHaveBeenCalledWith('a8F2')
      expect(updateAccountMock).not.toHaveBeenCalled()
      const input = wrapper.get('input[type="password"]')
      expect((input.element as HTMLInputElement).value).toBe('')
      await input.setValue('synthetic-draft-key-zX91')
      expect(row.text()).toContain('************a8F2')
      expect(row.text()).not.toContain('zX91')
      await wrapper.setProps({ apiKeySuffix: undefined })
      expect(wrapper.find('[data-testid="current-api-key-suffix"]').exists()).toBe(false)
    } finally {
      wrapper.unmount()
    }
  })

  it('keeps the saved API key suffix on a failed replacement and omits it from saves', async () => {
    const account = { ...buildAccount(), credentials_status: { has_api_key: true } }
    account.credentials = { base_url: 'https://fixture.example', model_mapping: { 'gpt-5.2': 'gpt-5.2' } }
    updateAccountMock.mockReset().mockRejectedValueOnce(new Error('fixture update failure')).mockResolvedValueOnce(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account, false, false, 'a8F2')
    try {
      await wrapper.get('input[type="password"]').setValue('synthetic-draft-key-zX91')
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      expect(updateAccountMock).toHaveBeenCalledTimes(1)
      expect(updateAccountMock.mock.calls[0][1].credentials.api_key).toBe('synthetic-draft-key-zX91')
      expect(updateAccountMock.mock.calls[0][1]).not.toHaveProperty('api_key_suffix')
      expect(wrapper.get('[data-testid="current-api-key-suffix"]').text()).toContain('a8F2')
      expect(wrapper.emitted('close')).toBeUndefined()
      await wrapper.get('input[type="password"]').setValue('')
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      expect(updateAccountMock).toHaveBeenCalledTimes(2)
      expect(updateAccountMock.mock.calls[1][1].credentials).not.toHaveProperty('api_key')
      expect(wrapper.emitted('close')).toHaveLength(1)
    } finally {
      wrapper.unmount()
    }
  })

  it('tests newly synced whitelist candidates before saving the chosen list', async () => {
    const account = { ...buildAccount(), platform: 'anthropic', credentials_status: { has_api_key: true } }
    const oldModel = 'claude-existing'
    const retainedModel = 'claude-candidate'
    const removedModel = 'claude-unavailable'
    const baseURL = 'https://upstream.example'
    account.credentials = { base_url: baseURL, model_mapping: { [oldModel]: oldModel } }
    getWhitelistRun.mockReset().mockResolvedValue({})
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    syncUpstreamModels.mockReset().mockResolvedValue({ models: [oldModel, retainedModel, removedModel] })

    const fetchMock = vi.fn(async (_url: string, init: RequestInit) => {
      const { preview_model, model_id } = JSON.parse(String(init.body))
      const model = preview_model ?? model_id
      const events = model === removedModel
        ? [{ type: 'error', error: 'Upstream model is not available' }]
        : [{ type: 'test_start', model }, { type: 'content', text: 'hello' }, { type: 'test_complete', success: true }]
      return new Response(events.map(event => `data: ${JSON.stringify(event)}\n\n`).join(''))
    })
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mountModal(account, false, true)
    try {
      const testButton = (model: string) => wrapper.get<HTMLButtonElement>(`[data-target="${model}"] [data-testid="quick-model-test-button"]`)
      await wrapper.get('[data-testid="sync-upstream-models"]').trigger('click')
      await flushPromises()
      expect(syncUpstreamModels).toHaveBeenCalledWith(account.id)
      expect(fetchMock).not.toHaveBeenCalled()
      expect(testButton(retainedModel).element.disabled).toBe(false)
      expect(testButton(removedModel).element.disabled).toBe(false)

      const baseUrlInput = wrapper.get('[data-testid="account-base-url"]')
      await baseUrlInput.setValue('https://unsaved.example')
      expect(testButton(retainedModel).element.disabled).toBe(true)
      expect(testButton(retainedModel).attributes('title')).toBe('admin.accounts.quickTest.saveConnectionFirst')
      await baseUrlInput.setValue(baseURL)

      await testButton(retainedModel).trigger('click')
      await flushPromises()
      expect(wrapper.find(`[data-target="${retainedModel}"] [data-testid="quick-model-test-success"]`).exists()).toBe(true)
      for (const model of [removedModel, oldModel]) {
        const row = wrapper.get(`[data-target="${model}"]`)
        expect(row.find('[data-testid="quick-model-test-success"], [data-testid="quick-model-test-error"]').exists()).toBe(false)
      }
      await testButton(removedModel).trigger('click')
      await flushPromises()
      expect(wrapper.find('[data-testid="quick-test-history"]').exists()).toBe(false)

      await testButton(oldModel).trigger('click')
      await flushPromises()
      const history = wrapper.get('[data-testid="quick-test-history"]').text()
      expect(history).toContain(oldModel)
      expect(history).not.toContain(retainedModel)
      expect(history).not.toContain(removedModel)
      expect(fetchMock.mock.calls.map(([, init]) => JSON.parse(String(init.body)))).toEqual([
        { preview_model: retainedModel },
        { preview_model: removedModel },
        { model_id: oldModel, mapping_target: oldModel }
      ])
      expect(wrapper.get(`[data-target="${retainedModel}"] [data-testid="quick-model-test-success"]`).exists()).toBe(true)
      expect(wrapper.get(`[data-target="${removedModel}"] [data-testid="quick-model-test-error"]`).text()).toContain('Upstream model is not available')
      expect(updateAccountMock).not.toHaveBeenCalled()

      for (const model of [oldModel, removedModel]) {
        await wrapper.get(`[data-testid="whitelist-remove-model"][data-model="${model}"]`).trigger('click')
      }
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      expect(updateAccountMock).toHaveBeenCalledTimes(1)
      expect(updateAccountMock.mock.calls[0][1].credentials.model_mapping).toEqual({ [retainedModel]: retainedModel })
    } finally {
      wrapper.unmount()
      vi.unstubAllGlobals()
    }
  })

  it('tests the current whitelist with synced candidates before saving once', async () => {
    const account = { ...buildAccount(), platform: 'command_code', saved_whitelist_testable_count: 2 }
    const [saved, removed, candidate, failed] = ['model-a', 'model-d', 'model-b', 'model-c']
    account.credentials.model_mapping = { [saved]: saved, [removed]: removed }
    updateAccountMock.mockReset().mockResolvedValue(account)
    getWhitelistRun.mockReset().mockResolvedValue({
      plan: null, applicable: false, remove_models: [], supports_draft_models: true, testable_models: [saved, removed],
      result: { batch: { run_id: 'saved-1', models: [{ model: saved, status: 'success' }, { model: removed, status: 'unknown' }] } }
    })
    startWhitelistRun.mockReset()
    startDraftWhitelistRun.mockReset().mockResolvedValue({
      plan: null, applicable: false, apply_reason: 'stale', remove_models: [], supports_draft_models: true,
      result: { batch: { run_id: 'draft-1', draft: true, models: [{ model: saved, status: 'success' }, { model: candidate, status: 'success' }, { model: failed, status: 'failure' }] } }
    })
    syncUpstreamModels.mockReset().mockResolvedValue({ models: [candidate, failed], preview_protocols: { [candidate]: 'responses' } })
    const fetchMock = vi.fn().mockRejectedValue(new Error('unexpected immediate probe'))
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mountModal(account, false, true)
    try {
      await flushPromises()
      const retry = () => wrapper.findAll('button').find(button => button.text() === 'admin.accounts.batchTest.retryIncomplete')!
      expect(retry().attributes('disabled')).toBeUndefined()
      await wrapper.get('[data-testid="sync-upstream-models"]').trigger('click')
      await flushPromises()
      await wrapper.get(`[data-testid="whitelist-remove-model"][data-model="${removed}"]`).trigger('click')
      expect(retry().attributes('disabled')).toBeDefined()
      await retry().trigger('click')
      expect(startWhitelistRun).not.toHaveBeenCalled()
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      await flushPromises()
      expect(startDraftWhitelistRun).toHaveBeenCalledOnce()
      expect(startDraftWhitelistRun).toHaveBeenCalledWith(account.id, { concurrency: 10, models: [
        { model: saved }, { model: candidate, preview_protocol: 'responses' }, { model: failed, preview_protocol: '' }
      ] }, expect.anything())
      expect(fetchMock).not.toHaveBeenCalled()
      expect(updateAccountMock).not.toHaveBeenCalled()
      expect(wrapper.get(`[data-testid="whitelist-model-batch-result"][data-model="${candidate}"]`).text()).toContain('admin.accounts.batchTest.success')
      expect(wrapper.get('[data-testid="whitelist-manual-run"]').text()).not.toContain(candidate)
      expect(wrapper.text()).not.toContain('admin.accounts.batchTest.applyReason.stale')
      await wrapper.get(`[data-testid="whitelist-remove-model"][data-model="${failed}"]`).trigger('click')
      const removedResults = wrapper.get('[data-testid="whitelist-other-models"]')
      expect(removedResults.attributes('open')).toBeUndefined()
      expect(removedResults.get(`[data-model="${failed}"]`).text()).toContain('admin.accounts.batchTest.failure')
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      expect(updateAccountMock).toHaveBeenCalledOnce()
      expect(updateAccountMock.mock.calls[0][1].credentials.model_mapping).toEqual({ [saved]: saved, [candidate]: candidate })
    } finally {
      wrapper.unmount()
      vi.unstubAllGlobals()
    }
  })

  it('uses the dedicated candidate preview in an immediate Vertex batch with no saved list', async () => {
    const account = { ...buildAccount(), type: 'service_account', platform: 'gemini', credentials: {}, saved_whitelist_testable_count: 0 }
    const model = 'gemini-synced'
    getWhitelistRun.mockReset().mockResolvedValue({ plan: null, result: null, applicable: false, remove_models: [], supports_draft_models: true, testable_models: [] })
    syncUpstreamModels.mockReset().mockResolvedValue({ models: [model] })
    startDraftWhitelistRun.mockReset()
    updateAccountMock.mockReset()
    const fetchMock = vi.fn()
      .mockResolvedValueOnce(new Response('404 page not found', { status: 404 }))
      .mockResolvedValueOnce(new Response('data: {"type":"error","code":"test_not_started","error":"fixture reason"}\n\n'))
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mountModal(account, false, true)
    try {
      await flushPromises()
      await wrapper.get('[data-testid="sync-upstream-models"]').trigger('click')
      await flushPromises()
      const test = wrapper.get('[data-testid="whitelist-test-all"]')
      const row = () => wrapper.get(`[data-testid="whitelist-model-batch-result"][data-model="${model}"]`)
      expect(test.attributes('disabled')).toBeUndefined()
      await test.trigger('click')
      await flushPromises()
      expect(fetchMock).toHaveBeenCalledOnce()
      expect(fetchMock.mock.calls[0][0]).toMatch(/\/accounts\/1\/test\/model-preview$/)
      expect(JSON.parse(fetchMock.mock.calls[0][1].body)).toEqual({ preview_model: model })
      expect(row().text()).toContain('admin.accounts.batchTest.notDispatched')
      expect(row().text()).toContain('admin.accounts.batchTest.control.draftRouteUnavailable')
      await test.trigger('click')
      await flushPromises()
      expect(fetchMock).toHaveBeenCalledTimes(2)
      expect(row().text()).toContain('fixture reason')
      expect(row().text()).not.toContain('admin.accounts.batchTest.control.draftRouteUnavailable')
      expect(wrapper.text()).not.toContain('admin.accounts.batchTest.saveWhitelistFirst')
      expect(getWhitelistRun).toHaveBeenCalledOnce()
      expect(startDraftWhitelistRun).not.toHaveBeenCalled()
      expect(updateAccountMock).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      vi.unstubAllGlobals()
    }
  })

  it('runs one exact saved probe and one candidate preview in the same immediate round', async () => {
    const saved = 'gemini-existing', candidate = 'gemini-synced'
    const account = { ...buildAccount(), type: 'service_account', platform: 'gemini', credentials: { model_mapping: { [saved]: saved } }, saved_whitelist_testable_count: 0 }
    getWhitelistRun.mockReset().mockResolvedValue({ plan: null, result: null, applicable: false, remove_models: [], supports_draft_models: true, testable_models: [] })
    syncUpstreamModels.mockReset().mockResolvedValue({ models: [candidate] })
    startDraftWhitelistRun.mockReset()
    startWhitelistRun.mockReset()
    updateAccountMock.mockReset()
    const fetchMock = vi.fn(async (_url: string, init: RequestInit) => {
      const payload = JSON.parse(String(init.body))
      const model = payload.preview_model ?? payload.mapping_target
      return new Response([
        { type: 'test_start', model }, { type: 'content', text: 'fixture' }, { type: 'test_complete', success: true }
      ].map(event => 'data: ' + JSON.stringify(event) + '\n\n').join(''))
    })
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mountModal(account, false, true)
    try {
      await flushPromises()
      await wrapper.get('[data-testid="sync-upstream-models"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      await flushPromises()
      expect(fetchMock.mock.calls.map(([url, init]) => [url.split('/accounts/1')[1], JSON.parse(String(init.body))])).toEqual([
        ['/test', { model_id: saved, mapping_target: saved }],
        ['/test/model-preview', { preview_model: candidate }]
      ])
      for (const model of [saved, candidate]) {
        expect(wrapper.get(`[data-testid="whitelist-model-batch-result"][data-model="${model}"]`).text()).toContain('admin.accounts.batchTest.success')
      }
      expect(startDraftWhitelistRun).not.toHaveBeenCalled()
      expect(startWhitelistRun).not.toHaveBeenCalled()
      expect(updateAccountMock).not.toHaveBeenCalled()
    } finally {
      wrapper.unmount()
      vi.unstubAllGlobals()
    }
  })

  it('retries the draft round after reopening an account with no saved models', async () => {
    const account = { ...buildAccount(), platform: 'anthropic', credentials: {}, saved_whitelist_testable_count: 0 }
    const candidate = 'claude-synced'
    const outcome = { plan: null, applicable: false, apply_reason: 'cancelled', remove_models: [], supports_draft_models: true, testable_models: [],
      result: { batch: { run_id: 'draft-before-close', draft: true, cancelled: true, models: [{ model: candidate, status: 'pending' }] } } }
    getWhitelistRun.mockReset().mockResolvedValue(outcome)
    startDraftWhitelistRun.mockReset().mockResolvedValue(outcome)
    startWhitelistRun.mockReset()
    syncUpstreamModels.mockReset()
    const wrapper = mountModal(account, false, true)
    try {
      await flushPromises()
      await wrapper.setProps({ show: false })
      await wrapper.setProps({ show: true })
      await flushPromises()
      expect(wrapper.get('[data-testid="whitelist-other-models"]').text()).toContain(candidate)
      expect(wrapper.get('[data-testid="whitelist-test-all"]').attributes('disabled')).toBeDefined()
      await wrapper.get('[data-testid="whitelist-test-concurrency"]').setValue('1')
      const retry = wrapper.findAll('button').find(button => button.text() === 'admin.accounts.batchTest.retryIncomplete')!
      expect(retry.attributes('disabled')).toBeUndefined()
      await retry.trigger('click')
      await flushPromises()
      expect(startDraftWhitelistRun).toHaveBeenCalledWith(account.id, { concurrency: 1, retry_run_id: 'draft-before-close' }, expect.anything())
      expect(startWhitelistRun).not.toHaveBeenCalled()
      expect(syncUpstreamModels).not.toHaveBeenCalled()
    } finally { wrapper.unmount() }
  })

  it('keeps the immediate results for the same background record and switches to a newer background round', async () => {
    const account = { ...buildAccount(), saved_whitelist_testable_count: 1 }
    const model = 'gpt-5.2'
    account.credentials.model_mapping['gpt-5.3'] = 'gpt-5.3'
    const recorded = (id: string, error: string) => ({
      plan: null, applicable: false, remove_models: [], testable_models: [], supports_draft_models: true,
      result: { batch: { run_id: id, cancelled: id === 'previous', models: [{ model, status: 'unknown', reason: error }] } }
    })
    getWhitelistRun.mockReset().mockResolvedValue(recorded('previous', 'earlier background error'))
    let finish!: (value: Response) => void
    const failure = () => new Response('data: {"type":"error","error":"immediate fixture error"}\n\n')
    const fetchMock = vi.fn().mockImplementationOnce(() => new Promise(resolve => { finish = resolve })).mockImplementation(async () => failure())
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mountModal(account)
    try {
      const result = () => wrapper.get(`[data-whitelist-row="${model}"] [data-testid="whitelist-model-batch-result"]`)
      const panel = () => wrapper.get('[data-testid="whitelist-manual-run"]')
      const refresh = () => panel().get('[data-testid="whitelist-refresh-run"]').trigger('click')
      await flushPromises()
      await wrapper.get('[data-testid="whitelist-test-concurrency"]').setValue('1')
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      const queued = wrapper.get('[data-whitelist-row="gpt-5.3"] [data-testid="whitelist-model-batch-result"]')
      expect(queued.text()).toContain('admin.accounts.batchTest.pending')
      expect(queued.text()).not.toContain('admin.accounts.batchTest.cancelled')
      expect(fetchMock).toHaveBeenCalledOnce()
      finish(failure())
      await flushPromises()
      expect(result().text()).toContain('immediate fixture error')
      expect(panel().element.tagName).toBe('DETAILS')
      expect(panel().attributes('open')).toBeUndefined()
      await refresh()
      await flushPromises()
      expect(result().text()).toContain('immediate fixture error')
      getWhitelistRun.mockResolvedValueOnce(recorded('current', 'current background error'))
      await refresh()
      await flushPromises()
      expect(result().text()).toContain('current background error')
      expect(result().text()).not.toContain('immediate fixture error')
      expect(panel().attributes('data-run-id')).toBe('current')
      expect(panel().element.tagName).toBe('DIV')
      expect(wrapper.get('[data-testid="whitelist-immediate-history"]').attributes('open')).toBeUndefined()
      expect(fetchMock).toHaveBeenCalledTimes(2)
    } finally {
      wrapper.unmount()
      vi.unstubAllGlobals()
    }
  })

  it.each([accountsEN.accounts.batchTest, accountsZH.accounts.batchTest])('localizes an unknown upstream protocol in a draft row and a rejected start', async (locale) => {
    const account = { ...buildAccount(), platform: 'command_code', credentials: {}, saved_whitelist_testable_count: 0 }
    const model = 'candidate-without-protocol'
    const reason = '后台原始协议文案'
    const previous = { plan: null, applicable: false, remove_models: [], testable_models: [], supports_draft_models: true,
      result: { batch: { run_id: 'previous', draft: true, models: [{ model, status: 'skipped', reason, reason_code: 'draft_preview_protocol_unknown' }] } } }
    getWhitelistRun.mockReset().mockResolvedValue(previous)
    syncUpstreamModels.mockReset().mockResolvedValue({ models: [model] })
    startDraftWhitelistRun.mockReset().mockRejectedValue({ status: 400, reason: 'WHITELIST_TEST_NO_MODELS', message: reason,
      metadata: { reason: 'draft_preview_protocol_unknown', model } })
    translateFixture.mockImplementation((key, params) => {
      if (key.endsWith('.draftProtocolUnknown')) return locale.draftProtocolUnknown
      if (key.endsWith('.draftProtocolUnknownModel')) return locale.control.draftProtocolUnknownModel.replace('{model}', String(params?.model))
    })
    const wrapper = mountModal(account, false, true)
    try {
      await flushPromises()
      await wrapper.get('[data-testid="sync-upstream-models"]').trigger('click')
      await flushPromises()
      const row = wrapper.get(`[data-testid="whitelist-model-batch-result"][data-model="${model}"]`)
      expect(row.text()).toContain(locale.draftProtocolUnknown)
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain(locale.control.draftProtocolUnknownModel.replace('{model}', model))
      expect(wrapper.text()).not.toContain(reason)
      expect(wrapper.get('[data-testid="whitelist-manual-run"]').attributes('data-run-id')).toBe('previous')
      expect(getWhitelistRun).toHaveBeenCalledOnce()
    } finally {
      wrapper.unmount()
      translateFixture.mockReset()
    }
  })

  it('uses the synced Command Code protocol and distinguishes an unstarted candidate test', async () => {
    const account = { ...buildAccount(), platform: 'command_code' }
    const withProtocol = 'provider-candidate'
    const withoutProtocol = 'provider-candidate-without-protocol'
    getWhitelistRun.mockReset().mockResolvedValue({})
    syncUpstreamModels.mockReset().mockResolvedValue({
      models: [withProtocol, withoutProtocol], preview_protocols: { [withProtocol]: 'responses' }
    })
    const fetchMock = vi.fn(async (_url: string, init: RequestInit) => {
      const { preview_model, preview_protocol } = JSON.parse(String(init.body))
      const events = preview_protocol
        ? [{ type: 'test_start', model: preview_model }, { type: 'content', text: 'hello' }, { type: 'test_complete', success: true }]
        : [{ type: 'error', code: 'test_not_started', error: 'The model protocol could not be determined' }]
      return new Response(events.map(event => `data: ${JSON.stringify(event)}\n\n`).join(''))
    })
    vi.stubGlobal('fetch', fetchMock)
    const wrapper = mountModal(account, false, true)
    try {
      await wrapper.get('[data-testid="sync-upstream-models"]').trigger('click')
      await flushPromises()
      for (const model of [withProtocol, withoutProtocol]) {
        await wrapper.get(`[data-target="${model}"] [data-testid="quick-model-test-button"]`).trigger('click')
        await flushPromises()
      }
      expect(fetchMock.mock.calls.map(([, init]) => JSON.parse(String(init.body)))).toEqual([
        { preview_model: withProtocol, preview_protocol: 'responses' },
        { preview_model: withoutProtocol }
      ])
      const unstarted = wrapper.get(`[data-target="${withoutProtocol}"] [data-testid="quick-model-test-error"] summary`)
      expect(unstarted.text()).toContain('admin.accounts.quickTest.notStarted')
      expect(unstarted.text()).not.toContain('admin.accounts.quickTest.failure')
      expect(wrapper.find(`[data-target="${withProtocol}"] [data-testid="quick-model-test-success"]`).exists()).toBe(true)

      syncUpstreamModels.mockResolvedValueOnce({
        models: [withProtocol, withoutProtocol], preview_protocols: { [withoutProtocol]: 'chat_completions' }
      })
      await wrapper.get('[data-testid="sync-upstream-models"]').trigger('click')
      await flushPromises()
      await wrapper.get(`[data-target="${withoutProtocol}"] [data-testid="quick-model-test-button"]`).trigger('click')
      await flushPromises()
      expect(JSON.parse(String(fetchMock.mock.calls[2][1].body))).toEqual({
        preview_model: withoutProtocol, preview_protocol: 'chat_completions'
      })
      expect(wrapper.find(`[data-target="${withoutProtocol}"] [data-testid="quick-model-test-success"]`).exists()).toBe(true)

      syncUpstreamModels.mockResolvedValueOnce({ models: [withProtocol, withoutProtocol] })
      await wrapper.get('[data-testid="sync-upstream-models"]').trigger('click')
      await flushPromises()
      await wrapper.get(`[data-target="${withoutProtocol}"] [data-testid="quick-model-test-button"]`).trigger('click')
      await flushPromises()
      expect(JSON.parse(String(fetchMock.mock.calls[3][1].body))).toEqual({ preview_model: withoutProtocol })
      expect(wrapper.get(`[data-target="${withoutProtocol}"] [data-testid="quick-model-test-error"] summary`).text()).toContain('admin.accounts.quickTest.notStarted')
      expect(wrapper.find(`[data-target="${withoutProtocol}"] [data-testid="quick-model-test-success"]`).exists()).toBe(false)
    } finally {
      wrapper.unmount()
      vi.unstubAllGlobals()
    }
  })

  it.each(['openai', 'gemini'])('shares target busy state with %s mapping and backup rows', async (platform) => {
    const account = buildAccount()
    account.platform = platform
    account.saved_whitelist_testable_count = 1
    account.credentials.model_mapping = platform === 'gemini' ? { foo: 'foo', alias: 'bar' } : { foo: 'foo', alias: 'foo', other: 'different' }
    if (platform === 'gemini') account.credentials.gemini_model_fallbacks = { alias: { enabled: true, targets: ['foo'] } }
    getWhitelistRun.mockReset().mockResolvedValue({ plan: { enabled: true, batch: { run_id: 'R1', concurrency: 10, models: [{ model: 'foo', status: 'running' }] } }, result: null, applicable: false, remove_models: [] })
    const wrapper = mountModal(account)
    await flushPromises()
    await wrapper.get('[data-testid="model-restriction-mapping"]').trigger('click')
    if (platform === 'gemini') {
      await wrapper.get('[data-testid="gemini-fallback-toggle"][data-mapping="alias"]').trigger('click')
      expect(wrapper.getComponent(GeminiFallbackPanel).props('busyTargets')?.has('foo')).toBe(true)
    }
    const busy = wrapper.findAllComponents(AccountQuickModelTest).find(row => row.props('target') === 'foo')!
    expect(busy.get<HTMLButtonElement>('[data-testid="quick-model-test-button"]').element.disabled).toBe(true)
    expect(busy.get('[data-testid="quick-model-test-button"]').attributes('title')).toContain('admin.accounts.batchTest.running')
    const other = wrapper.findAllComponents(AccountQuickModelTest).find(row => row.props('target') !== 'foo')!
    expect(other.get<HTMLButtonElement>('[data-testid="quick-model-test-button"]').element.disabled).toBe(false)
    wrapper.unmount()
  })
  it.each(editCases)('builds the shared backend Update evidence for $name', async (fixture) => {
    const account = { ...buildAccount(), platform: fixture.platform, type: fixture.type, credentials: structuredClone(fixture.credentials), extra: structuredClone(fixture.extra), credentials_status: { has_api_key: true, has_access_token: true } }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()
    if (fixture.action) {
      const control = fixture.action.text ? wrapper.findAll('button').find(button => button.text().includes(fixture.action!.text!))! : wrapper.get(fixture.action.selector!)
      if (fixture.action.click || fixture.action.text) await control.trigger('click')
      else await control.setValue(fixture.action.value)
    }
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const payload = updateAccountMock.mock.calls[0][1]
    expect(payload.credentials).toEqual(fixture.payload.credentials)
    expect(payload.extra || {}).toMatchObject(fixture.payload.extra)
    expect(payload.preserve_model_mapping === true).toBe(fixture.payload.preserve_model_mapping === true)
    wrapper.unmount()
  })
  it('keeps immediate results for deleted draft rows and closes only future work', async () => {
    const account = buildAccount()
    account.credentials.model_mapping = { 'gpt-5.2': 'gpt-5.2', 'gpt-5.3': 'gpt-5.3' }
    let finish!: (value: Response) => void
    const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountModal(account)
    try {
      await flushPromises()
      await wrapper.get('[data-testid="whitelist-test-concurrency"]').setValue('1')
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      await flushPromises()
      expect(fetch).toHaveBeenCalledTimes(1)
      wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', ['gpt-5.3'])
      await flushPromises()
      const removed = wrapper.get('[data-testid="whitelist-other-models"]')
      expect(removed.attributes('open')).toBeUndefined()
      expect(removed.get('[data-model="gpt-5.2"]').text()).toContain('admin.accounts.batchTest.removedFromDraft')
      await wrapper.setProps({ show: false })
      finish(new Response('data: {"type":"test_start","model":"resolved-fixture-model"}\n\ndata: {"type":"content","text":"retained partial output"}\n\ndata: {"type":"error","error":"retained failure evidence"}\n\n'))
      await flushPromises()
      await wrapper.setProps({ show: true })
      await flushPromises()
      expect(fetch).toHaveBeenCalledTimes(1)
      const row = wrapper.get('[data-whitelist-row="gpt-5.2"] [data-testid="whitelist-model-batch-result"]')
      expect(row.text()).toContain('retained failure evidence')
      expect(row.text()).toContain('resolved-fixture-model')
      expect(row.text()).toContain('retained partial output')
      expect(row.text()).toMatch(/\d+\.\ds/)
      expect(wrapper.get('[data-whitelist-row="gpt-5.3"] [data-testid="whitelist-model-batch-result"]').text()).toContain('admin.accounts.batchTest.not_started')
      expect(wrapper.find('[data-testid="whitelist-other-models"]').exists()).toBe(false)
    } finally { wrapper.unmount(); fetch.mockRestore() }
  })

  it('disables the immediate stop button while preserving active and unsent whitelist rows', async () => {
    const account = buildAccount()
    account.credentials.model_mapping = { 'gpt-5.2': 'gpt-5.2', 'gpt-5.3': 'gpt-5.3' }
    let finish: ((value: Response) => void) | undefined
    const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(() => new Promise(resolve => { finish = resolve }))
    const wrapper = mountModal(account)
    const successResponse = () => new Response('data: {"type":"test_complete","success":true}\n\n')
    try {
      await flushPromises()
      await wrapper.get('[data-testid="whitelist-test-concurrency"]').setValue('1')
      const start = wrapper.get('[data-testid="whitelist-test-all"]')
      await start.trigger('click')
      expect(fetch).toHaveBeenCalledTimes(1)
      expect(start.attributes('disabled')).toBeDefined()
      const stop = wrapper.findAll('button').find(button => button.text() === 'admin.accounts.batchTest.stop')!
      expect(stop.attributes('disabled')).toBeUndefined()
      await stop.trigger('click')
      expect(stop.attributes('disabled')).toBeDefined()
      const result = (model: string) => wrapper.get(`[data-whitelist-row="${model}"] [data-testid="whitelist-model-batch-result"]`)
      expect(wrapper.text()).toContain('admin.accounts.batchTest.finishingCount:1')
      expect(result('gpt-5.2').text()).toContain('admin.accounts.batchTest.running')
      expect(result('gpt-5.3').text()).toContain('admin.accounts.batchTest.pending')
      const signal = fetch.mock.calls[0][1]?.signal
      expect(signal?.aborted).not.toBe(true)
      finish?.(successResponse())
      await flushPromises()
      expect(fetch).toHaveBeenCalledTimes(1)
      expect(result('gpt-5.2').text()).toContain('admin.accounts.batchTest.success')
      expect(result('gpt-5.3').text()).toContain('admin.accounts.batchTest.not_started')
    } finally {
      wrapper.unmount()
      finish?.(successResponse())
      await flushPromises()
      fetch.mockRestore()
    }
  })

  it.each(['immediate', 'background', 'hide and clear'])('contains the old whitelist queue when leaving for %s', async (next) => {
    const account = buildAccount()
    account.credentials.model_mapping = { 'gpt-5.2': 'gpt-5.2', 'gpt-5.3': 'gpt-5.3' }
    const finishes: ((value: Response) => void)[] = []
    const fetch = vi.spyOn(globalThis, 'fetch').mockImplementation(() => new Promise(resolve => { finishes.push(resolve) }))
    const wrapper = mountModal(account)
    const successResponse = () => new Response('data: {"type":"test_complete","success":true}\n\n')
    try {
      await flushPromises()
      await wrapper.get('[data-testid="whitelist-test-concurrency"]').setValue('1')
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      expect(fetch).toHaveBeenCalledTimes(1)
      if (next === 'hide and clear') {
        await wrapper.setProps({ show: false, account: null })
        finishes[0](successResponse())
        await flushPromises()
        expect(fetch).toHaveBeenCalledTimes(1)
        return
      }

      const other = { ...buildAccount(), id: 2, name: 'Second account' }
      if (next === 'background') {
        other.saved_whitelist_testable_count = 1
        const noRun = { plan: null, result: null, applicable: false, remove_models: [], testable_models: ['gpt-5.2'] }
        getWhitelistRun.mockReset().mockResolvedValue(noRun)
        startWhitelistRun.mockReset().mockResolvedValue(noRun)
      }
      await wrapper.setProps({ account: other })
      await flushPromises()
      expect(fetch.mock.calls[0][1]?.signal?.aborted).not.toBe(true)
      const start = wrapper.get('[data-testid="whitelist-test-all"]')
      expect(start.element.closest('.space-y-2')?.textContent).not.toContain('admin.accounts.batchTest.previousFinishing')
      await start.trigger('click')
      if (next === 'background') {
        expect(startWhitelistRun).toHaveBeenCalledWith(other.id, expect.anything(), expect.anything())
        return
      }

      expect(fetch).toHaveBeenCalledTimes(2)
      expect(fetch.mock.calls[1][0]).toContain('/accounts/2/')
      finishes[0](new Response('data: {"type":"content","text":"a-late-output"}\n\ndata: {"type":"test_complete","success":true}\n\n'))
      await flushPromises()
      expect(fetch).toHaveBeenCalledTimes(2)
      expect(wrapper.text()).not.toContain('a-late-output')
      await wrapper.setProps({ account })
      await flushPromises()
      expect(wrapper.get('[data-whitelist-row="gpt-5.2"] [data-testid="whitelist-model-batch-result"]').text()).toContain('a-late-output')
      expect(wrapper.get('[data-whitelist-row="gpt-5.3"] [data-testid="whitelist-model-batch-result"]').text()).toContain('admin.accounts.batchTest.not_started')
    } finally {
      wrapper.unmount()
      finishes.forEach(finish => finish(successResponse()))
      await flushPromises()
      fetch.mockRestore()
    }
  })

  it('does not start an immediate batch when the initial background state read fails', async () => {
    const account = buildAccount()
    account.saved_whitelist_testable_count = 1
    getWhitelistRun.mockReset().mockRejectedValue(new Error('progress unavailable'))
    startWhitelistRun.mockReset()
    const fetch = vi.spyOn(globalThis, 'fetch')
    const wrapper = mountModal(account)
    try {
      await flushPromises()
      expect(wrapper.text()).toContain('progress unavailable')
      expect(wrapper.text()).not.toContain('admin.accounts.batchTest.noRun')
      expect(wrapper.get('[data-testid="whitelist-test-all"]').attributes('disabled')).toBeDefined()
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      expect(startWhitelistRun).not.toHaveBeenCalled()
      expect(fetch).not.toHaveBeenCalled()
    } finally { wrapper.unmount(); fetch.mockRestore() }
  })
  it('distinguishes an unread round from confirmed absence and paints the frozen pending start targets immediately', async () => {
    const account = buildAccount()
    account.saved_whitelist_testable_count = 1
    let finishRead!: (value: unknown) => void, finishStart!: (value: unknown) => void
    getWhitelistRun.mockReset().mockImplementation(() => new Promise(resolve => { finishRead = resolve }))
    startWhitelistRun.mockReset().mockImplementation(() => new Promise(resolve => { finishStart = resolve }))
    const wrapper = mountModal(account)
    try {
      await flushPromises()
      expect(wrapper.text()).not.toContain('admin.accounts.batchTest.noRun')
      finishRead({ plan: null, result: null, applicable: false, remove_models: [], testable_models: ['gpt-5.2'] })
      await flushPromises()
      expect(wrapper.text()).toContain('admin.accounts.batchTest.noRun')
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      expect(wrapper.text()).toContain('admin.accounts.batchTest.control.starting')
      expect(wrapper.text()).not.toContain('admin.accounts.batchTest.noRun')
      const pending = () => wrapper.get('[data-testid="whitelist-model-batch-result"][data-model="gpt-5.2"]')
      expect(pending().text()).toContain('admin.accounts.batchTest.pending')
      expect(wrapper.get('[data-whitelist-row="gpt-5.2"]').find('[data-testid="whitelist-model-batch-result"]').exists()).toBe(true)
      expect(wrapper.text()).not.toContain('admin.accounts.batchTest.control.startUnconfirmed')
      wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', [])
      await flushPromises()
      expect(wrapper.get('[data-testid="whitelist-other-models"]').text()).toContain('gpt-5.2')
      finishStart({ plan: { enabled: true, batch: { run_id: 'R2', models: [{ model: 'gpt-5.2', status: 'running' }] } }, result: null, applicable: false, remove_models: [] })
      await flushPromises()
      expect(pending().text()).toContain('admin.accounts.batchTest.running')
      expect(pending().text()).not.toContain('admin.accounts.batchTest.pending')
      expect(wrapper.get('[data-testid="whitelist-manual-run"]').attributes('data-run-id')).toBe('R2')
      expect(startWhitelistRun).toHaveBeenCalledTimes(1)
    } finally { wrapper.unmount() }
  })
  it.each([
    'direct response', 'interleaved refresh of the prior round',
    'interleaved refresh of another completed round', 'interleaved refresh of another active round',
    'interleaved refresh with a rejected start', 'interleaved refresh followed by an older start receipt'
  ])('distinguishes old whitelist errors from a new start outcome after a %s', async (responseOrder) => {
    vi.useFakeTimers()
    const account = buildAccount()
    const models = ['gpt-5.2', 'gpt-5.3', 'gpt-5.4', 'gpt-5.4-mini', 'gpt-5.4-nano', 'gpt-5.5']
    account.credentials.model_mapping = Object.fromEntries(models.map(model => [model, model]))
    account.saved_whitelist_testable_count = models.length
    const terminal = (id: string, time: string, error: string) => ({
      plan: null,
      result: { batch: { run_id: id, started_at: time, models: models.map(model => ({
        model, status: 'unknown', attempts: [{ status: 'unknown', finished_at: time, elapsed_ms: 100, error }]
      })) } },
      apply_reason: 'no_success', applicable: false, remove_models: [] as string[], testable_models: models
    })
    const previous = terminal('R1', '2026-12-08T08:21:16Z', 'previous attempt error')
    const current = terminal('R3', '2026-12-08T10:51:16Z', 'current attempt error')
    const interleaved = responseOrder !== 'direct response'
    const rejectedStart = responseOrder === 'interleaved refresh with a rejected start'
    const olderStartReceipt = responseOrder === 'interleaved refresh followed by an older start receipt'
    const anotherActive = rejectedStart || olderStartReceipt || responseOrder === 'interleaved refresh of another active round'
    const anotherRun = anotherActive || responseOrder === 'interleaved refresh of another completed round'
    const earlierView = anotherRun ? terminal('R2', '2026-12-08T09:40:00Z', 'other attempt error') : previous
    if (anotherRun) {
      const [success, failure] = earlierView.result.batch.models.slice(-2)
      success.status = 'success'
      success.attempts[0].status = 'success'
      success.attempts[0].error = ''
      failure.status = 'failure'
      failure.attempts[0].status = 'failure'
      failure.attempts.push({ ...failure.attempts[0], finished_at: '2026-12-08T09:42:00Z' })
      earlierView.apply_reason = ''
      earlierView.applicable = true
      earlierView.remove_models = [models[5]]
    }
    const viewDuringStart = anotherActive ? {
      ...earlierView,
      plan: { enabled: true, batch: { ...earlierView.result.batch, models: earlierView.result.batch.models.map(row => ({ ...row, status: 'running' })) } },
      result: null, apply_reason: 'running', applicable: false, remove_models: []
    } : earlierView
    const activeCurrent = {
      ...current,
      plan: { enabled: true, batch: { ...current.result.batch, models: models.map(model => ({ model, status: 'running' })) } },
      result: null, apply_reason: 'running'
    }
    const retainedRunId = olderStartReceipt ? current.result.batch.run_id : earlierView.result.batch.run_id
    let resolveStart!: (value: typeof viewDuringStart) => void
    let rejectStart!: (reason: unknown) => void
    getWhitelistRun.mockReset().mockResolvedValue(previous)
    startWhitelistRun.mockReset().mockImplementation(() => new Promise((resolve, reject) => {
      resolveStart = resolve
      rejectStart = reject
    }))
    const staleStopReason = '测试结果已过期或账号配置已变化，请重新测试后应用筛选'
    cancelWhitelistRun.mockReset().mockRejectedValue({ status: 409, reason: 'WHITELIST_TEST_STALE', message: staleStopReason })
    const wrapper = mountModal(account)
    const panel = () => wrapper.get('[data-testid="whitelist-manual-run"]')
    const start = () => wrapper.get('[data-testid="whitelist-test-all"]')
    const refresh = () => wrapper.get('[data-testid="whitelist-refresh-run"]')
    const retry = () => panel().findAll('button').find(button => button.text() === 'admin.accounts.batchTest.retryIncomplete')!
    const stopFeedback = () => wrapper.findAll('[role="status"]').find(status => status.text().includes(staleStopReason))?.text()
    const startedAt = (view: typeof current) => `admin.accounts.batchTest.startedAt ${formatDateTime(view.result.batch.started_at)}`
    try {
      await vi.advanceTimersByTimeAsync(1)
      await wrapper.setProps({ show: false })
      await wrapper.setProps({ show: true })
      await vi.advanceTimersByTimeAsync(1)
      expect(getWhitelistRun).toHaveBeenCalledTimes(2)
      expect(panel().attributes('data-run-id')).toBe('R1')
      await start().trigger('click')
      expect(startWhitelistRun).toHaveBeenCalledTimes(1)
      expect(startWhitelistRun).toHaveBeenCalledWith(account.id, { concurrency: 10 }, expect.anything())
      expect(wrapper.text()).toContain('admin.accounts.batchTest.control.starting')
      expect(panel().text()).toContain('admin.accounts.batchTest.lastResult')
      expect(panel().text()).toContain('previous attempt error')
      expect(panel().text()).toContain(startedAt(previous))
      expect(panel().text()).not.toContain('admin.accounts.batchTest.backgroundDone')

      if (interleaved) {
        await vi.advanceTimersByTimeAsync(5_000)
        getWhitelistRun.mockResolvedValueOnce(viewDuringStart)
        await refresh().trigger('click')
        await flushPromises()
        expect(getWhitelistRun).toHaveBeenCalledTimes(3)
        expect(panel().attributes('data-run-id')).toBe(earlierView.result.batch.run_id)
        expect(wrapper.text()).toContain('admin.accounts.batchTest.control.startUnconfirmed')
        if (anotherActive) {
          await panel().get('[data-testid="whitelist-stop-run"]').trigger('click')
          await flushPromises()
          expect(cancelWhitelistRun).toHaveBeenCalledTimes(1)
          expect(cancelWhitelistRun).toHaveBeenCalledWith(account.id, 'R2', expect.anything())
          expect(stopFeedback()).toContain('admin.accounts.batchTest.stopFeedback')
          if (olderStartReceipt) {
            getWhitelistRun.mockResolvedValueOnce(activeCurrent)
            await refresh().trigger('click')
            await flushPromises()
            expect(panel().attributes('data-run-id')).toBe('R3')
            expect(stopFeedback()).toContain('admin.accounts.batchTest.previousStopFeedback')
          }
        } else {
          expect(panel().text()).toContain('admin.accounts.batchTest.lastResult')
          expect(panel().text()).not.toContain('admin.accounts.batchTest.backgroundDone')
        }
        if (!rejectedStart) getWhitelistRun.mockRejectedValueOnce(new Error('fixture read failure'))
      }
      if (rejectedStart) {
        rejectStart({ status: 503, reason: 'WHITELIST_RUNNER_BUSY', message: 'new start rejected' })
        await flushPromises()
        expect(wrapper.text()).toContain('new start rejected')
        expect(stopFeedback()).toContain('admin.accounts.batchTest.stopFeedback')
        expect(panel().text()).toContain('admin.accounts.batchTest.backgroundActive')
        expect(getWhitelistRun).toHaveBeenCalledTimes(3)
        expect(startWhitelistRun).toHaveBeenCalledTimes(1)
        return
      }
      resolveStart(olderStartReceipt ? viewDuringStart : current)
      await flushPromises()

      if (interleaved) {
        expect(panel().attributes('data-run-id')).toBe(retainedRunId)
        expect(panel().text()).toContain('admin.accounts.batchTest.control.accepted')
        expect(panel().text()).toContain('admin.accounts.batchTest.lastResult')
        expect(wrapper.get('[data-whitelist-row="gpt-5.2"] [data-testid="whitelist-model-batch-result"]').text()).toContain('admin.accounts.batchTest.pending')
        expect(panel().text()).not.toContain('admin.accounts.batchTest.backgroundDone')
        expect(start().attributes('disabled')).toBeDefined()
        if (anotherActive) {
          expect(panel().text()).not.toContain('admin.accounts.batchTest.backgroundActive')
          expect(panel().find('[data-testid="whitelist-stop-run"]').exists()).toBe(false)
          expect(stopFeedback()).toContain('admin.accounts.batchTest.previousStopFeedback')
        } else {
          expect(retry().attributes('disabled')).toBeDefined()
          if (anotherRun) expect(panel().get('[data-testid="whitelist-apply-filter"]').attributes('disabled')).toBeDefined()
        }
        await vi.advanceTimersByTimeAsync(1)
        expect(getWhitelistRun).toHaveBeenCalledTimes(olderStartReceipt ? 5 : 4)
        expect(panel().text()).toContain('fixture read failure')
        expect(panel().text()).toContain('admin.accounts.batchTest.lastResult')
        expect(panel().text()).toContain(olderStartReceipt ? startedAt(current) : earlierView.result.batch.models[0].attempts[0].error)
        expect(panel().find('[data-testid="whitelist-stop-run"]').exists()).toBe(false)
        if (anotherActive) {
          expect(panel().text()).toContain('admin.accounts.batchTest.control.accepted')
          expect(stopFeedback()).toContain('admin.accounts.batchTest.previousStopFeedback')
          expect(cancelWhitelistRun).toHaveBeenCalledTimes(1)
        }
        expect(refresh().attributes('disabled')).toBeUndefined()
        if (anotherActive && !olderStartReceipt) {
          getWhitelistRun.mockResolvedValueOnce(activeCurrent)
          await refresh().trigger('click')
          await flushPromises()
          expect(panel().attributes('data-run-id')).toBe('R3')
          expect(panel().text()).toContain('admin.accounts.batchTest.backgroundActive')
          expect(panel().text()).not.toContain(staleStopReason)
          expect(panel().find('[data-testid="whitelist-stop-run"]').exists()).toBe(true)
          expect(stopFeedback()).toContain('admin.accounts.batchTest.previousStopFeedback')
        }
        getWhitelistRun.mockResolvedValue(current)
        await refresh().trigger('click')
        await flushPromises()
      }
      expect(getWhitelistRun).toHaveBeenCalledTimes(anotherActive ? 6 : interleaved ? 5 : 2)
      expect(startWhitelistRun).toHaveBeenCalledTimes(1)
      expect(panel().attributes('data-run-id')).toBe('R3')
      expect(panel().text()).toContain('admin.accounts.batchTest.backgroundDone')
      expect(panel().text()).toContain(startedAt(current))
      expect(panel().text()).not.toContain(startedAt(earlierView))
      expect(panel().get('[data-testid="whitelist-outcome-counts"]').text()).toContain('admin.accounts.batchTest.outcomeCounts 6')
      expect(panel().text()).not.toContain('current attempt error')
      for (const model of models) {
        expect(wrapper.get(`[data-whitelist-row="${model}"] [data-testid="whitelist-model-batch-result"]`).text()).toContain('current attempt error')
      }
      expect(panel().text()).not.toContain('previous attempt error')
      expect(panel().text()).not.toContain('admin.accounts.batchTest.lastResult')
      expect(wrapper.text()).not.toContain('admin.accounts.batchTest.control.accepted')
      if (anotherActive) {
        expect(stopFeedback()).toContain('admin.accounts.batchTest.previousStopFeedback')
        expect(panel().text()).not.toContain(staleStopReason)
      }
      expect(start().attributes('disabled')).toBeUndefined()
    } finally { wrapper.unmount() }
  })
  it.each(['retry', 'restart'])('disables the %s button when draft changes invalidate its shared start eligibility', async (kind) => {
    vi.useFakeTimers()
    const account = buildAccount()
    account.saved_whitelist_testable_count = 1
    const run = { plan: null, result: { batch: { run_id: 'R1', models: [{ model: 'gpt-5.2', status: 'unknown' }] } }, applicable: false, remove_models: [], testable_models: ['gpt-5.2'] }
    getWhitelistRun.mockReset().mockResolvedValue(run)
    startWhitelistRun.mockReset().mockRejectedValue({ message: 'unconfirmed network result' })
    const wrapper = mountModal(account)
    await flushPromises()
    if (kind === 'restart') {
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      await flushPromises()
      await vi.advanceTimersByTimeAsync(1)
      await flushPromises()
    }
    const button = () => kind === 'restart' ? wrapper.get('[data-testid="whitelist-restart"]') : wrapper.findAll('button').find(button => button.text().includes('admin.accounts.batchTest.retryIncomplete'))!
    expect(button().attributes('disabled')).toBeUndefined()
    wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', [])
    await flushPromises()
    expect(button().attributes('disabled')).toBeDefined()
    const before = startWhitelistRun.mock.calls.length
    await button().trigger('click')
    expect(startWhitelistRun).toHaveBeenCalledTimes(before)
    wrapper.unmount()
  })
  it('returns to the saved immediate subset after a lost start response is calibrated directly to a new terminal round', async () => {
    vi.useFakeTimers()
    const account = buildAccount()
    account.saved_whitelist_testable_count = 2
    account.credentials.model_mapping = { 'gpt-5.2': 'gpt-5.2', 'gpt-5.3': 'gpt-5.3' }
    const empty = { plan: null, result: null, applicable: false, remove_models: [], testable_models: ['gpt-5.2', 'gpt-5.3'] }
    const terminal = { ...empty, result: { batch: { run_id: 'R2', cancelled: false, models: [
      { model: 'gpt-5.2', status: 'success' }, { model: 'gpt-5.3', status: 'unknown' }
    ] } } }
    getWhitelistRun.mockReset().mockResolvedValueOnce(empty).mockResolvedValue(terminal)
    startWhitelistRun.mockReset().mockImplementation(() => new Promise(() => {}))
    const fetch = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('data: {"type":"test_complete","success":true}\n\n'))
    const wrapper = mountModal(account)
    try {
      await flushPromises()
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      await vi.advanceTimersByTimeAsync(30_002)
      await flushPromises()
      expect(wrapper.get('[data-testid="whitelist-manual-run"]').attributes('data-run-id')).toBe('R2')
      wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', ['gpt-5.2'])
      await flushPromises()
      expect(wrapper.get('[data-testid="whitelist-test-all"]').attributes('disabled')).toBeUndefined()
      await wrapper.get('[data-testid="whitelist-test-all"]').trigger('click')
      await flushPromises()
      expect(startWhitelistRun).toHaveBeenCalledTimes(1)
      expect(fetch).toHaveBeenCalledTimes(1)
      expect(JSON.parse(String(fetch.mock.calls[0][1]?.body))).toMatchObject({ model_id: 'gpt-5.2', mapping_target: 'gpt-5.2' })
    } finally { wrapper.unmount(); fetch.mockRestore() }
  })

  it('keeps the real untouched Gemini edit payload stable for the backend Update regression', async () => {
    const account = { ...buildAccount(), platform: 'gemini' }
    account.credentials = structuredClone(untouchedTestFixture.credentials)
    account.credentials_status = { has_api_key: true }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const payload = updateAccountMock.mock.calls[0][1]
    expect(payload.credentials).toEqual(untouchedTestFixture.payload.credentials)
    expect(payload.preserve_model_mapping).toBe(true)
    wrapper.unmount()
  })
  it.each(['oauth', 'bedrock'])('preserves untouched test identity representations for %s edits', async (type) => {
    const account = type === 'oauth' ? buildOpenAIOAuthParentAccount() : {
      ...buildAccount(), platform: 'anthropic', type: 'bedrock', credentials: {
        aws_region: 'us-east-1', aws_access_key_id: 'synthetic-access-id', aws_force_global: false,
        model_mapping: { 'claude-fixture': 'claude-fixture' }
      }
    }
    account.extra = { enable_tls_fingerprint: false }
    if (type === 'oauth') { account.credentials = { model_mapping: { 'gpt-fixture': 'gpt-fixture' } }; account.credentials_status = { has_access_token: true } }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const payload = updateAccountMock.mock.calls[0][1]
    expect(payload.extra.enable_tls_fingerprint).toBe(false)
    if (type === 'bedrock') {
      expect(wrapper.text()).toContain('admin.accounts.poolModeHint')
      expect(payload.credentials.aws_force_global).toBe(false)
      expect(payload.credentials.aws_region).toBe('us-east-1')
    }
    expect(payload.credentials).not.toHaveProperty('access_token')
    wrapper.unmount()
  })

  it('reopens a completed background run, requires an explicit apply, and only saves with matching run id and revision', async () => {
    const account = buildAccount()
    account.saved_whitelist_testable_count = 2
    account.credentials.model_mapping = { healthy: 'healthy', failing: 'failing', 'image-model': 'image-model', 'wild-*':'wild-*', public: 'actual' }
    const at = '2026-12-03T00:00:00Z'
    const attempt = (status: string) => ({ status, elapsed_ms: 200, actual_model: 'failing', finished_at: at })
    const run = {
      plan: { id: 4, enabled: false, plan_kind: 'whitelist_manual' },
      result: { id: 7, batch: { run_id: 'round-1', started_at: at, cancelled: false, models: [
        { model: 'healthy', status: 'success', attempts: [attempt('success')] },
        { model: 'failing', status: 'failure', attempts: [attempt('failure'), attempt('failure')] },
        { model: 'image-model', status: 'skipped', attempts: [] },
        { model: 'wild-*', status: 'skipped', attempts: [] }
      ] } },
      applicable: true, remove_models: ['failing'], scope_revision: 'saved-config'
    }
    getWhitelistRun.mockReset().mockResolvedValue(run)
    updateAccountMock.mockReset().mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await flushPromises()
    expect(getWhitelistRun).toHaveBeenCalledTimes(1)
    expect(updateAccountMock).not.toHaveBeenCalled()
    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toContain('failing')
    await wrapper.get('[data-testid="whitelist-apply-filter"]').trigger('click')
    await flushPromises()
    expect(getWhitelistRun).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('healthy,image-model,wild-*')
    expect(wrapper.get('[data-testid="whitelist-filter-applied"]').exists()).toBe(true)
    expect(updateAccountMock).not.toHaveBeenCalled()
    // A subsequent draft change must not convert old failures into a new list.
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://different.example')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).not.toHaveBeenCalled()
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://api.openai.com')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload).toMatchObject({ run_id: 'round-1', scope_revision: 'saved-config' })
    expect(payload.credentials.model_mapping).toEqual({ healthy: 'healthy', 'image-model': 'image-model', 'wild-*':'wild-*', public: 'actual' })
    wrapper.unmount()
  })

  it.each(['save-first', 'apply-first', 'edit-first', 'close-first'])('does not apply an obsolete filtering read across %s', async (order) => {
    const account = buildAccount()
    account.saved_whitelist_testable_count = 2
    account.credentials.model_mapping = { healthy: 'healthy', failing: 'failing' }
    const run = { plan: null, result: { batch: { run_id: 'R1', cancelled: false, models: [
      { model: 'healthy', status: 'success', attempts: [{ status: 'success' }] },
      { model: 'failing', status: 'failure', attempts: [{ status: 'failure' }, { status: 'failure' }] }
    ] } }, applicable: true, remove_models: ['failing'], scope_revision: 'scope' }
    let finishRead!: (value: unknown) => void
    let finishSave: ((value: unknown) => void) | undefined
    getWhitelistRun.mockReset().mockResolvedValueOnce(run).mockImplementationOnce(() => new Promise(resolve => { finishRead = resolve }))
    updateAccountMock.mockReset().mockImplementationOnce(() => new Promise(resolve => { finishSave = resolve }))
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()
    const originalModels = wrapper.get('[data-testid="model-whitelist-value"]').text()
    if (order === 'save-first') {
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      await wrapper.get('[data-testid="whitelist-apply-filter"]').trigger('click')
      expect(getWhitelistRun).toHaveBeenCalledTimes(1)
    } else {
      await wrapper.get('[data-testid="whitelist-apply-filter"]').trigger('click')
      await flushPromises()
      expect(getWhitelistRun).toHaveBeenCalledTimes(2)
      if (order === 'apply-first') await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      if (order === 'edit-first') await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://changed.example')
      if (order === 'close-first') await wrapper.setProps({ show: false })
      finishRead(run)
    }
    await flushPromises()
    if (order === 'close-first') { await wrapper.setProps({ show: true }); await flushPromises() }
    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe(originalModels)
    expect(wrapper.find('[data-testid="whitelist-filter-applied"]').exists()).toBe(false)
    if (finishSave) {
      expect(updateAccountMock.mock.calls[0]?.[1]?.credentials.model_mapping).toEqual({ healthy: 'healthy', failing: 'failing' })
      finishSave(account)
      await flushPromises()
    }
    wrapper.unmount()
  })

  it('rejects a newer background round containing a model not present in the old editor', async () => {
    const account = buildAccount()
    account.saved_whitelist_testable_count = 2
    account.credentials.model_mapping = { healthy: 'healthy', failing: 'failing' }
    const at = '2026-12-03T00:00:00Z'
    const run = {
      plan: { id: 4, enabled: false, plan_kind: 'whitelist_manual' },
      result: { id: 7, batch: { run_id: 'newer-round', started_at: at, cancelled: false, models: [
        { model: 'healthy', status: 'success', attempts: [{ status: 'success' }] },
        { model: 'newly-saved', status: 'success', attempts: [{ status: 'success' }] },
        { model: 'failing', status: 'failure', attempts: [{ status: 'failure' }, { status: 'failure' }] },
      ] } }, applicable: true, remove_models: ['failing'], scope_revision: 'new-config'
    }
    getWhitelistRun.mockReset().mockResolvedValue(run)
    updateAccountMock.mockReset()
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await flushPromises()
    await wrapper.get('[data-testid="whitelist-apply-filter"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toContain('failing')
    expect(wrapper.find('[data-testid="whitelist-filter-applied"]').exists()).toBe(false)
    expect(updateAccountMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('rejects stale or incomplete background filtering after a fresh GET', async () => {
    const account = buildAccount()
    account.saved_whitelist_testable_count = 1
    getWhitelistRun.mockReset().mockResolvedValueOnce({ plan: null, result: null, applicable: true, remove_models: ['gpt-5.2'] })
      .mockResolvedValueOnce({ plan: null, result: null, applicable: false, remove_models: [], apply_reason: 'stale' })
    updateAccountMock.mockReset()
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await flushPromises()
    await wrapper.get('[data-testid="whitelist-apply-filter"]').trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toContain('gpt-5.2')
    expect(wrapper.find('[data-testid="whitelist-filter-applied"]').exists()).toBe(false)
    expect(updateAccountMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('uses the saved connection until the administrator changes the upstream', async () => {
    const account = buildAccount()
    account.notes = 'local notes'
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const sync = wrapper.getComponent({ name: 'UpstreamGroupSyncButton' }).get('button')
    previewUpstreamGroup.mockResolvedValue({ name: 'Updated group' })
    await sync.trigger('click')
    await flushPromises()
    expect(previewUpstreamGroup).toHaveBeenLastCalledWith({ account_id: account.id }, expect.anything())
    expect(wrapper.get<HTMLInputElement>('[data-tour="edit-account-form-name"]').element.value).toBe('Updated group')
    expect(wrapper.get<HTMLTextAreaElement>('textarea').element.value).toBe('local notes')

    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://new-relay.example')
    expect(sync.element.disabled).toBe(true)
    await wrapper.get('input[type="password"]').setValue('replacement-key')
    await sync.trigger('click')
    expect(previewUpstreamGroup).toHaveBeenLastCalledWith({
      platform: 'openai', base_url: 'https://new-relay.example', api_key: 'replacement-key', proxy_id: null
    }, expect.anything())
    wrapper.unmount()
  })

  it('blocks edit while group options are unavailable and preserves group IDs after recovery', async () => {
    const account = buildAccount()
    account.group_ids = [17]
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.setProps({ groupsReady: false, groupsFailed: true })
    expect(wrapper.get<HTMLButtonElement>('[data-tour="account-form-submit"]').element.disabled).toBe(true)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).not.toHaveBeenCalled()
    await wrapper.setProps({ groupsReady: true, groupsFailed: false })
    expect(wrapper.get<HTMLButtonElement>('[data-tour="account-form-submit"]').element.disabled).toBe(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.group_ids).toEqual([17])
    wrapper.unmount()
  })

  it.each(['apikey', 'oauth'])('can opt a passthrough %s account into model filtering without changing groups', async (type) => {
    const account = buildAccount()
    account.type = type
    account.extra = { openai_passthrough: true }
    account.group_ids = [17]
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.findComponent(ModelWhitelistSelectorStub).exists()).toBe(false)
    await wrapper.get('[data-testid="edit-openai-passthrough-model-filter"]').setValue(true)
    await wrapper.get('[data-testid="rewrite-to-snapshot"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload.extra.openai_passthrough).toBe(true)
    expect(payload.extra.openai_passthrough_model_filter).toBe(true)
    expect(payload.credentials.model_mapping).toEqual({ 'gpt-5.2-2025-12-11': 'gpt-5.2-2025-12-11' })
    expect(payload.group_ids).toEqual([17])
    wrapper.unmount()
  })

  it('loads the saved model filter and removes it when passthrough is disabled', async () => {
    const account = buildAccount()
    account.extra = { openai_passthrough: true, openai_passthrough_model_filter: true }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get<HTMLInputElement>('[data-testid="edit-openai-passthrough-model-filter"]').element.checked).toBe(true)
    expect(wrapper.findComponent(ModelWhitelistSelectorStub).exists()).toBe(true)
    await wrapper.get('[data-testid="edit-openai-passthrough-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('openai_passthrough_model_filter')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials.model_mapping).toEqual(account.credentials.model_mapping)
    wrapper.unmount()
  })

  it('passes existing non-identity mappings to the whitelist selector and preserves them on save', async () => {
    const account = buildAccount()
    account.credentials.model_mapping = { 'gpt-5.2': 'gpt-5.2', 'gpt-latest': 'deepseek-chat' }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('modelMappings')).toEqual([
      { from: 'gpt-latest', to: 'deepseek-chat' }
    ])
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.model_mapping).toEqual(account.credentials.model_mapping)
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, account: { ...account } })
    expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('modelMappings')).toEqual([
      { from: 'gpt-latest', to: 'deepseek-chat' }
    ])
  })

  it('sets expiry presets from now instead of extending the saved expiry', async () => {
    vi.useFakeTimers({ toFake: ['Date'] })
    vi.setSystemTime(new Date('2028-02-29T12:34:00'))
    const account = buildAccount()
    account.expires_at = new Date('2030-06-15T09:00:00').getTime() / 1000
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const input = wrapper.get<HTMLInputElement>('input[type="datetime-local"]')

    for (const [label, expected] of [
      ['payment.oneMonth', '2028-03-29T12:34'],
      ['payment.oneYear', '2029-02-28T12:34'],
    ]) {
      const button = wrapper.findAll('button').find((candidate) => candidate.text() === label)!
      expect(button.attributes('type')).toBe('button')
      await button.trigger('click')
      expect(input.element.value).toBe(expected)
      expect(updateAccountMock).not.toHaveBeenCalled()
    }

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.expires_at).toBe(new Date('2029-02-28T12:34:00').getTime() / 1000)
    wrapper.unmount()
  })

  it('can clear a selected expiry preset before saving the account', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const button = wrapper.findAll('button').find((candidate) => candidate.text() === 'payment.oneYear')!
    await button.trigger('click')
    const input = wrapper.get<HTMLInputElement>('input[type="datetime-local"]')
    expect(input.element.value).not.toBe('')
    await input.setValue('')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.expires_at).toBe(0)
    wrapper.unmount()
  })

  it('allows removing assigned inactive groups and undoing the selection before saving', async () => {
    authIsSimpleMode.value = false
    const account = buildAccount()
    const activeGroup = {
      id: 1,
      name: 'Active group',
      platform: 'openai',
      status: 'active',
      subscription_type: 'standard',
      rate_multiplier: 1
    }
    const inactiveGroup = { ...activeGroup, id: 2, name: 'Paused group', status: 'inactive' }
    account.group_ids = [1, 2]
    account.groups = [
      { ...activeGroup, name: 'Outdated name' },
      inactiveGroup,
      inactiveGroup,
      { ...inactiveGroup, id: 3, name: 'Unassigned paused group' }
    ]
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account, true)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.setProps({ groups: [activeGroup] as any })
    const selector = wrapper.get('[data-tour="account-form-groups"]')
    expect(selector.findAll('input[type="checkbox"]').map(input => input.attributes('value')))
      .toEqual(['1', '2'])
    expect(selector.text()).toContain('Active group')
    expect(selector.text()).not.toContain('Outdated name')
    const pausedCheckbox = selector.get<HTMLInputElement>('input[value="2"]')
    expect(pausedCheckbox.element.checked).toBe(true)

    await pausedCheckbox.setValue(false)
    expect(selector.get<HTMLInputElement>('input[value="2"]').element.checked).toBe(false)
    await pausedCheckbox.setValue(true)
    expect(pausedCheckbox.element.checked).toBe(true)
    await pausedCheckbox.setValue(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.group_ids).toEqual([1])
    expect(account.group_ids).toEqual([1, 2])
  })

  it('reopening the same account rehydrates the OpenAI whitelist from props', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-5.2')

    await wrapper.get('[data-testid="rewrite-to-snapshot"]').trigger('click')
    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-5.2-2025-12-11')

    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true })
    await flushPromises()

    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-5.2')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.model_mapping).toEqual({
      'gpt-5.2': 'gpt-5.2'
    })
  })

  it('preserves OpenCode Zen account type and endpoints on submit', async () => {
    const account = buildAccount()
    account.platform = 'opencode_go'
    account.credentials = {
      api_key: 'sk-opencode',
      account_mode: 'zen',
      api_protocol: 'adaptive',
      base_url: 'https://opencode.ai/zen/v1',
      api_base_urls: {
        chat_completions: 'https://opencode.ai/zen/v1',
        anthropic: 'https://opencode.ai/zen',
        responses: 'https://opencode.ai/zen/v1'
      },
      protocol_rules: [
        { pattern: 'grok-*', protocol: 'responses' },
        { pattern: 'gpt-*', protocol: 'responses' },
        { pattern: 'muse-spark-*', protocol: 'responses' },
        { pattern: 'claude-*', protocol: 'anthropic' },
        { pattern: 'qwen*', protocol: 'anthropic' }
      ]
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      account_mode: 'zen',
      api_protocol: 'adaptive',
      base_url: 'https://opencode.ai/zen/v1',
      api_base_urls: {
        chat_completions: 'https://opencode.ai/zen/v1',
        anthropic: 'https://opencode.ai/zen',
        responses: 'https://opencode.ai/zen/v1'
      },
      protocol_rules: [
        { pattern: 'grok-*', protocol: 'responses' },
        { pattern: 'gpt-*', protocol: 'responses' },
        { pattern: 'muse-spark-*', protocol: 'responses' },
        { pattern: 'claude-*', protocol: 'anthropic' },
        { pattern: 'qwen*', protocol: 'anthropic' }
      ]
    })
  })

  it('edits the Ollama Cloud monthly credit in credits mode', async () => {
    const account = buildAccount()
    account.platform = 'ollama_cloud'
    account.credentials = {
      api_key: 'sk-ollama',
      account_mode: 'ollama_credits',
      api_protocol: 'chat_completions',
      base_url: 'https://ollama.com/v1',
      monthly_credit_usd: 60
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready
    const input = wrapper.get('[data-testid="edit-ollama-monthly-credit-usd"]')
    expect((input.element as HTMLInputElement).value).toBe('60')
    await input.setValue('300')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      account_mode: 'ollama_credits',
      monthly_credit_usd: 300
    })
    wrapper.unmount()
  })

  it('drops the Ollama Cloud monthly credit in legacy mode', async () => {
    const account = buildAccount()
    account.platform = 'ollama_cloud'
    account.credentials = {
      api_key: 'sk-ollama',
      account_mode: 'ollama_legacy',
      api_protocol: 'chat_completions',
      base_url: 'https://ollama.com/v1',
      monthly_credit_usd: 60
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready
    expect(wrapper.find('[data-testid="edit-ollama-monthly-credit-usd"]').exists()).toBe(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials).toMatchObject({ account_mode: 'ollama_legacy' })
    expect('monthly_credit_usd' in credentials).toBe(false)
    wrapper.unmount()
  })

  it('treats a legacy OpenCode account without account_mode as GO', async () => {
    const account = buildAccount()
    account.platform = 'opencode_go'
    account.credentials = {
      api_key: 'sk-opencode',
      api_protocol: 'adaptive',
      base_url: 'https://opencode.ai/zen/go/v1',
      api_base_urls: {
        chat_completions: 'https://opencode.ai/zen/go/v1',
        anthropic: 'https://opencode.ai/zen/go',
        responses: 'https://opencode.ai/zen/go/v1'
      }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      api_protocol: 'adaptive',
      base_url: 'https://opencode.ai/zen/go/v1'
    })
  })

  describe('providers using the generic form', () => {
    beforeEach(() => {
      setPlatformCatalog({
        platforms: [
          ...BUILTIN_PLATFORM_CATALOG.platforms,
          {
            id: 'acme_router',
            display_name: 'Acme Router',
            gateway: 'openai',
            cn_provider: false,
            multi_protocol: {
              default_mode: 'standard',
              routing: 'by_model',
              modes: [
                {
                  mode: 'standard',
                  base_urls: {
                    chat_completions: 'https://api.acme-router.example/provider/v1',
                    anthropic: 'https://api.acme-router.example/provider'
                  },
                  protocol_rules: [{ pattern: 'claude-*', protocol: 'anthropic' }]
                },
                {
                  mode: 'team',
                  base_urls: {
                    chat_completions: 'https://team.acme-router.example/provider/v1',
                    anthropic: 'https://team.acme-router.example/provider'
                  },
                  protocol_rules: [{ pattern: 'sonnet-*', protocol: 'anthropic' }]
                }
              ]
            }
          }
        ],
        composite_precedence: [...BUILTIN_PLATFORM_CATALOG.composite_precedence, 'acme_router']
      })
      checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    })

    afterEach(() => {
      resetPlatformCatalog()
    })

    function commandCodeAccount() {
      const account = buildAccount()
      account.platform = 'acme_router'
      account.credentials = {
        api_key: 'sk-cc',
        account_mode: 'standard',
        api_protocol: 'adaptive',
        base_url: 'https://relay.example.com/v1',
        api_base_urls: {
          chat_completions: 'https://relay.example.com/v1',
          anthropic: 'https://relay.example.com'
        },
        protocol_rules: [{ pattern: 'custom-*', protocol: 'anthropic' }]
      }
      updateAccountMock.mockReset().mockResolvedValue(account)
      return account
    }

    it('preserves stored endpoints and rules on submit', async () => {
      const wrapper = mountModal(commandCodeAccount())
    await flushPromises() // form load and its saved-configuration baseline are ready

      await wrapper.get('form#edit-account-form').trigger('submit.prevent')

      expect(updateAccountMock).toHaveBeenCalledTimes(1)
      expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
        account_mode: 'standard',
        api_protocol: 'adaptive',
        base_url: 'https://relay.example.com/v1',
        api_base_urls: {
          chat_completions: 'https://relay.example.com/v1',
          anthropic: 'https://relay.example.com'
        },
        protocol_rules: [{ pattern: 'custom-*', protocol: 'anthropic' }]
      })
      expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.api_base_urls).not.toHaveProperty('responses')
    })

    it('offers the provider modes and keeps customised endpoints when switching mode', async () => {
      const wrapper = mountModal(commandCodeAccount())
    await flushPromises() // form load and its saved-configuration baseline are ready

      const modeButtons = wrapper.get('[data-testid="edit-generic-account-mode"]').findAll('button')
      expect(modeButtons.map(button => button.text())).toEqual(['standard', 'team'])
      await modeButtons[1].trigger('click')
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')

      expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
        account_mode: 'team',
        // 自定义端点与规则不是上一模式的默认值，切换模式时保留。
        api_base_urls: {
          chat_completions: 'https://relay.example.com/v1',
          anthropic: 'https://relay.example.com'
        },
        protocol_rules: [{ pattern: 'custom-*', protocol: 'anthropic' }]
      })
    })
  })

  it('preserves adaptive Kimi Responses endpoint on submit', async () => {
    const account = buildAccount()
    account.platform = 'kimi'
    account.credentials = {
      api_key: 'sk-kimi',
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://api.moonshot.cn/v1',
      api_base_urls: {
        chat_completions: 'https://api.moonshot.cn/v1',
        anthropic: 'https://api.moonshot.cn/anthropic',
        responses: 'https://api.moonshot.cn/v1'
      }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://api.moonshot.cn/v1',
      api_base_urls: {
        chat_completions: 'https://api.moonshot.cn/v1',
        anthropic: 'https://api.moonshot.cn/anthropic',
        responses: 'https://api.moonshot.cn/v1'
      }
    })
  })

  it('preserves adaptive GLM endpoints on submit', async () => {
    const account = buildAccount()
    account.platform = 'zhipu'
    account.credentials = {
      api_key: 'sk-glm',
      account_mode: 'coding',
      api_protocol: 'adaptive',
      base_url: 'https://open.bigmodel.cn/api/coding/paas/v4',
      api_base_urls: {
        chat_completions: 'https://open.bigmodel.cn/api/coding/paas/v4',
        anthropic: 'https://open.bigmodel.cn/api/anthropic'
      }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      account_mode: 'coding',
      api_protocol: 'adaptive',
      base_url: 'https://open.bigmodel.cn/api/coding/paas/v4',
      api_base_urls: {
        chat_completions: 'https://open.bigmodel.cn/api/coding/paas/v4',
        anthropic: 'https://open.bigmodel.cn/api/anthropic'
      }
    })
  })

  it.each([
    ['explicit Chat Completions', 'chat_completions'],
    ['legacy missing protocol', undefined]
  ])('preserves a custom CN relay for %s accounts', async (_name, storedProtocol) => {
    const account = buildAccount()
    account.platform = 'zhipu'
    account.credentials = {
      api_key: 'sk-glm',
      account_mode: 'payg',
      base_url: 'https://relay.example.com/v1'
    }
    if (storedProtocol) {
      account.credentials.api_protocol = storedProtocol
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const submittedCredentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(submittedCredentials).toMatchObject({
      account_mode: 'payg',
      base_url: 'https://relay.example.com/v1'
    })
    expect(submittedCredentials.api_protocol).toBe(storedProtocol)
    expect(submittedCredentials).not.toHaveProperty('api_base_urls')
  })

  it('uses the legacy base_url when adaptive endpoints are missing', async () => {
    const account = buildAccount()
    account.platform = 'zhipu'
    account.credentials = {
      api_key: 'sk-glm',
      account_mode: 'payg',
      api_protocol: 'adaptive',
      base_url: 'https://relay.example.com/v1',
      api_base_urls: {
        chat_completions: '   '
      }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      api_protocol: 'adaptive',
      base_url: 'https://relay.example.com/v1',
      api_base_urls: account.credentials.api_base_urls
    })
  })

  it('carries a fixed Chat relay into Adaptive when the user switches protocols', async () => {
    const account = buildAccount()
    account.platform = 'zhipu'
    account.credentials = {
      api_key: 'sk-glm',
      account_mode: 'payg',
      api_protocol: 'chat_completions',
      base_url: 'https://relay.example.com/v1'
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const adaptiveButton = wrapper
      .findAll('button')
      .find(button => button.text().includes('admin.accounts.cnProviders.apiProtocol.adaptive'))
    expect(adaptiveButton).toBeDefined()
    await adaptiveButton!.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      api_protocol: 'adaptive',
      base_url: 'https://relay.example.com/v1',
      api_base_urls: {
        chat_completions: 'https://relay.example.com/v1'
      }
    })
  })

  it.each([
    {
      name: 'Anthropic',
      platform: 'zhipu',
      protocol: 'anthropic',
      baseUrl: 'https://relay.example.com/anthropic',
      expectedBaseUrl: 'https://open.bigmodel.cn/api/paas/v4',
      expectedProtocolUrls: {
        chat_completions: 'https://open.bigmodel.cn/api/paas/v4',
        anthropic: 'https://relay.example.com/anthropic'
      }
    },
    {
      name: 'Responses',
      platform: 'deepseek',
      protocol: 'responses',
      baseUrl: 'https://relay.example.com/responses',
      expectedBaseUrl: 'https://api.deepseek.com',
      expectedProtocolUrls: {
        chat_completions: 'https://api.deepseek.com',
        anthropic: 'https://api.deepseek.com/anthropic',
        responses: 'https://relay.example.com/responses'
      }
    }
  ])('keeps a fixed $name relay in its protocol slot when switching to Adaptive', async (testCase) => {
    const account = buildAccount()
    account.platform = testCase.platform
    account.credentials = {
      api_key: 'sk-cn',
      account_mode: 'payg',
      api_protocol: testCase.protocol,
      base_url: testCase.baseUrl
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const adaptiveButton = wrapper
      .findAll('button')
      .find(button => button.text().includes('admin.accounts.cnProviders.apiProtocol.adaptive'))
    expect(adaptiveButton).toBeDefined()
    await adaptiveButton!.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      api_protocol: 'adaptive',
      base_url: testCase.expectedBaseUrl,
      api_base_urls: testCase.expectedProtocolUrls
    })
  })

  it('preserves model mappings when editing the whitelist', async () => {
    const account = buildAccount()
    account.credentials.model_mapping = {
      'gpt-5.2': 'gpt-5.2',
      'gpt-latest': 'gpt-5.2'
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-5.2')

    await wrapper.get('[data-testid="rewrite-to-snapshot"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.model_mapping).toEqual({
      'gpt-5.2-2025-12-11': 'gpt-5.2-2025-12-11',
      'gpt-latest': 'gpt-5.2'
    })
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.model_mapping_order).toEqual(['gpt-5.2-2025-12-11', 'gpt-latest'])
  })

  it('reopens and saves both model mapping sections in their own order, retaining compact mappings', async () => {
    let account = buildAccount()
    account.credentials = {
      ...account.credentials,
      model_mapping: { a: 'a', b: 'target-b', y: 'target-y', z: 'z' },
      model_mapping_order: ['z', 'a', 'y', 'b'],
      compact_model_mapping: { a: 'compact-a', z: 'compact-z' },
      compact_model_mapping_order: ['z', 'a'],
    }
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)
    for (let i = 0; i < 3; i++) {
      const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

      expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe(i === 0 ? 'z,a' : 'zz,a')
      expect(wrapper.getComponent(ModelWhitelistSelectorStub).props('modelMappings')).toEqual([
        { from: 'y', to: 'target-y' }, { from: 'b', to: 'target-b' },
      ])
      expect(wrapper.findAll<HTMLInputElement>('input[placeholder="admin.accounts.fromModel"]').map(input => input.element.value)).toEqual(['z', 'a'])
      if (i === 0) await wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', ['zz', 'a'])
      if (i < 2) {
        await wrapper.get('form#edit-account-form').trigger('submit.prevent')
        await flushPromises()
        const credentials = updateAccountMock.mock.lastCall![1].credentials
        expect(credentials.model_mapping_order).toEqual(['zz', 'a', 'y', 'b'])
        expect(credentials.model_mapping).toEqual({ zz: 'zz', a: 'a', y: 'target-y', b: 'target-b' })
        expect(credentials.compact_model_mapping_order).toEqual(['z', 'a'])
        expect(credentials.compact_model_mapping).toEqual({ a: 'compact-a', z: 'compact-z' })
        account = { ...account, credentials }
      }
      wrapper.unmount()
    }
  })

  it('clears edited mapping and compact rows with explicit empty maps and orders', async () => {
    const account = buildAccount()
    account.credentials = {
      ...account.credentials,
      model_mapping: { z: 'z' }, model_mapping_order: ['z'],
      compact_model_mapping: { a: 'compact-a' }, compact_model_mapping_order: ['a'],
    }
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    wrapper.getComponent(ModelWhitelistSelectorStub).vm.$emit('update:modelValue', [])
    const compact = wrapper.get('input[placeholder="admin.accounts.fromModel"]')
    await compact.element.parentElement!.querySelector('button')!.click()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const credentials = updateAccountMock.mock.lastCall![1].credentials
    expect(credentials).toMatchObject({
      model_mapping: {}, model_mapping_order: [],
      compact_model_mapping: {}, compact_model_mapping_order: [],
    })
    wrapper.unmount()
  })

  it('submits OpenAI compact mode and compact-only model mapping', async () => {
    const account = buildAccount()
    account.extra = {
      openai_compact_mode: 'force_on'
    }
    account.credentials = {
      ...account.credentials,
      compact_model_mapping: {
        'gpt-5.4': 'gpt-5.4-openai-compact'
      }
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_compact_mode).toBe('force_on')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.compact_model_mapping).toEqual({
      'gpt-5.4': 'gpt-5.4-openai-compact'
    })
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials.compact_model_mapping_order).toEqual(['gpt-5.4'])
  })

  it('loads and submits the per-account OpenAI long-context billing toggle', async () => {
    const account = buildAccount()
    account.extra = {
      openai_long_context_billing_enabled: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const toggle = wrapper.get('[data-testid="openai-long-context-billing-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('true')

    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('loads and clears the OAuth-only Codex namespace flatten toggle', async () => {
    const account = buildAccount()
    account.type = 'oauth'
    account.extra = {
      openai_responses_flatten_namespaces: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const toggle = wrapper.get('[data-testid="edit-openai-flatten-namespaces-toggle"]')

    // 关闭后应从 extra 中删除该键，而不是写入 false
    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty(
      'openai_responses_flatten_namespaces'
    )
  })

  it('submits the Codex namespace flatten toggle when switched on', async () => {
    const account = buildAccount()
    account.type = 'oauth'
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="edit-openai-flatten-namespaces-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_flatten_namespaces).toBe(
      true
    )
  })

  it('loads the Codex request compression toggle and writes false when it is cleared', async () => {
    const account = buildAccount()
    account.type = 'oauth'
    account.extra = { codex_request_compression: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    const toggle = wrapper.get('[data-testid="edit-codex-request-compression-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('true')

    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_request_compression).toBe(false)
  })

  it('submits the Codex request compression toggle when switched on', async () => {
    const account = buildAccount()
    account.type = 'oauth'
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    const toggle = wrapper.get('[data-testid="edit-codex-request-compression-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('false')

    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_request_compression).toBe(true)
  })

  it('omits the Codex request compression toggle for OpenAI API key accounts', async () => {
    const account = buildAccount()
    account.type = 'apikey'
    const wrapper = mountModal(account)

    expect(wrapper.find('[data-testid="edit-codex-request-compression-toggle"]').exists()).toBe(false)
  })

  it('writes the upstream request id header into extra only when it changes', async () => {
    const account = buildAccount()
    account.extra = { openai_compact_mode: 'force_on' }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const untouched = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await untouched.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.upstream_request_id_header).toBeUndefined()

    updateAccountMock.mockClear()
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="upstream-request-id-header"]').setValue(' X-Oneapi-Request-Id ')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toMatchObject({
      openai_compact_mode: 'force_on',
      upstream_request_id_header: 'X-Oneapi-Request-Id'
    })
  })

  it('requests one new upstream ID check using the existing account save', async () => {
    const account = buildAccount()
    account.extra = { upstream_request_id_detection: { checked: true, warning: 'unrecognized', header: '' } }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises()
    expect(wrapper.find('[data-testid="upstream-request-id-warning"]').exists()).toBe(true)
    await wrapper.get('[data-testid="upstream-request-id-recheck"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const extra = updateAccountMock.mock.calls[0]?.[1]?.extra
    expect(extra?.upstream_request_id_recheck).toBe(true)
    expect(extra).not.toHaveProperty('upstream_request_id_detection')
  })

  it('removes the upstream request id header from extra when cleared', async () => {
    const account = buildAccount()
    account.extra = { upstream_request_id_header: 'X-Request-ID' }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect((wrapper.get('[data-testid="upstream-request-id-header"]').element as HTMLInputElement).value).toBe('X-Request-ID')
    await wrapper.get('[data-testid="upstream-request-id-header"]').setValue('')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toBeDefined()
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('upstream_request_id_header')
  })

  it('writes images_url_to_b64_json into extra when toggled on', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const toggle = wrapper.get('[data-testid="openai-images-url-to-b64-json-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('false')
    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.images_url_to_b64_json).toBe(true)
  })

  it('removes images_url_to_b64_json from extra when toggled off', async () => {
    const account = buildAccount()
    account.extra = { images_url_to_b64_json: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const toggle = wrapper.get('[data-testid="openai-images-url-to-b64-json-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('true')
    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toBeDefined()
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('images_url_to_b64_json')
  })

  it('writes restricted image size tiers into extra', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="openai-image-size-tier-1K"]').setValue(false)
    await wrapper.get('[data-testid="openai-image-size-tier-2K"]').setValue(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_image_size_tiers).toEqual(['4K'])
  })

  it('removes image size tiers from extra when every tier is selected again', async () => {
    const account = buildAccount()
    account.extra = { openai_image_size_tiers: ['1K', '2K'] }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const tier4K = wrapper.get('[data-testid="openai-image-size-tier-4K"]')
    expect((tier4K.element as HTMLInputElement).checked).toBe(false)
    await tier4K.setValue(true)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toBeDefined()
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('openai_image_size_tiers')
  })

  it('hides the Codex namespace flatten toggle for non-OAuth OpenAI accounts', async () => {
    const account = buildAccount()
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.find('[data-testid="edit-openai-flatten-namespaces-toggle"]').exists()).toBe(
      false
    )
  })

  it('defaults legacy OpenAI accounts to long-context billing disabled', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const toggle = wrapper.get('[data-testid="openai-long-context-billing-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('false')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('does not render or submit the long-context billing toggle for Spark shadow accounts', async () => {
    const account = buildOpenAISparkShadowAccount()
    account.extra = {
      openai_long_context_billing_enabled: false
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.find('[data-testid="openai-long-context-billing-toggle"]').exists()).toBe(false)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty(
      'openai_long_context_billing_enabled'
    )
  })

  it('preserves an explicit OpenAI long-context billing opt-out', async () => {
    const account = buildAccount()
    account.extra = {
      openai_long_context_billing_enabled: false
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const toggle = wrapper.get('[data-testid="openai-long-context-billing-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('false')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('fails closed for malformed OpenAI long-context billing values', async () => {
    const account = buildAccount()
    account.extra = {
      openai_long_context_billing_enabled: 'false'
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get('[data-testid="openai-long-context-billing-toggle"]').attributes('aria-checked')).toBe('false')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_long_context_billing_enabled).toBe(false)
  })

  it('loads and submits Grok OAuth model mapping edits', async () => {
    const account = buildGrokOAuthAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.text()).toContain('Imagine Image')
    expect(wrapper.text()).toContain('Imagine Video')

    const inputWithValue = (value: string) => {
      const input = wrapper
        .findAll('input')
        .find((input) => (input.element as HTMLInputElement).value === value)
      expect(input).toBeTruthy()
      return input!
    }

    await inputWithValue('grok-latest').setValue('grok')
    await inputWithValue('grok-4.3').setValue('grok-build-0.1')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.model_mapping).toEqual({
      grok: 'grok-build-0.1'
    })
  })

  it('uses the official xAI base URL when a Grok API-key account omits base_url', async () => {
    const account = buildGrokAPIKeyAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect((wrapper.get('input[placeholder="https://api.x.ai/v1"]').element as HTMLInputElement).value)
      .toBe('https://api.x.ai/v1')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('base_url') // retain the saved default representation
  })

  it('only submits model mapping credentials when saving an OpenAI spark shadow account', async () => {
    authIsSimpleMode.value = false
    const account = buildOpenAISparkShadowAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="set-shadow-group"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload?.group_ids).toEqual([7])
    expect(payload?.credentials).toEqual({
      model_mapping: {
        'gpt-5.3-codex-spark': 'gpt-5.3-codex-spark'
      },
      model_mapping_order: ['gpt-5.3-codex-spark'],
      compact_model_mapping: {
        'gpt-5.3-codex-spark': 'gpt-5.3-codex-spark-compact'
      },
      compact_model_mapping_order: ['gpt-5.3-codex-spark']
    })
  })

  it.each([true, false])('reads and changes search mode without overwriting ordinary capabilities (simple=%s)', async (simple) => {
    authIsSimpleMode.value = simple
    const account = buildAccount()
    account.credentials.openai_capabilities = ['chat_completions']
    account.extra = { openai_alpha_search_mode: 'only', openai_responses_mode: 'force_responses' }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const select = wrapper.get<HTMLSelectElement>('[data-testid="openai-alpha-search-mode-select"]')
    expect(select.element.value).toBe('only')
    expect(wrapper.text()).toContain('admin.accounts.openai.alphaSearchModeOnlyHint')
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-chat_completions"]').element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-embeddings"]').element.checked).toBe(false)
    await select.setValue('disabled')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const payload = updateAccountMock.mock.calls[0][1]
    expect(payload.extra.openai_alpha_search_mode).toBe('disabled')
    expect(payload.extra.openai_responses_mode).toBe('force_responses')
    expect(payload.credentials.openai_capabilities).toEqual(['chat_completions'])
    wrapper.unmount()

    const reopened = mountModal({ ...account, extra: payload.extra, credentials: payload.credentials })
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(reopened.get<HTMLSelectElement>('[data-testid="openai-alpha-search-mode-select"]').element.value).toBe('disabled')
    await reopened.get('[data-testid="openai-alpha-search-mode-select"]').setValue('default')
    await reopened.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const reset = updateAccountMock.mock.calls[1][1]
    expect(reset.extra).not.toHaveProperty('openai_alpha_search_mode')
    expect(reset.extra.openai_responses_mode).toBe('force_responses')
    expect(reset.credentials.openai_capabilities).toEqual(['chat_completions'])
    reopened.unmount()
  })

  it('retains the selected search mode after a rejected save and displays the saved mode on reopen', async () => {
    const account = buildAccount()
    account.extra = { openai_alpha_search_mode: 'disabled' }
    updateAccountMock.mockReset().mockRejectedValue(new Error('fixture save rejected'))
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="openai-alpha-search-mode-select"]').setValue('only')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(wrapper.get<HTMLSelectElement>('[data-testid="openai-alpha-search-mode-select"]').element.value).toBe('only')
    expect(wrapper.emitted('updated')).toBeUndefined()
    wrapper.unmount()
    const reopened = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(reopened.get<HTMLSelectElement>('[data-testid="openai-alpha-search-mode-select"]').element.value).toBe('disabled')
    reopened.unmount()
  })

  it('does not expose standalone search routing on OAuth or a video-configured account', async () => {
    const oauth = mountModal(buildOpenAIOAuthParentAccount())
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(oauth.find('[data-testid="openai-alpha-search-mode-select"]').exists()).toBe(false)
    oauth.unmount()
    const account = buildAccount()
    account.credentials.openai_videos = null
    account.extra = { openai_alpha_search_mode: 'only' }
    const video = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(video.find('[data-testid="openai-alpha-search-mode-select"]').exists()).toBe(false)
    video.unmount()
  })

  it('submits OpenAI APIKey Responses support override mode', async () => {
    const account = buildAccount()
    account.extra = {
      openai_responses_mode: 'force_chat_completions',
      openai_responses_supported: false
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="openai-responses-mode-select"]').setValue('force_responses')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_mode).toBe('force_responses')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_supported).toBe(false)
  })

  it('submits the account upstream billing auto-probe setting', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const toggle = wrapper.get('[data-testid="upstream-billing-auto-probe"]')
    expect(toggle.attributes('aria-checked')).toBe('false')

    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_probe_enabled).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty(
      'upstream_billing_probe_enabled'
    )
  })

  it('permits New API cost edits and emits the actual probe toggle without enabling sync', async () => {
    const account = buildAccount()
    account.credentials.base_url = 'https://relay.example/v1'
    account.extra = { upstream_newapi_group: 'fixed', upstream_billing_probe_enabled: true,
      upstream_billing_group_sync_enabled: true, upstream_billing_rate_sync_enabled: true }
    updateAccountMock.mockReset().mockResolvedValue({ ...account, extra: { upstream_newapi_group: 'fixed', upstream_billing_probe_enabled: false } })
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.findComponent({ name: 'UpstreamGroupSyncButton' }).exists()).toBe(false)
    expect(wrapper.find('[data-testid="upstream-billing-rate-sync"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="account-rate-multiplier"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('[data-testid="account-rate-multiplier"]').setValue(0.8)
    await wrapper.get('[data-testid="upstream-billing-auto-probe"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.calls[0]?.[1]).toMatchObject({ rate_multiplier: 0.8, upstream_billing_probe_enabled: false, upstream_billing_group_sync_enabled: false, upstream_billing_rate_sync_enabled: false })
    const event = wrapper.emitted('updated')?.[0]
    expect(event?.[1]).toMatchObject({ enabled: false, capture: { registered: true } })
    wrapper.unmount()
  })

  it('exposes the upstream billing auto-probe toggle for non-OpenAI API-key accounts', async () => {
    // 探测已放宽到全部 API-key 平台：grok 账号同样能开启并保存。
    const account = buildAccount()
    account.platform = 'grok'
    account.name = 'grok-relay'
    account.credentials = { api_key: 'sk-grok', base_url: 'https://relay.example/v1' }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const toggle = wrapper.get('[data-testid="upstream-billing-auto-probe"]')
    expect(toggle.attributes('aria-checked')).toBe('false')

    await toggle.trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.upstream_billing_probe_enabled).toBe(true)
  })

  it('opts into group sync independently and clears it when probing stops', async () => {
    const account = buildAccount()
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const group = wrapper.get('[data-testid="upstream-billing-group-sync"]')
    const probe = wrapper.get('[data-testid="upstream-billing-auto-probe"]')
    const rate = wrapper.get('[data-testid="upstream-billing-rate-sync"]')
    expect(group.attributes('aria-checked')).toBe('false')
    await group.trigger('click')
    expect(probe.attributes('aria-checked')).toBe('true')
    expect(rate.attributes('aria-checked')).toBe('false')
    await wrapper.get('form').trigger('submit.prevent')
    expect(updateAccountMock.mock.lastCall?.[1]).toMatchObject({
      upstream_billing_group_sync_enabled: true, upstream_billing_rate_sync_enabled: false
    })
    await probe.trigger('click')
    expect(group.attributes('aria-checked')).toBe('false')
    wrapper.unmount()
  })

  it('enabling rate sync also enables probing and stops submitting a manual rate', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const syncToggle = wrapper.get('[data-testid="upstream-billing-rate-sync"]')
    const probeToggle = wrapper.get('[data-testid="upstream-billing-auto-probe"]')
    const rateInput = wrapper.get<HTMLInputElement>('[data-testid="account-rate-multiplier"]')
    expect(syncToggle.attributes('aria-checked')).toBe('false')
    expect(probeToggle.attributes('aria-checked')).toBe('false')
    expect(rateInput.element.disabled).toBe(false)
    expect(wrapper.text()).toContain('admin.accounts.billingRateMultiplierHint')
    expect(wrapper.text()).not.toContain('admin.accounts.upstreamBilling.syncRateManagedHint')

    await syncToggle.trigger('click')
    expect(syncToggle.attributes('aria-checked')).toBe('true')
    expect(probeToggle.attributes('aria-checked')).toBe('true')
    expect(rateInput.element.disabled).toBe(true)
    expect(wrapper.text()).toContain('admin.accounts.upstreamBilling.syncRateManagedHint')
    expect(wrapper.text()).not.toContain('admin.accounts.billingRateMultiplierHint')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload?.upstream_billing_probe_enabled).toBe(true)
    expect(payload?.upstream_billing_rate_sync_enabled).toBe(true)
    expect(payload).not.toHaveProperty('rate_multiplier')
  })

  it('disabling probing also disables rate sync and restores manual rate editing', async () => {
    const account = buildAccount()
    account.extra = {
      upstream_billing_probe_enabled: true,
      upstream_billing_rate_sync_enabled: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const syncToggle = wrapper.get('[data-testid="upstream-billing-rate-sync"]')
    const probeToggle = wrapper.get('[data-testid="upstream-billing-auto-probe"]')
    const rateInput = wrapper.get<HTMLInputElement>('[data-testid="account-rate-multiplier"]')
    expect(syncToggle.attributes('aria-checked')).toBe('true')
    expect(rateInput.element.disabled).toBe(true)

    await probeToggle.trigger('click')
    expect(probeToggle.attributes('aria-checked')).toBe('false')
    expect(syncToggle.attributes('aria-checked')).toBe('false')
    expect(rateInput.element.disabled).toBe(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload?.upstream_billing_probe_enabled).toBe(false)
    expect(payload?.upstream_billing_rate_sync_enabled).toBe(false)
    expect(payload?.rate_multiplier).toBe(1)
  })

  it('disabling only rate sync keeps automatic probing enabled', async () => {
    const account = buildAccount()
    account.extra = {
      upstream_billing_probe_enabled: true,
      upstream_billing_rate_sync_enabled: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="upstream-billing-rate-sync"]').trigger('click')
    expect(wrapper.get('[data-testid="upstream-billing-auto-probe"]').attributes('aria-checked')).toBe(
      'true'
    )
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload?.upstream_billing_probe_enabled).toBe(true)
    expect(payload?.upstream_billing_rate_sync_enabled).toBe(false)
    expect(payload?.rate_multiplier).toBe(1)
  })

  it('clears OpenAI APIKey Responses override when set back to auto', async () => {
    const account = buildAccount()
    account.extra = {
      openai_responses_mode: 'force_chat_completions',
      openai_responses_supported: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="openai-responses-mode-select"]').setValue('auto')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('openai_responses_mode')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_supported).toBe(true)
  })

  it('submits OpenAI APIKey endpoint capabilities from credentials', async () => {
    const account = buildAccount()
    account.credentials.openai_capabilities = ['chat_completions']
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.findAll('input[type="checkbox"]').some((input) => (input.element as HTMLInputElement).checked)).toBe(true)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_capabilities).toEqual([
      'chat_completions'
    ])
  })

	it('submits OpenAI quota auto-pause thresholds in extra', async () => {
	  const account = buildAccount()
	  account.extra = {
		auto_pause_5h_threshold: 0.9,
		auto_pause_7d_threshold: 0.8
	  }
	  updateAccountMock.mockReset()
	  checkMixedChannelRiskMock.mockReset()
	  checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
	  updateAccountMock.mockResolvedValue(account)

	  const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

	  await wrapper.get('[data-testid="auto-pause-5h-threshold"]').setValue('95')
	  await wrapper.get('[data-testid="auto-pause-7d-threshold"]').setValue('96')
	  await wrapper.get('form#edit-account-form').trigger('submit.prevent')

	  expect(updateAccountMock).toHaveBeenCalledTimes(1)
	  expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.auto_pause_5h_threshold).toBe(0.95)
	  expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.auto_pause_7d_threshold).toBe(0.96)
	})

	it('submits OpenAI quota auto-pause disable flag in extra', async () => {
	  // Toggling the per-account disable flag must persist as auto_pause_5h_disabled
	  // so an admin can exempt one account from auto-pause even when a global default
	  // threshold is configured (otherwise leaving the threshold blank would silently
	  // fall back to the global default).
	  const account = buildAccount()
	  updateAccountMock.mockReset()
	  checkMixedChannelRiskMock.mockReset()
	  checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
	  updateAccountMock.mockResolvedValue(account)

	  const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

	  await wrapper.get('[data-testid="auto-pause-5h-disabled"]').trigger('click')
	  await wrapper.get('form#edit-account-form').trigger('submit.prevent')

	  expect(updateAccountMock).toHaveBeenCalledTimes(1)
	  expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.auto_pause_5h_disabled).toBe(true)
	  expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.auto_pause_7d_disabled).toBeUndefined()
	})

  it('keeps public cost import independent of associated selling prices and group selection', async () => {
    authIsSimpleMode.value = false
    const account = buildAccount()
    account.credentials.openai_capabilities = ['videos']
    account.credentials.openai_videos = { resolutions: ['720p'], min_seconds: 5, max_seconds: 45, default_seconds: 10, model_overrides: { 'fixture-base': {} } }
    account.credentials.model_mapping = {'public-bound':'bound-base','public-next':'next-base','public-image':'ordinary-image'}
    account.group_ids = [7]
    const quote = { id: 7, name: 'bound', platform: 'openai', rate_multiplier: 2,
      video_rate_independent: false, video_rate_multiplier: 1, model_pricing: [
        { models: ['public-bound'], billing_mode: 'video' as const, per_request_price: 1, intervals: [] },
        { models: ['public-image'], billing_mode: 'per_request' as const, per_request_price: 1, intervals: [] },
      ], channel: null }
    const nextQuote = { ...quote, id: 8, name: 'next', rate_multiplier: 3,
      model_pricing: [{ ...quote.model_pricing[0], models: ['public-next'] }] }
    account.video_pricing_comparison = [quote]
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const options = [{ id: 7, name: 'bound', platform: 'openai' }, { id: 8, name: 'next', platform: 'openai' }]
    await wrapper.setProps({ groups: options as any })
    const field = () => wrapper.getComponent(OpenAIVideoSettingsField)
    const names = () => field().findAll<HTMLInputElement>('[data-testid="video-relay-select-model"]').map(row => row.element.value)
    expect(names()).toEqual(['bound-base','fixture-base'])
    expect(field().findComponent({ name: 'VideoRelayQuoteRows' }).exists()).toBe(false)
    expect(field().props('bulkEnabled')).toBe(true)
    expect(field().props('pricingBaseUrl')).toBe(account.credentials.base_url)
    expect(field().props('pricingProxyId')).toBe(account.proxy_id)
    await wrapper.get('[data-testid="account-base-url"]').setValue('')
    expect(field().props('pricingBaseUrl')).toBe('')
    await wrapper.get('input[data-testid="video-relay-select-model"][value="fixture-base"]').setValue(true)
    await wrapper.get('[data-testid="video-relay-open-cost"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-cost-factor"]').setValue('1')
    expect(wrapper.get('[data-testid="video-relay-cost-preview"]').attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    expect(previewVideoPricing).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="video-relay-cost-cancel"]').trigger('click')
    await wrapper.get('[data-testid="account-base-url"]').setValue(account.credentials.base_url)
    await wrapper.setProps({ groups: [
      { ...options[0], video_pricing_comparison: { ...quote, model_pricing: [] } },
      { ...options[1], video_pricing_comparison: nextQuote },
    ] as any })
    expect(field().findComponent({ name: 'VideoRelayQuoteRows' }).exists()).toBe(false)
    wrapper.getComponent(GroupSelectorStub).vm.$emit('update:modelValue', [7, 8])
    await flushPromises()
    expect(names()).toEqual(['bound-base','next-base','fixture-base'])
    expect(field().text()).not.toContain('admin.videoRelay.associatedPrices')
    expect(field().text()).not.toContain('Associated selling prices')
    expect(field().text()).not.toContain('关联分组售价')
    wrapper.unmount()
  })

  it('applies selected bulk specs and cost preview through the existing actual edit save', async () => {
    authIsSimpleMode.value = false
    const account = buildAccount()
    const old = { resolution: '720p', min_seconds: 5, max_seconds: 10, unit: 'per_item', price: 0.6, has_reference_video: false }
    account.credentials.model_mapping = { 'public-a': 'base-a', 'public-b': 'base-b' }
    account.group_ids = [7]
    account.video_pricing_comparison = [{id:7,name:'fixture',platform:'openai',rate_multiplier:1,video_rate_independent:false,video_rate_multiplier:1,model_pricing:[{models:['public-a','public-b'],billing_mode:'video',per_request_price:1,intervals:[]}],channel:null}]
    account.credentials.openai_capabilities = ['videos']
    const singleSource = {reference_format:'single_video_url',reference_limits:{max_images:0,max_videos:1,max_audios:0,max_total:1,allow_first_frame:false,allow_last_frame:false,allow_image_base64:false,image_base64_max_bytes:0,base64_total_max_bytes:0,allow_audio_only:false,require_image_or_video:true,reference_resolutions:['720p']}}
    account.credentials.openai_videos = {
      resolutions: ['720p'], min_seconds: 5, max_seconds: 10, default_seconds: 5, allowed_seconds: [5, 10], status_identity: 'path_bound',
      model_overrides: { 'base-a': { cost_rules: [old], models_by_seconds: { '10': 'final-a' }, timing_note: 'fixture timing' }, 'base-b': singleSource }
    }
    const candidate = { ...old, price: 1.6, has_reference_video: true }
    const spec = { resolutions: ['720p'], min_seconds: 5, max_seconds: 10, default_seconds: 5, allowed_seconds: [5, 10] }
    vi.mocked(previewVideoPricing).mockReset().mockResolvedValue({
      upstream_groups: ['default'], upstream_group: 'default', group_ratio: '1', conversion_factor: '2', fetched_at: '2026-11-29T12:00:00Z',
      rows: [{ model: 'base-b', spec, old_cost_rules: [], cost_inherited: true, segments: [], cost_rules: [candidate] }]
    })
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="video-relay-select-all"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-open-bulk"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-bulk-mode-paste"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-bulk-paste"]').setValue(JSON.stringify([{ model: 'base-a', min_seconds: 4 }, { model: 'base-b', min_seconds: 4 }]))
    await wrapper.get('[data-testid="video-relay-bulk-preview"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-bulk-apply"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-open-cost"]').trigger('click')
    await wrapper.get('[data-testid="video-relay-cost-factor"]').setValue('2')
    await wrapper.get('[data-testid="video-relay-cost-preview"]').trigger('click')
    await flushPromises()
    await wrapper.get('[data-testid="video-relay-cost-candidate"]').setValue(true)
    await wrapper.get('[data-testid="video-relay-cost-apply"]').trigger('click')
    expect(updateAccountMock).not.toHaveBeenCalled()
    expect(wrapper.find('[data-testid="video-relay-cost-import"]').exists()).toBe(false)
    const form = wrapper.get<HTMLFormElement>('form#edit-account-form')
    const invalid = Array.from(form.element.elements).filter((field): field is HTMLInputElement => field instanceof HTMLInputElement && field.willValidate && !field.validity.valid).map(field => ({ type: field.type, label: field.closest('label')?.textContent?.trim(), reason: field.validationMessage }))
    expect(form.element.checkValidity(), JSON.stringify(invalid)).toBe(true)
    await form.trigger('submit.prevent')
    await flushPromises()
    await confirmVideoImpact(wrapper)
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const credentials = updateAccountMock.mock.calls[0][1].credentials
    expect(credentials.model_mapping).toEqual(account.credentials.model_mapping)
    expect(credentials.openai_videos.status_identity).toBe('path_bound')
    expect(credentials.openai_videos.model_overrides).toEqual({
      'base-a': { min_seconds: 4, cost_rules: [old], models_by_seconds: { '10': 'final-a' }, timing_note: 'fixture timing' },
      'base-b': { ...singleSource, min_seconds: 4, cost_rules: [candidate] }
    })
    expect(previewVideoPricing).toHaveBeenCalledTimes(1)
    expect(vi.mocked(previewVideoPricing).mock.calls[0][0].openai_videos.model_overrides?.['base-b']).not.toHaveProperty('reference_format')
    vi.mocked(previewVideoPricing).mockReset()
    wrapper.unmount()
  })

  it('loads, saves and reopens the account query protocol, returning to the default without discarding other settings', async () => {
    authIsSimpleMode.value = false
    const account = buildAccount()
    const spec = { resolutions: ['720p'], min_seconds: 5, max_seconds: 45, default_seconds: 10, timing_note: 'sample' }
    account.credentials.openai_capabilities = ['videos']
    account.credentials.openai_videos = { ...spec, status_identity: 'path_bound' }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get<HTMLSelectElement>('[data-testid="video-status-identity"]').element.value).toBe('path_bound')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const saved = updateAccountMock.mock.calls[0][1].credentials.openai_videos
    expect(saved).toEqual(account.credentials.openai_videos)
    wrapper.unmount()
    const reopened = mountModal({ ...account, credentials: { ...account.credentials, openai_videos: saved } })
    await flushPromises() // form load and its saved-configuration baseline are ready

    const select = reopened.get<HTMLSelectElement>('[data-testid="video-status-identity"]')
    expect(select.element.value).toBe('path_bound')
    await select.setValue('strict')
    await reopened.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    await confirmVideoImpact(reopened)
    expect(updateAccountMock).toHaveBeenCalledTimes(2)
    expect(updateAccountMock.mock.calls[1][1].credentials.openai_videos).toEqual(spec)
    expect(account.credentials.openai_videos.status_identity).toBe('path_bound')
    reopened.unmount()
  })

  it.each([true, false])('does not expose or send advanced settings in simple mode with video enabled=%s', async enabled => {
    const account = buildAccount()
    const legacy = { resolutions: ['720p'], min_seconds: 5, max_seconds: 45, default_seconds: 10 }
    account.credentials.openai_capabilities = ['videos']
    const advanced = { status_identity: 'path_bound', allowed_seconds: [5, 10], model_overrides: { 'base-video': { reference_format: 'single_video_url', reference_limits: {max_images:0,max_videos:1,max_audios:0,max_total:1,allow_first_frame:false,allow_last_frame:false,allow_image_base64:false,image_base64_max_bytes:0,base64_total_max_bytes:0,allow_audio_only:false,require_image_or_video:true,reference_resolutions:['720p']} } } }
    account.credentials.openai_videos = { ...legacy, ...advanced }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.find('[data-testid="video-status-identity"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="video-model-reference-format"]').exists()).toBe(false)
    if (!enabled) await wrapper.get('[data-testid="openai-endpoint-capability-videos"]').setValue(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0][1].credentials.openai_videos).toEqual(legacy)
    // The detached simple-mode form does not erase existing account data.
    expect(account.credentials.openai_videos).toEqual({ ...legacy, ...advanced })
    wrapper.unmount()
  })

  it('does not activate legacy ineffective combinations; saves explicit additions and an explicit empty mixed account', async()=>{
    authIsSimpleMode.value=false
    const account=buildAccount()
    const spec={resolutions:['720p'],min_seconds:5,max_seconds:45,default_seconds:10}
    account.credentials.openai_videos=spec
    account.credentials.openai_capabilities=['videos','chat_completions','embeddings','images']
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({has_risk:false})
    const wrapper=mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const chat=wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-chat_completions"]')
    const images=wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-images"]')
    expect(chat.element.checked).toBe(false)
    expect(images.element.checked).toBe(false)
    expect(chat.element.disabled).toBe(false)
    await chat.setValue(true)
    await images.setValue(true)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    await confirmVideoImpact(wrapper)
    const saved=updateAccountMock.mock.calls[0][1].credentials
    expect(saved.openai_capabilities).toEqual(['chat_completions','images','videos','media_multi_endpoint'])
    wrapper.unmount()
    const reopened=mountModal({...account,credentials:saved})
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(reopened.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-chat_completions"]').element.checked).toBe(true)
    await reopened.get('[data-testid="openai-endpoint-capability-chat_completions"]').setValue(false)
    await reopened.get('[data-testid="openai-endpoint-capability-images"]').setValue(false)
    await reopened.get('[data-testid="openai-endpoint-capability-videos"]').setValue(false)
    expect(reopened.find('[data-testid="video-settings-specification"]').exists()).toBe(false)
    await reopened.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    await confirmVideoImpact(reopened)
    expect(updateAccountMock.mock.calls[1][1].credentials.openai_capabilities).toEqual(['media_multi_endpoint'])
    expect(updateAccountMock.mock.calls[1][1].credentials.openai_videos).toEqual(spec)
    reopened.unmount()
  })
  it('requires saving changed endpoint capabilities before a mapped model quick test', async () => {
    authIsSimpleMode.value = false
    const account = buildAccount()
    account.credentials.model_mapping = { 'public-image': 'gpt-image-2' }
    account.credentials.openai_videos = { resolutions: ['720p'], min_seconds: 5, max_seconds: 45, default_seconds: 10 }
    account.credentials.openai_capabilities = ['media_multi_endpoint', 'videos', 'chat_completions', 'images']
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const quick = wrapper.get('[data-target="gpt-image-2"] [data-testid="quick-model-test-button"]')
    expect(quick.attributes('disabled')).toBeUndefined()
    await wrapper.get('[data-testid="openai-endpoint-capability-images"]').setValue(false)
    expect(quick.attributes('disabled')).toBeDefined()
    expect(quick.attributes('title')).toBe('admin.accounts.quickTest.saveFirst')
    const fetchMock = vi.fn()
    vi.stubGlobal('fetch', fetchMock)
    try {
      await quick.trigger('click')
      expect(fetchMock).not.toHaveBeenCalled()
    } finally {
      vi.unstubAllGlobals()
      wrapper.unmount()
    }
  })
  it('does not treat an internal marker on a null video root as an enabled interface', async () => {
    authIsSimpleMode.value=false
    const account=buildAccount()
    account.credentials.openai_videos=null
    account.credentials.openai_capabilities=['chat_completions','images','media_multi_endpoint']
    const wrapper=mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-chat_completions"]').element.checked).toBe(false)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-images"]').element.checked).toBe(false)
    wrapper.unmount()
  })
  it('opts ordinary accounts into speech without compressing a two-capability selection to defaults', async()=>{
    authIsSimpleMode.value=false
    const account=buildAccount()
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({has_risk:false})
    const wrapper=mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="openai-endpoint-capability-embeddings"]').setValue(false)
    await wrapper.get('[data-testid="openai-endpoint-capability-audio_speech"]').setValue(true)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    const saved=updateAccountMock.mock.calls[0][1].credentials
    expect(saved.openai_capabilities).toEqual(['chat_completions','audio_speech'])
    expect(saved).not.toHaveProperty('openai_videos')
    wrapper.unmount()
    const reopened=mountModal({...account,credentials:saved})
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(reopened.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-audio_speech"]').element.checked).toBe(true)
    await reopened.get('[data-testid="openai-endpoint-capability-embeddings"]').setValue(true)
    await reopened.get('[data-testid="openai-endpoint-capability-audio_speech"]').setValue(false)
    await reopened.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    // Omitting the field preserves a previously configured capability; an
    // explicit null is needed when intentionally restoring ordinary defaults.
    expect(updateAccountMock.mock.calls[1][1].credentials.openai_capabilities).toBeNull()
    reopened.unmount()
  })
  it('protects ordinary speech settings in simple mode without activating other audio endpoints',async()=>{
    authIsSimpleMode.value=true
    const account=buildAccount()
    account.credentials.openai_capabilities=['audio_speech','embeddings']
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({has_risk:false})
    const wrapper=mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-audio_speech"]').element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-audio_speech"]').element.disabled).toBe(true)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-chat_completions"]').element.checked).toBe(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.calls[0][1].credentials).not.toHaveProperty('openai_capabilities')
    wrapper.unmount()
  })

  it('keeps the protected mixed capabilities and specifications out of a simple-mode update', async()=>{
    authIsSimpleMode.value=true
    const account=buildAccount()
    account.credentials.openai_videos={resolutions:['720p'],min_seconds:5,max_seconds:45,default_seconds:10}
    account.credentials.openai_capabilities=['chat_completions','images','videos','media_multi_endpoint']
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({has_risk:false})
    const wrapper=mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-chat_completions"]').element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-videos"]').element.disabled).toBe(true)
    expect(wrapper.find('[data-testid="video-settings-specification"]').exists()).toBe(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock.mock.calls[0][1].credentials).not.toHaveProperty('openai_capabilities')
    expect(updateAccountMock.mock.calls[0][1].credentials).not.toHaveProperty('openai_videos')
    wrapper.unmount()
  })

  it('turns off video submissions while keeping dedicated settings for the account', async () => {
    authIsSimpleMode.value=false
    const account = buildAccount()
    const settings = { resolutions: ['720p'], min_seconds: 5, max_seconds: 45, default_seconds: 10 }
    account.credentials.openai_capabilities = ['videos']
    account.credentials.openai_videos = settings
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const video = wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-videos"]')
    expect(video.element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-video-resolution-720p"]').element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-video-default-seconds"]').element.value).toBe('10')
    expect(wrapper.get('[data-testid="openai-video-requirements"] li:nth-child(4)').exists()).toBe(true)
    await video.setValue(false)
    expect(wrapper.find('[data-testid="openai-video-requirements"]').exists()).toBe(false)
    expect(wrapper.find('[data-testid="openai-video-min-seconds"]').exists()).toBe(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    await confirmVideoImpact(wrapper)
    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials?.openai_capabilities ?? []).toEqual([])
    expect(credentials?.openai_videos).toEqual(settings)
    wrapper.unmount()
  })

  it('preserves Seedance when exactly two endpoint capabilities are selected', async () => {
    const account = buildAccount()
    account.credentials.openai_capabilities = ['chat_completions', 'seedance']
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get<HTMLInputElement>('[data-testid="openai-endpoint-capability-seedance"]').element.checked).toBe(true)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_capabilities).toEqual(['chat_completions', 'seedance'])
  })

  it('keeps at least one OpenAI APIKey endpoint capability selected', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const chatCheckbox = wrapper.get<HTMLInputElement>(
      '[data-testid="openai-endpoint-capability-chat_completions"]'
    )
    const embeddingsCheckbox = wrapper.get<HTMLInputElement>(
      '[data-testid="openai-endpoint-capability-embeddings"]'
    )

    expect(chatCheckbox.element.checked).toBe(true)
    expect(embeddingsCheckbox.element.checked).toBe(true)

    await embeddingsCheckbox.setValue(false)

    expect(chatCheckbox.element.checked).toBe(true)
    expect(embeddingsCheckbox.element.checked).toBe(false)

    await chatCheckbox.setValue(false)

    expect(chatCheckbox.element.checked).toBe(true)
    expect(embeddingsCheckbox.element.checked).toBe(false)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_capabilities).toEqual([
      'chat_completions'
    ])
  })

  it('disables text generation protocol when only embeddings requests are accepted', async () => {
    const account = buildAccount()
    account.credentials.openai_capabilities = ['embeddings']
    account.extra = {
      openai_responses_mode: 'force_responses',
      openai_responses_supported: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const responsesModeSelect = wrapper.get<HTMLSelectElement>(
      '[data-testid="openai-responses-mode-select"]'
    )

    expect(responsesModeSelect.element.disabled).toBe(true)
    expect(wrapper.find('[data-testid="openai-responses-mode-not-applicable"]').exists()).toBe(true)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.openai_capabilities).toEqual([
      'embeddings'
    ])
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_mode).toBe('force_responses') // disabled, untouched legacy representation
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_responses_supported).toBe(true)
  })

  it('submits Codex image tool force-inject mode as bridge override', async () => {
    const account = buildAccount()
    account.extra = {
      codex_image_generation_bridge: false,
      codex_image_generation_bridge_enabled: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.text()).toContain('admin.accounts.openai.codexImageTool')
    expect(wrapper.text()).toContain('admin.accounts.openai.codexImageToolDesc')
    expect(wrapper.text()).toContain('admin.accounts.openai.codexImageToolEnabledDesc')

    await wrapper.get('button[data-testid="codex-image-tool-enabled"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_image_generation_bridge).toBe(true)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_bridge_enabled')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_explicit_tool_policy')
  })

  it('submits Codex image tool no-injection mode without strip policy', async () => {
    const account = buildAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('button[data-testid="codex-image-tool-disabled"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_image_generation_bridge).toBe(false)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_explicit_tool_policy')
  })

  it('submits Codex image tool block mode as strip policy and clears bridge override', async () => {
    const account = buildAccount()
    account.extra = {
      codex_image_generation_bridge: true
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.text()).toContain('admin.accounts.openai.codexImageToolBlock')
    expect(wrapper.text()).toContain('admin.accounts.openai.codexImageToolBlockDesc')

    await wrapper.get('button[data-testid="codex-image-tool-block"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_image_generation_explicit_tool_policy).toBe('strip')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_bridge')
  })

  it('loads strip policy as block mode and clears both keys when reset to inherit', async () => {
    const account = buildAccount()
    account.extra = {
      codex_image_generation_explicit_tool_policy: 'strip'
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('button[data-testid="codex-image-tool-inherit"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_explicit_tool_policy')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_image_generation_bridge')
  })

  it('hydrates and submits Codex video_read bridge modes for direct OpenAI OAuth accounts', async () => {
    const account = buildAccount()
    account.type = 'oauth'
    account.extra = {
      codex_video_read_bridge_enabled: true,
      openai: { codex_video_read_bridge: false, keep_me: 'ok' }
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    expect(wrapper.text()).toContain('admin.accounts.openai.codexVideoReadBridge')
    expect(wrapper.text()).toContain('admin.accounts.openai.codexVideoReadBridgeBadgeEnabled')

    await wrapper.get('button[data-testid="codex-video-read-bridge-disabled"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_video_read_bridge).toBe(false)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_video_read_bridge_enabled')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai).toEqual({ keep_me: 'ok' })

    updateAccountMock.mockClear()
    await wrapper.get('button[data-testid="codex-video-read-bridge-enabled"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_video_read_bridge).toBe(true)

    updateAccountMock.mockClear()
    await wrapper.get('button[data-testid="codex-video-read-bridge-inherit"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_video_read_bridge')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_video_read_bridge_enabled')
  })

  it('hydrates and submits Codex video_read bridge explicit opt-in for OpenAI API Key accounts', async () => {
    const account = buildAccount()
    account.type = 'apikey'
    account.extra = {
      openai: { codex_video_read_bridge_enabled: true, keep_me: 'ok' }
    }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    expect(wrapper.text()).toContain('admin.accounts.openai.codexVideoReadBridge')
    expect(wrapper.text()).toContain('admin.accounts.openai.codexVideoReadBridgeApiKeyDesc')
    expect(wrapper.text()).toContain('admin.accounts.openai.codexVideoReadBridgeBadgeEnabled')
    expect(wrapper.find('button[data-testid="codex-video-read-bridge-inherit"]').exists()).toBe(false)
    expect(wrapper.find('button[data-testid="codex-video-read-bridge-enabled"]').exists()).toBe(true)
    expect(wrapper.find('button[data-testid="codex-video-read-bridge-disabled"]').exists()).toBe(true)

    await wrapper.get('button[data-testid="codex-video-read-bridge-disabled"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_video_read_bridge')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty('codex_video_read_bridge_enabled')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai).toEqual({ keep_me: 'ok' })

    updateAccountMock.mockClear()
    await wrapper.get('button[data-testid="codex-video-read-bridge-enabled"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.codex_video_read_bridge).toBe(true)
    wrapper.unmount()

    // Unset API key defaults to disabled badge.
    const defaultAPIKey = buildAccount()
    defaultAPIKey.type = 'apikey'
    defaultAPIKey.extra = {}
    const defaultWrapper = mountModal(defaultAPIKey)
    expect(defaultWrapper.text()).toContain('admin.accounts.openai.codexVideoReadBridgeBadgeDisabled')
    defaultWrapper.unmount()
  })

  it('hides Codex video_read bridge control for setup-token and spark shadow accounts', () => {
    const setupTokenWrapper = mountModal(buildOpenAISetupTokenAccount())
    expect(setupTokenWrapper.find('[data-testid="codex-video-read-bridge-enabled"]').exists()).toBe(false)
    setupTokenWrapper.unmount()

    const shadowAccount = buildAccount()
    shadowAccount.parent_account_id = 99
    const shadowWrapper = mountModal(shadowAccount)
    expect(shadowWrapper.find('[data-testid="codex-video-read-bridge-enabled"]').exists()).toBe(false)
    shadowWrapper.unmount()
  })

  it('setup-token account can select and submit OAuth WS mode', async () => {
    const account = buildOpenAISetupTokenAccount()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="edit-openai-ws-mode-select"]').setValue('http_bridge')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_oauth_responses_websockets_v2_mode).toBe('http_bridge')
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_oauth_responses_websockets_v2_enabled).toBe(true)
  })

  it('allows saving apikey account when backend redacted api_key but credentials_status reports it exists', async () => {
    // 新前端 + 新后端：响应已脱敏，credentials 里没有 api_key，credentials_status.has_api_key=true
    const account = buildAccount()
    account.credentials = {
      base_url: 'https://api.openai.com',
      model_mapping: { 'gpt-5.2': 'gpt-5.2' }
    }
    account.credentials_status = { has_api_key: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    // 用户未输入新 key 时，payload 不应带 api_key，由后端合并保留旧值
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty('api_key')
  })

  it('allows saving apikey account against legacy backend without credentials_status', async () => {
    // 新前端 + 旧后端：credentials_status 缺失，但 credentials.api_key 仍是明文，应允许保存
    const account = buildAccount()
    // 显式确保没有 credentials_status
    expect(account.credentials_status).toBeUndefined()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    // 旧后端响应未脱敏，原 api_key 会随 currentCredentials 一起传回去（旧行为，等价于无操作）
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.api_key).toBe('sk-test')
  })

  it('blocks apikey save when neither credentials_status nor legacy api_key indicates existence', async () => {
    const account = buildAccount()
    account.credentials = {
      base_url: 'https://api.openai.com'
    }
    // 既没有 credentials_status 也没有旧的 api_key
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).not.toHaveBeenCalled()
  })

  it('allows saving Vertex SA account when backend redacted service_account_json but credentials_status reports it exists', async () => {
    // 新前端 + 新后端：响应已脱敏，credentials 里没有 service_account_json，credentials_status.has_service_account_json=true
    const account = buildVertexAccount()
    account.credentials = {
      project_id: 'demo-project',
      client_email: 'sa@example.iam.gserviceaccount.com',
      location: 'us-central1',
      tier_id: 'vertex'
    }
    account.credentials_status = { has_service_account_json: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.project_id).toBe('demo-project')
  })

  it('allows saving Vertex SA account against legacy backend without credentials_status', async () => {
    // 新前端 + 旧后端：credentials_status 缺失，但 credentials.service_account_json 仍是明文，应允许保存
    const account = buildVertexAccount()
    expect(account.credentials_status).toBeUndefined()
    expect(account.credentials.service_account_json).toBeTruthy()
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
  })

  it('shows quota limit card for Vertex SA account and keeps quota limits on save', async () => {
    const account = buildVertexAccount()
    account.extra = { quota_limit: 200, quota_daily_limit: 20, quota_used: 35.5 }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.findComponent({ name: 'QuotaLimitCard' }).exists()).toBe(true)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const extra = updateAccountMock.mock.calls[0]?.[1]?.extra
    expect(extra?.quota_limit).toBe(200)
    expect(extra?.quota_daily_limit).toBe(20)
    expect(extra?.quota_weekly_limit).toBeUndefined()
  })

  it('blocks Vertex SA save when neither credentials_status nor legacy json indicates existence', async () => {
    const account = buildVertexAccount()
    account.credentials = {
      project_id: 'demo-project',
      client_email: 'sa@example.iam.gserviceaccount.com',
      location: 'us-central1',
      tier_id: 'vertex'
    }
    // 既没有 credentials_status 也没有旧的 service_account_json
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).not.toHaveBeenCalled()
  })

  it('keeps the redacted Vertex API key when saving without entering a new one', async () => {
    const account = buildVertexAccount()
    account.credentials = {
      auth_mode: 'apikey',
      project_id: 'demo-project',
      location: 'us-central1',
      tier_id: 'vertex'
    }
    account.credentials_status = { has_api_key: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.find('[data-testid="edit-vertex-api-key-input"]').exists()).toBe(true)
    await wrapper.get('[data-testid="edit-vertex-api-key-project-id-input"]').setValue('')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials).toMatchObject({ auth_mode: 'apikey', location: 'us-central1', tier_id: 'vertex' })
    expect(credentials).not.toHaveProperty('api_key')
    expect(credentials).not.toHaveProperty('project_id')
  })

  it('submits a rotated Vertex API key', async () => {
    const account = buildVertexAccount()
    account.credentials = { auth_mode: 'apikey', location: 'global', tier_id: 'vertex' }
    account.credentials_status = { has_api_key: true }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="edit-vertex-api-key-input"]').setValue(' rotated-key ')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.api_key).toBe('rotated-key')
  })

  it('blocks Vertex API key save when no key exists and none is entered', async () => {
    const account = buildVertexAccount()
    account.credentials = { auth_mode: 'apikey', location: 'global', tier_id: 'vertex' }
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).not.toHaveBeenCalled()
  })

  it('preserves the single Antigravity section order including self mappings', async () => {
    let account = buildAntigravityAccount()
    account.credentials = {
      ...account.credentials,
      model_mapping: { a: 'target-a', z: 'z', m: 'target-m' },
      model_mapping_order: ['z', 'm', 'a'],
    }
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)
    for (let i = 0; i < 3; i++) {
      const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

      const from = wrapper.findAll<HTMLInputElement>('input[placeholder="admin.accounts.requestModel"]')
      const to = wrapper.findAll<HTMLInputElement>('input[placeholder="admin.accounts.actualModel"]')
      expect(from.map(input => input.element.value)).toEqual(['z', 'm', 'a'])
      expect(to.map(input => input.element.value)).toEqual(['z', 'target-m', 'target-a'])
      if (i < 2) {
        await wrapper.get('form#edit-account-form').trigger('submit.prevent')
        await flushPromises()
        const credentials = updateAccountMock.mock.lastCall![1].credentials
        expect(credentials.model_mapping_order).toEqual(['z', 'm', 'a'])
        account = { ...account, credentials }
      }
      wrapper.unmount()
    }
  })

  it('loads and submits Antigravity configured project fallback', async () => {
    const account = buildAntigravityAccount('configured-project')
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const input = wrapper.get<HTMLInputElement>('[data-testid="antigravity-project-id-input"]')
    expect(input.element.value).toBe('configured-project')

    await input.setValue('  updated-project  ')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials?.antigravity_project_id).toBe(
      'updated-project'
    )
  })

  it('clears Antigravity configured project fallback when input is empty', async () => {
    const account = buildAntigravityAccount('configured-project')
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    const input = wrapper.get<HTMLInputElement>('[data-testid="antigravity-project-id-input"]')

    await input.setValue('')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).not.toHaveProperty(
      'antigravity_project_id'
    )
  })
})

describe('EditAccountModal OpenAI 自动使用重置卡', () => {
  beforeEach(() => {
    authIsSimpleMode.value = true
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
  })

  it('仅对 OpenAI OAuth 母账号显示，默认关闭且阈值为 100/100', async () => {
    const parent = mountModal(buildOpenAIOAuthParentAccount())
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(parent.find('[data-testid="auto-reset-credit-settings"]').exists()).toBe(true)
    expect((parent.get('[data-testid="auto-reset-credit-5h-threshold"]').element as HTMLInputElement).value).toBe('100')
    expect((parent.get('[data-testid="auto-reset-credit-7d-threshold"]').element as HTMLInputElement).value).toBe('100')
    expect((parent.get('[data-testid="auto-reset-credit-5h-condition"]').element as HTMLInputElement).checked).toBe(true)
    expect((parent.get('[data-testid="auto-reset-credit-7d-condition"]').element as HTMLInputElement).checked).toBe(true)
    expect(parent.get('[data-testid="auto-reset-credit-5h-threshold"]').attributes('disabled')).toBeDefined()
    parent.unmount()

    for (const account of [buildAccount(), buildOpenAISetupTokenAccount(), buildOpenAISparkShadowAccount()]) {
      const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

      expect(wrapper.find('[data-testid="auto-reset-credit-settings"]').exists()).toBe(false)
      wrapper.unmount()
    }
  })

  it('独立保存两个阈值，并禁止把运行态回写到管理请求', async () => {
    const account = buildOpenAIOAuthParentAccount()
    account.extra = {
      codex_auto_reset_credit_state: {
        status: 'success',
        trigger_window: '5h',
        available_count: 1
      }
    }
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="auto-reset-credit-enabled"]').trigger('click')
    await wrapper.get('[data-testid="auto-reset-credit-5h-threshold"]').setValue('75.5')
    await wrapper.get('[data-testid="auto-reset-credit-7d-threshold"]').setValue('92')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const extra = updateAccountMock.mock.calls[0]?.[1]?.extra
    expect(extra).toMatchObject({
      auto_reset_credit_enabled: true,
      auto_reset_credit_5h_disabled: false,
      auto_reset_credit_7d_disabled: false,
      auto_reset_credit_5h_threshold: 0.755,
      auto_reset_credit_7d_threshold: 0.92
    })
    expect(extra).not.toHaveProperty('codex_auto_reset_credit_state')
    wrapper.unmount()
  })

  it('只选择 7d 时保存触发条件并禁用 5h 阈值', async () => {
    const account = buildOpenAIOAuthParentAccount()
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises()
    await wrapper.get('[data-testid="auto-reset-credit-enabled"]').trigger('click')
    await wrapper.get('[data-testid="auto-reset-credit-5h-condition"]').setValue(false)
    expect(wrapper.get('[data-testid="auto-reset-credit-5h-threshold"]').attributes('disabled')).toBeDefined()
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toMatchObject({
      auto_reset_credit_enabled: true,
      auto_reset_credit_5h_disabled: true,
      auto_reset_credit_7d_disabled: false,
      auto_reset_credit_7d_threshold: 1
    })
    wrapper.unmount()
  })

  it('开启后不能取消所有触发条件', async () => {
    const wrapper = mountModal(buildOpenAIOAuthParentAccount())
    await flushPromises()
    await wrapper.get('[data-testid="auto-reset-credit-enabled"]').trigger('click')
    await wrapper.get('[data-testid="auto-reset-credit-5h-condition"]').setValue(false)
    await wrapper.get('[data-testid="auto-reset-credit-7d-condition"]').setValue(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('开启后拒绝超出 0.1–100 范围的任一阈值', async () => {
    const wrapper = mountModal(buildOpenAIOAuthParentAccount())
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="auto-reset-credit-enabled"]').trigger('click')
    await wrapper.get('[data-testid="auto-reset-credit-5h-threshold"]').setValue('0')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('取消勾选 5h 时忽略已禁用的 5h 无效草稿并保留原有阈值', async () => {
    const account = buildOpenAIOAuthParentAccount()
    account.extra = {
      auto_reset_credit_enabled: true,
      auto_reset_credit_5h_threshold: 0.85,
      auto_reset_credit_7d_threshold: 0.95
    }
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises()
    await wrapper.get('[data-testid="auto-reset-credit-5h-threshold"]').setValue('0')
    await wrapper.get('[data-testid="auto-reset-credit-5h-condition"]').setValue(false)
    await wrapper.get('[data-testid="auto-reset-credit-7d-threshold"]').setValue('100')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).toMatchObject({
      auto_reset_credit_enabled: true,
      auto_reset_credit_5h_disabled: true,
      auto_reset_credit_7d_disabled: false,
      auto_reset_credit_5h_threshold: 0.85,
      auto_reset_credit_7d_threshold: 1
    })
    wrapper.unmount()
  })

  it('无历史阈值时取消勾选 5h 省略无效草稿，关闭总开关允许保存且切换账号同步勾选态', async () => {
    const account = buildOpenAIOAuthParentAccount()
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises()
    await wrapper.get('[data-testid="auto-reset-credit-enabled"]').trigger('click')
    await wrapper.get('[data-testid="auto-reset-credit-5h-threshold"]').setValue('0')
    await wrapper.get('[data-testid="auto-reset-credit-5h-condition"]').setValue(false)
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const firstExtra = updateAccountMock.mock.calls[0]?.[1]?.extra
    expect(firstExtra).toMatchObject({
      auto_reset_credit_enabled: true,
      auto_reset_credit_5h_disabled: true,
      auto_reset_credit_7d_disabled: false,
      auto_reset_credit_7d_threshold: 1
    })
    expect(firstExtra).not.toHaveProperty('auto_reset_credit_5h_threshold')

    // 关闭总开关后即使双条件都取消勾选也允许保存
    await wrapper.get('[data-testid="auto-reset-credit-7d-condition"]').setValue(false)
    await wrapper.get('[data-testid="auto-reset-credit-enabled"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(2)
    expect(updateAccountMock.mock.calls[1]?.[1]?.extra).toMatchObject({
      auto_reset_credit_enabled: false,
      auto_reset_credit_5h_disabled: true,
      auto_reset_credit_7d_disabled: true
    })

    // 切换回无 *_disabled 字段的存量账号时默认双选
    await wrapper.setProps({ account: { ...buildOpenAIOAuthParentAccount(), id: 88, extra: {} } })
    await flushPromises()
    expect((wrapper.get('[data-testid="auto-reset-credit-5h-condition"]').element as HTMLInputElement).checked).toBe(true)
    expect((wrapper.get('[data-testid="auto-reset-credit-7d-condition"]').element as HTMLInputElement).checked).toBe(true)
    wrapper.unmount()
  })

  it('非 OpenAI OAuth 母账号即使残留历史自动用卡脏字段也不阻塞提交且剥离脏键', async () => {
    for (const account of [buildAccount(), buildOpenAISparkShadowAccount()]) {
      updateAccountMock.mockReset().mockResolvedValue(account)
      account.extra = {
        ...account.extra,
        auto_reset_credit_enabled: true,
        auto_reset_credit_5h_disabled: true,
        auto_reset_credit_7d_disabled: true,
        auto_reset_credit_5h_threshold: 0.8,
        auto_reset_credit_7d_threshold: 0.9,
        codex_auto_reset_credit_state: { status: 'available', available_count: 1 }
      }
      const wrapper = mountModal(account)
      await flushPromises()
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      expect(updateAccountMock).toHaveBeenCalledTimes(1)
      const submittedExtra = updateAccountMock.mock.calls[0]?.[1]?.extra
      expect(submittedExtra).not.toHaveProperty('auto_reset_credit_enabled')
      expect(submittedExtra).not.toHaveProperty('auto_reset_credit_5h_disabled')
      expect(submittedExtra).not.toHaveProperty('auto_reset_credit_7d_disabled')
      expect(submittedExtra).not.toHaveProperty('auto_reset_credit_5h_threshold')
      expect(submittedExtra).not.toHaveProperty('auto_reset_credit_7d_threshold')
      expect(submittedExtra).not.toHaveProperty('codex_auto_reset_credit_state')
      wrapper.unmount()
    }
  })
})

describe('EditAccountModal gemini explicit cache upstream switch', () => {
  function buildGeminiApiKeyAccount(credentials: Record<string, unknown>) {
    return {
      id: 21,
      name: 'Gemini upstream gateway',
      notes: '',
      platform: 'gemini',
      type: 'apikey',
      credentials: { api_key: 'sk-upstream', ...credentials },
      credentials_status: { has_api_key: true },
      extra: {},
      proxy_id: null,
      concurrency: 1,
      priority: 1,
      rate_multiplier: 1,
      status: 'active',
      group_ids: [],
      expires_at: null,
      auto_pause_on_expired: false
    } as any
  }

  beforeEach(() => {
    authIsSimpleMode.value = true
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
  })

  it('saves image capability states for the actual mapped model and preserves other Extra', async () => {
    const account = buildGeminiApiKeyAccount({
      model_mapping: { 'identity-image': 'identity-image', short: 'actual-image', long: 'actual-image', next: 'next-image' },
    })
    account.extra = {
      upstream_request_id_header: 'x-existing',
      gemini_image_capabilities: { 'actual-image': { svg_from_image: true, mask_8k: false } },
    }
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    try {
      await flushPromises()
      const selector = wrapper.get<HTMLSelectElement>('[data-testid="gemini-image-capability-model"]')
      expect(Array.from(selector.element.options).map(o => o.value)).toEqual(['identity-image', 'actual-image', 'next-image'])
      await wrapper.get('[data-testid="model-restriction-mapping"]').trigger('click')
      expect(Array.from(selector.element.options).map(o => o.value)).toEqual(['identity-image', 'actual-image', 'next-image'])
      await selector.setValue('actual-image')
      expect(wrapper.get<HTMLSelectElement>('[data-testid="gemini-image-capability-svg_from_image"]').element.value).toBe('allow')
      expect(wrapper.get<HTMLSelectElement>('[data-testid="gemini-image-capability-mask_8k"]').element.value).toBe('deny')
      expect(wrapper.get<HTMLSelectElement>('[data-testid="gemini-image-capability-output_4k"]').element.value).toBe('unset')
      await selector.setValue('next-image')
      expect(wrapper.get<HTMLSelectElement>('[data-testid="gemini-image-capability-svg_from_image"]').element.value).toBe('unset')
      await selector.setValue('actual-image')
      await wrapper.get('[data-testid="gemini-image-capability-svg_from_image"]').setValue('unset')
      await wrapper.get('[data-testid="gemini-image-capability-output_4k"]').setValue('allow')
      const custom = wrapper.get('[data-testid="gemini-image-capability-custom-input"]')
      await custom.setValue('custom_id')
      await custom.trigger('keydown.enter')
      await wrapper.get('[data-testid="gemini-image-capability-custom_id"]').setValue('deny')
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      await flushPromises()
      const extra = updateAccountMock.mock.calls[0]?.[1]?.extra
      expect(extra.upstream_request_id_header).toBe('x-existing')
      expect(extra.gemini_image_capabilities).toEqual({
        'actual-image': { mask_8k: false, output_4k: true, custom_id: false },
      })
    } finally {
      wrapper.unmount()
    }
  })

  it('omits unchanged mappings with explicit preserve intent for ordinary Gemini accounts', async () => {
    const account = buildGeminiApiKeyAccount({ model_mapping: { flash: 'channel-A' }, model_mapping_order: ['flash'] })
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    const payload = updateAccountMock.mock.calls[0]?.[1]
    expect(payload.preserve_model_mapping).toBe(true)
    expect(payload.credentials).not.toHaveProperty('model_mapping')
    expect(payload.credentials).not.toHaveProperty('model_mapping_order')
  })

  it('hides the switch for the official AI Studio address', async () => {
    const wrapper = mountModal(buildGeminiApiKeyAccount({ base_url: 'https://generativelanguage.googleapis.com' }))
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.find('[data-testid="explicit-cache-upstream-section"]').exists()).toBe(false)
  })

  it('loads and saves the switch and ttl limit for a custom upstream', async () => {
    const account = buildGeminiApiKeyAccount({
      base_url: 'https://upstream.example.com',
      explicit_cache_upstream: true,
      explicit_cache_upstream_max_ttl_seconds: 1800
    })
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.find('[data-testid="explicit-cache-upstream-section"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="explicit-cache-upstream-toggle"]').attributes('aria-checked')).toBe('true')
    const ttlInput = wrapper.get('[data-testid="explicit-cache-upstream-max-ttl"]')
    expect((ttlInput.element as HTMLInputElement).value).toBe('1800')

    await ttlInput.setValue('3600')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock.mock.calls[0]?.[1]?.credentials).toMatchObject({
      explicit_cache_upstream: true,
      explicit_cache_upstream_max_ttl_seconds: 3600
    })
  })

  it('removes both fields when the switch is turned off', async () => {
    const account = buildGeminiApiKeyAccount({
      base_url: 'https://upstream.example.com',
      explicit_cache_upstream: true,
      explicit_cache_upstream_max_ttl_seconds: 1800
    })
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    await wrapper.get('[data-testid="explicit-cache-upstream-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(credentials).not.toHaveProperty('explicit_cache_upstream')
    expect(credentials).not.toHaveProperty('explicit_cache_upstream_max_ttl_seconds')
  })
})

describe('EditAccountModal temp-unschedulable rule scope', () => {
  function buildAccountWithTempUnschedRules(rules: Array<Record<string, unknown>>) {
    const account = buildAccount()
    return {
      ...account,
      credentials: {
        ...account.credentials,
        temp_unschedulable_enabled: true,
        temp_unschedulable_rules: rules
      }
    } as any
  }

  const checkedScopes = (wrapper: ReturnType<typeof mountModal>) =>
    wrapper
      .findAll('[data-testid^="temp-unsched-scope-"][aria-checked="true"]')
      .map((radio) => radio.attributes('data-testid'))

  const savedRules = () =>
    updateAccountMock.mock.calls[0]?.[1]?.credentials?.temp_unschedulable_rules

  beforeEach(() => {
    authIsSimpleMode.value = true
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
  })

  it('shows rules without scope the way the backend treats them and keeps that on save', async () => {
    const account = buildAccountWithTempUnschedRules([
      { error_code: 401, keywords: ['unauthorized'], duration_minutes: 10 },
      { error_code: 503, keywords: ['unavailable'], duration_minutes: 30 }
    ])
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(checkedScopes(wrapper)).toEqual(['temp-unsched-scope-account', 'temp-unsched-scope-model'])

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(savedRules()).toEqual(account.credentials.temp_unschedulable_rules) // unchanged missing scopes retain their backend defaults
    wrapper.unmount()
  })

  it('respects an explicit scope and saves the card the operator picks', async () => {
    const account = buildAccountWithTempUnschedRules([
      { error_code: 401, keywords: ['unauthorized'], duration_minutes: 10, scope: 'model' },
      { error_code: 503, keywords: ['unavailable'], duration_minutes: 30, scope: ' Account ' }
    ])
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(checkedScopes(wrapper)).toEqual(['temp-unsched-scope-model', 'temp-unsched-scope-account'])

    await wrapper.findAll('[data-testid="temp-unsched-scope-model"]')[1].trigger('click')
    expect(checkedScopes(wrapper)).toEqual(['temp-unsched-scope-model', 'temp-unsched-scope-model'])

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')

    expect(savedRules().map((rule: { scope: string }) => rule.scope)).toEqual(['model', 'model'])
    wrapper.unmount()
  })

  it('defaults a newly added rule to model scope', async () => {
    const wrapper = mountModal(buildAccountWithTempUnschedRules([]))
    await flushPromises() // form load and its saved-configuration baseline are ready

    const addRule = wrapper
      .findAll('button')
      .find((button) => button.text().includes('admin.accounts.tempUnschedulable.addRule'))
    await addRule!.trigger('click')

    expect(checkedScopes(wrapper)).toEqual(['temp-unsched-scope-model'])
    wrapper.unmount()
  })
})

describe('EditAccountModal ollama_cloud regressions', () => {
  beforeEach(() => {
    resetPlatformCatalog()
    authIsSimpleMode.value = true
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
  })

  it('defaults missing api_protocol to adaptive and loads extra.allowed_models whitelist', async () => {
    const account = {
      ...buildAccount(),
      platform: 'ollama_cloud',
      type: 'apikey',
      credentials: {
        api_key: 'sk-ollama',
        account_mode: 'ollama_legacy'
      },
      extra: {
        allowed_models: ['qwen3.5:397b', 'gpt-oss:120b']
      }
    } as any
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // form load and its saved-configuration baseline are ready

    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('qwen3.5:397b,gpt-oss:120b')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const payload = updateAccountMock.mock.calls[0]?.[1]
    const submitted = payload?.credentials
    expect(submitted).toMatchObject({
      account_mode: 'ollama_legacy',
      api_protocol: 'adaptive',
      base_url: 'https://ollama.com/v1',
      model_mapping: {
        'qwen3.5:397b': 'qwen3.5:397b',
        'gpt-oss:120b': 'gpt-oss:120b'
      },
      api_base_urls: {
        chat_completions: 'https://ollama.com/v1',
        responses: 'https://ollama.com/v1',
        anthropic: 'https://ollama.com'
      }
    })
    expect(payload?.extra?.allowed_models).toBeUndefined()
    wrapper.unmount()
  })

  it.each(['adaptive', undefined])('keeps saved mappings and endpoint snapshots when removing stale legacy allowed models (%s protocol)', async (protocol) => {
    const account = {
      ...buildAccount(),
      platform: 'ollama_cloud',
      credentials: {
        api_key: 'sk-ollama',
        account_mode: 'ollama_legacy',
        api_protocol: protocol,
        base_url: 'https://ollama-relay.internal/v1',
        api_base_urls: {
          chat_completions: ' https://ollama-relay.internal/v1 ',
          responses: 'https://ollama-relay.internal/responses',
          anthropic: 'https://ollama-relay.internal/anthropic'
        },
        model_mapping: { alias: 'qwen3.5:397b', 'gpt-oss:120b': 'gpt-oss:120b' },
        model_mapping_order: ['gpt-oss:120b', 'alias'],
        account_scheduling_threshold: 85
      },
      extra: { allowed_models: ['stale-model'] }
    } as any
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    try {
      await flushPromises()
      expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('gpt-oss:120b')

      await wrapper.get('form#edit-account-form').trigger('submit.prevent')

      expect(updateAccountMock).toHaveBeenCalledTimes(1)
      const payload = updateAccountMock.mock.calls[0]?.[1]
      expect(payload.credentials).toEqual({ ...account.credentials, api_protocol: 'adaptive' })
      expect(payload.extra).not.toHaveProperty('allowed_models')
    } finally {
      wrapper.unmount()
    }
  })

  it.each(['adaptive', undefined])('saves the displayed endpoint when switching from %s to chat completions', async (protocol) => {
    const account = {
      ...buildAccount(),
      platform: 'ollama_cloud',
      credentials: {
        api_key: 'sk-ollama', account_mode: 'ollama_legacy', api_protocol: protocol,
        base_url: 'https://old-endpoint.internal/v1',
        api_base_urls: {
          chat_completions: 'https://displayed-endpoint.internal/v1',
          responses: 'https://responses.internal/v1',
          anthropic: 'https://anthropic.internal'
        },
        model_mapping: { alias: 'qwen3.5:397b' }
      },
      extra: {}
    } as any
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    try {
      await flushPromises()
      const button = wrapper.findAll('button').find(item => item.text() === 'admin.accounts.cnProviders.apiProtocol.chatCompletions')
      expect(button).toBeDefined()
      await button!.trigger('click')
      await flushPromises()
      await wrapper.get('form#edit-account-form').trigger('submit.prevent')
      expect(updateAccountMock).toHaveBeenCalledTimes(1)
      const credentials = updateAccountMock.mock.calls[0]?.[1]?.credentials
      expect(credentials.api_protocol).toBe('chat_completions')
      expect(credentials.base_url).toBe('https://displayed-endpoint.internal/v1')
      expect(credentials.api_base_urls).toBeUndefined()
      expect(credentials.model_mapping).toEqual(account.credentials.model_mapping)
    } finally {
      wrapper.unmount()
    }
  })

  it('preserves custom base_url in chat_completions protocol and clears threshold override when switching to credits', async () => {
    const account = {
      ...buildAccount(),
      platform: 'ollama_cloud',
      type: 'apikey',
      credentials: {
        api_key: 'sk-ollama',
        account_mode: 'ollama_legacy',
        api_protocol: 'chat_completions',
        base_url: 'https://ollama-relay.internal/v1',
        account_scheduling_threshold: 85,
        model_mapping: { 'qwen3.5:397b': 'qwen3.5:397b' }
      },
      extra: {}
    } as any
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises() // mode changes must happen after the saved baseline is captured

    const creditsBtn = wrapper
      .get('[data-testid="edit-generic-account-mode"]')
      .findAll('button')
      .find((btn) => btn.text().includes('admin.accounts.ollamaCloud.accountMode.credits'))
    expect(creditsBtn).toBeDefined()
    await creditsBtn!.trigger('click')
    await flushPromises()
    expect(wrapper.get('[data-testid="edit-ollama-monthly-credit-usd"]').element).toHaveProperty('value', '60')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const submitted = updateAccountMock.mock.calls[0]?.[1]?.credentials
    expect(submitted).toMatchObject({
      account_mode: 'ollama_credits',
      api_protocol: 'chat_completions',
      base_url: 'https://ollama-relay.internal/v1',
      monthly_credit_usd: 60,
      account_scheduling_threshold: null
    })
    wrapper.unmount()
  })

  it('loads, toggles, and clears openai_ignore_default_service_tier_downgrade on OpenAI API key accounts', async () => {
    const account = {
      ...buildAccount(),
      platform: 'openai',
      type: 'apikey',
      credentials: {
        api_key: 'sk-relay',
        base_url: 'http://127.0.0.1:8080/v1'
      },
      extra: {
        openai_ignore_default_service_tier_downgrade: true
      }
    } as any
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(account)

    const wrapper = mountModal(account)
    await flushPromises()
    const toggle = wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('true')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(false)

    await toggle.trigger('click')
    expect(toggle.attributes('aria-checked')).toBe('false')
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(true)

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty(
      'openai_ignore_default_service_tier_downgrade'
    )
    wrapper.unmount()
  })

  it('enables openai_ignore_default_service_tier_downgrade and hides toggle on OpenAI OAuth', async () => {
    const apiKeyAccount = {
      ...buildAccount(),
      platform: 'openai',
      type: 'apikey',
      credentials: {
        api_key: 'sk-relay',
        base_url: 'https://codex-relay.example.com/v1'
      },
      extra: {}
    } as any
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset()
    checkMixedChannelRiskMock.mockResolvedValue({ has_risk: false })
    updateAccountMock.mockResolvedValue(apiKeyAccount)

    const wrapper = mountModal(apiKeyAccount)
    await flushPromises()
    expect(
      wrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-custom-base-url-hint"]').exists()
    ).toBe(true)
    await wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').trigger('click')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()

    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(
      updateAccountMock.mock.calls[0]?.[1]?.extra?.openai_ignore_default_service_tier_downgrade
    ).toBe(true)
    wrapper.unmount()

    const oauthAccount = {
      ...buildAccount(),
      platform: 'openai',
      type: 'oauth',
      extra: {}
    } as any
    const oauthWrapper = mountModal(oauthAccount)
    await flushPromises()
    expect(
      oauthWrapper.find('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').exists()
    ).toBe(false)
    oauthWrapper.unmount()
  })

  it('切回官方地址时停用并清除中转档位设置', async () => {
    const account = {
      ...buildAccount(),
      platform: 'openai' as const,
      type: 'apikey' as const,
      credentials: { api_key: 'sk-test', base_url: 'https://relay.example/v1' },
      extra: { openai_ignore_default_service_tier_downgrade: true }
    }
    updateAccountMock.mockReset().mockResolvedValue(account)
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
    const wrapper = mountModal(account)
    await flushPromises()
    const toggle = wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]')
    expect(toggle.attributes('aria-checked')).toBe('true')
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://api.openai.com/v1')
    expect(toggle.attributes('disabled')).toBeDefined()
    expect(toggle.attributes('aria-checked')).toBe('false')
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://another-relay.example/v1')
    expect(toggle.attributes('disabled')).toBeUndefined()
    expect(toggle.attributes('aria-checked')).toBe('false')
    await wrapper.get('input[placeholder="https://api.openai.com"]').setValue('https://api.openai.com/v1')
    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    expect(updateAccountMock.mock.calls[0]?.[1]?.extra).not.toHaveProperty(
      'openai_ignore_default_service_tier_downgrade'
    )
    wrapper.unmount()
  })

  it('resyncs openai_ignore_default_service_tier_downgrade when switching account prop while mounted', async () => {
    const enabledAccount = {
      ...buildAccount(),
      id: 101,
      platform: 'openai',
      type: 'apikey',
      credentials: { api_key: 'sk-1', base_url: 'http://127.0.0.1:8080/v1' },
      extra: { openai_ignore_default_service_tier_downgrade: true }
    } as any
    const disabledAccount = {
      ...buildAccount(),
      id: 102,
      platform: 'openai',
      type: 'apikey',
      credentials: { api_key: 'sk-2', base_url: 'https://api.openai.com' },
      extra: {}
    } as any

    const wrapper = mountModal(enabledAccount)
    await flushPromises()
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('true')

    await wrapper.setProps({ account: disabledAccount })
    await flushPromises()
    expect(
      wrapper.get('[data-testid="openai-ignore-default-service-tier-downgrade-toggle"]').attributes('aria-checked')
    ).toBe('false')
    wrapper.unmount()
  })
})

describe('EditAccountModal typesafe regressions', () => {
  beforeEach(() => {
    resetPlatformCatalog()
    authIsSimpleMode.value = true
    updateAccountMock.mockReset()
    checkMixedChannelRiskMock.mockReset().mockResolvedValue({ has_risk: false })
  })

  it('loads extra.allowed_models whitelist for typesafe accounts', async () => {
    const account = {
      ...buildAccount(),
      platform: 'typesafe',
      type: 'apikey',
      credentials: {
        api_key: 'ts-secret',
        base_url: 'https://api.typesafe.ai'
      },
      extra: {
        allowed_models: ['jev-1.16.0', 'clef-2']
      }
    } as any
    updateAccountMock.mockResolvedValue(account)
    const wrapper = mountModal(account)
    await flushPromises()

    expect(wrapper.get('[data-testid="model-whitelist-value"]').text()).toBe('jev-1.16.0,clef-2')

    await wrapper.get('form#edit-account-form').trigger('submit.prevent')
    await flushPromises()
    expect(updateAccountMock).toHaveBeenCalledTimes(1)
    const payload = updateAccountMock.mock.calls[0]?.[1]
    const submitted = payload?.credentials
    expect(submitted).toMatchObject({
      base_url: 'https://api.typesafe.ai',
      model_mapping: {
        'jev-1.16.0': 'jev-1.16.0',
        'clef-2': 'clef-2'
      }
    })
    expect(payload?.extra?.allowed_models).toBeUndefined()
    wrapper.unmount()
  })
})
