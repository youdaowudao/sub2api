import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import AutoUpstreamCooldownCard from '../AutoUpstreamCooldownCard.vue'
import { getSettings, saveAutoUpstreamCooldown, type AutoUpstreamCooldownView, type SystemSettings } from '@/api/admin/settings'

vi.mock('@/api/admin/settings', () => ({ getSettings: vi.fn(), saveAutoUpstreamCooldown: vi.fn() }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

it('retains the draft when a reload races a save and confirms the later revision', async () => {
  const defaults = { enabled: false, failure_threshold: 5, window_seconds: 120, cooldown_seconds: 60 }
  const view: AutoUpstreamCooldownView = {
    preset: defaults,
    current: { ...defaults, effective_at: '2026-12-10T00:00:00Z', revision: 1 },
    ranges: { failure_threshold: { min: 2, max: 20 }, window_seconds: { min: 30, max: 300 }, cooldown_seconds: { min: 15, max: 120 } },
  }
  const saved = { ...view.current, failure_threshold: 8, revision: 2 }
  vi.mocked(saveAutoUpstreamCooldown).mockRejectedValueOnce(new Error('network')).mockRejectedValueOnce({ status: 409 })
  vi.mocked(getSettings)
    .mockResolvedValueOnce({ auto_upstream_cooldown: view } as SystemSettings)
    .mockResolvedValueOnce({ auto_upstream_cooldown: { ...view, current: saved } } as SystemSettings)
  const saveAll = vi.fn()
  const outer = mount({
    components: { AutoUpstreamCooldownCard },
    setup: () => ({ view, saveAll }),
    template: '<form @submit.prevent="saveAll"><AutoUpstreamCooldownCard :settings="view" /></form>',
  })
  const wrapper = outer.getComponent(AutoUpstreamCooldownCard)
  await wrapper.findAll('input')[0].setValue(8)
  await wrapper.get('button.btn-primary').trigger('click')
  await flushPromises()
  expect(saveAutoUpstreamCooldown).toHaveBeenLastCalledWith({ ...defaults, failure_threshold: 8 }, 1)
  await wrapper.findAll('button').at(-1)!.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('admin.settings.autoCooldown.unconfirmed')
  await wrapper.get('button.btn-primary').trigger('click')
  await flushPromises()
  expect(saveAutoUpstreamCooldown).toHaveBeenLastCalledWith({ ...defaults, failure_threshold: 8 }, 1)
  await wrapper.findAll('button').at(-1)!.trigger('click')
  await flushPromises()
  expect(wrapper.text()).toContain('admin.settings.autoCooldown.confirmed')
  expect((wrapper.findAll('input')[0].element as HTMLInputElement).value).toBe('8')
  expect(saveAll).not.toHaveBeenCalled()
  vi.mocked(saveAutoUpstreamCooldown).mockClear()
  const pauseInput = wrapper.findAll('input')[2]
  await pauseInput.setValue(121)
  await wrapper.get('button.btn-primary').trigger('click')
  expect(pauseInput.attributes('aria-invalid')).toBe('true')
  expect(wrapper.get('[role="alert"]').text()).toBe('admin.settings.autoCooldown.invalidField')
  expect(saveAutoUpstreamCooldown).not.toHaveBeenCalled()
})
