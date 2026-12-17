import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import type { PaginatedResponse } from '@/types'
import type { VideoSuccessSource } from '@/api/videoModels'
import type { ChargeCheckResult, VideoTask, VideoBillingCheck, VideoBillingCheckEntry } from '@/api/admin/videoTasks'
import VideoTasksView from '../VideoTasksView.vue'
import { useAuthStore } from '@/stores/auth'

const { list, checkUpstreamCharge } = vi.hoisted(() => ({ list: vi.fn(), checkUpstreamCharge: vi.fn() }))
const source = vi.hoisted(()=>({getSource:vi.fn(),saveSource:vi.fn(),refreshSource:vi.fn(),admin:vi.fn()}))
vi.mock('@/api/videoModels',()=>({videoModelsAPI:source}))
vi.mock('@/stores/app',()=>({useAppStore:()=>({cachedPublicSettings:{}})}))
const {mode}=vi.hoisted(()=>({mode:{simple:false}}))
vi.mock('@/stores/auth', async () => {
  const { reactive } = await import('vue')
  const auth = reactive({ user: {id: 12}, token: '', logoutVersion: 0, isAuthenticated: true, isLoggingOut: false, get isSimpleMode(){return mode.simple} })
  return { useAuthStore: () => auth }
})
vi.mock('@/api/admin', () => ({ adminAPI: { videoTasks: { list, checkUpstreamCharge } } }))
const statsLocale = vi.hoisted(() => ({ value: '' }))
vi.mock('vue-i18n', async (importOriginal) => {
  const original = await importOriginal<typeof import('vue-i18n')>()
  const messages = {
    en: { videoSpecs: (await import('@/i18n/locales/en/videoSpecs')).default },
    zh: { videoSpecs: (await import('@/i18n/locales/zh/videoSpecs')).default },
  }
  const i18n = original.createI18n({ legacy: false, locale: 'en', messages })
  return {
    ...original,
    useI18n: () => ({
      te: () => true,
      locale: { value: 'en' },
      t: (key: string, values?: Record<string, unknown>) => {
        if (statsLocale.value && key.startsWith('videoSpecs.')) {
          i18n.global.locale.value = statsLocale.value as 'en' | 'zh'
          return i18n.global.t(key, values ?? {})
        }
        return values ? `${key} ${Object.values(values).join(' ')}` : key
      },
    }),
  }
})

enableAutoUnmount(afterEach)

const refund: VideoTask = {
  task_id: 'video_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa',
  user_id: 12, user_email: '', user_name: '', group_id: 15, group_name: '', account_id: 17, account_name: '', account_deleted: false,
  model: 'site-video', upstream_model: 'provider-video', seconds: 5, resolution: '480p',
  hold_amount: 2.5, status: 'failed', billing_state: 'refunded',
  failure_reason: 'tracking_expired', upstream_task_id: '',
  created_at: '2026-11-24T03:00:00Z', settled_at: '2026-11-24T08:00:00Z', risk: true,
  storage_state: null, storage_due_at: null, storage_size: null, storage_attempts: 0, storage_error: null,
  storage_versioned: false, retention_expires_at: null, storage_expired: false
}

function page(items: VideoTask[], total = items.length): PaginatedResponse<VideoTask> {
  return { items, total, page: 1, page_size: 20, pages: Math.max(1, Math.ceil(total / 20)) }
}

function render() {
  return mount(VideoTasksView, {
    global: {
      stubs: {
        BaseDialog: {props: ['show','title'], emits:['close'], template:'<section v-if="show" data-test="diagnostic-modal"><button data-test="diagnostic-close" @click="$emit(\'close\')">Close</button><slot /></section>'},
        AppLayout: { template: '<main><slot /></main>' },
        TablePageLayout: { template: '<div><slot name="filters" /><slot name="table" /><slot name="pagination" /></div>' },
        Select: {
          props: ['modelValue', 'options'],
          emits: ['update:modelValue'],
          template: '<select :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option v-for="item in options" :key="item.value" :value="item.value">{{ item.label }}</option></select>'
        },
        Pagination: {
          emits: ['update:page'],
          template: '<button data-test="next-page" @click="$emit(\'update:page\', 2)">next</button>'
        }
      }
    }
  })
}

