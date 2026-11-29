import { flushPromises, mount } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import AnnouncementsView from '../AnnouncementsView.vue'
const { list, groups } = vi.hoisted(() => ({list: vi.fn(), groups: vi.fn()}))
vi.mock('@/api/admin', () => ({ adminAPI: { announcements: { list }, groups: { getAllOptions: groups } } }))
vi.mock('@/stores/app', () => ({useAppStore: () => ({showError:vi.fn(),showSuccess:vi.fn()})}))
vi.mock('vue-i18n', async () => ({ ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'), useI18n:()=>({t:(key:string)=>key}) }))
it('renders announcement rows before subscription group options and retries only the failed options', async () => {
  let fail!: (reason:unknown)=>void
  groups.mockReturnValueOnce(new Promise((_,reject)=>{ fail=reject })).mockResolvedValueOnce([])
  list.mockResolvedValue({items:[{id:1,title:'Fixture announcement',status:'draft',targeting:{any_of:[]}}],total:1,pages:1,page:1,page_size:20})
  const wrapper=mount(AnnouncementsView,{global:{stubs:{AppLayout:{template:'<div><slot/></div>'},TablePageLayout:{template:'<div><slot name="filters"/><slot name="table"/></div>'},DataTable:{props:['data'],template:'<div>{{data[0]?.title}}</div>'},BaseDialog:true,ConfirmDialog:true,AnnouncementTargetingEditor:true,AnnouncementReadStatusDialog:true,AnnouncementPopup:true,Select:true,Pagination:true,Icon:true}}})
  try {
    await flushPromises()
    expect(list).toHaveBeenCalledTimes(1)
    expect(wrapper.text()).toContain('Fixture announcement')
    fail(new Error('fixture options failed')); await flushPromises()
    await (wrapper.vm as any).loadSubscriptionGroups();await flushPromises()
    expect(groups).toHaveBeenCalledTimes(2)
    expect(list).toHaveBeenCalledTimes(1)
    expect(groups).toHaveBeenCalledWith({withAccountCount:true})
  } finally {wrapper.unmount()}
})
