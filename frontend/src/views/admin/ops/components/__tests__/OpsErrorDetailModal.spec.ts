import { flushPromises, shallowMount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { OpsErrorRecord } from '@/api/admin/ops'
import { formatDateTime } from '@/utils/format'
import OpsErrorDetailModal from '../OpsErrorDetailModal.vue'

const mocks = vi.hoisted(() => ({
  copyToClipboard: vi.fn(),
  getRequestErrorDetail: vi.fn(),
  listRequestErrorUpstreamErrors: vi.fn()
}))

vi.mock('@/api/admin/ops', () => ({
  opsAPI: {
    getRequestErrorDetail: mocks.getRequestErrorDetail,
    getUpstreamErrorDetail: vi.fn(),
    listRequestErrorUpstreamErrors: mocks.listRequestErrorUpstreamErrors
  }
}))

vi.mock('@/stores', () => ({
  useAppStore: () => ({ showError: vi.fn() })
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({ copyToClipboard: mocks.copyToClipboard })
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  const { default: zhOps } = await import('@/i18n/locales/zh/admin/ops')
  return {
    ...actual,
    useI18n: () => ({ t: (key: string, params?: Record<string, string | number>) => {
      const name = key.split('.').pop() || ''
      if (key.startsWith('admin.ops.errorExplanation.timeout524') || key.startsWith('admin.ops.errorExplanation.closedUpstreamTime')) {
        const value = (zhOps.ops.errorExplanation as Record<string, unknown>)[name]
        if (typeof value === 'string') return value.replace('{seconds}', String(params?.seconds ?? ''))
      }
      if (key === 'admin.ops.errorExplanation.messages.uploadInterrupted') {
        return zhOps.ops.errorExplanation.messages.uploadInterrupted
      }
      if (key.startsWith('admin.ops.errorExplanation.messages.closed')) {
        return (zhOps.ops.errorExplanation.messages as Record<string, string>)[name]
      }
      if (key === 'admin.ops.errorDetail.payloads.upload' || key === 'admin.ops.errorDetail.payloads.client') {
        return zhOps.ops.errorDetail.payloads[key.endsWith('.upload') ? 'upload' : 'client']
      }
      return key
    } })
  }
})

describe('OpsErrorDetailModal', () => {
  beforeEach(() => {
    mocks.getRequestErrorDetail.mockReset()
    mocks.listRequestErrorUpstreamErrors.mockReset()
    mocks.listRequestErrorUpstreamErrors.mockResolvedValue({ items: [] })
  })

  it('displays the latest async task evidence and real upstream status', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 92, created_at: '2026-12-18T00:00:00Z', phase: 'upstream', type: 'upstream_error',
      error_owner: 'provider', error_source: 'upstream_http', status_code: 502, upstream_status_code: 200,
      message: 'Provider failed', duration_ms: 190000, account_id: 636, account_name: 'fixture-account',
      async_task: { task_id: 'imgtask_fixture', kind: 'image', fact: 'generation', stage: 'generation', result_state: 'failed', dispatch: 'sent', observed_request_id: 'fixture-provider-id' }
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 92, errorType: 'request', record: { client_status_code: 504, upstream_status_code: 504 } as OpsErrorRecord },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()
    const task = wrapper.get('[data-testid="ops-async-task-detail"]').text()
    expect(task).toContain('imgtask_fixture')
    expect(task).toContain('fixture-provider-id')
    expect(task).toContain('190.0 s')
    expect(wrapper.text()).toContain('502')
    expect(wrapper.text()).toContain('200')
    expect(wrapper.text()).not.toContain('504')
  })

  const uploadInterruption = 'Client closed the connection before the request body was received 上传中断：请求体还没传完，客户端已断开连接。'
  const uploadProgress = '请求约 4.3 MB，31 秒内只收到 0.7 MB，随后连接断开。'
  it.each([
    { path: '/responses', message: 'Client closed the connection before the request was forwarded 请求已收完，还没转发，客户端就断开了连接。', summary: '请求已收完，转发前客户端断开连接', ms: undefined, timing: '' },
    { path: '/v1/alpha/search', message: 'Client closed the connection while waiting for the response 请求已开始处理，还没拿到结果，客户端就断开了连接。', summary: '请求已开始处理，客户端在等待结果时断开连接', ms: 131400, timing: '已记录的上游用时：131.4 秒' },
    { path: '/v1/alpha/search', message: 'Client closed the connection while waiting for the response 请求已开始处理，还没拿到结果，客户端就断开了连接。', summary: '请求已开始处理，客户端在等待结果时断开连接', ms: undefined, timing: '没有记录上游用时' },
    { path: '/v1/alpha/search', message: '', summary: '', ms: undefined, timing: '' }
  ])('shows the recorded stage for $path even when the route normally excludes explanations', async ({ path, message, summary, ms, timing }) => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 92, created_at: '2026-12-18T00:00:00Z', phase: 'request', type: 'invalid_request_error',
      error_owner: 'client', error_source: 'client_request', status_code: 499, message,
      request_path: path, upstream_latency_ms: ms
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 92, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()
    const explanation = wrapper.find('[data-testid="admin-error-explanation"]')
    expect(explanation.exists()).toBe(!!summary)
    if (summary) {
      expect(explanation.text()).toContain(summary)
      if (timing) expect(explanation.text()).toContain(timing)
      else expect(explanation.text()).not.toContain('上游用时')
    }
    wrapper.unmount()
  })
  it.each([
    { status: 499, message: uploadInterruption, body: uploadProgress, upload: true },
    { status: 499, message: 'Client closed request', body: 'Existing response', upload: false },
    { status: 499, message: 'Client closed the connection before the request body was received', body: 'Existing response', upload: false },
    { status: 408, message: 'Timed out reading request body', body: '{"error":{"message":"上传超时"}}', upload: false }
  ])('labels the diagnostic payload for $status with message "$message"', async ({ status, message, body, upload }) => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 92, created_at: '2026-12-18T00:00:00Z', phase: 'request', type: 'invalid_request_error',
      error_owner: 'client', error_source: 'client_request', status_code: status, message, error_body: body
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 92, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()

    expect(wrapper.text()).toContain(upload ? '上传情况' : '客户端响应')
    expect(wrapper.text()).not.toContain(upload ? '客户端响应' : '上传情况')
    const displayedPayload = wrapper.get('pre').text()
    if (status === 408) {
      expect(JSON.parse(displayedPayload)).toEqual(JSON.parse(body))
    } else {
      expect(displayedPayload).toBe(body)
    }
    if (upload) {
      expect(wrapper.get('[data-testid="admin-error-explanation"]').text()).toContain('客户端在上传请求体途中断开连接')
    } else {
      expect(wrapper.text()).not.toContain('客户端在上传请求体途中断开连接')
    }
    wrapper.unmount()
  })

  it('explains the recorded upstream 524 and final 499 without losing diagnostic text', async () => {
    const event = { account_id: 361, account_name: 'A-340', upstream_status_code: 524, detail: 'error code: 524' }
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 91, created_at: '2026-12-11T00:00:00Z', phase: 'upstream', type: 'upstream_error',
      error_owner: 'provider', error_source: 'upstream_http', status_code: 524, upstream_status_code: 524,
      account_id: 361, account_name: 'A-340', upstream_endpoint: '/v1/responses',
      message: 'error code: 524', error_body: '', upstream_error_detail: 'error code: 524',
      upstream_latency_ms: 125013, upstream_errors: JSON.stringify([event])
    })
    const record = { id: 91, representative_id: 91, client_status_code: 499, upstream_status_code: 524 } as OpsErrorRecord
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 91, errorType: 'request', record },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()
    const explanation = wrapper.get('[data-testid="admin-error-explanation"]')
    expect(explanation.text()).toContain('上游返回 HTTP 524')
    expect(explanation.text()).toContain('本次记录最近一次上游等待约 125 秒')
    expect(explanation.text()).toContain('499')
    expect(explanation.text()).toContain('下游已断开')
    expect(wrapper.text()).toContain('/v1/responses')
    expect(wrapper.text()).toContain('A-340')
    expect(wrapper.findAll('pre').some(pre => pre.text().includes('error code: 524'))).toBe(true)
    expect(wrapper.text()).not.toContain('admin.ops.errorDetail.rootCause')
    await wrapper.setProps({ record: undefined })
    await flushPromises()
    expect(explanation.text()).not.toContain('125 秒')
    expect(explanation.text()).not.toContain('下游已断开')
    wrapper.unmount()
  })

  it('shows the dedicated administrator diagnosis without changing the stored client response', async () => {
    const message = 'Service temporarily unavailable（服务暂时不可用，请稍后重试）'
    const body = JSON.stringify({ error: { type: 'api_error', message } })
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 90, created_at: '2026-12-11T00:00:00Z', phase: 'routing', type: 'api_error',
      error_owner: 'platform', error_source: 'gateway', status_code: 503, request_id: 'synthetic',
      message, error_body: body,
      admin_diagnostic: { kind: 'routing_selection', pool: 9, filtered: { model_not_supported: 7, runtime_blocked: 2 } }
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 90, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()
    const explanation = wrapper.get('[data-testid="admin-error-explanation"]')
    expect(explanation.text()).toContain('admin.ops.errorExplanation.diagnostic.routing_selection')
    expect(explanation.text()).toContain('admin.ops.errorExplanation.filterReasons.model_not_supported')
    expect(explanation.text()).toContain('7')
    expect(wrapper.findAll('pre').some(pre => JSON.parse(pre.text()).error?.message === message)).toBe(true)
    expect(mocks.getRequestErrorDetail).toHaveBeenCalledTimes(1)
    wrapper.unmount()
  })

  it('shows bilingual upload advice and retains the original historical client payload', async () => {
    const english = 'Request body too large, limit is 32MB'
    const message = english + ' 请求超过大小上限。请保留原会话和截图，在新会话用文字摘要继续。'
    const payload = { error: { type: 'invalid_request_error', message: english } }
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 21, created_at: '2026-12-08T00:00:00Z', phase: 'request', type: 'invalid_request_error',
      error_owner: 'client', error_source: 'client_request', status_code: 413, request_id: 'previous-upload',
      message, error_body: JSON.stringify(payload),
    })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 21, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } },
    })
    await flushPromises()

    expect(wrapper.get('div[title^="Request body too large"]').text()).toBe(message)
    expect(wrapper.text()).toContain('413')
    expect(wrapper.text()).toContain('previous-upload')
    const upstreamLabel = wrapper.findAll('div').find(node => node.text() === 'admin.ops.errorDetail.upstreamStatus')
    expect(upstreamLabel?.element.parentElement?.lastElementChild?.textContent?.trim()).toBe('—')
    expect(wrapper.findAll('pre')).toHaveLength(1)
    expect(JSON.parse(wrapper.get('pre').text())).toEqual(payload)
    wrapper.unmount()
  })

  it('prioritizes upstream root cause and deduplicates diagnostic payloads', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 1,
      created_at: '2026-08-19T00:00:00Z',
      phase: 'request',
      type: 'upstream_error',
      error_owner: 'provider',
      error_source: 'gateway',
      severity: 'P1',
      status_code: 502,
      upstream_status_code: 429,
      platform: 'openai',
      model: 'gpt-5.6',
      resolved: false,
      request_id: 'rid-1',
      message: 'All available accounts exhausted',
      error_body: '{"error":"same"}',
      upstream_error_message: 'provider rate limit exhausted',
      upstream_error_detail: '{"error":"same"}',
      upstream_errors: '[]',
      account_name: 'account',
      group_name: 'group',
      is_business_limited: false
    })

    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 1, errorType: 'request' },
      global: {
        stubs: {
          BaseDialog: { template: '<div><slot /></div>' },
          Icon: true
        }
      }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('provider rate limit exhausted')
    expect(wrapper.text()).toContain('admin.ops.errorDetail.upstreamStatus')
    expect(wrapper.text()).toContain('429')
    expect(wrapper.findAll('pre')).toHaveLength(2)
    expect(wrapper.text()).not.toContain('admin.ops.errorDetail.payloads.upstream_detail')
    expect(wrapper.find('[data-testid="error-detail-reported-headers"]').exists()).toBe(false)
  })

  it('shows the identity headers that were reported upstream and copies them', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 2,
      created_at: '2026-11-24T00:00:00Z',
      phase: 'upstream',
      error_owner: 'provider',
      status_code: 502,
      platform: 'openai',
      request_id: 'rid-2',
      upstream_errors: JSON.stringify([
        {
          account_id: 5,
          account_name: 'relay-a',
          upstream_status_code: 400,
          reported_headers: { 'x-gateway-user-id': '7' }
        }
      ])
    })

    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 2, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await flushPromises()

    const section = wrapper.get('[data-testid="error-detail-reported-headers"]')
    expect(section.text()).toContain('relay-a')
    expect(section.text()).toContain('x-gateway-user-id')
    await section.get('button').trigger('click')
    expect(mocks.copyToClipboard).toHaveBeenCalledWith(
      'x-gateway-user-id: 7',
      'admin.ops.errorDetail.reportedHeaders.copied'
    )
  })

  it('keeps the selected detail and correlated errors when older responses arrive late', async () => {
    let resolveDetail!: (value: unknown) => void
    let resolveCorrelated!: (value: unknown) => void
    mocks.getRequestErrorDetail
      .mockImplementationOnce(() => new Promise(resolve => { resolveDetail = resolve }))
      .mockResolvedValueOnce({ id: 2, message: 'current detail' })
    mocks.listRequestErrorUpstreamErrors
      .mockImplementationOnce(() => new Promise(resolve => { resolveCorrelated = resolve }))
      .mockResolvedValueOnce({ items: [{ id: 22, type: 'current correlation' }] })
    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 1, errorType: 'request' },
      global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
    })
    await wrapper.setProps({ show: false })
    await wrapper.setProps({ show: true, errorId: 2 })
    await flushPromises()
    resolveDetail({ id: 1, message: 'stale detail' })
    resolveCorrelated({ items: [{ id: 11, type: 'stale correlation' }] })
    await flushPromises()
    expect(wrapper.text()).toContain('current detail')
    expect(wrapper.text()).toContain('current correlation')
    expect(wrapper.text()).not.toContain('stale detail')
    expect(wrapper.text()).not.toContain('stale correlation')
    wrapper.unmount()
  })

  it('shows the requester alongside the account for a provider 400 in request details', async () => {
    mocks.getRequestErrorDetail.mockResolvedValue({
      id: 2,
      created_at: '2026-11-20T00:00:00Z',
      phase: 'upstream',
      type: 'upstream_error',
      error_owner: 'provider',
      status_code: 400,
      upstream_status_code: 400,
      platform: 'openai',
      account_name: 'test-provider-account',
      user_id: 42,
      user_email: 'requester@example.test'
    })

    const wrapper = shallowMount(OpsErrorDetailModal, {
      props: { show: true, errorId: 2, errorType: 'request' },
      global: {
        stubs: {
          BaseDialog: { template: '<div><slot /></div>' },
          Icon: true
        }
      }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('test-provider-account')
    expect(wrapper.text()).toContain('requester@example.test')
  })
})

