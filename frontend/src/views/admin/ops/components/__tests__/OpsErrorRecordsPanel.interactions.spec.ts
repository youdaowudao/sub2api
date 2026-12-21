import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createPinia } from 'pinia'
import OpsErrorRecordsPanel from '../OpsErrorRecordsPanel.vue'
import OpsErrorIdentityFilter from '../OpsErrorIdentityFilter.vue'
import OpsErrorLogTable from '../OpsErrorLogTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import Select from '@/components/common/Select.vue'
import { opsAPI, type OpsErrorRecord, type OpsErrorLog } from '@/api/admin/ops'
import { adminAPI } from '@/api/admin'

enableAutoUnmount(afterEach)
const route = reactive({ query: {} as Record<string, string>, path: '/admin/ops' })
const auth = reactive({ user: { id: 987651 }, isAdmin: true })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace: vi.fn(async (target: { query: Record<string, string> }) => { route.query = target.query }) }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => auth }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
vi.mock('@/api/admin/ops', async original => { const actual = await original<typeof import('@/api/admin/ops')>(); return { ...actual, opsAPI: { ...actual.opsAPI, listErrorRecords: vi.fn(), listErrorRecordMembers: vi.fn() } } })
vi.mock('vue-i18n', async original => ({ ...await original<typeof import('vue-i18n')>(), useI18n: () => ({ t: (key: string) => key }) }))
const sample = { id: 5, created_at: '2026-11-16T00:00:00Z', message: 'unavailable', phase: 'upstream', type: 'upstream_error', error_owner: 'provider', error_source: 'upstream_http', severity: 'P1', status_code: 503, platform: 'openai', model: 'model-a', resolved: false, client_request_id: '', request_id: '', user_id: 999, user_email: 'representative@example.test', account_name: '', group_name: '' } as OpsErrorLog
const record = { representative: sample, representative_id: 5, count: 20, first_at: sample.created_at, last_at: sample.created_at, is_request_error: true, is_upstream_error: true, user_count: 1, api_key_count: 0, single_user: { id: 42, email: 'unique@example.test' }, has_unknown_user: false, has_unknown_api_key: true, client_ip_count: 0, has_unknown_client_ip: true, user_agent_count: 0, has_unknown_user_agent: true } as OpsErrorRecord
const result = { items: [record], total: 20, total_records: 20, page: 1, page_size: 10, window_start: '2026-11-16T00:00:00Z', window_end: '2026-11-16T01:00:00Z' }
const memberResult = { ...result, items: [{ ...record, ...sample, representative: undefined, id: 110, representative_id: 110, count: 1 }] }
const mountPanel = () => {
  const pinia = createPinia()
  pinia.state.value.auth = { user: { id: auth.user.id } }
  return mount(OpsErrorRecordsPanel, { props: { timeRange: '1h', platform: '', groupId: null, refreshToken: 0 }, global: { plugins: [pinia], stubs: {
  IpGeoBatchToolbar: true, OpsErrorDetailModal: true, OpsErrorIdentityFilter: true,
  BaseDialog: { props: ['show'], template: '<div v-if="show"><slot /></div>' },
  UserBalanceHistoryModal: { name: 'UserBalanceHistoryModal', props: { show: Boolean, user: Object, hideActions: Boolean }, template: '<div v-if="show" data-testid="balance-modal">{{ user.id }}</div>' }
} } })
}

