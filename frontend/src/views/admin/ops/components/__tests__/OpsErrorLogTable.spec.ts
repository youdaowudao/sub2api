import { describe, it, expect, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import OpsErrorLogTable from '../OpsErrorLogTable.vue'
import zhLocale from '@/i18n/locales/zh'
import enLocale from '@/i18n/locales/en'
import type { OpsErrorLog } from '@/api/admin/ops'

vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() }) }))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({ t: (key: string) => key }),
  }
})

const TooltipStub = { template: '<div><slot /></div>' }
const PaginationStub = { template: '<div class="pagination-stub" />' }

function mountTable(row: Partial<OpsErrorLog>) {
  const base = {
    id: 1,
    created_at: '2026-06-05T23:59:50Z',
    phase: 'upstream',
    type: '',
    error_owner: 'provider',
    error_source: 'upstream_http',
    severity: 'error',
    status_code: 529,
    platform: 'anthropic',
    model: 'claude-opus-4-8',
    resolved: false,
    client_request_id: '',
    request_id: 'req-1',
    message: 'boom',
    user_email: '',
    account_name: '',
    group_name: '',
    ...row,
  } as OpsErrorLog

  return mount(OpsErrorLogTable, {
    props: { rows: [base], total: 1, loading: false, page: 1, pageSize: 20 },
    global: { stubs: { 'el-tooltip': TooltipStub, Pagination: PaginationStub } },
  })
}

describe('OpsErrorLogTable user/api-key/account columns', () => {
  // 回归:上游错误行(phase=upstream, owner=provider)以前在单一「用户」列里只显示账号、
  // 丢失用户;现在用户/API Key/账号各占独立列,三者同时可见。
  it('renders user, api key and account in separate columns for an upstream row', () => {
    const wrapper = mountTable({
      user_id: 2,
      user_email: 'alice@test.com',
      api_key_id: 5,
      api_key_name: 'my-key',
      account_id: 9,
      account_name: 'acct-A',
    })

    const text = wrapper.text()
    expect(text).toContain('alice@test.com') // 用户列(上游行也显示用户)
    expect(text).toContain('my-key') // API Key 列
    expect(text).toContain('acct-A') // 账号列
  })

  it('shows the deleted badge for a soft-deleted api key', () => {
    const wrapper = mountTable({
      api_key_id: 5,
      api_key_name: 'old-key',
      api_key_deleted: true,
    })

    expect(wrapper.text()).toContain('old-key')
    expect(wrapper.text()).toContain('admin.ops.errorLog.keyDeletedBadge')
  })
})

describe('OpsErrorLogTable column order', () => {
  it('sorts account names on the loaded page without emitting a server sort', async () => {
    const wrapper = mountTable({ account_id: 1, account_name: 'Alpha' })
    const original = wrapper.props('rows')[0]
    await wrapper.setProps({ rows: [original, { ...original, id: 2, account_id: 2, account_name: 'Zulu' }], total: 50 })
    const button = wrapper.get('button[aria-label="admin.ops.errorLog.account (admin.sort.currentPage)"]')
    await button.trigger('click')
    expect(wrapper.findAll('tbody tr')[0].text()).toContain('Zulu')
    await button.trigger('click')
    expect(wrapper.findAll('tbody tr')[0].text()).toContain('Alpha')
    expect(wrapper.emitted('sort')).toBeUndefined()
    wrapper.unmount()
  })

  it('puts time and response content first for ops without changing time sorting', async () => {
    const wrapper = mountTable({})
    await wrapper.setProps({ summaryFirst: true })

    const headers = wrapper.findAll('thead th')
    expect(headers.slice(0, 3).map(header => header.attributes('data-col-key'))).toEqual(['created_at', 'message', 'user'])
    expect(headers[1].get('button').attributes('aria-label')).toBe('admin.ops.errorLog.message (admin.sort.currentPage)')
    expect(headers[2].get('button').attributes('aria-label')).toBe('admin.ops.errorLog.user (admin.sort.currentPage)')
    expect(wrapper.findAll('tbody td')[1].text()).toBe('boom')

    await headers[0].trigger('click')
    expect(wrapper.emitted('sort')).toEqual([['created_at', 'asc']])
    wrapper.unmount()
  })

  it('preserves the usage column order and visibility by default', async () => {
    const wrapper = mountTable({})
    await wrapper.setProps({ visibleColumnKeys: ['created_at', 'user', 'message'] })

    expect(wrapper.findAll('thead th').map(header => header.attributes('data-col-key'))).toEqual(['user', 'message', 'created_at'])
    wrapper.unmount()
  })
})