describe('VideoTasksView', () => {
  beforeEach(() => {
    list.mockReset()
    checkUpstreamCharge.mockReset()
    source.getSource.mockReset()
    source.saveSource.mockReset()
    source.refreshSource.mockReset()
    source.admin.mockReset().mockResolvedValue({groups:[],selected:null})
    statsLocale.value = ''
    mode.simple=false
    localStorage.clear()
    vi.stubGlobal('matchMedia', () => ({
      matches: true,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn()
    }))
  })
  afterEach(() => vi.unstubAllGlobals())

  it('opens statistics settings in the model list and refreshes a newly saved URL', async()=>{
    list.mockResolvedValue(page([]))
    localStorage.setItem('auth_token','fixture.'+btoa(JSON.stringify({user_id:12,sid:'video-session'}))+'.synthetic')
    source.getSource.mockResolvedValue({statistics_url:'',enabled:false})
    const view=render()
    await flushPromises()
    expect(source.getSource).not.toHaveBeenCalled()
    expect(view.find('[data-test="success-settings"]').exists()).toBe(false)
    await view.get('[data-testid="video-models-tab"]').trigger('click')
    await view.get('[data-test="success-settings"]').trigger('click')
    await flushPromises()
    const panel=view.get('[data-test="success-form"]')
    const toggle=panel.get('input[type="checkbox"]')
    expect(toggle.element).toHaveProperty('checked',false)
    expect(panel.get('[data-test="refresh-success"]').attributes('disabled')).toBeDefined()
    const saved={statistics_url:'https://statistics.example.test/feed',enabled:true}
    source.saveSource.mockResolvedValue(saved)
    source.refreshSource.mockResolvedValue(saved)
    await panel.get('input[type="url"]').setValue(saved.statistics_url)
    await toggle.setValue(true)
    await panel.trigger('submit')
    await flushPromises()
    expect(source.saveSource).toHaveBeenCalledWith(saved,expect.anything())
    expect(source.refreshSource).toHaveBeenCalledTimes(1)
    await panel.get('[data-test="refresh-success"]').trigger('click')
    await flushPromises()
    expect(source.refreshSource).toHaveBeenCalledTimes(2)
    statsLocale.value = 'en'
    for (const [reason, message] of [
      ['VIDEO_SUCCESS_BUSY', 'Statistics are being updated. Try again shortly.'],
      ['VIDEO_SUCCESS_READ', 'Update failed. Check the URL and data format and try again.'],
    ]) {
      source.refreshSource.mockRejectedValueOnce({ reason, message: '原始错误' })
      await panel.get('[data-test="refresh-success"]').trigger('click')
      await flushPromises()
      expect(view.get('[data-test="stats-message"]').text()).toBe(message)
      expect(view.text()).not.toContain('videoSpecs.sourceRefreshed')
    }
    await panel.get('input[type="url"]').setValue('http://public.example.test')
    source.saveSource.mockRejectedValueOnce({reason:'VIDEO_SUCCESS_URL',message:'原始错误'})
    await panel.trigger('submit')
    await flushPromises()
    expect(view.get('[data-test="stats-message"]').text()).toContain('public HTTPS URL')
    expect(source.refreshSource).toHaveBeenCalledTimes(4)
    expect(list).toHaveBeenCalledTimes(1)
  })

  it('keeps query keys bound to the edited domain and reports scheduled failures', async () => {
    list.mockResolvedValue(page([]))
    localStorage.setItem('auth_token', 'fixture.' + btoa(JSON.stringify({ user_id: 12, sid: 'video-session' })) + '.synthetic')
    statsLocale.value = 'zh'
    const saved = {
      statistics_url: '', enabled: true, daily_runs: 2,
      video_stats_sources: [{ host: 'old.example.test', metric: 'success', secret_configured: true,
        last_at: '2026-12-15T00:00:00Z', last_result: 'failed', last_reason: 'denied', http_status: 401 }],
    }
    source.getSource.mockResolvedValue(saved)
    const view = render()
    await flushPromises()
    await view.get('[data-testid="video-models-tab"]').trigger('click')
    await view.get('[data-test="success-settings"]').trigger('click')
    await flushPromises()
    const panel = view.get('[data-test="success-form"]')
    expect(panel.get('[data-test="stats-status"]').text()).toContain('查询被拒绝（401），请核对查询权限')
    expect(panel.find('[data-test="refresh-success"]').exists()).toBe(false)
    expect(panel.text()).toContain('不要填视频生成密钥')
    expect(panel.text()).toContain('更换域名时不会沿用原密钥')
    const password = panel.get<HTMLInputElement>('[data-test="stats-key"]')
    expect(password.element.value).toBe('')
    await password.setValue('synthetic-read-key')
    await panel.get('[data-test="stats-host"]').setValue('new.example.test')
    expect(password.element.value).toBe('')
    await panel.get('[data-test="stats-counts"]').setValue(true)
    await panel.get('[data-test="stats-daily-runs"]').setValue(3)
    source.saveSource.mockResolvedValue({
      statistics_url: '', enabled: true, daily_runs: 3, show_counts_to_users: true,
      video_stats_sources: [{ host: 'new.example.test', metric: 'success', secret_configured: false }],
    })
    source.refreshSource.mockResolvedValue({
      statistics_url: '', enabled: true, daily_runs: 3, show_counts_to_users: true,
      video_stats_sources: [{ host: 'new.example.test', metric: 'success', last_at: '2026-12-15T01:00:00Z', last_result: 'success' }],
    })
    await panel.trigger('submit')
    await flushPromises()
    expect(source.saveSource).toHaveBeenCalledWith({
      statistics_url: '', enabled: true, daily_runs: 3, show_counts_to_users: true,
      video_stats_sources: [{ host: 'new.example.test', metric: 'success' }],
    }, expect.anything())
    expect(source.refreshSource).toHaveBeenCalledTimes(1)
    expect(source.refreshSource).toHaveBeenCalledWith(expect.anything(), 'new.example.test')
  })

  it('updates only the requested saved domain with scheduling off and shows its model matches', async () => {
    list.mockResolvedValue(page([]))
    localStorage.setItem('auth_token', 'fixture.' + btoa(JSON.stringify({ user_id: 12, sid: 'video-session' })) + '.synthetic')
    const group = {id:15,name:'Video',enabled:true,models:[],issues:[],price_cards:[],model_costs:{},presentation:{},price_warning_margin_percent:50}
    const other = {...group,id:16,name:'Other'}
    const groups = [group,other]
    const lastAt = '2026-12-15T01:00:00Z'
    source.admin.mockResolvedValueOnce({groups,selected:group}).mockResolvedValueOnce({
      groups, selected: {...group, stats_matches: {'one.example.test': {total:9, matched:8, collected_at:lastAt}}},
    }).mockResolvedValueOnce({groups,selected:other}).mockResolvedValueOnce({groups,selected:group})
    const sites = [{host:'one.example.test',metric:'output'}, {host:'two.example.test',metric:'success'}]
    source.getSource.mockResolvedValue({statistics_url:'',enabled:false,video_stats_sources:sites})
    source.refreshSource.mockResolvedValue({statistics_url:'',enabled:false,
      video_stats_sources:[{...sites[0],last_at:lastAt,last_result:'success'},sites[1]]})
    const view = render()
    await view.get('[data-testid="video-models-tab"]').trigger('click')
    await view.get('[data-test="success-settings"]').trigger('click')
    await flushPromises()
    const rows = view.findAll('[data-test="stats-site"]')
    await rows[0].get('[data-test="refresh-stats-site"]').trigger('click')
    await flushPromises()
    expect(source.refreshSource).toHaveBeenCalledTimes(1)
    expect(source.refreshSource).toHaveBeenCalledWith(expect.anything(), 'one.example.test')
    expect(source.admin).toHaveBeenCalledTimes(2)
    expect(source.admin).toHaveBeenLastCalledWith(15,expect.anything(),true)
    expect(rows[0].get('[data-test="stats-status"]').text()).toContain('videoSpecs.statsMatched 9 8 1')
    expect(rows[1].get('[data-test="stats-status"]').text()).toContain('videoSpecs.statsNotChecked')
    const groupSelect = view.get('[data-testid="video-catalog-group"]')
    await groupSelect.setValue(16)
    await flushPromises()
    await groupSelect.setValue(15)
    await flushPromises()
    expect(rows[0].get('[data-test="stats-status"]').text()).not.toContain('videoSpecs.statsMatched')
    expect(source.admin).toHaveBeenCalledTimes(4)
  })

  it('checks each source once on first enable, reports a partial failure and skips frequency-only changes', async () => {
    list.mockResolvedValue(page([]))
    localStorage.setItem('auth_token', 'fixture.' + btoa(JSON.stringify({ user_id: 12, sid: 'video-session' })) + '.synthetic')
    statsLocale.value = 'zh'
    const sites: NonNullable<VideoSuccessSource['video_stats_sources']> = [
      { host: 'one.example.test', metric: 'output', secret_configured: false },
      { host: 'two.example.test', metric: 'success', secret_configured: true },
    ]
    const initial = { statistics_url: '', enabled: false, daily_runs: 2, video_stats_sources: sites }
    const enabled = { ...initial, enabled: true }
    const lastAt = '2026-12-15T01:00:00Z'
    const denied = { ...sites[0], last_at: lastAt, last_result: 'failed', last_reason: 'denied', http_status: 403 }
    const refreshed = { ...enabled, video_stats_sources: [denied, {...sites[1],last_at:lastAt,last_result:'success'}] }
    source.getSource.mockResolvedValue(initial)
    source.saveSource.mockResolvedValueOnce(enabled).mockResolvedValueOnce({...refreshed,daily_runs:3})
    source.refreshSource.mockResolvedValueOnce({...enabled,video_stats_sources:[denied,sites[1]]}).mockResolvedValueOnce(refreshed)
    const view = render()
    await view.get('[data-testid="video-models-tab"]').trigger('click')
    await view.get('[data-test="success-settings"]').trigger('click')
    await flushPromises()
    const panel = view.get('[data-test="success-form"]')
    await panel.get('[data-test="stats-enabled"]').setValue(true)
    await panel.trigger('submit')
    await flushPromises()
    expect(source.refreshSource.mock.calls.map(([,host])=>host)).toEqual(['one.example.test','two.example.test'])
    const rows = panel.findAll('[data-test="stats-status"]')
    expect(rows[0].text()).toContain('查询被拒绝（403）')
    expect(rows[1].text()).toContain('已读取型号汇总')
    await panel.get('[data-test="stats-daily-runs"]').setValue(3)
    await panel.trigger('submit')
    await flushPromises()
    expect(source.refreshSource).toHaveBeenCalledTimes(2)
  })

  it.each(['before refresh','during refresh','during group change','with the zero threshold field cleared'])('preserves the model-list context %s', async (timing) => {
    list.mockResolvedValue(page([]))
    localStorage.setItem('auth_token', 'fixture.' + btoa(JSON.stringify({ user_id: 12, sid: 'video-session' })) + '.synthetic')
    const cleared = timing === 'with the zero threshold field cleared'
    const first = {id:15,name:'First',enabled:true,models:[],issues:[],price_cards:[],model_costs:{},presentation:{},price_warning_margin_percent:cleared?0:50}
    const second = {...first,id:16,name:'Second'}
    const groups = [first,second]
    let finishCatalog!: (value: {groups: typeof groups; selected: typeof first}) => void
    const pendingCatalog = new Promise<{groups: typeof groups; selected: typeof first}>(resolve => { finishCatalog = resolve })
    source.admin.mockResolvedValueOnce({groups,selected:first}).mockReturnValueOnce(pendingCatalog)
    const initial: VideoSuccessSource = {statistics_url:'',enabled:true,video_stats_sources:[{host:'one.example.test',metric:'success',secret_configured:false}]}
    let finishRefresh!: (data: VideoSuccessSource) => void
    source.getSource.mockResolvedValue(initial)
    source.refreshSource.mockReturnValueOnce(new Promise(resolve => { finishRefresh = resolve }))
    const view = render()
    await view.get('[data-testid="video-models-tab"]').trigger('click')
    await view.get('[data-test="success-settings"]').trigger('click')
    await flushPromises()
    const line = view.get<HTMLInputElement>('input[aria-label="videoSpecs.lineTitle"]')
    await view.get('[data-test="refresh-stats-site"]').trigger('click')
    if (timing === 'before refresh') await line.setValue(65)
    if (cleared) await line.setValue('')
    if (timing === 'during group change') await view.get('[data-testid="video-catalog-group"]').setValue(16)
    finishRefresh({...initial,video_stats_sources:[{...initial.video_stats_sources![0],last_at:'2026-12-15T01:00:00Z',last_result:'success'}]})
    await flushPromises()
    if (timing === 'during refresh') await line.setValue(65)
    finishCatalog({groups,selected:timing === 'during group change' ? second : first})
    await flushPromises()
    expect(source.admin).toHaveBeenCalledTimes(timing === 'before refresh' || cleared ? 1 : 2)
    if (timing === 'during group change') {
      expect(source.admin).toHaveBeenLastCalledWith(16,expect.anything())
      expect(view.get<HTMLSelectElement>('[data-testid="video-catalog-group"]').element.value).toBe('16')
    } else {
      expect(line.element.value).toBe(cleared?'':'65')
    }
    expect(view.get('[data-test="stats-status"]').text()).toContain('videoSpecs.statsChecked')
  })

  it('keeps new net evidence independent of legacy risk and refreshes only a changed filter membership', async () => {
    const entry:VideoBillingCheckEntry={estimated_at_quantity:'0.01000000',maximum_estimate:'1.00000000',net_cost:'0.00000000',cost_difference:'-0.01000000',actual_profit:'2.50000000',estimated_profit:'2.49000000',stats_cost:'0.00000000',stats_cost_source:'final_net',cost_source:'final_net',net_quality:'final',flags:[],reference_seconds:null,checked_at:'2026-11-24T08:00:00Z'}
    const check:VideoBillingCheck={state:'verified',flags:[],can_review:true,settlement:entry,review:null}
    const original={...refund,billing_check:check}
    list.mockResolvedValue(page([original]))
    const view=render();await flushPromises()
    expect(view.get('[data-testid="video-task-cost"]').text()).toContain('¥0.00000000')
    expect(view.get('[data-testid="video-task-profit"]').text()).toContain('¥2.50000000')
    const changed={...check,state:'alert',flags:['changed_after_settlement']}
    checkUpstreamCharge.mockResolvedValueOnce({outcome:'confirmed',risk:false,billing_check:changed})
    await view.get('[data-testid="video-net-check"]').trigger('click');await flushPromises()
    expect(checkUpstreamCharge).toHaveBeenCalledWith(refund.task_id,'net_v1')
    expect(view.get('[data-testid="video-billing-check"]').text()).toContain('changed_after_settlement')
    expect(view.get('[data-testid="check-upstream-charge"]').exists()).toBe(true)
    expect(list).toHaveBeenCalledTimes(1)
    list.mockResolvedValueOnce(page([{...refund,billing_check:check}]))
    const filter=view.findAll('select').find(x=>x.find('option[value="verified"]').exists())!
    await filter.setValue('verified');await flushPromises()
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({billing_check:'verified'}))
    checkUpstreamCharge.mockResolvedValueOnce({outcome:'confirmed',risk:false,billing_check:changed})
    list.mockResolvedValueOnce(page([],0))
    await view.get('[data-testid="video-net-check"]').trigger('click');await flushPromises()
    expect(list).toHaveBeenCalledTimes(3)
    expect(view.find('[data-testid="video-net-check"]').exists()).toBe(false)
  })

  it('does not turn a missing amount into a micro charge or profit', async () => {
    const entry: VideoBillingCheckEntry = {estimated_at_quantity:null,maximum_estimate:null,net_cost:null,cost_difference:null,actual_profit:null,estimated_profit:null,stats_cost:null,stats_cost_source:'legacy_unknown',cost_source:'unknown',net_quality:'unknown',flags:[],reference_seconds:null,checked_at:null,micro:{net_cost:'+',estimated_profit:'-',stats_cost:'+'}}
    list.mockResolvedValue(page([{...refund,billing_check:{state:'alert',flags:['evidence_unreadable'],can_review:false,settlement:entry,review:null}}]))
    const view=render();await flushPromises()
    expect(view.get('[data-testid="video-task-cost"]').text()).toContain('—')
    expect(view.get('[data-testid="video-task-profit"]').text()).toContain('—')
    expect(view.get('[data-testid="video-billing-check"]').text()).not.toContain('<0.00000001')
  })

  it('sorts existing video costs in each direction without changing the page request', async () => {
    const second = { ...refund, task_id: 'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', hold_amount: 8 }
    list.mockResolvedValue(page([refund, second], 100))
    const view = render()
    await flushPromises()
    const header = view.get('th[data-col-key="hold_amount"] button')
    await header.trigger('click')
    expect(view.findAll('tbody tr').map(row => row.attributes('data-row-id'))).toEqual([second.task_id, refund.task_id])
    await header.trigger('click')
    expect(view.findAll('tbody tr').map(row => row.attributes('data-row-id'))).toEqual([refund.task_id, second.task_id])
    expect(view.text()).toContain('admin.sort.currentPage')
    expect(list).toHaveBeenCalledTimes(1)
    expect(checkUpstreamCharge).not.toHaveBeenCalled()
  })

  it('sorts displayed actual and estimated costs and signed profits rather than frozen maxima', async () => {
    const entry = (cost: string | null, profit: string | null): VideoBillingCheckEntry => ({estimated_at_quantity:null,maximum_estimate:null,net_cost:cost,cost_difference:null,actual_profit:profit,estimated_profit:null,stats_cost:null,stats_cost_source:'final_net',cost_source:'final_net',net_quality:'final',flags:[],reference_seconds:null,checked_at:null})
    const make = (id: string, legacyCost: number, legacyProfit: number, costs: VideoBillingCheckEntry): VideoTask => ({...refund,task_id:'video_'+id.repeat(32),upstream_cost:legacyCost,profit:legacyProfit,billing_check:{state:'verified',can_review:false,flags:[],settlement:costs,review:null}})
    const a = make('a',2,5,entry('2.00000000','-2.00000000'))
    const b = make('b',3,-5,entry('1.00000000','1.00000000'))
    const c = make('c',4,6,entry('0.00000001','0.00000000'))
    c.billing_check!.settlement!.micro = {net_cost:'+',actual_profit:'-'}
    const d = make('d',1,7,entry(null,null))
    const fixed = make('e',6,9,{...entry(null,null),fixed_estimate:'1.50000000',estimated_profit:'-1.00000000',basis:'fixed',cost_source:'fixed_estimate',net_quality:'unknown'})
    const f = make('f',999999999999,999999999999,entry('999999999999.12345678','999999999999.12345677'))
    const g = make('0',999999999999,999999999999,entry('999999999999.12345677','999999999999.12345678'))
    list.mockResolvedValue(page([a,b,c,d,fixed,f,g]))
    const view=render();await flushPromises()
    const microRow=view.get(`[data-row-id="${c.task_id}"]`)
    expect(microRow.get('[data-testid="video-task-cost"]').text()).toContain('¥<0.00000001')
    expect(microRow.get('[data-testid="video-task-profit"]').text()).toContain('−¥<0.00000001')
    const order=()=>view.findAll('tbody tr').map(r=>r.attributes('data-row-id'))
    const costs=view.get('th[data-col-key="upstream_cost"] button')
    await costs.trigger('click')
    expect(order()).toEqual([f.task_id,g.task_id,a.task_id,fixed.task_id,b.task_id,c.task_id,d.task_id])
    await costs.trigger('click')
    expect(order()).toEqual([c.task_id,b.task_id,fixed.task_id,a.task_id,g.task_id,f.task_id,d.task_id])
    const profits=view.get('th[data-col-key="profit"] button')
    await profits.trigger('click')
    expect(order()).toEqual([g.task_id,f.task_id,b.task_id,c.task_id,fixed.task_id,a.task_id,d.task_id])
    await profits.trigger('click')
    expect(order()).toEqual([a.task_id,fixed.task_id,c.task_id,b.task_id,f.task_id,g.task_id,d.task_id])
    const red=view.findAll('[data-testid="video-task-profit"]').filter(node=>node.classes().includes('text-red-600'))
    expect(red).toHaveLength(3)
    expect(list).toHaveBeenCalledTimes(1)
    expect(checkUpstreamCharge).not.toHaveBeenCalled()
  })

  it.each([
    { desktop: true, simple: false }, { desktop: false, simple: false },
    { desktop: true, simple: true }, { desktop: false, simple: true }
  ])('renders original and diagnostic ID histories in desktop=$desktop simple=$simple without changing GET or checks', async ({ desktop, simple }) => {
    vi.stubGlobal('matchMedia', () => ({
      matches: desktop,
      addEventListener: vi.fn(),
      removeEventListener: vi.fn()
    }))
    mode.simple = simple
    const first = 'record-' + 'a'.repeat(121)
    const latest = 'record-' + 'b'.repeat(121)
    const taskID = 'returned-task-only'
    const records: VideoTask[] = [
      {...refund, upstream_task_id: 'original-query', upstream_status_ids: {
        id: { first, latest }, task_id: { first: taskID, latest: taskID }
      }},
      {...refund, task_id:'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', upstream_task_id:'another-original'},
      {...refund, task_id:'video_cccccccccccccccccccccccccccccccc', upstream_status_ids: null},
    ]
    list.mockResolvedValue(page(records))
    const view = render()
    await flushPromises()
    expect(view.text()).toContain('admin.videoTasks.columns.upstream_task_id')
    expect(view.findAll('[data-testid="video-original-query-id"]').map(node => node.text())).toEqual(['original-query', 'another-original', '—'])
    const diagnostic = view.get('[data-testid="video-status-ids"]')
    expect(view.findAll('[data-testid="video-status-ids"]')).toHaveLength(1)
    const id = diagnostic.get('[data-testid="video-status-id-id"]')
    expect(id.text()).toContain('admin.videoTasks.statusIDs.id')
    expect(id.get('[data-testid="video-status-id-first"]').text()).toBe(first)
    expect(id.get('[data-testid="video-status-id-latest"]').text()).toBe(latest)
    const returnedTaskID = diagnostic.get('[data-testid="video-status-id-task_id"]')
    expect(returnedTaskID.text()).toContain('admin.videoTasks.statusIDs.task_id')
    expect(returnedTaskID.get('[data-testid="video-status-id-first"]').text()).toBe(taskID)
    expect(returnedTaskID.find('[data-testid="video-status-id-latest"]').exists()).toBe(false)
    expect(diagnostic.text()).toContain('admin.videoTasks.statusIDs.help')
    expect(diagnostic.find('a').exists()).toBe(false)
    expect(diagnostic.find('button').exists()).toBe(false)
    expect(diagnostic.text()).not.toContain('original-query')
    expect(list).toHaveBeenCalledTimes(1)
    expect(checkUpstreamCharge).not.toHaveBeenCalled()
    if (!simple) {
      checkUpstreamCharge.mockResolvedValueOnce({ outcome: 'no_record', reason: 'no_record', risk: true })
      await view.findAll('[data-testid="check-upstream-charge"]')[0].trigger('click')
      await flushPromises()
      expect(checkUpstreamCharge).toHaveBeenCalledWith(refund.task_id)
      expect(list).toHaveBeenCalledTimes(1)
    } else {
      expect(view.find('[data-testid="check-upstream-charge"]').exists()).toBe(false)
    }
  })

  it('displays safe managed storage states and reasons in the original list, without new requests', async () => {
    const managed: VideoTask = {
      ...refund, status: 'completed', billing_state: 'charged', risk: false, failure_reason: '',
      storage_state: 'pending', storage_due_at: '2026-11-29T00:00:00Z', retention_expires_at: 1796000000,
    }
    const records: VideoTask[] = [
      refund,
      managed,
      {...managed, storage_attempts: 2, storage_error: 'upload_failed'},
      {...managed, storage_state: 'stored', storage_size: 1024, storage_attempts: 1},
      {...managed, storage_state: 'failed', storage_due_at: null, storage_error: 'retry_exhausted'},
      {...managed, storage_state: 'failed', storage_size: 1024, storage_error: 'cleanup_failed'},
      {...managed, storage_state: 'stored', storage_size: 1024, storage_expired: true, storage_error: 'target_changed'},
      {...managed, storage_state: 'stored', storage_size: 1024, storage_expired: true},
      {...managed, storage_state: 'deleted', storage_expired: true, storage_due_at: null, storage_versioned: true}
    ].map((row, index) => ({...row, task_id: 'video_' + index.toString(16).padStart(32, '0')})) as VideoTask[]
    list.mockResolvedValue(page(records))
    const view = render()
    await flushPromises()
    expect(view.findAll('[data-testid="video-storage-state"]').map(node => node.text())).toEqual(
      ['legacy', 'pending', 'retry', 'stored', 'failed', 'cleanupPending', 'expiredCleanupFailed', 'expiredCleanupPending', 'deleted']
        .map(state => 'admin.videoTasks.storage.states.' + state)
    )
    const rows = view.findAll('tbody tr')
    expect(rows[3].text()).toContain('admin.videoTasks.storage.expiresAt')
    expect(rows[3].text()).toContain('admin.videoTasks.storage.size 1 KB')
    expect(rows[3].text()).toContain('admin.videoTasks.storage.attempts 1')
    expect(rows[2].text()).toContain('admin.videoTasks.storage.reasons.upload_failed')
    expect(rows[5].text()).toContain('admin.videoTasks.storage.reasons.cleanup_failed')
    expect(rows[6].text()).toContain('admin.videoTasks.storage.reasons.target_changed')
    expect(rows[8].text()).toContain('admin.videoTasks.storage.versioned')
    const storageHeader = view.get('th[data-col-key="storage_state"] button')
    await storageHeader.trigger('click')
    expect(view.findAll('[data-testid="video-storage-state"]').map(node => node.text())).toEqual(
      ['stored', 'retry', 'pending', 'legacy', 'failed', 'expiredCleanupPending', 'expiredCleanupFailed', 'deleted', 'cleanupPending'].map(state => 'admin.videoTasks.storage.states.' + state)
    )
    expect(list).toHaveBeenCalledTimes(1)
    expect(checkUpstreamCharge).not.toHaveBeenCalled()
  })

  it('distinguishes zero, negative profit and unknown; hides both columns in simple mode', async()=>{
    list.mockResolvedValue(page([
      {...refund, upstream_cost: 0},
      {...refund, task_id:'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',status:'completed',billing_state:'charged',upstream_cost:3,profit:-0.5},
      {...refund, task_id:'video_cccccccccccccccccccccccccccccccc',status:'completed',billing_state:'charged',upstream_cost:2.5,profit:0},
    ]))
    const view=render();await flushPromises()
    const rows=view.findAll('tbody tr')
    expect(rows[0].text()).toContain('¥0.00000000')
    expect(rows[0].text()).toContain('—')
    expect(rows[1].text()).toContain('¥-0.50000000')
    expect(rows[2].text()).toContain('¥0.00000000')
    mode.simple=true;view.unmount()
    const simple=render();await flushPromises()
    expect(simple.text()).not.toContain('admin.videoTasks.columns.upstream_cost')
    expect(simple.text()).not.toContain('admin.videoTasks.columns.profit')
  })
  it('renders exact partial customer billing without re-rounding', async () => {
    list.mockResolvedValue(page([{...refund,status:'completed',billing_state:'charged',billing:{state:'charged',maximum_amount:'999999999999.12345678',charged_amount:'999999999999.12345677',refunded_amount:'0.00000001',basis:'fixed',reference_seconds:null}}]))
    const view=render();await flushPromises()
    expect(view.text()).toContain('¥999999999999.12345678')
    expect(view.text()).toContain('¥999999999999.12345677')
    expect(view.text()).toContain('¥0.00000001')
  })
  it('renders the original freeze and warns about provider cost only where returned by the API', async () => {
    const completed: VideoTask = {
      ...refund, task_id: 'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', status: 'completed',
      billing_state: 'charged', upstream_task_id: 'safe-provider-id', failure_reason: '', risk: false
    }
    list.mockResolvedValue(page([refund, completed]))
    const view = render()
    await flushPromises()
    expect(list).toHaveBeenCalledTimes(1)
    const [failedRow, completedRow] = view.findAll('tbody tr')
    expect(failedRow.text()).toContain('2.5000')
    expect(failedRow.text()).toContain('admin.videoTasks.reasons.tracking_expired')
    expect(failedRow.text()).toContain('admin.videoTasks.providerCostBadge')
    expect(failedRow.text()).not.toContain('safe-provider-id')
    expect(completedRow.text()).toContain('safe-provider-id')
    expect(completedRow.text()).not.toContain('admin.videoTasks.providerCostBadge')
  })

  it('shows names and filterable IDs and preserves column choices across remounts', async () => {
    const normal = { ...refund, user_email: 'customer@example.com', user_name: 'Customer', group_name: 'Video group', account_name: 'Video account' }
    const deleted = { ...normal, task_id: 'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', account_name: 'Old account', account_deleted: true }
    list.mockResolvedValue(page([normal, deleted, refund]))
    let view = render()
    await flushPromises()
    const rows = view.findAll('tbody tr')
    expect(rows[0].text()).toContain('customer@example.com')
    expect(rows[0].text()).toContain('Customer')
    expect(rows[0].text()).toContain('Video account')
    expect(rows[0].text()).toContain('Video group')
    expect(rows[1].text()).toContain('Old account')
    expect(rows[1].text()).toContain('admin.videoTasks.deleted')
    expect(rows[2].text()).toContain('admin.videoTasks.deletedAccount')
    for (const row of rows) for (const id of ['#12', '#15', '#17']) expect(row.text()).toContain(id)
    async function openColumns() {
      await view.get('button[title="admin.videoTasks.columnSettings"]').trigger('click')
    }
    function option(key: string) {
      return view.findAll('button[aria-pressed]').find(button => button.text() === 'admin.videoTasks.columns.' + key)!
    }
    await openColumns()
    expect(option('task_id')).toBeUndefined()
    await option('account_id').trigger('click')
    expect(view.text()).toContain('Video group')
    expect(view.text()).not.toContain('Video account')
    expect(list).toHaveBeenCalledTimes(1)
    view.unmount()
    view = render()
    await flushPromises()
    expect(view.text()).toContain('Video group')
    expect(view.text()).not.toContain('Video account')
    await openColumns()
    await option('account_id').trigger('click')
    view.unmount()
    view = render()
    await flushPromises()
    expect(view.text()).toContain('Video account')
    expect(view.text()).toContain(normal.task_id)
  })

  it('returns to the first page for filters and ignores an older failed response', async () => {
    list.mockResolvedValueOnce(page([refund], 31))
    const view = render()
    await flushPromises()

    let rejectOld!: (reason: Error) => void
    list.mockImplementationOnce(() => new Promise((_resolve, reject) => { rejectOld = reject }))
    await view.get('[data-test="next-page"]').trigger('click')
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ page: 2 }))
    list.mockResolvedValueOnce(page([]))
    await view.get('select').setValue('confirmation')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({ page: 1, status: 'confirmation' }))
    expect(view.text()).toContain('admin.videoTasks.empty')
    rejectOld(new Error('superseded'))
    await flushPromises()
    expect(view.text()).not.toContain('admin.videoTasks.loadFailed')
    expect(view.text()).not.toContain(refund.task_id)
  })

  it('allows retry after a failure with the current filters', async () => {
    list.mockRejectedValueOnce(new Error('local fixture outage'))
    const view = render()
    await flushPromises()
    expect(view.text()).toContain('admin.videoTasks.loadFailed')
    expect(view.text()).not.toContain('admin.videoTasks.empty')
    list.mockResolvedValueOnce(page([refund]))
    await view.get('[data-test="retry-video-tasks"]').trigger('click')
    await flushPromises()
    expect(view.text()).toContain(refund.task_id)
    expect(view.text()).not.toContain('admin.videoTasks.loadFailed')
  })

  it('identifies invalid filters without requesting a list and accepts corrected values', async () => {
    list.mockResolvedValue(page([refund]))
    const view = render()
    await flushPromises()
    const [userID, taskID] = view.findAll('form input[type=text]')
    const form = view.get('form')

    for (const invalid of ['word', '0', '9223372036854775808']) {
      await userID.setValue(invalid)
      await form.trigger('submit')
      expect(view.text()).toContain('admin.videoTasks.invalidUserId')
      expect(view.text()).toContain(refund.task_id)
      expect(list).toHaveBeenCalledTimes(1)
    }
    await userID.setValue('9223372036854775807')
    await taskID.setValue('video_not_a_site_task_id')
    await form.trigger('submit')
    expect(view.text()).toContain('admin.videoTasks.invalidTaskId')
    expect(view.text()).toContain(refund.task_id)
    expect(view.text()).not.toContain('admin.videoTasks.loadFailed')
    expect(view.find('[data-test="retry-video-tasks"]').exists()).toBe(false)
    expect(list).toHaveBeenCalledTimes(1)

    await taskID.setValue(refund.task_id)
    await form.trigger('submit')
    await flushPromises()
    expect(list).toHaveBeenCalledTimes(2)
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({
      user_id: '9223372036854775807', task_id: refund.task_id
    }))
    expect(view.text()).not.toContain('admin.videoTasks.invalidTaskId')
    expect(view.text()).toContain(refund.task_id)
  })

  it('ignores old rows that arrive after the latest filter results', async () => {
    let resolveOld!: (value: PaginatedResponse<VideoTask>) => void
    list.mockImplementationOnce(() => new Promise(resolve => { resolveOld = resolve }))
    const view = render()
    list.mockResolvedValueOnce(page([]))
    await view.get('select').setValue('completed')
    await flushPromises()
    resolveOld(page([refund]))
    await flushPromises()
    expect(view.text()).toContain('admin.videoTasks.empty')
    expect(view.text()).not.toContain(refund.task_id)
  })
  const positive = {
    checked_at: '2026-11-29T08:00:00Z', quota: '9223372036854775807',
    quota_per_unit: '1', amount: '9223372036854775807', ratio_checked_at: '2026-11-29T08:00:00Z', display_type: 'USD'
  }
  const zero = { checked_at: '2026-11-29T08:00:00Z', quota: '0' }

  it('only checks on click, disables only that row, and updates exact string amounts', async () => {
    const second = { ...refund, task_id: 'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb' }
    list.mockResolvedValue(page([{ ...refund }, second]))
    let finish!: (value: ChargeCheckResult) => void
    checkUpstreamCharge.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    const view = render()
    await flushPromises()
    expect(checkUpstreamCharge).not.toHaveBeenCalled()
    const buttons = view.findAll('[data-testid="check-upstream-charge"]')
    expect(buttons).toHaveLength(2)
    await buttons[0].trigger('click')
    expect(checkUpstreamCharge).toHaveBeenCalledTimes(1)
    expect(checkUpstreamCharge).toHaveBeenCalledWith(refund.task_id)
    expect(buttons[0].attributes('disabled')).toBeDefined()
    expect(buttons[1].attributes('disabled')).toBeUndefined()
    await buttons[0].trigger('click')
    expect(checkUpstreamCharge).toHaveBeenCalledTimes(1)
    finish({ outcome: 'confirmed', risk: true, upstream_charge_check: positive })
    await flushPromises()
    expect(view.get('[data-testid="upstream-charge-quota"]').text()).toContain('9223372036854775807')
    expect(view.get('[data-testid="upstream-charge-amount"]').text()).toContain('9223372036854775807')
    expect(view.text()).toContain('admin.videoTasks.chargeGrossNote')
    expect(buttons[0].attributes('disabled')).toBeUndefined()
    expect(list).toHaveBeenCalledTimes(1)
    expect(view.findAll('tbody tr')[0].text()).not.toContain('providerCostBadge')
  })

  it('preserves the dated evidence on unconfirmed or failed checks and clears it only when invalidated', async () => {
    list.mockResolvedValue(page([{ ...refund, upstream_charge_check: positive }]))
    const view = render(); await flushPromises()
    const button = view.get('[data-testid="check-upstream-charge"]')
    checkUpstreamCharge.mockResolvedValueOnce({ outcome: 'no_record', reason: 'no_record', risk: true })
    await button.trigger('click'); await flushPromises()
    expect(view.get('[data-testid="upstream-charge-quota"]').text()).toContain(positive.quota)
    expect(view.text()).toContain('chargePreviousKept')
    expect(view.text()).toContain('chargeReasons.no_record')
    checkUpstreamCharge.mockRejectedValueOnce({ status: 409 })
    await button.trigger('click'); await flushPromises()
    expect(view.text()).toContain('chargeChanged')
    expect(view.get('[data-testid="upstream-charge-amount"]').text()).toContain(positive.amount)
    checkUpstreamCharge.mockResolvedValueOnce({ outcome: 'invalidated', reason: 'conflict', risk: true })
    await button.trigger('click'); await flushPromises()
    expect(view.find('[data-testid="upstream-charge-quota"]').exists()).toBe(false)
    expect(view.text()).toContain('chargeInvalidated')
    expect(view.text()).toContain('providerCostBadge')
    expect(list).toHaveBeenCalledTimes(1)
  })

  it('refreshes risk-only once on zero confirmation and safely shrinks the page', async () => {
    list.mockResolvedValue(page([{ ...refund }], 21))
    const view = render(); await flushPromises()
    await view.get('input[type="checkbox"]').setValue(true)
    await flushPromises()
    expect(view.text()).toContain('checkedRiskFilter')
    await view.get('[data-test="next-page"]').trigger('click')
    await flushPromises()
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({page: 2, risk_only: true}))
    expect(checkUpstreamCharge).not.toHaveBeenCalled()
    const previousCalls = list.mock.calls.length
    list.mockResolvedValueOnce(page([], 20))
    checkUpstreamCharge.mockResolvedValueOnce({outcome: 'confirmed', risk: false, upstream_charge_check: zero})
    await view.get('[data-testid="check-upstream-charge"]').trigger('click')
    await flushPromises()
    expect(list).toHaveBeenCalledTimes(previousCalls + 1)
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({page: 1, risk_only: true}))
    expect(view.text()).toContain('chargeZeroRemoved')
    expect(view.text()).not.toContain('providerCostBadge')
  })

  it.each(['confirmed', 'invalidated'] as const)('keeps a concurrent %s result across the zero-triggered refresh', async (outcome) => {
    const second = { ...refund, task_id: 'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',
      upstream_charge_check: outcome === 'invalidated' ? positive : undefined }
    list.mockImplementation(() => Promise.resolve(page([{ ...refund }, { ...second }])))
    const view = render(); await flushPromises()
    await view.get('input[type="checkbox"]').setValue(true); await flushPromises()
    let finishFirst!: (value: ChargeCheckResult) => void
    let finishSecond!: (value: ChargeCheckResult) => void
    checkUpstreamCharge.mockImplementationOnce(() => new Promise(resolve => { finishFirst = resolve }))
    checkUpstreamCharge.mockImplementationOnce(() => new Promise(resolve => { finishSecond = resolve }))
    const buttons = view.findAll('[data-testid="check-upstream-charge"]')
    await buttons[0].trigger('click')
    await buttons[1].trigger('click')
    let finishList!: (value: PaginatedResponse<VideoTask>) => void
    list.mockImplementationOnce(() => new Promise(resolve => { finishList = resolve }))
    const lists = list.mock.calls.length
    finishFirst({ outcome: 'confirmed', risk: false, upstream_charge_check: zero })
    await flushPromises()
    expect(list).toHaveBeenCalledTimes(lists + 1)
    finishSecond(outcome === 'confirmed'
      ? { outcome: 'confirmed', risk: true, upstream_charge_check: positive }
      : { outcome: 'invalidated', risk: true, reason: 'conflict' })
    await flushPromises()
    // Old snapshot from the GET initiated by A, before B completed.
    finishList(page([{ ...second }]))
    await flushPromises()
    expect(view.find(`[data-row-id="${refund.task_id}"]`).exists()).toBe(false)
    expect(view.find(`[data-row-id="${second.task_id}"]`).exists()).toBe(true)
    if (outcome === 'confirmed') {
      expect(view.get('[data-testid="upstream-charge-quota"]').text()).toContain(positive.quota)
    } else {
      expect(view.find('[data-testid="upstream-charge-quota"]').exists()).toBe(false)
      expect(view.text()).toContain('chargeInvalidated')
      expect(view.text()).toContain('providerCostBadge')
    }
    expect(list).toHaveBeenCalledTimes(lists + 1)
    expect(checkUpstreamCharge).toHaveBeenCalledTimes(2)
  })

  it('refreshes after each different concurrent zero confirmation without discarding the later result', async () => {
    const second = { ...refund, task_id: 'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb' }
    list.mockImplementation(() => Promise.resolve(page([{ ...refund }, { ...second }])))
    const view = render(); await flushPromises()
    await view.get('input[type="checkbox"]').setValue(true); await flushPromises()
    let finishFirst!: (value: ChargeCheckResult) => void
    let finishSecond!: (value: ChargeCheckResult) => void
    checkUpstreamCharge.mockImplementationOnce(() => new Promise(resolve => { finishFirst = resolve }))
    checkUpstreamCharge.mockImplementationOnce(() => new Promise(resolve => { finishSecond = resolve }))
    const buttons = view.findAll('[data-testid="check-upstream-charge"]')
    await buttons[0].trigger('click'); await buttons[1].trigger('click')
    const lists = list.mock.calls.length
    list.mockResolvedValueOnce(page([{ ...second }]))
    finishFirst({outcome: 'confirmed', risk: false, upstream_charge_check: zero})
    await flushPromises()
    expect(view.find(`[data-row-id="${refund.task_id}"]`).exists()).toBe(false)
    expect(view.find(`[data-row-id="${second.task_id}"]`).exists()).toBe(true)
    list.mockResolvedValueOnce(page([]))
    finishSecond({outcome: 'confirmed', risk: false, upstream_charge_check: zero})
    await flushPromises()
    expect(view.find(`[data-row-id="${second.task_id}"]`).exists()).toBe(false)
    expect(view.text()).toContain('chargeZeroRemoved')
    expect(list).toHaveBeenCalledTimes(lists + 2)
    expect(checkUpstreamCharge).toHaveBeenCalledTimes(2)
  })

  it('ignores a check result after the page or filters have changed', async () => {
    list.mockResolvedValueOnce(page([{ ...refund }]))
    const view = render(); await flushPromises()
    let finish!: (value: ChargeCheckResult) => void
    checkUpstreamCharge.mockImplementationOnce(() => new Promise(resolve => { finish = resolve }))
    await view.get('[data-testid="check-upstream-charge"]').trigger('click')
    list.mockResolvedValueOnce(page([{ ...refund }]))
    await view.get('select').setValue('failed'); await flushPromises()
    finish({outcome: 'confirmed', risk: true, upstream_charge_check: positive})
    await flushPromises()
    expect(view.find('[data-testid="upstream-charge-quota"]').exists()).toBe(false)
    expect(view.text()).toContain('providerCostBadge')
    expect(view.get('[data-testid="check-upstream-charge"]').attributes('disabled')).toBeUndefined()
  })

  it('shows zero or unknown conversion without rounding and hides checks in simple mode', async () => {
    const rows = [{ ...refund, risk: false, upstream_charge_check: zero },
      { ...refund, task_id: 'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb', upstream_charge_check: {checked_at: positive.checked_at, quota: '2'} },
      { ...refund, task_id: 'video_cccccccccccccccccccccccccccccccc', upstream_charge_check: {...positive, quota: '1', amount: '0', below_display_precision: true} },
      { ...refund, task_id: 'video_dddddddddddddddddddddddddddddddd', risk: false }]
    list.mockResolvedValue(page(rows))
    const view = render(); await flushPromises()
    expect(view.findAll('[data-testid="check-upstream-charge"]')).toHaveLength(3)
    expect(view.text()).toContain('chargeZero')
    expect(view.text()).toContain('chargeConversionUnknown')
    expect(view.text()).toContain('<0.00000001')
    expect(checkUpstreamCharge).not.toHaveBeenCalled()
    view.unmount(); mode.simple = true
    const simple = render(); await flushPromises()
    expect(simple.find('[data-testid="check-upstream-charge"]').exists()).toBe(false)
    expect(simple.find('[data-testid="upstream-charge-quota"]').exists()).toBe(false)
    expect(simple.text()).not.toContain('checkedRiskFilter')
  })

})