it('keeps the request status ahead of its upstream error in the request scope', async () => {
  route.query = { errors_scope: 'request', errors_status_codes: '499' }
  vi.mocked(opsAPI.listErrorRecords).mockResolvedValue({
    ...result,
    items: [{ ...record, client_status_code: 499, upstream_status_code: 502 }],
  })
  const wrapper = mountPanel()
  await flushPromises()
  const row = table(wrapper).get('tbody tr')
  expect(row.text()).toContain('499 · admin.ops.records.upstreamStatus 502')
  expect(vi.mocked(opsAPI.listErrorRecords)).toHaveBeenLastCalledWith(
    expect.objectContaining({ scope: 'request', status_codes: '499' }),
    expect.anything(),
  )
})
it('restores and clears an asynchronous task ID filter', async () => {
  route.query = { errors_task_id: 'imgtask_fixture' }
  const wrapper = mountPanel()
  await flushPromises()
  await wrapper.findAll('button').find(button => button.text().startsWith('admin.ops.records.more'))!.trigger('click')
  expect((wrapper.get('#ops-task-id').element as HTMLInputElement).value).toBe('imgtask_fixture')
  expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ task_id: 'imgtask_fixture' }), expect.anything())
  await wrapper.get('#ops-task-id').setValue('')
  await flushPromises()
  expect(route.query.errors_task_id).toBeUndefined()
  expect(vi.mocked(opsAPI.listErrorRecords).mock.lastCall?.[0].task_id).toBeUndefined()
  wrapper.unmount()
})
const table = (wrapper: ReturnType<typeof mountPanel>, index = 0) => wrapper.findAllComponents(OpsErrorLogTable)[index]
const header = (wrapper: ReturnType<typeof mountPanel>, key: string, index = 0) => table(wrapper, index).get(`thead th[data-col-key="${key}"]`)
async function column(wrapper: ReturnType<typeof mountPanel>, key: string, show: boolean) {
  await wrapper.findAll('label').find(label => label.text() === `admin.ops.errorLog.${key}`)!.get('input').setValue(show)
  await flushPromises()
}
async function retry(wrapper: ReturnType<typeof mountPanel>) {
  await wrapper.findAll('button').find(button => button.text() === 'admin.ops.records.retry')!.trigger('click'); await flushPromises()
}
beforeEach(() => {
  vi.clearAllMocks(); route.query = {}; auth.user.id = 987651; localStorage.clear()
  vi.mocked(opsAPI.listErrorRecords).mockResolvedValue(result)
  vi.mocked(opsAPI.listErrorRecordMembers).mockResolvedValue(memberResult)
})
afterEach(() => vi.restoreAllMocks())

it('preserves full bilingual upload advice and the request identity when expanding a group', async () => {
  const message = 'Timed out reading request body 上传超时。若反复发生，请保留原会话和截图，在新会话用文字摘要继续。'
  const upload = {
    ...sample, status_code: 408, phase: 'request', type: 'invalid_request_error',
    error_owner: 'client', error_source: 'client_request', message, request_id: 'current-upload',
  }
  const group = { ...record, representative: upload, count: 2, client_status_code: 408, is_upstream_error: false }
  const members = [upload, { ...upload, id: 110, request_id: 'previous-upload' }].map(row => ({
    ...group, ...row, representative: undefined, representative_id: row.id, count: 1,
  }))
  vi.mocked(opsAPI.listErrorRecords).mockResolvedValue({ ...result, items: [group], total: 1, total_records: 2 })
  vi.mocked(opsAPI.listErrorRecordMembers).mockResolvedValue({ ...result, items: members, total: 2, total_records: 2 })
  const wrapper = mountPanel()
  await flushPromises()

  const row = table(wrapper).get('tbody tr')
  expect(row.text()).toContain('408')
  expect(row.text()).not.toContain('499')
  expect(row.get('span[title^="Timed out reading"]').attributes('title')).toBe(message)
  await row.findAll('button').find(button => button.text() === 'admin.ops.records.count')!.trigger('click')
  await flushPromises()

  const memberRows = table(wrapper, 1).findAll('tbody tr')
  expect(memberRows).toHaveLength(2)
  expect(memberRows.map(item => item.get('span[title^="Timed out reading"]').attributes('title'))).toEqual([message, message])
  const previous = memberRows.find(item => item.find('span[title="previous-upload"]').exists())!
  await previous.trigger('click')
  await flushPromises()
  const detail = wrapper.findComponent({ name: 'OpsErrorDetailModal' })
  expect(detail.props('errorId')).toBe(110)
  expect(detail.props('errorType')).toBe('request')
})

