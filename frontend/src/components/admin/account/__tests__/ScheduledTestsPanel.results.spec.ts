import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, shallowMount } from '@vue/test-utils'

vi.mock('vue-i18n', async (importOriginal) => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (key: string, params?: Record<string, unknown>) => key.endsWith('outcomeCounts') ? JSON.stringify(params || {}) : key.endsWith('roundConcurrency') ? 'C:' + params?.count : key }),
}))
enableAutoUnmount(afterEach)

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason: unknown) => void
  const promise = new Promise<T>((res, rej) => { resolve = res; reject = rej })
  return { promise, resolve, reject }
}

import ScheduledTestsPanel from '../ScheduledTestsPanel.vue'
import Select from '@/components/common/Select.vue'
import WhitelistTestBatchDetails from '../WhitelistTestBatchDetails.vue'
import WhitelistBatchControls from '@/components/account/WhitelistBatchControls.vue'
import type { WhitelistTestBatch, ManualWhitelistTestRun } from '@/types'
const { listByAccount, listResults, showError, create, update, deletePlan, showSuccess } = vi.hoisted(() => ({
  listByAccount: vi.fn(), listResults: vi.fn(), showError: vi.fn(), create: vi.fn(), update: vi.fn(), deletePlan: vi.fn(), showSuccess: vi.fn(),
}))
vi.mock('@/api/admin', () => ({ adminAPI: { scheduledTests: { listByAccount, listResults, create, update, delete: deletePlan } } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError, showSuccess }) }))

async function openPanel() {
  const wrapper = shallowMount(ScheduledTestsPanel, {
    props: { show: false, accountId: 1, modelOptions: [] },
    global: { stubs: { BaseDialog: { template: '<div><slot /></div>' } } },
  })
  await wrapper.setProps({ show: true })
  await flushPromises()
  return wrapper
}
const result = (id: number) => ({ id, latency_ms: id, status: 'success', started_at: '2026-10-03T00:00:00Z' })

it('summarizes frozen outcome rows and displays legacy serial concurrency as one', async () => {
  const at = '2026-12-05T00:00:00Z'
  const fail = { status: 'failure' as const, elapsed_ms: 1, finished_at: at }
  const batch: WhitelistTestBatch = { run_id: 'R1', started_at: at, cancelled: false, models: [
    { model: 'good', status: 'success' }, { model: 'bad', status: 'failure', attempts: [fail, fail] },
    { model: 'unknown', status: 'unknown' }, { model: 'wait', status: 'waiting_retry' },
    { model: 'skip', status: 'skipped' }, { model: 'pending', status: 'pending' }, { model: 'active', status: 'running' }
  ] }
  const details = shallowMount(WhitelistTestBatchDetails, { props: { batch, draftModels: ['good'] } })
  const text = details.get('[data-testid="whitelist-outcome-counts"]').text()
  expect(text).toContain('C:1')
  for (const key of ['success', 'failure', 'unknown', 'waiting', 'skipped', 'pending', 'running']) expect(text).toContain('"' + key + '":1')
  const running = details.findAll('summary').find(summary => summary.text().startsWith('active'))!
  await details.setProps({ batch: { ...batch, cancelled: true } })
  expect(running.text()).toContain('admin.accounts.batchTest.running')
  expect(details.text()).toContain('admin.accounts.batchTest.notRetested')
  const controls = shallowMount(WhitelistBatchControls, { props: {
    batchRunning: false, quickBusy: false, testableCount: 1, manualAvailable: true, canStartManual: false, canApply: false,
    manualBusy: false, manualError: '', applied: null, concurrencyInput: '10',
    run: { plan: { id: 1, account_id: 1, model_id: '', cron_expression: '*/30 * * * *', enabled: true, batch, max_results: 50, auto_recover: false, last_run_at: null, next_run_at: at, created_at: at, updated_at: at }, result: null, applicable: false, remove_models: [] } as ManualWhitelistTestRun
  } })
  expect(controls.get<HTMLInputElement>('[data-testid="whitelist-test-concurrency"]').element.value).toBe('1')
  controls.unmount(); details.unmount()
})

