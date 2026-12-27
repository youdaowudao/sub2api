import { mount, flushPromises } from '@vue/test-utils'
import { expect, it, vi, beforeEach } from 'vitest'
import { getPartnerGroups, savePartnerGroups, type PartnerGroupRow } from '@/api/partner'
import PartnerGroups from '../components/PartnerGroups.vue'

vi.mock('@/api/partner', () => ({ getPartnerGroups: vi.fn(), savePartnerGroups: vi.fn() }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const row: PartnerGroupRow = {
  group_id: 5, display_name: 'Basic', description: 'Text', enabled: true, mode: 'percent',
  amount: '0.2', purchase: '0.8', revision: 3, group_name: 'Wholesale A', position: 1,
  sale: '0.96', reference_rate: '0.8', profit: '16.67', minimum: '0.8', floor_applied: false
}
beforeEach(() => {
  vi.clearAllMocks()
  const legacyQuote = {
    groups: [row, { ...row, group_id: 7, group_name: 'Wholesale B' }], owner_fee: '0.016'
  }
  vi.mocked(getPartnerGroups).mockResolvedValue(legacyQuote)
})

function render() {
  return mount(PartnerGroups, {
    global: { stubs: { Toggle: true, BaseDialog: {
      props: ['show'], template: '<div v-if="show" role="dialog"><slot /><footer><slot name="footer" /></footer></div>'
    } } }
  })
}

it('confirms the changed rows with the old quote and saves only the edits', async () => {
  const wrapper = render()
  try {
    await flushPromises()
    const first = wrapper.get('article')
    expect(first.text()).toContain('0.96')
    expect(first.text()).toContain('16.67')
    await first.get('select').setValue('fixed')
    await first.get('input[inputmode="decimal"]').setValue('0.1')
    await wrapper.get('form').trigger('submit')
    expect(savePartnerGroups).not.toHaveBeenCalled()
    const dialog = wrapper.get('[role=dialog]')
    expect(dialog.text()).toContain('0.96')
    expect(dialog.text()).toContain('0.9')
    expect(dialog.text()).not.toContain('Wholesale B')
    vi.mocked(savePartnerGroups).mockResolvedValue([{ ...row, mode: 'fixed', amount: '0.1', sale: '0.9', revision: 4 }])
    await dialog.get('footer button:last-child').trigger('click')
    await flushPromises()
    expect(savePartnerGroups).toHaveBeenCalledWith([{
      group_id: 5, display_name: 'Basic', description: 'Text', position: 1, enabled: true,
      mode: 'fixed', amount: '0.1', purchase: '0.8', revision: 3
    }])
    expect(wrapper.find('[role=dialog]').exists()).toBe(false)
    expect(wrapper.get('article').text()).toContain('0.9')
    expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeDefined()
    expect(getPartnerGroups).toHaveBeenCalledTimes(1)
  } finally {
    wrapper.unmount()
  }
})

it('rejects a price below the floor and retains a valid draft if the supplier changed the price', async () => {
  const wrapper = render()
  try {
    await flushPromises()
    const group = wrapper.get('article')
    await group.get('select').setValue('manual')
    const field = group.get('input[inputmode="decimal"]')
    await field.setValue('0.799')
    expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeDefined()
    expect(group.text()).toContain('partner.groupPricing.below')
    await field.setValue('1.25')
    expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    vi.mocked(savePartnerGroups).mockRejectedValueOnce(new Error('stale'))
    await wrapper.get('footer button:last-child').trigger('click')
    await flushPromises()
    expect(wrapper.get('[role=alert]').text()).toContain('partner.groupPricing.conflict')
    expect((field.element as HTMLInputElement).value).toEqual('1.25')
    expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeUndefined()
  } finally {
    wrapper.unmount()
  }
})

it('shows the tracked manual rate and lets the owner restore the original number', async () => {
  const manual = { ...row, mode: 'manual' as const, amount: '1.2', reference_rate: '0.8', purchase: '1', minimum: '1', sale: '1.5' }
  vi.mocked(getPartnerGroups).mockResolvedValueOnce({ groups: [manual] })
  const wrapper = render()
  try {
    await flushPromises()
    const input = wrapper.get('article input[inputmode="decimal"]')
    expect((input.element as HTMLInputElement).value).toBe('1.5')
    expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeDefined()
    await input.setValue('1.2')
    expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    const modal = wrapper.get('[role=dialog]')
    expect(modal.text()).toContain('1.5')
    expect(modal.text()).toContain('1.2')
    vi.mocked(savePartnerGroups).mockResolvedValue([{ ...manual, reference_rate: '1', sale: '1.2', revision: 4 }])
    await modal.get('footer button:last-child').trigger('click')
    await flushPromises()
    expect(savePartnerGroups).toHaveBeenCalledWith([expect.objectContaining({ mode: 'manual', amount: '1.2', purchase: '1' })])
    expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeDefined()
  } finally {
    wrapper.unmount()
  }
})

it('shows the sole fallback without editing the stored choice, then lets the owner assign both purposes', async () => {
  vi.mocked(getPartnerGroups).mockResolvedValueOnce({
    groups: [
      { ...row, platform: 'openai', allow_image_generation: true },
      { ...row, platform: 'openai', group_id: 7, display_name: 'Retired', enabled: false }
    ], assistant_groups: { codex: 7 }
  })
  const wrapper = render()
  await flushPromises()
  expect(wrapper.get('[data-testid="effective-codex"]').text()).toContain('Basic')
  expect(wrapper.get('[data-testid="effective-image"]').text()).toContain('Basic')
  expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeDefined()
  await wrapper.get('[data-testid="assign-codex"]').setValue('5')
  await wrapper.get('[data-testid="assign-image"]').setValue('5')
  expect(wrapper.get('button[type=submit]').attributes('disabled')).toBeUndefined()
  expect(savePartnerGroups).not.toHaveBeenCalled()
  wrapper.unmount()
})

it('uses the independent image price and previews a replacement even when only visibility changes', async () => {
  const dual = { ...row, platform: 'openai', allow_image_generation: true,
    image_rate_independent: true, image_rate_multiplier: 2 }
  vi.mocked(getPartnerGroups).mockResolvedValueOnce({
    groups: [dual, { ...dual, group_id: 7, display_name: 'Second', image_rate_multiplier: 1 }],
    assistant_groups: { codex: 5 }
  })
  const view = render()
  try {
    await flushPromises()
    expect(view.get('[data-testid="assign-image"]').text()).toContain('Basic · ×2.4')
    expect(view.get('[data-testid="effective-image"]').text()).toContain('Basic ×2.4')
    await view.get('article input[type="number"]').setValue('2')
    await view.get('[data-testid="assign-codex"]').setValue('0')
    expect(view.get('[data-testid="effective-codex"]').text()).toContain('Second')
    await view.get('[data-testid="assign-codex"]').setValue('5')
    view.findAllComponents({ name: 'Toggle' })[0].vm.$emit('update:modelValue', false)
    await view.get('form').trigger('submit')
    const items = view.findAll('[role=dialog] li').map(item => item.text())
    expect(items.some(item => item.includes('Codex') && item.includes('Basic') && item.includes('Second'))).toBe(true)
    expect(items.some(item => item.includes('Basic ×2.4') && item.includes('Second ×1.2'))).toBe(true)
  } finally {
    view.unmount()
  }
})

it('retains unchanged rows in the next preview after saving targets alone', async () => {
  const base = { ...row, platform: 'openai', allow_image_generation: true }
  vi.mocked(getPartnerGroups).mockResolvedValueOnce({
    groups: [base, { ...base, group_id: 7, display_name: 'Reserve', position: 2 }],
    assistant_groups: {}
  })
  vi.mocked(savePartnerGroups).mockResolvedValueOnce([])
  const view = render()
  try {
    await flushPromises()
    await view.get('[data-testid="assign-codex"]').setValue('5')
    await view.get('form').trigger('submit')
    await view.get('[role=dialog] footer button:last-child').trigger('click')
    await flushPromises()
    expect(savePartnerGroups).toHaveBeenCalledWith([], expect.objectContaining({ next: expect.objectContaining({ codex: 5 }) }))
    await view.get('[data-testid="assign-image"]').setValue('7')
    await view.get('form').trigger('submit')
    const changes = view.findAll('[role=dialog] li')
    expect(changes).toHaveLength(1)
    expect(changes[0].text()).toContain('Basic')
    expect(changes[0].text()).toContain('Reserve')
    expect(changes[0].text()).not.toContain('Codex')
  } finally {
    view.unmount()
  }
})
