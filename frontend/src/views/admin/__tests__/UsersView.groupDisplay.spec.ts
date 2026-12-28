import { createPinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { describe, expect, it, vi } from 'vitest'
import UsersView from '../UsersView.vue'
import type { AdminUser } from '@/types'
const { getAll } = vi.hoisted(() => ({ getAll: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: {
  groups: { getAllOptions: getAll },
  users: { list: vi.fn().mockResolvedValue({ items: [], total: 0, pages: 0 }) },
  userAttributes: { listEnabledDefinitions: vi.fn().mockResolvedValue([]) },
} }))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n: () => ({ t: (k: string) => k }) }))
const rows = [
  { id: 3, name: 'OpenAI exclusive', platform: 'openai', status: 'active', subscription_type: 'standard', is_exclusive: true, sort_order: -100 },
  { id: 2, name: 'Later exclusive', platform: 'anthropic', status: 'active', subscription_type: 'standard', is_exclusive: true, sort_order: 10 },
  { id: 1, name: 'First exclusive', platform: 'anthropic', status: 'active', subscription_type: 'standard', is_exclusive: true, sort_order: 0 },
  { id: 4, name: 'Public', platform: 'anthropic', status: 'active', subscription_type: 'standard', is_exclusive: false, sort_order: -100 },
]

function mountGroups(row: Partial<AdminUser>) {
  return mount(UsersView, {
    attachTo: document.body,
    global: {
      plugins: [createPinia()],
      stubs: {
        AppLayout: { template: '<div><slot /></div>' },
        TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /></div>' },
        DataTable: { template: '<div><slot name="cell-groups" :row="row" /></div>', setup: () => ({ row }) },
        Select: true, Pagination: true, Icon: true, UserCreateModal: true, UserEditModal: true,
        BulkEditUserModal: true, UserPlatformQuotaModal: true, UserApiKeysModal: true,
        UserAllowedGroupsModal: true, UserBalanceModal: true, UserBalanceHistoryModal: true,
        UserAttributesConfigModal: true, GroupReplaceModal: true,
      },
    },
  })
}

describe('UsersView group column and replacement menu', () => {
  it.each([
    { role: 'member', member: [3, 2], restricted: false, exclusive: 1, public: 0 },
    { role: 'admin', member: null, restricted: false, exclusive: 1, public: 1 },
    { role: 'member', member: null, restricted: true, exclusive: 1, public: 0 },
    { role: 'member', member: [], restricted: false, exclusive: 0, public: 0 },
    { role: 'admin', member: [4], restricted: true, exclusive: 0, public: 0 },
  ] as const)('shows company grants intersected with $role assignment $member, restricted=$restricted', async (test) => {
    getAll.mockResolvedValue(rows)
    const w = mountGroups({
      id: 42, enterprise_id: 8, enterprise_role: test.role, allowed_groups: [1],
      enterprise_group_access: {
        member_groups: test.member && [...test.member], company_groups: [3], restricted: test.restricted,
      },
    })
    try {
      await (w.vm as any).loadAllGroups()
      await flushPromises()
      const exclusive = w.find('[class~="group/ex"]')
      const publicGroups = w.find('[class~="group/pub"]')
      expect(exclusive.exists() ? Number(exclusive.find('span').text()) : 0).toBe(test.exclusive)
      expect(publicGroups.exists() ? Number(publicGroups.find('span').text()) : 0).toBe(test.public)
      if (exclusive.exists()) {
        const hitTest = Object.getOwnPropertyDescriptor(document, 'elementsFromPoint')
        const bounds = vi.spyOn(exclusive.element, 'getBoundingClientRect').mockReturnValue(new DOMRect(240, 160, 80, 18))
        Object.defineProperty(document, 'elementsFromPoint', { configurable: true, value: () => [exclusive.element] })
        try {
          await exclusive.trigger('pointerenter', { pointerType: 'mouse' })
          expect(document.body.querySelector('.user-group-tooltip')?.textContent).toBe('OpenAI exclusive')
          await exclusive.trigger('pointerleave', { pointerType: 'mouse' })
          await exclusive.trigger('click')
          const menu = document.body.querySelector('.user-group-replace-menu')
          expect(menu?.textContent).toContain('OpenAI exclusive')
          expect(menu?.textContent?.includes('Public')).toBe(!!test.public)
          expect(menu?.querySelector('.cursor-pointer')).toBeNull()
        } finally {
          bounds.mockRestore()
          if (hitTest) Object.defineProperty(document, 'elementsFromPoint', hitTest)
          else Reflect.deleteProperty(document, 'elementsFromPoint')
        }
      }
    } finally {
      w.unmount()
    }
  })

  it('does not infer employee permissions from an old response without the company policy', async () => {
    getAll.mockResolvedValue(rows)
    const w = mountGroups({ id: 42, enterprise_id: 8, enterprise_role: 'member', allowed_groups: [1] })
    try {
      await (w.vm as any).loadAllGroups()
      await flushPromises()
      expect(w.find('[class~="group/ex"]').exists()).toBe(false)
      expect(w.find('[class~="group/pub"]').exists()).toBe(false)
    } finally {
      w.unmount()
    }
  })

  it('uses the owner’s own restricted public groups without expanding to other groups', async () => {
    getAll.mockResolvedValue(rows)
    const w = mountGroups({ id: 42, enterprise_id: 42, enterprise_role: 'owner', restrict_public_groups: true, allowed_groups: [3] })
    try {
      await (w.vm as any).loadAllGroups()
      await flushPromises()
      expect(w.get('[class~="group/ex"]').text()).toContain('1')
      expect(w.find('[class~="group/pub"]').exists()).toBe(false)
    } finally {
      w.unmount()
    }
  })

  it('keeps exclusive/public partitions ordered and replaces the clicked original group', async () => {
    localStorage.clear()
    getAll.mockResolvedValue(rows)
    const w = mountGroups({ id: 42, allowed_groups: [3, 2, 1] })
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
