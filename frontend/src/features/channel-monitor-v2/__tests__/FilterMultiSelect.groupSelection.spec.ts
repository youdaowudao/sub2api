import { flushPromises, mount } from '@vue/test-utils'
import { afterEach, describe, expect, it, vi } from 'vitest'
import FilterMultiSelect from '../FilterMultiSelect.vue'

vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } }),
}))
let wrapper: ReturnType<typeof mount> | undefined
afterEach(() => { wrapper?.unmount(); document.body.innerHTML = '' })

describe('group multi-select original values', () => {
  it('preserves long option names, values, count and clear behavior', async () => {
    const label = 'Gemini 分组【缓存率70–80%】' + 'UnbrokenName'.repeat(10)
    wrapper = mount(FilterMultiSelect, {
      props: {
        label: 'Group', allLabel: 'All groups', expandGroups: true, compact: true,
        modelValue: [], options: [{ value: 'group:11', label, count: 7 }],
      },
      attachTo: document.body,
    })
    await wrapper.get('button').trigger('click')
    await flushPromises()
    const option = document.querySelector<HTMLElement>('[role="option"]')!
    expect(option.textContent).toContain(label)
    expect(option.querySelector('small')?.textContent).toBe('7')
    option.click()
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')).toEqual([[['group:11']]])
    await wrapper.setProps({ modelValue: ['group:11'] })
    document.querySelector<HTMLElement>('.select-option-group')!.click()
    await flushPromises()
    expect(wrapper.emitted('update:modelValue')?.at(-1)).toEqual([[]])
  })
})