it('reads actual today and 3h error windows and keeps the returned window for pagination', async () => {
  vi.useFakeTimers()
  vi.setSystemTime(new Date(2026,10,27,15,10,0))
  const wrapper=mountPanel()
  try {
    await flushPromises()
    vi.mocked(opsAPI.listErrorRecords).mockClear()
    const today={start_time:new Date(2026,10,27,0,0,0).toISOString(),end_time:new Date(2026,10,27,15,10,0).toISOString()}
    vi.mocked(opsAPI.listErrorRecords).mockResolvedValue({...result,window_start:today.start_time,window_end:today.end_time})
    await wrapper.setProps({timeRange:'today'});await flushPromises()
    expect(opsAPI.listErrorRecords).toHaveBeenCalledTimes(1)
    expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining(today),expect.anything())
    expect(vi.mocked(opsAPI.listErrorRecords).mock.lastCall?.[0].time_range).toBeUndefined()
    vi.setSystemTime(new Date(2026,10,27,15,20,0))
    table(wrapper).findComponent(Pagination).vm.$emit('update:page',2);await flushPromises()
    expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({...today,page:2}),expect.anything())
    await wrapper.setProps({refreshToken:1});await flushPromises()
    expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({start_time:today.start_time,end_time:new Date(2026,10,27,15,20,0).toISOString()}),expect.anything())
    await wrapper.setProps({timeRange:'3h'});await flushPromises()
    expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({time_range:'3h'}),expect.anything())
  } finally {wrapper.unmount();vi.useRealTimers()}
})

it('selects the shared browser user history in the real ops identity filter without user lookup', async () => {
  localStorage.setItem('admin-user-query-history:987651',JSON.stringify([{id:42,email:'saved@example.test',lastQueriedAt:1,pinned:true}]))
  const lookup=vi.spyOn(adminAPI.usage,'searchUsers').mockResolvedValue([])
  const w=mount(OpsErrorIdentityFilter,{props:{kind:'user',label:'User'},global:{plugins:[createPinia()]}})
  try {
    await w.get('input').trigger('focus')
    await w.findAll('button').find(b=>b.text().includes('saved@example.test'))!.trigger('click')
    expect(w.emitted('update:id')).toEqual([[42]])
    expect(lookup).not.toHaveBeenCalled()
  } finally {w.unmount();localStorage.removeItem('admin-user-query-history:987651')}
})

describe('sorting stays consistent with requests', () => {
  it.each(['model', 'status'] as const)('restores main %s sorting after a failed page and retry', async key => {
    const wrapper = mountPanel(); await flushPromises()
    if (key === 'status') await column(wrapper, key, true)
    await header(wrapper, key).trigger('click'); await flushPromises()
    vi.mocked(opsAPI.listErrorRecords).mockRejectedValueOnce(new Error('page failed'))
    table(wrapper).findComponent(Pagination).vm.$emit('update:page', 2); await flushPromises()
    expect(wrapper.findAllComponents(OpsErrorLogTable)).toHaveLength(0)
    await retry(wrapper)
    expect(header(wrapper, key).attributes('aria-sort')).toBe('ascending')
    const calls = vi.mocked(opsAPI.listErrorRecords).mock.calls.length
    await header(wrapper, key).trigger('click'); await flushPromises()
    expect(opsAPI.listErrorRecords).toHaveBeenCalledTimes(calls + 1)
    expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ sort_by: key === 'status' ? 'status_code' : key, sort_order: 'desc' }), expect.anything())
  })
  it.each(['model', 'status'] as const)('restores member %s sorting after a failed page and retry', async key => {
    const wrapper = mountPanel(); await flushPromises()
    table(wrapper).vm.$emit('openErrorDetail', 5); await flushPromises()
    await header(wrapper, key, 1).trigger('click'); await flushPromises()
    vi.mocked(opsAPI.listErrorRecordMembers).mockRejectedValueOnce(new Error('member page failed'))
    table(wrapper, 1).findComponent(Pagination).vm.$emit('update:page', 2); await flushPromises()
    expect(wrapper.findAllComponents(OpsErrorLogTable)).toHaveLength(1)
    await retry(wrapper)
    expect(header(wrapper, key, 1).attributes('aria-sort')).toBe('ascending')
    const calls = vi.mocked(opsAPI.listErrorRecordMembers).mock.calls.length
    await header(wrapper, key, 1).trigger('click'); await flushPromises()
    expect(opsAPI.listErrorRecordMembers).toHaveBeenCalledTimes(calls + 1)
    expect(opsAPI.listErrorRecordMembers).toHaveBeenLastCalledWith(5, expect.objectContaining({ sort_by: key === 'status' ? 'status_code' : key, sort_order: 'desc' }), expect.anything())
  })
  it.each(['model', 'status'] as const)('resets both the query and indicator when sorted %s is hidden', async key => {
    const wrapper = mountPanel(); await flushPromises()
    if (key === 'status') await column(wrapper, key, true)
    await header(wrapper, key).trigger('click'); await flushPromises()
    await column(wrapper, key, false)
    expect(header(wrapper, 'created_at').attributes('aria-sort')).toBe('descending')
    expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ sort_by: 'created_at', sort_order: 'desc' }), expect.anything())
  })
})