// 防回归:组件用 admin.ops.errorLog.* 命名空间。若 i18n 键写错命名空间(如误放到
// errorDetail),真实 vue-i18n 会回退返回 key 本身 → 界面显示原始路径字符串。
// 这里用真实 locale 校验键确实可解析(返回译文而非 key)。
// 防回归:组件用 admin.ops.errorLog.* 命名空间。若键写错命名空间(如误放到
// errorDetail),界面会显示原始路径字符串而非译文。vitest 的 vue-i18n 为 runtime-only
// (无消息编译器,t() 对任何键都回退返回 key),故直接校验 locale 对象的命名空间含这些键。
describe('OpsErrorLogTable i18n keys exist in the errorLog namespace', () => {
  const locales: Record<string, any> = { zh: zhLocale, en: enLocale }
  for (const [name, msgs] of Object.entries(locales)) {
    it(`has apiKey & keyDeletedBadge for ${name}`, () => {
      const errorLog = msgs?.admin?.ops?.errorLog
      expect(errorLog?.apiKey).toBeTruthy()
      expect(errorLog?.keyDeletedBadge).toBeTruthy()
    })
  }
})

it('renders aggregate identities and unknown values instead of a representative person', async () => {
  const wrapper = mountTable({ user_id: null, user_email: '', api_key_id: null, api_key_name: '', client_ip: null, user_agent: '' })
  await wrapper.setProps({ recordMeta: { 1: {
    representative_id: 1, count: 12, first_at: '2026-06-05T23:50:00Z', last_at: '2026-06-05T23:59:50Z',
    user_count: 3, api_key_count: 4, has_unknown_user: true, has_unknown_api_key: true,
    client_ip_count: 2, has_unknown_client_ip: true, user_agent_count: 2, has_unknown_user_agent: true,
    is_request_error: true, is_upstream_error: true,
  } } } as never)
  expect(wrapper.text()).toContain('admin.ops.records.users')
  expect(wrapper.text()).toContain('admin.ops.records.keys')
  expect(wrapper.text()).toContain('admin.ops.records.unknownKey')
  expect(wrapper.text()).toContain('admin.ops.records.unknownValue')
  expect(wrapper.text()).toContain('admin.ops.records.span')
  expect(wrapper.text()).not.toContain('alice@test.com')
  expect(wrapper.find('button[title="admin.usage.clickToViewBalance"]').exists()).toBe(false)
  wrapper.unmount()
})

it('does not expose a known user/key as unique when unknown members also exist', async () => {
  const wrapper = mountTable({ user_id: 9, user_email: 'known@example.test', api_key_id: 8, api_key_name: 'known-key', account_id: 5 })
  await wrapper.setProps({userClickable:true,quickFilters:true,recordMeta:{1:{representative_id:1,count:2,representative:{id:1},user_count:1,has_unknown_user:true,single_user:{id:9,email:'known@example.test'},api_key_count:1,has_unknown_api_key:true,single_api_key:{id:8,name:'known-key'}}}} as never)
  expect(wrapper.text()).not.toContain('known@example.test')
  expect(wrapper.find('button[title="admin.usage.clickToViewBalance"]').exists()).toBe(false)
  expect(wrapper.find('button[title="admin.usage.filterThisKey"]').exists()).toBe(false)
  wrapper.unmount()
})