describe('video task information and filters', () => {
  beforeEach(() => { mode.simple=false; localStorage.clear(); vi.stubGlobal('matchMedia', () => ({matches:true, addEventListener:vi.fn(), removeEventListener:vi.fn()})) })
  afterEach(() => vi.unstubAllGlobals())
  it('uses today by default, displays real progress and filters an account across all time', async () => {
    list.mockReset()
    localStorage.clear()
    list.mockResolvedValue(page([{...refund, progress:20, display_stage:'refunded', api_key_id:'9007199254740993', failure_message:'参考素材总数量超过限制（上限：12）', sent_at:'2026-11-24T03:01:00Z', updated_at:'2026-11-24T08:00:00Z'}]))
    const view=render(); await flushPromises()
    expect(list).toHaveBeenCalledTimes(1)
    const initial=list.mock.calls[0][0]
    expect(initial.start_date).toMatch(/^\d{4}-\d{2}-\d{2}$/)
    expect(initial.start_date).toBe(initial.end_date)
    expect(view.get('[data-testid="video-task-progress"]').text()).toContain('20')
    expect(view.get('[data-testid="video-task-failure-message"]').text()).toContain('上限：12')
    await view.get('[data-testid="video-account-shortcut"]').trigger('click');await flushPromises()
    expect(list).toHaveBeenCalledTimes(2)
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({account_id:'17',start_date:initial.start_date}))
    await view.get('[data-testid="video-active-all"]').trigger('click');await flushPromises()
    expect(list).toHaveBeenCalledTimes(3)
    const active=list.mock.calls[2][0];expect(active.account_id).toBe('17');expect(active.billing_state).toBe('held');expect(active.start_date).toBeUndefined()
  })
  it('does not restore a risk row after the charge-triggered GET fails', async () => {
    list.mockReset(); checkUpstreamCharge.mockReset()
    list.mockResolvedValue(page([{...refund}], 21))
    const view=render();await flushPromises()
    await view.get('input[type="checkbox"]').setValue(true);await flushPromises()
    await view.get('[data-test="next-page"]').trigger('click');await flushPromises()
    checkUpstreamCharge.mockResolvedValueOnce({outcome:'confirmed',risk:false,upstream_charge_check:{checked_at:'2026-11-29T08:00:00Z',quota:'0'}})
    list.mockRejectedValueOnce(new Error('offline'))
    const before=list.mock.calls.length
    await view.get('[data-testid="check-upstream-charge"]').trigger('click');await flushPromises()
    expect(list).toHaveBeenCalledTimes(before+1)
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({risk_only:true,page:1}))
    expect(view.get('[data-test="retry-video-tasks"]').exists()).toBe(true)
    expect(view.find('[data-row-id]').exists()).toBe(false)
    expect(view.text()).toContain('admin.videoTasks.chargeZeroRemoved')
  })
  it('applies a custom date range once, then an exact local time range', async () => {
    list.mockReset();list.mockResolvedValue(page([refund]))
    const view=render();await flushPromises()
    await view.get('.date-picker-trigger').trigger('click')
    const dates=view.findAll('input[type="date"]')
    await dates[0].setValue('2026-11-23');await dates[1].setValue('2026-11-25')
    expect(list).toHaveBeenCalledTimes(1)
    await view.get('.date-picker-apply').trigger('click');await flushPromises()
    expect(list).toHaveBeenCalledTimes(2)
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({start_date:'2026-11-23',end_date:'2026-11-25',page:1}))
    await view.get('[data-testid="video-exact-range"]').trigger('click')
    await view.get('[data-testid="video-start-time"]').setValue('2026-11-24T01:20')
    await view.get('[data-testid="video-end-time"]').setValue('2026-11-24T02:40')
    expect(list).toHaveBeenCalledTimes(2)
    await view.get('form').trigger('submit');await flushPromises()
    expect(list).toHaveBeenCalledTimes(3)
    const exact=list.mock.calls[2][0]
    expect(exact.start_time).toBe(new Date(2026,10,24,1,20).toISOString())
    expect(exact.end_time).toBe(new Date(2026,10,24,2,40).toISOString())
    expect(exact.start_date).toBeUndefined();expect(exact.end_date).toBeUndefined()
  })
  it('rolls the relative today query across midnight without applying draft filters', async () => {
    vi.useFakeTimers({toFake:['Date']})
    try {
      vi.setSystemTime(new Date(2026,11,1,23,59))
      list.mockReset();list.mockResolvedValue(page([refund],21))
      const view=render();await flushPromises()
      expect(list).toHaveBeenLastCalledWith(expect.objectContaining({start_date:'2026-12-01',end_date:'2026-12-01'}))
      await view.get('[data-testid="video-account-shortcut"]').trigger('click');await flushPromises()
      await view.get('[data-test="next-page"]').trigger('click');await flushPromises()
      await view.get('[data-testid="video-filter-account"]').setValue('999')
      vi.setSystemTime(new Date(2026,11,2,0,1))
      const before=list.mock.calls.length
      await view.findAll('button').find(b=>b.text()==='common.refresh')!.trigger('click');await flushPromises()
      expect(list).toHaveBeenCalledTimes(before+1)
      expect(list).toHaveBeenLastCalledWith(expect.objectContaining({page:1,account_id:'17',start_date:'2026-12-02',end_date:'2026-12-02'}))
    } finally {vi.useRealTimers()}
  })
  it('returns from an empty later page to the first page with the applied scope', async () => {
    list.mockReset();list.mockResolvedValue(page([refund],21))
    const view=render();await flushPromises()
    await view.get('[data-testid="video-account-shortcut"]').trigger('click');await flushPromises()
    await view.get('[data-test="next-page"]').trigger('click');await flushPromises()
    await view.get('[data-testid="video-filter-account"]').setValue('999')
    list.mockResolvedValueOnce(page([],0))
    await view.findAll('button').find(b=>b.text()==='common.refresh')!.trigger('click');await flushPromises()
    const before=list.mock.calls.length
    await view.get('[data-testid="video-tasks-first-page"]').trigger('click');await flushPromises()
    expect(list).toHaveBeenCalledTimes(before+1)
    expect(list).toHaveBeenLastCalledWith(expect.objectContaining({page:1,account_id:'17'}))
  })
  it('keeps an existing same-page snapshot on manual refresh failure', async () => {
    list.mockReset();list.mockResolvedValueOnce(page([refund])).mockRejectedValueOnce(new Error('offline'))
    const view=render();await flushPromises()
    const refresh=view.findAll('button').find(b=>b.text()==='common.refresh')!
    await refresh.trigger('click');await flushPromises()
    expect(view.get('[data-testid="video-list-stale"]').exists()).toBe(true)
    expect(view.text()).toContain(refund.task_id)
    expect(list).toHaveBeenCalledTimes(2)
  })
})