it('aborts a pending member page when returning to the previous page and rejects its late response', async () => {
  const wrapper = mountPanel(); await flushPromises()
  table(wrapper).vm.$emit('openErrorDetail', 5); await flushPromises()
  let finish!: (value: typeof memberResult) => void
  vi.mocked(opsAPI.listErrorRecordMembers).mockImplementationOnce(() => new Promise(resolve => { finish=resolve }))
  table(wrapper, 1).findComponent(Pagination).vm.$emit('update:page', 2); await flushPromises()
  const oldSignal = vi.mocked(opsAPI.listErrorRecordMembers).mock.lastCall?.[2]?.signal
  table(wrapper, 1).findComponent(Pagination).vm.$emit('update:page', 1); await flushPromises()
  expect(oldSignal?.aborted).toBe(true)
  expect(opsAPI.listErrorRecordMembers).toHaveBeenCalledTimes(3)
  expect(opsAPI.listErrorRecordMembers).toHaveBeenLastCalledWith(5,expect.objectContaining({page:1}),expect.anything())
  finish({...memberResult,page:2,items:[{...memberResult.items[0],id:111,representative_id:111}]})
  await flushPromises()
  expect(table(wrapper,1).props('rows').map((row:OpsErrorLog)=>row.id)).toEqual([110])
  expect(table(wrapper,1).props('page')).toBe(1)
})

it('keeps loading and in-memory page changes usable when storage reads and writes throw', async () => {
  vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('storage blocked') })
  vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('storage blocked') })
  const wrapper = mountPanel(); await flushPromises()
  expect(table(wrapper).findAll('tbody tr')).toHaveLength(1)
  table(wrapper).findComponent(Pagination).findComponent(Select).vm.$emit('update:modelValue', 20); await flushPromises()
  expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ page_size: 20 }), expect.anything())
  expect(table(wrapper).findComponent(Pagination).props('pageSize')).toBe(20)
  expect(wrapper.find('[role="alert"]').exists()).toBe(false)
})

it('isolates administrator preferences and the member width key across remounts', async () => {
  localStorage.setItem('admin-ops-error-records:987651:column-widths', JSON.stringify({ message: 640 }))
  localStorage.setItem('admin-ops-error-records:987652:column-widths', JSON.stringify({ message: 360 }))
  localStorage.setItem('admin-ops-error-records:987652:members-column-widths', JSON.stringify({ message: 500 }))
  let wrapper = mountPanel(); await flushPromises()
  expect(header(wrapper, 'message').attributes('style')).toContain('width: 640px')
  expect(JSON.parse(localStorage.getItem('admin-table-layout:987651:ops-errors:widths')!)).toEqual({ message: 640 })
  const finance = wrapper.findAllComponents(Select).find(select => select.props('options').some((option: { value: unknown }) => option.value === 'only'))!
  finance.vm.$emit('update:modelValue', 'only'); finance.vm.$emit('change', 'only'); await flushPromises()
  table(wrapper).findComponent(Pagination).findComponent(Select).vm.$emit('update:modelValue', 20); await flushPromises()
  expect(localStorage.getItem('admin-ops-error-records:987651:finance')).toBe('"only"')
  wrapper.unmount(); route.query = {}; auth.user.id = 987652
  wrapper = mountPanel(); await flushPromises()
  expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ finance: 'hide', page_size: 10 }), expect.anything())
  expect(table(wrapper).props('columnWidthStorageKey')).toBe('admin-ops-error-records:987652:column-widths')
  expect(header(wrapper, 'message').attributes('style')).toContain('width: 360px')
  table(wrapper).vm.$emit('openErrorDetail', 5); await flushPromises()
  expect(table(wrapper, 1).props('columnWidthStorageKey')).toBe('admin-ops-error-records:987652:members-column-widths')
  expect(header(wrapper, 'message', 1).attributes('style')).toContain('width: 500px')
  expect(JSON.parse(localStorage.getItem('admin-table-layout:987652:ops-error-members:widths')!)).toEqual({ message: 500 })
  wrapper.unmount(); route.query = {}; auth.user.id = 987651
  wrapper = mountPanel(); await flushPromises()
  expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ finance: 'only', page_size: 20 }), expect.anything())
  expect(header(wrapper, 'message').attributes('style')).toContain('width: 640px')
})

