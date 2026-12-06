import { createPinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import UsersView from '../UsersView.vue'
const { getAll } = vi.hoisted(() => ({ getAll: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: {
  groups: { getAllOptions: getAll },
  users: { list: vi.fn().mockResolvedValue({ items: [], total: 0, pages: 0 }) },
  userAttributes: { listEnabledDefinitions: vi.fn().mockResolvedValue([]) },
} }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n: () => ({ t: (k: string) => k }) }))
describe('UsersView group column and replacement menu', () => {
  it('keeps exclusive/public partitions ordered and replaces the clicked original group', async () => {
    localStorage.clear()
    const rows = [
      { id: 3, name: 'OpenAI exclusive', platform: 'openai', status: 'active', subscription_type: 'standard', is_exclusive: true, sort_order: -100 },
      { id: 2, name: 'Later exclusive', platform: 'anthropic', status: 'active', subscription_type: 'standard', is_exclusive: true, sort_order: 10 },
      { id: 1, name: 'First exclusive', platform: 'anthropic', status: 'active', subscription_type: 'standard', is_exclusive: true, sort_order: 0 },
      { id: 4, name: 'Public', platform: 'anthropic', status: 'active', subscription_type: 'standard', is_exclusive: false, sort_order: -100 },
    ]
    getAll.mockResolvedValue(rows)
    const w = mount(UsersView, { attachTo: document.body, global: {
      plugins: [createPinia()], stubs: {
        AppLayout: { template: '<div><slot /></div>' }, TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /></div>' },
        DataTable: { template: '<div><slot name="cell-groups" :row="{ id: 42, allowed_groups: [3, 2, 1] }" /></div>' },
        Select: true, Pagination: true, Icon: true, UserCreateModal: true, UserEditModal: true, BulkEditUserModal: true, UserPlatformQuotaModal: true, UserApiKeysModal: true, UserAllowedGroupsModal: true, UserBalanceModal: true, UserBalanceHistoryModal: true, UserAttributesConfigModal: true, GroupReplaceModal: true,
      },
    } })
    const originalHitTest = Object.getOwnPropertyDescriptor(document, 'elementsFromPoint')
    try {
      await (w.vm as any).loadAllGroups()
      await flushPromises()
      const exclusive = w.get('[class~="group/ex"]')
      const publicGroups = w.get('[class~="group/pub"]')
      vi.spyOn(exclusive.element, 'getBoundingClientRect').mockReturnValue(new DOMRect(240, 160, 80, 18))
      vi.spyOn(publicGroups.element, 'getBoundingClientRect').mockReturnValue(new DOMRect(240, 180, 80, 18))
      Object.defineProperty(document, 'elementsFromPoint', {
        configurable: true,
        value: (_x: number, y: number) => [y < 180 ? exclusive.element : publicGroups.element],
      })

      await exclusive.trigger('pointerenter', { pointerType: 'mouse' })
      expect([...document.body.querySelectorAll('.user-group-tooltip span')].map(node => node.textContent))
        .toEqual(['OpenAI exclusive', 'First exclusive', 'Later exclusive'])
      await exclusive.trigger('pointerleave', { pointerType: 'mouse' })
      await publicGroups.trigger('pointerenter', { pointerType: 'mouse' })
      expect(document.body.querySelector('.user-group-tooltip')?.textContent).toContain('Public')
      await publicGroups.trigger('pointerleave', { pointerType: 'mouse' })

      await exclusive.trigger('click')
      const items = document.body.querySelectorAll<HTMLElement>('.user-group-replace-menu .cursor-pointer')
      expect([...items].map(item => item.textContent?.trim())).toEqual(['OpenAI exclusive', 'First exclusive', 'Later exclusive'])
      items[2].click()
      await flushPromises()
      const replacement = w.findComponent({ name: 'GroupReplaceModal' })
      expect(replacement.props('oldGroup').id).toBe(2)
      expect(replacement.props('user').id).toBe(42)
      expect(rows.map(g => g.id)).toEqual([3, 2, 1, 4])
    } finally {
      w.unmount()
      vi.restoreAllMocks()
      if (originalHitTest) Object.defineProperty(document, 'elementsFromPoint', originalHitTest)
      else Reflect.deleteProperty(document, 'elementsFromPoint')
      localStorage.clear()
    }
  })
})
