import { defineComponent } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import GroupDeletionDialog from '@/components/admin/group/GroupDeletionDialog.vue'
import type { AdminGroup, AdminGroupOption } from '@/types'
import type { GroupDeletionPreview } from '@/api/admin/groups'

const mocks = vi.hoisted(() => ({ preview: vi.fn(), delete: vi.fn(), showSuccess: vi.fn(), showError: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { groups: { getDeletionPreview: mocks.preview, delete: mocks.delete } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: mocks.showSuccess, showError: mocks.showError }) }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => params ? `${key} ${JSON.stringify(params)}` : key }) }))
const group = (id = 1) => ({ id, name: `Group ${id}`, platform: 'openai', subscription_type: 'standard' } as AdminGroup)
const target = (id = 2, platform: AdminGroupOption['platform'] = 'anthropic') => ({ id, name: `Target ${id}`, platform, status: 'active', sort_order: id, rate_multiplier: 0.8 } as AdminGroupOption)
const preview = (count = 5, targets = [target()], supported = true): GroupDeletionPreview => ({ bound_key_count: count, migration_supported: supported, targets })
function deferred<T>() {
  let resolve!: (v: T) => void
  let reject!: (err: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}
const SelectStub = defineComponent({
  props: ['modelValue', 'options', 'disabled'], emits: ['update:modelValue'],
  template: '<select :value="modelValue ?? \'\'" :disabled="disabled" @change="$emit(\'update:modelValue\', $event.target.value ? Number($event.target.value) : null)"><option value="">Choose</option><option v-for="o in options" :key="o.value" :value="o.value">{{ o.label }}</option></select>'
})
function open(id = 1, simpleMode = false) {
  return mount(GroupDeletionDialog, { props: { group: group(id), simpleMode }, global: { stubs: {
    BaseDialog: { template: '<section><slot/><slot name="footer"/></section>' }, Select: SelectStub, GroupOptionItem: true
  } } })
}
const disabled = (wrapper: ReturnType<typeof open>) => wrapper.get('[data-testid="deletion-confirm"]').attributes('disabled') !== undefined
const confirm = (wrapper: ReturnType<typeof open>) => wrapper.get('[data-testid="deletion-confirm"]').trigger('click')
const choose = (wrapper: ReturnType<typeof open>, id: number) => wrapper.get('[data-testid="deletion-target"]').setValue(String(id))
const noMigration = (wrapper: ReturnType<typeof open>) => wrapper.get('[data-testid="deletion-without-migration"]').setValue(true)

beforeEach(() => {
  vi.resetAllMocks()
  mocks.delete.mockResolvedValue({ message: 'ok', migrated_keys: 5 })
})

describe('group deletion and migration dialog', () => {
  it('requires a target, permits another platform, and submits once with actual migrated count', async () => {
    const p = deferred<GroupDeletionPreview>()
    const submission = deferred<{ message: string; migrated_keys: number }>()
    mocks.preview.mockReturnValue(p.promise)
    mocks.delete.mockReturnValue(submission.promise)
    const wrapper = open()
    expect(wrapper.find('[data-testid="deletion-loading"]').exists()).toBe(true)
    expect(disabled(wrapper)).toBe(true)
    p.resolve(preview(52)); await flushPromises()
    expect(wrapper.get('[data-testid="deletion-bound-count"]').text()).toContain('52')
    expect((wrapper.get('[data-testid="deletion-migrate"]').element as HTMLInputElement).checked).toBe(true)
    expect(disabled(wrapper)).toBe(true)
    expect(wrapper.get('[data-testid="deletion-target"]').text()).toContain('Target 2')
    expect(wrapper.get('[data-testid="deletion-target"]').text()).toContain('0.8×')
    await choose(wrapper, 2)
    expect(disabled(wrapper)).toBe(false)
    await confirm(wrapper); await confirm(wrapper)
    expect(mocks.delete).toHaveBeenCalledTimes(1)
    expect(mocks.delete).toHaveBeenCalledWith(1, { mode: 'migrate', target_group_id: 2 })
    expect(wrapper.get('[data-testid="deletion-cancel"]').attributes('disabled')).toBeDefined()
    submission.resolve({ message: 'ok', migrated_keys: 48 }); await flushPromises()
    expect(mocks.showSuccess).toHaveBeenCalledWith(expect.stringContaining('48'))
    expect(wrapper.emitted('deleted')).toHaveLength(1)
    wrapper.unmount()
  })

  it('never treats preview failure as zero; retry and delete an empty group', async () => {
    mocks.preview.mockRejectedValueOnce({ status: 500 }).mockResolvedValueOnce(preview(0, []))
    const wrapper = open(); await flushPromises()
    expect(wrapper.find('[data-testid="deletion-preview-error"]').exists()).toBe(true)
    expect(disabled(wrapper)).toBe(true)
    await wrapper.get('[data-testid="deletion-retry"]').trigger('click'); await flushPromises()
    expect(wrapper.get('[data-testid="deletion-bound-count"]').text()).toContain('deletion.empty')
    expect(wrapper.find('[data-testid="deletion-target"]').exists()).toBe(false)
    await confirm(wrapper); await flushPromises()
    expect(mocks.delete).toHaveBeenCalledWith(1, { mode: 'empty' })
    wrapper.unmount()
  })

  it('shows explicit no-migration consequences; ordinary failure keeps choice', async () => {
    mocks.preview.mockResolvedValue(preview())
    mocks.delete.mockRejectedValueOnce({ status: 409, reason: 'GROUP_NOT_EMPTY' })
    const wrapper = open(); await flushPromises()
    await noMigration(wrapper)
    expect(wrapper.find('[data-testid="deletion-no-migration-warning"]').exists()).toBe(true)
    await confirm(wrapper); await flushPromises()
    expect(mocks.delete).toHaveBeenCalledWith(1, { mode: 'without_migration' })
    expect(wrapper.get('[data-testid="deletion-submit-error"]').text()).toContain('GROUP_NOT_EMPTY')
    expect(mocks.preview).toHaveBeenCalledTimes(1)
    expect((wrapper.get('[data-testid="deletion-without-migration"]').element as HTMLInputElement).checked).toBe(true)
    expect(disabled(wrapper)).toBe(false)
    expect(mocks.showSuccess).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('rechecks a stale target and does not automatically choose another group', async () => {
    mocks.preview.mockResolvedValueOnce(preview()).mockResolvedValueOnce(preview(5, [target(3)]))
    mocks.delete.mockRejectedValueOnce({ status: 400, reason: 'GROUP_NOT_ACTIVE' })
    const wrapper = open(); await flushPromises(); await choose(wrapper, 2)
    await confirm(wrapper); await flushPromises()
    expect(mocks.preview).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid="deletion-submit-error"]').text()).toContain('GROUP_NOT_ACTIVE')
    expect(disabled(wrapper)).toBe(true)
    expect(wrapper.get('[data-testid="deletion-target"]').text()).toContain('Target 3')
    expect(mocks.delete).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('requires a fresh choice if a zero-key group acquires bindings', async () => {
    mocks.preview.mockResolvedValueOnce(preview(0, [])).mockResolvedValueOnce(preview(1))
    mocks.delete.mockRejectedValueOnce({ status: 409, reason: 'GROUP_HAS_BOUND_KEYS' })
    const wrapper = open(); await flushPromises(); await confirm(wrapper); await flushPromises()
    expect(mocks.preview).toHaveBeenCalledTimes(2)
    expect(wrapper.get('[data-testid="deletion-bound-count"]').text()).toContain('1')
    expect(disabled(wrapper)).toBe(true)
    expect(mocks.showSuccess).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('uses current preview for subscription warning even with zero keys; simple mode hides rates', async () => {
    mocks.preview.mockResolvedValueOnce(preview(0, [], false)).mockResolvedValueOnce(preview(4, [], false)).mockResolvedValueOnce(preview(4))
    const empty = open(); await flushPromises()
    expect(empty.find('[data-testid="deletion-subscription-warning"]').exists()).toBe(true)
    expect(disabled(empty)).toBe(false)
    empty.unmount()
    const sub = open(); await flushPromises()
    expect(sub.find('[data-testid="deletion-migrate"]').exists()).toBe(false)
    expect(sub.find('[data-testid="deletion-no-migration-warning"]').exists()).toBe(true)
    await confirm(sub); await flushPromises()
    expect(mocks.delete).toHaveBeenLastCalledWith(1, { mode: 'without_migration' })
    sub.unmount()
    const simple = open(1, true); await flushPromises()
    expect(simple.get('[data-testid="deletion-target"]').text()).not.toContain('0.8×')
    simple.unmount()
  })

  it.each([0, 503])('does not retry an uncertain submission (status %s)', async (status) => {
    mocks.preview.mockResolvedValue(preview(0, []))
    mocks.delete.mockRejectedValueOnce({ status })
    const wrapper = open(); await flushPromises(); await confirm(wrapper); await flushPromises()
    expect(wrapper.find('[data-testid="deletion-confirm"]').exists()).toBe(false)
    expect(wrapper.get('[data-testid="deletion-submit-error"]').text()).toContain('deletion.uncertain')
    expect(mocks.showSuccess).not.toHaveBeenCalled()
    await wrapper.get('[data-testid="deletion-refresh"]').trigger('click')
    expect(wrapper.emitted('refresh')).toHaveLength(1)
    expect(mocks.delete).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('refreshes the list even when closing an uncertain dialog', async () => {
    mocks.preview.mockResolvedValue(preview(0, []))
    mocks.delete.mockRejectedValueOnce({ status: 0 })
    const wrapper = open(); await flushPromises(); await confirm(wrapper); await flushPromises()
    await wrapper.get('[data-testid="deletion-cancel"]').trigger('click')
    expect(wrapper.emitted('refresh')).toHaveLength(1)
    expect(wrapper.emitted('close')).toBeUndefined()
    wrapper.unmount()
  })

  it('refreshes a stale source row when the deletion preview reports the group is gone', async () => {
    mocks.preview.mockRejectedValueOnce({ status: 404, reason: 'GROUP_NOT_FOUND' })
    const wrapper = open(); await flushPromises()
    expect(mocks.showError).toHaveBeenCalledWith(expect.stringContaining('GROUP_NOT_FOUND'))
    expect(wrapper.emitted('refresh')).toHaveLength(1)
    expect(mocks.delete).not.toHaveBeenCalled()
    wrapper.unmount()
  })

  it('aborts closed preview and never applies a late result to another group', async () => {
    const old = deferred<GroupDeletionPreview>()
    mocks.preview.mockReturnValueOnce(old.promise).mockResolvedValueOnce(preview(0, []))
    const first = open(1)
    const signal = mocks.preview.mock.calls[0][1] as AbortSignal
    await first.get('[data-testid="deletion-cancel"]').trigger('click')
    expect(first.emitted('close')).toHaveLength(1)
    first.unmount(); expect(signal.aborted).toBe(true)
    const second = open(9); await flushPromises()
    old.resolve(preview(99)); await flushPromises()
    expect(second.get('[data-testid="deletion-bound-count"]').text()).toContain('deletion.empty')
    expect(second.text()).not.toContain('99')
    expect(mocks.preview.mock.calls[1][0]).toBe(9)
    second.unmount()
  })

  it('selects a cross-platform target using the real select and dialog', async () => {
    mocks.preview.mockResolvedValue(preview())
    const wrapper = mount(GroupDeletionDialog, { props: { group: group(), simpleMode: false }, global: { stubs: { Teleport: true } } })
    await flushPromises()
    await wrapper.get('#group-deletion-target').trigger('click')
    await flushPromises()
    const choice = wrapper.findAll('[role="option"]').find(option => option.text().includes('Target 2'))
    expect(choice).toBeDefined()
    await choice!.trigger('click')
    expect(disabled(wrapper)).toBe(false)
    await confirm(wrapper); await flushPromises()
    expect(mocks.delete).toHaveBeenCalledWith(1, { mode: 'migrate', target_group_id: 2 })
    wrapper.unmount()
  })

  it('shows no eligible targets without permitting migration', async () => {
    mocks.preview.mockResolvedValue(preview(5, []))
    const wrapper = open(); await flushPromises()
    expect(wrapper.text()).toContain('deletion.noTargets')
    expect(disabled(wrapper)).toBe(true)
    await noMigration(wrapper)
    expect(disabled(wrapper)).toBe(false)
    wrapper.unmount()
  })
})