it('opens the unique actual user balance history with actions hidden', async () => {
  const getUser = vi.spyOn(adminAPI.users, 'getById').mockResolvedValue({ id: 42, email: 'unique@example.test' } as never)
  const wrapper = mountPanel(); await flushPromises()
  await table(wrapper).findAll('button').find(button => button.text() === 'unique@example.test')!.trigger('click'); await flushPromises()
  expect(getUser).toHaveBeenCalledTimes(1)
  expect(getUser).toHaveBeenCalledWith(42, true)
  const modal = wrapper.findComponent({ name: 'UserBalanceHistoryModal' })
  expect(modal.props('show')).toBe(true)
  expect(modal.props('user')).toEqual(expect.objectContaining({ id: 42 }))
  expect(modal.props('hideActions')).toBe(true)
  expect(opsAPI.listErrorRecordMembers).not.toHaveBeenCalled()
})

it('renders recovery evidence in the existing message cell using the same GET and preserves the parent snapshot', async () => {
  const asOf = '2026-11-16T01:00:00Z'
  const scope = 'fixture-account-scope'
  const withRecovery = {
    ...record, record_category: 'request_failed', recovery_candidate_id: 5,
    recovery_candidate_at: sample.created_at, recovery_scope_key: scope
  }
  vi.mocked(opsAPI.listErrorRecords).mockResolvedValue({
    ...result, items: [withRecovery],
    recovery_window_start: '2026-11-15T00:00:00Z', recovery_as_of: asOf,
    recovery: { 5: { state: 'high_risk', latest_error_at: sample.created_at, reason: 'no_evidence', scope_key: scope } }
  })
  vi.mocked(opsAPI.listErrorRecordMembers).mockResolvedValue({
    ...memberResult, items: [{ ...memberResult.items[0], recovery_candidate_id: 110, recovery_candidate_at: sample.created_at, recovery_scope_key: scope }]
  })
  const wrapper = mountPanel(); await flushPromises()
  expect(opsAPI.listErrorRecords).toHaveBeenCalledTimes(1)
  expect(wrapper.text()).toContain('admin.ops.records.recovery.observation')
  expect(table(wrapper).get('td[data-col-key="message"]').text()).toContain('admin.ops.records.recovery.high_risk')
  expect(table(wrapper).findAll('th[data-col-key="recovery"]')).toHaveLength(0)
  expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ timezone: expect.any(String) }), expect.anything())
  const selector = wrapper.findAllComponents(Select).find(x => x.props('ariaLabel') === 'admin.ops.records.recovery.filter')!
  selector.vm.$emit('update:modelValue', 'high_risk')
  selector.vm.$emit('change', 'high_risk')
  await flushPromises()
  expect(opsAPI.listErrorRecords).toHaveBeenCalledTimes(2)
  expect(opsAPI.listErrorRecords).toHaveBeenLastCalledWith(expect.objectContaining({ recovery_state: 'high_risk' }), expect.anything())
  table(wrapper).vm.$emit('openErrorDetail', 5); await flushPromises()
  expect(opsAPI.listErrorRecords).toHaveBeenCalledTimes(2)
  expect(opsAPI.listErrorRecordMembers).toHaveBeenCalledTimes(1)
  expect(vi.mocked(opsAPI.listErrorRecordMembers).mock.lastCall?.[1]).not.toHaveProperty('recovery_state')
  expect(table(wrapper, 1).props('recordMeta')?.[110].recovery?.state).toBe('high_risk')
})

