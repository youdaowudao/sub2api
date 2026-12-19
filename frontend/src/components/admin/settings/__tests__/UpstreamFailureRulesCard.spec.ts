import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, expect, it, vi } from 'vitest'
import UpstreamFailureRulesCard from '../UpstreamFailureRulesCard.vue'
import { getSettings, saveOpenAI403Policy, type UpstreamFailureRules, type SystemSettings } from '@/api/admin/settings'

vi.mock('@/api/admin/settings', () => ({ getSettings: vi.fn(), saveOpenAI403Policy: vi.fn() }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string, params: unknown) => key + JSON.stringify(params) }) }))
const current = { mode: 'escalate' as const, revision: 4, threshold: 3, window_minutes: 180, pause_minutes: 10 }
const rules: UpstreamFailureRules = {
  openai_403: current,
  model: { second_seconds: 10, later_seconds: 45, observe_minutes: 30 },
  proxy: { enabled: true, threshold: 4, window_seconds: 90, pause_seconds: 120, collapse_seconds: 3 },
  transport: { enabled: false, reachability_seconds: 30, proxy_auth_seconds: 600 },
  health: { enabled: true, failure_threshold: 1, window_minutes: 2, cooldown_minutes: 5, is_default: false },
}
const save = '[data-testid="save-refusal"]'
const reload = '[data-testid="reload-refusal"]'
const radio = 'input[value="temp_only"]'
const read = vi.mocked(getSettings)
const write = vi.mocked(saveOpenAI403Policy)
beforeEach(() => { vi.resetAllMocks() })

it('uses loaded values and saves only the selected mode with the current revision', async () => {
  const w = mount(UpstreamFailureRulesCard, { props: { rules } })
  expect(w.findAll('details')).toHaveLength(4)
  expect(w.get('[data-rule="proxy"]').text()).toContain('"threshold":4')
  expect(w.get('[data-rule="health"]').text()).toContain('"failure_threshold":1')
  expect(w.get('[data-rule="transport"]').text()).toContain('failureRules.disabled')
  expect(w.findAll('button').every(b => b.attributes('type') === 'button')).toBe(true)
  expect(w.get(save).attributes('disabled')).toBeDefined()
  await w.get(radio).setValue(true)
  await w.get('[data-rule="proxy"] summary').trigger('click')
  expect(read).not.toHaveBeenCalled()
  expect(write).not.toHaveBeenCalled()
  write.mockResolvedValueOnce({ ...current, mode: 'temp_only', revision: 5 })
  await w.get(save).trigger('click')
  await flushPromises()
  expect(write).toHaveBeenCalledWith('temp_only', 4)
  expect(w.get(save).attributes('disabled')).toBeDefined()
  await w.get('input[value="escalate"]').setValue(true)
  expect(w.text()).toContain('failureRules.previous')
  await w.get('button.btn-secondary').trigger('click')
  expect(w.get(save).attributes('disabled')).toBeDefined()
  expect(read).not.toHaveBeenCalled()
})

it.each([409, 503])('blocks overwrites after %i until reread and confirmation', async status => {
  const w = mount(UpstreamFailureRulesCard, { props: { rules } })
  write.mockRejectedValueOnce({ status })
  await w.get(radio).setValue(true)
  await w.get(save).trigger('click')
  await flushPromises()
  expect(w.text()).toContain(status === 409 ? 'failureRules.conflict' : 'failureRules.unknown')
  expect(read).not.toHaveBeenCalled()
  expect(w.get(save).attributes('disabled')).toBeDefined()
  read.mockRejectedValueOnce(new Error('failed')).mockResolvedValueOnce({
    upstream_failure_rules: { ...rules, openai_403: { ...current, revision: 6 } },
  } as SystemSettings)
  await w.get(reload).trigger('click')
  await flushPromises()
  expect(w.text()).toContain('failureRules.reloadFailed')
  expect(w.get(save).attributes('disabled')).toBeDefined()
  await w.get(reload).trigger('click')
  await flushPromises()
  expect((w.get(radio).element as HTMLInputElement).checked).toBe(true)
  expect(w.get(save).attributes('disabled')).toBeDefined()
  await w.get('[data-testid="confirm-refusal"]').trigger('click')
  write.mockResolvedValueOnce({ ...current, mode: 'temp_only', revision: 7 })
  await w.get(save).trigger('click')
  await flushPromises()
  expect(write).toHaveBeenLastCalledWith('temp_only', 6)
  expect(read).toHaveBeenCalledTimes(2)
  expect(w.text()).toContain('failureRules.saved')
})

it('does not invent defaults or submit a missing or invalid policy', async () => {
  const w = mount(UpstreamFailureRulesCard)
  expect(w.find(save).exists()).toBe(false)
  await w.setProps({ rules: { ...rules, openai_403: { ...current, revision: -1 }, health: null } })
  expect(w.find(save).exists()).toBe(false)
  expect(w.text()).toContain('failureRules.invalidHealth')
  expect(read).not.toHaveBeenCalled()
  expect(write).not.toHaveBeenCalled()
})

it('locates the conversation charged-failure setting without reading or saving settings', async () => {
  const target = document.createElement('div')
  target.id = 'rule-charged-failure'
  target.tabIndex = -1
  target.scrollIntoView = vi.fn()
  document.body.append(target)
  const w = mount(UpstreamFailureRulesCard, { props: { rules } })
  try {
    await w.get('[data-rule-target="charged-failure"]').trigger('click')
    expect(document.activeElement).toBe(target)
    expect(target.scrollIntoView).toHaveBeenCalledOnce()
    expect(read).not.toHaveBeenCalled()
    expect(write).not.toHaveBeenCalled()
  } finally {
    w.unmount()
    target.remove()
  }
})
