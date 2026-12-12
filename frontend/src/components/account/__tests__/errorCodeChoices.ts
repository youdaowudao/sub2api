import type { VueWrapper } from '@vue/test-utils'
import { expect, vi } from 'vitest'
import zh from '@/i18n/locales/zh/admin/accounts'
import en from '@/i18n/locales/en/admin/accounts'

export async function exerciseErrorCodeChoices(wrapper: VueWrapper) {
  for (const copy of [zh.accounts, en.accounts]) {
    expect(copy.customErrorCodesHint).toContain('API Key')
    expect(copy.noneSelectedUsesDefault).toContain('529')
    expect(copy.noneSelectedUsesDefault).toContain('API Key')
    expect(copy.poolModeInfo).toContain('API Key')
  }
  const confirm = vi.spyOn(window, 'confirm')
  try {
    expect(wrapper.text()).toContain('admin.accounts.noneSelectedUsesDefault')
    expect(confirm).not.toHaveBeenCalled()
    for (const code of [429, 529]) {
      const button = wrapper.findAll('button').find(b => b.text().startsWith(code + ' '))!
      confirm.mockReturnValueOnce(false)
      await button.trigger('click')
      expect(confirm).toHaveBeenLastCalledWith('admin.accounts.customErrorCodes' + code + 'Warning')
      expect(wrapper.text()).toContain('admin.accounts.noneSelectedUsesDefault')
      confirm.mockReturnValueOnce(true)
      await button.trigger('click')
      expect(wrapper.text()).not.toContain('admin.accounts.noneSelectedUsesDefault')
      await button.trigger('click')
      expect(wrapper.text()).toContain('admin.accounts.noneSelectedUsesDefault')
    }
    expect(confirm).toHaveBeenCalledTimes(4)
  } finally {
    confirm.mockRestore()
  }
}
