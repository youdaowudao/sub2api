import { defineComponent, toRaw } from 'vue'
import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'

import type { ChannelMonitor, RunNowResponse } from '@/api/admin/channelMonitor'
import MonitorActionsCell from '@/components/admin/monitor/MonitorActionsCell.vue'
import ChannelMonitorView from '@/views/admin/ChannelMonitorView.vue'

const { listMonitors, runNow } = vi.hoisted(() => ({ listMonitors: vi.fn(), runNow: vi.fn() }))

vi.mock('@/utils/featureFlags', () => ({
  isChannelMonitorV1Mode: () => true,
  isChannelMonitorV2Mode: () => false,
  getChannelMonitorMode: () => 'v1' as const
}))
vi.mock('@/features/channel-monitor-v2/MonitorSettingsPanel.vue', () => ({
  default: { name: 'MonitorSettingsPanel', template: '<div />' }
}))
vi.mock('@/api/admin', () => ({
  adminAPI: { channelMonitor: { list: listMonitors, runNow } }
}))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: vi.fn(), showError: vi.fn() })
}))
vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

const DataTableStub = defineComponent({
  props: { data: { type: Array, default: () => [] } },
  template: '<div><div v-for="row in data" :key="row.id"><slot name="cell-actions" :row="row" /></div></div>'
})

function makeMonitor(id: number, name: string): ChannelMonitor {
  return {
    id,
    name,
    provider: 'openai',
    api_mode: 'chat_completions',
    endpoint: 'https://api.example.com',
    api_key_masked: 'sk-t***',
    primary_model: 'gpt-4o-mini',
    extra_models: [],
    group_name: '',
    enabled: true,
    interval_seconds: 60,
    jitter_seconds: 0,
    last_checked_at: null,
    created_by: 1,
    created_at: '2026-07-16T00:00:00Z',
    updated_at: '2026-07-16T00:00:00Z',
    primary_status: '',
    primary_latency_ms: null,
    availability_7d: 0,
    extra_models_status: [],
    template_id: null,
    extra_headers: {},
    body_override_mode: 'off',
    body_override: null,
    check_mode: 'probe',
    account_id: null
  }
}

function monitorResult(id: number): RunNowResponse {
  return {
    results: [{
      model: 'gpt-4o-mini',
      status: 'operational',
      latency_ms: 23,
      ping_latency_ms: null,
      message: `Monitor ${id} check evidence`,
      checked_at: '2026-07-16T00:00:00Z'
    }]
  }
}

it('runs monitors independently and displays the last completed check with its own name', async () => {
  localStorage.clear()
  let latestRows: ChannelMonitor[] = []
  listMonitors.mockImplementation(async () => {
    latestRows = [makeMonitor(1, 'Primary monitor'), makeMonitor(2, 'Secondary monitor')]
    return { items: latestRows, total: 2, page: 1, page_size: 20, pages: 1 }
  })
  const pending = new Map<number, (result: RunNowResponse) => void>()
  runNow.mockImplementation((id: number) => new Promise<RunNowResponse>(resolve => { pending.set(id, resolve) }))
  const wrapper = mount(ChannelMonitorView, {
    global: {
      stubs: {
        AppLayout: { template: '<main><slot /></main>' },
        TablePageLayout: { template: '<section><slot name="filters" /><slot name="table" /><slot name="pagination" /></section>' },
        DataTable: DataTableStub,
        BaseDialog: {
          props: { show: Boolean, title: String },
          template: '<section v-if="show" data-testid="run-result"><h2>{{ title }}</h2><slot /></section>'
        },
        MonitorFiltersBar: true,
        Pagination: true,
        ConfirmDialog: true,
        EmptyState: true,
        HelpTooltip: true,
        Toggle: true,
        MonitorFormDialog: true,
        MonitorTemplateManagerDialog: true,
        MonitorPrimaryModelCell: true
      }
    }
  })
  try {
    await flushPromises()
    const actions = () => wrapper.findAllComponents(MonitorActionsCell)
    for (const row of actions()) {
      await row.findAll('button').find(button => button.text() === 'admin.channelMonitor.runNow')!.trigger('click')
    }
    expect(runNow.mock.calls).toEqual([[1], [2]])
    expect(actions().map(row => row.props('running'))).toEqual([true, true])
    actions()[0].vm.$emit('run', actions()[0].props('row'))
    expect(runNow.mock.calls).toEqual([[1], [2]])

    const dialog = () => wrapper.get('[data-testid="run-result"]')
    const finish = async (id: number) => {
      const listCalls = listMonitors.mock.calls.length
      pending.get(id)!(monitorResult(id))
      pending.delete(id)
      await flushPromises()
      expect(listMonitors).toHaveBeenCalledTimes(listCalls + 1)
      actions().forEach((row, index) => expect(toRaw(row.props('row'))).toBe(latestRows[index]))
    }

    await finish(2)
    expect(dialog().get('h2').text()).toContain('Secondary monitor')
    expect(dialog().text()).toContain('Monitor 2 check evidence')
    expect(dialog().text()).not.toContain('Monitor 1 check evidence')
    expect(actions().map(row => row.props('running'))).toEqual([true, false])
    await finish(1)
    expect(dialog().get('h2').text()).toContain('Primary monitor')
    expect(dialog().text()).toContain('Monitor 1 check evidence')
    expect(dialog().text()).not.toContain('Monitor 2 check evidence')
    expect(actions().map(row => row.props('running'))).toEqual([false, false])
  } finally {
    wrapper.unmount()
    pending.forEach((resolve, id) => resolve(monitorResult(id)))
    await flushPromises()
  }
})
