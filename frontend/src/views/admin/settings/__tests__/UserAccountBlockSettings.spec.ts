import { defineComponent, ref } from 'vue'
import { createI18n } from 'vue-i18n'
import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import UserAccountBlockSettings from '../UserAccountBlockSettings.vue'
import Select from '@/components/common/Select.vue'
import type { UserAccountBlockItem } from '@/api/admin/settings'
import { formatDateTime } from '@/utils/format'
import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'

const mock = vi.hoisted(() => {
  vi.stubGlobal('__INTLIFY_JIT_COMPILATION__', true)
  return { list: vi.fn(), remove: vi.fn(), create: vi.fn(), success: vi.fn(), error: vi.fn() }
})

vi.mock('@/api/admin/settings', () => ({
  listUserAccountBlocks: mock.list,
  deleteUserAccountBlock: mock.remove,
  createUserAccountBlock: mock.create,
}))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: mock.success, showError: mock.error }) }))

const entry: UserAccountBlockItem = {
  user_id: 17, account_id: 9, created_at: '2026-11-24T01:00:00Z', expires_at: '2026-11-24T07:00:00Z',
}
const wrappers: VueWrapper[] = []

function mountCard(locale = 'zh', visible = true) {
  const duration = ref(12)
  const savedDuration = ref(12)
  const saving = ref(false)
  const loadFailed = ref(false)
  const active = ref(visible)
  const submit = vi.fn()
  const component = defineComponent({
    components: { UserAccountBlockSettings },
    setup: () => ({ duration, savedDuration, saving, loadFailed, active, submit }),
    template: '<form @submit.prevent="submit"><UserAccountBlockSettings v-model="duration" :active="active" :saved-duration="savedDuration" :saving="saving" :load-failed="loadFailed" /></form>',
  })
  const wrapper = mount(component, {
    attachTo: document.body,
    global: { plugins: [createI18n({ locale, legacy: false, messages: { zh, en } })] },
  })
  wrappers.push(wrapper)
  return { wrapper, duration, savedDuration, saving, loadFailed, active, submit }
}

function button(wrapper: VueWrapper, name: string) {
  const match = wrapper.findAll('button').find(node => node.text().trim() === name)
  if (!match) throw new Error(`Could not find button ${name}`)
  return match
}

async function enterIDs(wrapper: VueWrapper, userID: string, accountID: string) {
  await wrapper.get('#user-account-block-user-id').setValue(userID)
  await wrapper.get('#user-account-block-account-id').setValue(accountID)
}