it('preserves the error record and distinctly marks recovery timeout without a second HTTP request', async () => {
  vi.mocked(opsAPI.listErrorRecords).mockResolvedValue({
    ...result, items: [{ ...record, recovery_candidate_id: 5, recovery_candidate_at: sample.created_at }],
    recovery_window_start: '2026-11-15T00:00:00Z', recovery_as_of: result.window_end,
    recovery_error: 'timeout'
  })
  const wrapper = mountPanel(); await flushPromises()
  expect(table(wrapper).text()).toContain('unavailable')
  expect(table(wrapper).text()).toContain('admin.ops.records.recovery.unverified')
  expect(table(wrapper).text()).not.toContain('admin.ops.records.recovery.high_risk')
  expect(wrapper.text()).toContain('admin.ops.records.recovery.reason_timeout')
  expect(opsAPI.listErrorRecords).toHaveBeenCalledTimes(1)
})

it('does not transfer recovery evidence across scope, across snapshot, or to unknown-age members', async () => {
  const { attachMemberRecovery } = await import('../../errorRecoveryPresentation')
  const parent = { ...record, recovery_scope_key: 'same', recovery_as_of: '2026-11-16T01:00:00Z',
    recovery_window_start: '2026-11-15T00:00:00Z', recovery: { state: 'recovered' as const } }
  const member = { ...record, representative: undefined, recovery_candidate_id: 6, recovery_scope_key: 'same', recovery_candidate_at: '2026-11-16T00:45:00Z' }
  const [same, other, later, unknown, young, nonE, midnight] = attachMemberRecovery({ ...memberResult, recovery_window_start: '2026-11-16T00:00:00Z', recovery_as_of: '2026-11-17T00:05:00Z', items: [
    member,
    { ...member, recovery_scope_key: 'other' },
    { ...member, recovery_candidate_at: '2026-11-16T01:01:00Z' },
    { ...member, recovery_scope_key: undefined },
    { ...member, recovery_scope_key: undefined, recovery_candidate_at: '2026-11-16T00:59:00Z' },
    { ...member, recovery_candidate_id: undefined, recovery_candidate_at: undefined, record_category: 'business_rejected' },
    { ...member, recovery_candidate_id: undefined, recovery_candidate_at: undefined, created_at: '2026-11-15T23:50:00Z', record_category: 'request_failed' }
  ] }, parent)
  expect([same, other, later, unknown, young].map(x => x.recovery?.state)).toEqual(['recovered','unverified','unverified','high_risk','observing'])
  expect(nonE.recovery).toBeUndefined()
  expect(midnight.recovery?.state).toBe('unverified')
})

it('keeps clear available but disables all fault values outside the two-day window', async () => {
  route.query = { errors_recovery_state: 'high_risk' }
  vi.mocked(opsAPI.listErrorRecords).mockResolvedValue({
    ...result, items: [], total: 0, total_records: 0,
    window_start: '2026-11-15T00:00:00Z', window_end: '2026-11-15T00:00:00Z',
    recovery_window_start: '2026-11-15T00:00:00Z', recovery_as_of: '2026-11-16T01:00:00Z'
  })
  const wrapper = mountPanel(); await flushPromises()
  const selector = wrapper.findAllComponents(Select).find(x => x.props('ariaLabel') === 'admin.ops.records.recovery.filter')!
  expect(selector.props('disabled')).toBe(false)
  expect(selector.props('options')).toEqual(expect.arrayContaining([
    expect.objectContaining({ value: '', disabled: false }),
    expect.objectContaining({ value: 'high_risk', disabled: true }),
    expect.objectContaining({ value: 'observing', disabled: true }),
    expect.objectContaining({ value: 'recovered', disabled: true })
  ]))
  expect(wrapper.text()).toContain('admin.ops.records.recovery.outside')
})