describe('video upstream diagnostic details', () => {
  const diagnostic = {version:1 as const,phase:'status' as const,observed_at:'2026-12-08T00:00:00Z',http_status:502,headers:{'Set-Cookie':['REDACTED','REDACTED']},headers_truncated:false,redacted:true,body:'<img src=x onerror=alert(1)> plain reason',body_read:'complete' as const}
  beforeEach(() => {
    list.mockReset();checkUpstreamCharge.mockReset();localStorage.clear();mode.simple=false
    const auth=useAuthStore();Object.assign(auth,{user:{id:12},logoutVersion:0,isAuthenticated:true,isLoggingOut:false})
    const token='fixture.'+btoa(JSON.stringify({user_id:12,sid:'diagnostic-session'}))+'.synthetic'
    Object.assign(auth,{token});localStorage.setItem('auth_token',token)
    vi.stubGlobal('matchMedia',()=>({matches:true,addEventListener:vi.fn(),removeEventListener:vi.fn()}))
  })
  afterEach(()=>vi.unstubAllGlobals())
  it('fetches once on explicit open, displays plain text, and discards on close', async () => {
    list.mockResolvedValueOnce(page([{...refund,has_upstream_diagnostic:true}]))
    const view=render();await flushPromises();expect(list).toHaveBeenCalledTimes(1)
    list.mockResolvedValueOnce(page([{...refund,has_upstream_diagnostic:true,upstream_diagnostic:diagnostic}]))
    await view.get('[data-testid="video-diagnostic-open"]').trigger('click');await flushPromises()
    expect(list).toHaveBeenLastCalledWith({task_id:refund.task_id,page:1,page_size:20,include_upstream_diagnostic:true},expect.objectContaining({signal:expect.any(AbortSignal),sessionGuard:expect.any(Function),passthroughUnauthorized:true}))
    expect(view.get('[data-testid="video-diagnostic-body"]').text()).toBe(diagnostic.body)
    expect(view.find('[data-testid="video-diagnostic-body"] img').exists()).toBe(false)
    expect(checkUpstreamCharge).not.toHaveBeenCalled()
    const options=list.mock.calls[1][1]
    await view.get('[data-test="diagnostic-close"]').trigger('click')
    expect(options.signal.aborted).toBe(true);expect(view.find('[data-testid="video-diagnostic-body"]').exists()).toBe(false)
  })
  it.each([
    [[], 'deleted'],
    [[{...refund,upstream_diagnostic_unreadable:true}], 'unreadable'],
    [[{...refund}], 'missing'],
  ] as const)('shows empty/corrupt/unsaved state without raw data', async (items,key) => {
    list.mockResolvedValueOnce(page([{...refund,has_upstream_diagnostic:true}]))
    const view=render();await flushPromises();list.mockResolvedValueOnce(page([...items]))
    await view.get('[data-testid="video-diagnostic-open"]').trigger('click');await flushPromises()
    expect(view.get('[data-test="diagnostic-modal"]').text()).toContain('admin.videoTasks.diagnostic.'+key)
  })
  it('does not retry or rotate credentials after a detail 401',async()=>{
    list.mockResolvedValueOnce(page([{...refund,has_upstream_diagnostic:true}]))
    const view=render();await flushPromises();list.mockRejectedValueOnce({status:401})
    await view.get('[data-testid="video-diagnostic-open"]').trigger('click');await flushPromises()
    expect(list).toHaveBeenCalledTimes(2);expect(view.text()).toContain('admin.videoTasks.diagnostic.unauthorized')
    expect(view.find('[data-testid="video-diagnostic-retry"]').exists()).toBe(false)
  })
  it('aborts an old task and ignores its late response after switching tasks',async()=>{
    const second={...refund,task_id:'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',has_upstream_diagnostic:true}
    list.mockResolvedValueOnce(page([{...refund,has_upstream_diagnostic:true},second]))
    const view=render();await flushPromises()
    let late!: (value:PaginatedResponse<VideoTask>)=>void
    list.mockImplementationOnce(()=>new Promise(resolve=>{late=resolve}))
    await view.findAll('[data-testid="video-diagnostic-open"]')[0].trigger('click')
    const first=list.mock.calls[1][1]
    list.mockResolvedValueOnce(page([{...second,upstream_diagnostic:{...diagnostic,body:'second body'}}]))
    await view.findAll('[data-testid="video-diagnostic-open"]')[1].trigger('click');await flushPromises()
    late(page([{...refund,upstream_diagnostic:diagnostic}]));await flushPromises()
    expect(first.signal.aborted).toBe(true);expect(view.get('[data-testid="video-diagnostic-body"]').text()).toBe('second body')
  })
  it('clears details and cancels the request when the authenticated session changes',async()=>{
    list.mockResolvedValueOnce(page([{...refund,has_upstream_diagnostic:true}]))
    const view=render();await flushPromises()
    let late!: (value:PaginatedResponse<VideoTask>)=>void
    list.mockImplementationOnce(()=>new Promise(resolve=>{late=resolve}))
    await view.get('[data-testid="video-diagnostic-open"]').trigger('click')
    const request=list.mock.calls[1][1]
    Object.assign(useAuthStore(),{user:{id:13},logoutVersion:1})
    late(page([{...refund,upstream_diagnostic:diagnostic}]));await flushPromises()
    expect(request.signal.aborted).toBe(true);expect(view.find('[data-test="diagnostic-modal"]').exists()).toBe(false)
  })
  it('keeps the diagnostic entry when the failure column was previously hidden', async () => {
    localStorage.setItem('video-tasks-hidden-columns', JSON.stringify(['failure_reason']))
    list.mockResolvedValueOnce(page([{...refund,has_upstream_diagnostic:true}]))
    const view=render();await flushPromises()
    expect(view.find('th[data-col-key="failure_reason"]').exists()).toBe(false)
    expect(view.find('[data-testid="video-diagnostic-open"]').exists()).toBe(true)
  })
  it('does not call a normal or successful row missing diagnostic an error',async()=>{
    list.mockResolvedValueOnce(page([{...refund,status:'processing',billing_state:'held'}, {...refund,task_id:'video_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb',status:'completed',billing_state:'charged'}, {...refund}]))
    const view=render();await flushPromises();expect(view.findAll('[data-testid="video-diagnostic-missing"]')).toHaveLength(1)
  })
})