describe('UserAccountBlockSettings', () => {
  beforeEach(() => { vi.resetAllMocks(); mock.list.mockResolvedValue([entry]); mock.remove.mockResolvedValue(undefined); mock.create.mockResolvedValue(entry) })
  afterEach(() => { wrappers.splice(0).forEach(wrapper => wrapper.unmount()) })
  afterAll(() => { vi.unstubAllGlobals() })

  it('loads the block list when the gateway tab opens', async () => {
    const { wrapper, active, duration } = mountCard('zh', false)
    expect(mock.list).not.toHaveBeenCalled()
    active.value = true
    await flushPromises()
    expect(mock.list).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('用户账号屏蔽')
    expect(wrapper.text()).toContain('#17')
    expect(wrapper.text()).toContain('#9')
    expect(wrapper.text()).toContain('到期时间')
    const select = wrapper.getComponent(Select)
    expect(select.props('modelValue')).toBe(12)
    select.vm.$emit('update:modelValue', 6)
    expect(duration.value).toBe(6)
  })

  it('keeps a row on failure and removes only that row on success', async () => {
    mock.list.mockResolvedValue([entry, { ...entry, user_id: 18 }])
    mock.remove.mockRejectedValueOnce({ code: 'RATE_LIMITED', status: 429 })
    const { wrapper, submit } = mountCard()
    await flushPromises()
    expect(button(wrapper, '解除').attributes('type')).toBe('button')
    await button(wrapper, '解除').trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('#17')
    expect(mock.error).toHaveBeenCalledWith(expect.stringContaining('操作未执行'))
    expect(mock.success).not.toHaveBeenCalled()
    await button(wrapper, '解除').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('#17')
    expect(wrapper.text()).toContain('#18')
    expect(mock.remove).toHaveBeenLastCalledWith(17, 9)
    expect(mock.success).toHaveBeenCalledWith('已解除')
    expect(submit).not.toHaveBeenCalled()
  })

  it.each([
    [{ status: 429 }, '暂时无法读取屏蔽名单，请重试。'],
    [{ status: 429, code: 'RATE_LIMITED' }, '请求过于频繁，暂时无法读取屏蔽名单，请稍后重试。'],
  ])('uses the error reason for a list failure %j', async (error, message) => {
    mock.list.mockRejectedValueOnce(error).mockResolvedValueOnce([])
    const { wrapper, submit } = mountCard()
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toBe(message)
    expect(button(wrapper, '重试').attributes('type')).toBe('button')
    await button(wrapper, '重试').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('当前没有账号屏蔽记录')
    expect(submit).not.toHaveBeenCalled()
  })

  it('disables refresh and removal while either request is pending', async () => {
    const { wrapper, submit } = mountCard('en')
    await flushPromises()
    let finishList!: (items: UserAccountBlockItem[]) => void
    mock.list.mockImplementationOnce(() => new Promise(resolve => { finishList = resolve }))
    expect(button(wrapper, 'Refresh').attributes('type')).toBe('button')
    await button(wrapper, 'Refresh').trigger('click')
    expect(button(wrapper, 'Refresh').attributes('disabled')).toBeDefined()
    await button(wrapper, 'Refresh').trigger('click')
    expect(mock.list).toHaveBeenCalledTimes(2)
    finishList([entry])
    await flushPromises()
    let finishRemove!: () => void
    mock.remove.mockImplementationOnce(() => new Promise<void>(resolve => { finishRemove = resolve }))
    await button(wrapper, 'Remove').trigger('click')
    expect(button(wrapper, 'Remove').attributes('disabled')).toBeDefined()
    await button(wrapper, 'Refresh').trigger('click')
    expect(mock.list).toHaveBeenCalledTimes(2)
    finishRemove()
    await flushPromises()
    expect(wrapper.text()).toContain('No account blocks right now')
    expect(submit).not.toHaveBeenCalled()
  })

  it('loads the latest list after returning to the gateway tab during removal', async () => {
    const { wrapper, active } = mountCard('en')
    await flushPromises()
    let finishRemove!: () => void
    mock.remove.mockImplementationOnce(() => new Promise<void>(resolve => { finishRemove = resolve }))
    mock.list.mockResolvedValueOnce([{ ...entry, user_id: 18, account_id: 10 }])
    await button(wrapper, 'Remove').trigger('click')
    active.value = false
    await flushPromises()
    active.value = true
    await flushPromises()
    expect(mock.list).toHaveBeenCalledTimes(1)
    finishRemove()
    await flushPromises()
    expect(mock.list).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).not.toContain('#17')
    expect(wrapper.text()).toContain('#18')
    expect(wrapper.text()).toContain('#10')
  })

  it('offers the nine time choices, with a singular day, and rejects unsupported values', async () => {
    const { wrapper, duration } = mountCard('en')
    await flushPromises()
    const select = wrapper.getComponent(Select)
    expect(select.props('options')).toEqual([
      { value: 6, label: '6 hours' }, { value: 12, label: '12 hours' }, { value: 24, label: '1 day' },
      ...Array.from({ length: 6 }, (_, i) => ({ value: (i + 2) * 24, label: `${i + 2} days` })),
    ])
    select.vm.$emit('update:modelValue', 168)
    expect(duration.value).toBe(168)
    select.vm.$emit('update:modelValue', 169)
    expect(duration.value).toBe(168)
  })

  it('adds and renews a tuple using only returned data, without a form submission or list reload', async () => {
    const other = { ...entry, user_id: 18 }
    mock.list.mockResolvedValue([entry, other])
    const { wrapper, submit } = mountCard()
    await flushPromises()
    await enterIDs(wrapper, ' #17 ', '9')
    const updated = { ...entry, created_at: '2026-11-25T01:00:00Z', expires_at: '2026-12-02T01:00:00Z' }
    let finish!: (item: UserAccountBlockItem) => void
    mock.create.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const add = button(wrapper, '添加屏蔽')
    expect(add.attributes('type')).toBe('button')
    await add.trigger('click')
    await add.trigger('click')
    expect(mock.create).toHaveBeenCalledTimes(1)
    expect(mock.create).toHaveBeenCalledWith(17, 9)
    expect(add.attributes('disabled')).toBeDefined()
    expect(button(wrapper, '刷新').attributes('disabled')).toBeDefined()
    expect(button(wrapper, '解除').attributes('disabled')).toBeDefined()
    expect(wrapper.getComponent(Select).props('disabled')).toBe(true)
    finish(updated)
    await flushPromises()
    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(2)
    expect(rows[0].text()).toContain('#17')
    expect(rows[0].text()).toContain(formatDateTime(updated.expires_at))
    expect(rows[1].text()).toContain('#18')
    expect(mock.success).toHaveBeenCalledWith(expect.stringContaining(formatDateTime(updated.expires_at)))
    expect(wrapper.get<HTMLInputElement>('#user-account-block-user-id').element.value).toBe('')
    expect(wrapper.get<HTMLInputElement>('#user-account-block-account-id').element.value).toBe('')
    expect(mock.list).toHaveBeenCalledTimes(1)
    expect(submit).not.toHaveBeenCalled()
  })

  it('blocks invalid IDs and unsaved, unconfirmed or in-flight duration settings', async () => {
    const { wrapper, duration, savedDuration, saving, loadFailed, submit } = mountCard()
    await flushPromises()
    const add = button(wrapper, '添加屏蔽')
    const select = wrapper.getComponent(Select)
    for (const input of ['', '0', '-1', '1.5', '1e2', '9007199254740992', '##1', 'abc']) {
      await enterIDs(wrapper, input, '9')
      expect(add.attributes('disabled')).toBeDefined()
      await add.trigger('click')
    }
    await enterIDs(wrapper, '17', '0')
    expect(add.attributes('disabled')).toBeDefined()
    await enterIDs(wrapper, '17', '9')
    await wrapper.get('#user-account-block-account-id').trigger('keydown.enter')
    expect(submit).not.toHaveBeenCalled()
    duration.value = 168
    await flushPromises()
    expect(add.attributes('disabled')).toBeDefined()
    expect(wrapper.text()).toContain('请先保存屏蔽时长设置')
    saving.value = true
    await flushPromises()
    expect(select.props('disabled')).toBe(true)
    select.vm.$emit('update:modelValue', 12)
    expect(duration.value).toBe(168)
    savedDuration.value = 168
    await flushPromises()
    expect(add.attributes('disabled')).toBeDefined()
    saving.value = false
    loadFailed.value = true
    await flushPromises()
    expect(add.attributes('disabled')).toBeDefined()
    expect(select.props('disabled')).toBe(true)
    expect(wrapper.text()).toContain('暂时无法读取屏蔽时长设置')
    expect(mock.create).not.toHaveBeenCalled()
    loadFailed.value = false
    await flushPromises()
    expect(add.attributes('disabled')).toBeUndefined()
  })

  it('allows independent creation after a list read error and preserves the error until refresh', async () => {
    mock.list.mockRejectedValueOnce(new Error('list failure'))
    const { wrapper } = mountCard()
    await flushPromises()
    await enterIDs(wrapper, '17', '9')
    await button(wrapper, '添加屏蔽').trigger('click')
    await flushPromises()
    expect(mock.create).toHaveBeenCalledWith(17, 9)
    expect(mock.success).toHaveBeenCalledTimes(1)
    expect(mock.list).toHaveBeenCalledTimes(1)
    expect(wrapper.get('[role="alert"]').text()).toContain('暂时无法读取屏蔽名单')
    expect(wrapper.find('tbody tr').exists()).toBe(false)
    await button(wrapper, '重试').trigger('click')
    await flushPromises()
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
  })

  it('keeps input and confirmed list on create failure', async () => {
    mock.create.mockRejectedValueOnce({ status: 500 })
    const { wrapper } = mountCard()
    await flushPromises()
    await enterIDs(wrapper, '18', '19')
    await button(wrapper, '添加屏蔽').trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>('#user-account-block-user-id').element.value).toBe('18')
    expect(wrapper.get<HTMLInputElement>('#user-account-block-account-id').element.value).toBe('19')
    expect(wrapper.findAll('tbody tr')).toHaveLength(1)
    expect(wrapper.get('tbody tr').text()).toContain('#17')
    expect(mock.error).toHaveBeenCalledWith(expect.stringContaining('暂时无法确认操作结果'))
    expect(mock.success).not.toHaveBeenCalled()
    expect(mock.list).toHaveBeenCalledTimes(1)
    expect(button(wrapper, '添加屏蔽').attributes('disabled')).toBeUndefined()
  })
})
