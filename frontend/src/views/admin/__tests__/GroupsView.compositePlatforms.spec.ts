import { afterEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent, h } from 'vue'
import type { AdminGroup } from '@/types'
import GroupsView from '../GroupsView.vue'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'

describe('GroupsView Composite route options', () => {
  it('offers Kimi, Zhipu GLM, and DeepSeek as route targets', () => {
    expect(CONCRETE_PLATFORM_OPTIONS.map((option) => option.value)).toEqual(
      expect.arrayContaining(['kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go'])
    )
  })
})

const { authState, listGroups, updateGroup } = vi.hoisted(() => ({
  authState: { isSimpleMode: false },
  listGroups: vi.fn(),
  updateGroup: vi.fn(),
}))

vi.mock('@/stores/auth', () => ({ useAuthStore: () => authState }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn(), showSuccess: vi.fn() }) }))
vi.mock('@/stores/onboarding', () => ({
  useOnboardingStore: () => ({ isCurrentStep: () => false, nextStep: vi.fn() }),
}))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key }),
}))
vi.mock('@/api/admin', () => ({
  adminAPI: {
    usage: { getCacheHitRate: vi.fn().mockResolvedValue({ items: [] }) },
    groups: {
      list: listGroups,
      listAllForDisplay: vi.fn().mockResolvedValue([]),
      getAll: vi.fn().mockResolvedValue([]),
      getModelAllowlistCandidates: vi.fn().mockResolvedValue([]),
      getUsageSummary: vi.fn().mockResolvedValue([]),
      getCapacitySummary: vi.fn().mockResolvedValue([]),
      getLiveCapability: vi.fn().mockResolvedValue({}),
      update: updateGroup,
    },
    accounts: { list: vi.fn().mockResolvedValue({ items: [] }) },
  },
}))

const setGroupList = (group: AdminGroup) => {
  listGroups.mockResolvedValue({ items: [group], total: 1, page: 1, page_size: 20, pages: 1 })
}
const validatingField = defineComponent({
  setup(_, { expose }) {
    expose({ validate: () => true, resetValidation: () => undefined })
    return () => h('div')
  },
})
const pricingCard = defineComponent({
  name: 'PricingEntryCard',
  props: ['entry', 'platform'],
  emits: ['update', 'remove'],
  template: '<div />',
})
const mountView = () => mount(GroupsView, {
  global: {
    stubs: {
      AppLayout: { template: '<main><slot /></main>' },
      TablePageLayout: { template: '<div><slot name="table" /></div>' },
      DataTable: { props: ['data'], template: '<div v-if="data.length"><slot name="cell-actions" :row="data[0]" /></div>' },
      BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /><slot name="footer" /></div>' },
      Select: {
        props: ['modelValue', 'options', 'disabled'],
        emits: ['update:modelValue'],
        template: `<select :disabled="disabled" :value="modelValue" @change="$emit('update:modelValue', $event.target.value)"><option v-for="option in options" :key="String(option.value)" :value="option.value">{{ option.label }}</option></select>`,
      },
      ReasoningEffortPolicyFields: validatingField,
      CodexManifestAccountsField: validatingField,
      PricingEntryCard: pricingCard,
      Pagination: true,
      ConfirmDialog: true,
      EmptyState: true,
      PlatformIcon: true,
      RouterLink: true,
      Icon: true,
      GroupRateMultipliersModal: true,
      GroupRPMOverridesModal: true,
      VueDraggable: true,
    },
  },
})

async function editGroup(wrapper: ReturnType<typeof mountView>) {
  const button = wrapper.findAll('button').find(item => item.text().includes('common.edit'))
  expect(button).toBeTruthy()
  await button!.trigger('click')
  await flushPromises()
}

async function openGroup(group: AdminGroup) {
  setGroupList(group)
  const wrapper = mountView()
  await flushPromises()
  await editGroup(wrapper)
  return wrapper
}

describe('GroupsView platform changes', () => {
  const allowlist = { enabled: true, models: ['fixture-speech'] }
  const price = {
    platform: 'openai',
    billing_mode: 'per_request',
    models: ['fixture-speech'],
    per_request_price: 0.138,
    intervals: [],
  }
  const group = {
    id: 42,
    name: 'Fixture media group',
    platform: 'openai',
    subscription_type: 'standard',
    status: 'active',
    rate_multiplier: 1,
    is_exclusive: false,
    claude_code_only: false,
    model_routing_enabled: false,
    mcp_xml_inject: true,
    model_allowlist: allowlist,
    model_pricing: [price],
    require_oauth_only: true,
    require_privacy_set: true,
  } as AdminGroup

  afterEach(() => {
    authState.isSimpleMode = false
    vi.clearAllMocks()
    localStorage.clear()
  })

  it('preserves restrictions and card platforms through two separate saves', async () => {
    const wrapper = await openGroup(group)
    const platform = () => wrapper.get<HTMLSelectElement>('select[data-tour="group-form-platform"]')
    expect(platform().findAll('option').map(option => option.element.value)).toEqual(['openai', 'composite'])
    expect(platform().element.disabled).toBe(false)
    expect(wrapper.text()).toContain('admin.groups.platformSwitchHint')
    await platform().setValue('composite')
    const addCard = wrapper.findAll('button').find(button => button.text().includes('admin.groups.modelPricing.add'))
    await addCard!.trigger('click')
    const newCard = wrapper.findAllComponents(pricingCard).at(-1)!
    newCard.vm.$emit('update', { ...newCard.props('entry'), models: ['new-model'] })
    const switchedGroup = {
      ...group,
      platform: 'composite',
      model_pricing: [price, { ...price, platform: 'composite', models: ['new-model'] }],
    } as AdminGroup
    updateGroup.mockResolvedValueOnce(switchedGroup)
    setGroupList(switchedGroup)
    await wrapper.get('#edit-group-form').trigger('submit')
    await flushPromises()
    expect(updateGroup).toHaveBeenNthCalledWith(1, group.id, expect.objectContaining({
      platform: 'composite',
      require_oauth_only: true,
      require_privacy_set: true,
      model_allowlist: allowlist,
      model_pricing: [expect.objectContaining(price), expect.objectContaining({
        models: ['new-model'], platform: 'composite',
      })],
    }))

    await editGroup(wrapper)
    await platform().setValue('openai')
    setGroupList(group)
    updateGroup.mockResolvedValueOnce(group)
    await wrapper.get('#edit-group-form').trigger('submit')
    await flushPromises()
    expect(updateGroup).toHaveBeenNthCalledWith(2, group.id, expect.objectContaining({
      platform: 'openai',
      require_oauth_only: true,
      require_privacy_set: true,
      model_allowlist: allowlist,
      model_pricing: [expect.objectContaining(price), expect.objectContaining({
        models: ['new-model'], platform: 'composite',
      })],
    }))
    wrapper.unmount()
  })

  it.each([
    ['grok', false],
    ['openai', true],
  ] as const)('keeps %s locked when simple mode is %s', async (platform, simpleMode) => {
    authState.isSimpleMode = simpleMode
    const wrapper = await openGroup({ ...group, platform })
    expect(wrapper.get<HTMLSelectElement>('select[data-tour="group-form-platform"]').element.disabled).toBe(true)
    expect(wrapper.text()).toContain('admin.groups.platformNotEditable')
    wrapper.unmount()
  })
})