it('shows the observed recovery and exact previous fault evidence without a recovery request', async () => {
  mocks.getRequestErrorDetail.mockReset()
  mocks.getRequestErrorDetail.mockResolvedValue({ id: 11, created_at: '2026-11-16T00:14:00Z', message: 'original error', status_code: 503 })
  mocks.listRequestErrorUpstreamErrors.mockReset()
  mocks.listRequestErrorUpstreamErrors.mockResolvedValue({ items: [] })
  const snapshot = {
    representative_id: 11,
    recovery_as_of: '2026-11-16T00:45:00Z',
    recovery_window_start: '2026-11-15T00:00:00Z',
    recovery: { state: 'recovered', reason: 'recorded_usage', ever_high_risk: true,
      latest_error_at: '2026-11-16T00:14:00Z',
      threshold_error_at: '2026-11-16T00:00:00Z',
      recovered_at: '2026-11-16T00:15:00Z'
    }
  } as OpsErrorRecord
  const wrapper = shallowMount(OpsErrorDetailModal, {
    props: { show: true, errorId: 11, errorType: 'request', record: snapshot },
    global: { stubs: { BaseDialog: { template: '<div><slot /></div>' }, Icon: true } }
  })
  await flushPromises()
  const section = wrapper.get('[data-testid="error-recovery-detail"]')
  expect(section.text()).toContain('admin.ops.records.recovery.previousFault')
  expect(section.text()).toContain('admin.ops.records.recovery.reason_recorded_usage')
  expect(section.text()).toContain('admin.ops.records.recovery.threshold: ' + formatDateTime(snapshot.recovery!.threshold_error_at!))
  expect(section.text()).toContain('admin.ops.records.recovery.usageTime: ' + formatDateTime(snapshot.recovery!.recovered_at!))
  expect(section.text()).toContain('admin.ops.records.recovery.asOf: ' + formatDateTime(snapshot.recovery_as_of!))
  expect(section.text()).not.toContain('admin.ops.records.recovery.high_risk')
  expect(mocks.getRequestErrorDetail).toHaveBeenCalledTimes(1)
  expect(mocks.listRequestErrorUpstreamErrors).toHaveBeenCalledTimes(1)
  wrapper.unmount()
})