describe('scheduled test result selection', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    listByAccount.mockResolvedValue([1, 2].map(id => ({ id, model_id: `model-${id}`, enabled: true })))
  })
  it('reports a failed initial plan read without claiming there are no plans', async () => {
    listByAccount.mockRejectedValueOnce(new Error('catalog unavailable'))
    const wrapper = await openPanel()
    expect(wrapper.text()).toContain('catalog unavailable')
    expect(wrapper.text()).not.toContain('admin.scheduledTests.noPlans')
  })
  it('keeps plans and their expanded history visible during a failed refresh', async () => {
    const pending = deferred<unknown>()
    listResults.mockResolvedValue([result(22)])
    const wrapper = await openPanel()
    await wrapper.findAll('.cursor-pointer')[0].trigger('click')
    await flushPromises()
    listByAccount.mockReturnValueOnce(pending.promise)
    await wrapper.findAll('button').find(button => button.text().includes('admin.accounts.batchTest.refreshResults'))!.trigger('click')
    expect(wrapper.text()).toContain('model-1')
    expect(wrapper.findAll('.cursor-pointer')).toHaveLength(2)
    pending.reject(new Error('refresh unavailable'))
    await flushPromises()
    expect(wrapper.text()).toContain('model-1')
    expect(wrapper.text()).toContain('refresh unavailable')
    expect(wrapper.text()).not.toContain('admin.scheduledTests.noPlans')
  })

  it.each(['resolve', 'reject'] as const)('ignores an old plan request that later %ss', async outcome => {
    const old = deferred<ReturnType<typeof result>[]>()
    listResults.mockReturnValueOnce(old.promise).mockResolvedValueOnce([result(22)])
    const wrapper = await openPanel()
    const headers = wrapper.findAll('.cursor-pointer')
    await headers[0].trigger('click')
    await headers[1].trigger('click')
    await flushPromises()
    const current = wrapper.html()
    if (outcome === 'resolve') old.resolve([result(11)])
    else old.reject(new Error('obsolete error'))
    await flushPromises()
    expect(wrapper.html()).toBe(current)
    expect(showError).not.toHaveBeenCalled()
  })

  it('keeps loading the current plan when the previous request completes', async () => {
    const old = deferred<ReturnType<typeof result>[]>()
    const current = deferred<ReturnType<typeof result>[]>()
    listResults.mockReturnValueOnce(old.promise).mockReturnValueOnce(current.promise)
    const wrapper = await openPanel()
    await wrapper.findAll('.cursor-pointer')[0].trigger('click')
    await wrapper.findAll('.cursor-pointer')[1].trigger('click')
    old.resolve([result(11)])
    await flushPromises()
    expect(wrapper.text()).toContain('common.loading')
    current.resolve([result(22)])
    await flushPromises()
    expect(wrapper.text()).not.toContain('common.loading')
  })

  it('invalidates a request when the same plan is collapsed and reopened', async () => {
    const old = deferred<ReturnType<typeof result>[]>()
    listResults.mockReturnValueOnce(old.promise).mockResolvedValueOnce([result(22)])
    const wrapper = await openPanel()
    const header = wrapper.findAll('.cursor-pointer')[0]
    await header.trigger('click')
    await header.trigger('click')
    await header.trigger('click')
    await flushPromises()
    const current = wrapper.html()
    old.resolve([result(11)])
    await flushPromises()
    expect(wrapper.html()).toBe(current)
  })
})

describe('scheduled whitelist plan and human-readable periods', () => {
  beforeEach(() => {
    vi.resetAllMocks()
    listByAccount.mockResolvedValue([])
  })
  async function panel(count: number) {
    const wrapper = shallowMount(ScheduledTestsPanel, {
      props: { show: true, accountId: 1, modelOptions: [{ value: 'ordinary', label: 'Ordinary' }], whitelistCount: count },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' } } },
    })
    await flushPromises()
    return wrapper
  }

  it('creates one periodic whitelist scope with a preset interval and reports an enabled schedule', async () => {
    create.mockResolvedValue({ id: 4, enabled: true, plan_kind: 'whitelist_periodic', cron_expression: '0 * * * *', model_id: '' })
    const wrapper = await panel(18)
    await wrapper.findAll('button').find(b => b.text().includes('admin.scheduledTests.addPlan'))!.trigger('click')
    wrapper.findAllComponents(Select).find(s => s.attributes('data-testid') === 'scheduled-plan-scope')!.vm.$emit('update:modelValue', 'whitelist_periodic')
    wrapper.findAllComponents(Select).find(s => s.attributes('data-testid') === 'scheduled-plan-period')!.vm.$emit('update:modelValue', '0 * * * *')
    await flushPromises()
    expect(wrapper.text()).toContain('admin.scheduledTests.whitelistDescription')
    await wrapper.get('[data-testid="scheduled-plan-create"]').trigger('click')
    await flushPromises()
    expect(create).toHaveBeenCalledWith(expect.objectContaining({ account_id: 1, plan_kind: 'whitelist_periodic', cron_expression: '0 * * * *', model_id: '', auto_recover: false }))
    expect(listByAccount).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('schedule-changed')?.at(-1)).toEqual([1, true])
    expect(wrapper.text()).toContain('admin.scheduledTests.periodHour')
  })

  it('does not create a whitelist plan when the saved whitelist has no eligible models', async () => {
    const wrapper = await panel(0)
    await wrapper.findAll('button').find(b => b.text().includes('admin.scheduledTests.addPlan'))!.trigger('click')
    wrapper.findAllComponents(Select).find(s => s.attributes('data-testid') === 'scheduled-plan-scope')!.vm.$emit('update:modelValue', 'whitelist_periodic')
    await flushPromises()
    expect(wrapper.get('[data-testid="scheduled-plan-create"]').attributes('disabled')).toBeDefined()
    expect(create).not.toHaveBeenCalled()
  })

  it('preserves an existing custom Cron expression and does not convert a single plan', async () => {
    const original = { id: 2, model_id: 'ordinary', enabled: true, cron_expression: '0 9 * * 1', max_results: 100, auto_recover: true }
    listByAccount.mockResolvedValue([original])
    update.mockResolvedValue(original)
    const wrapper = await panel(3)
    expect(wrapper.text()).toContain('admin.scheduledTests.periodCustom')
    await wrapper.get('[data-testid="scheduled-plan-edit"]').trigger('click')
    await wrapper.get('[data-testid="scheduled-plan-save"]').trigger('click')
    await flushPromises()
    expect(update).toHaveBeenCalledWith(2, { model_id: 'ordinary', cron_expression: '0 9 * * 1', enabled: true, max_results: 100, auto_recover: true })
  })
})
