import { mount, flushPromises } from '@vue/test-utils'
import { setPartnerState } from '@/api/partner'
import { expect, it, vi } from 'vitest'
import PartnersView from '../PartnersView.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({}) }))
vi.mock('@/api/partner', () => ({
  setPartnerState: vi.fn(),
  getPartnerDirectory: async () => ({
    total: 2, running: 2, customers: 0,
    sites: [
      { id: 1, state: 'paused', owner_paused: true, admin_paused: false, requested_addresses: { web: null, api: ['https://api.a.example'] } },
      { id: 2, state: 'active', owner_paused: false, admin_paused: false, requested_addresses: { web: ['https://www.b.example'], api: null } }
    ]
  })
}))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<div><slot /></div>' } }))
vi.mock('@/features/partner/components/PartnerFinance.vue', () => ({ default: {} }))
vi.mock('@/features/partner/components/PartnerRecords.vue', () => ({ default: {} }))

it('keeps both applications reviewable when only the API or the website remains', async () => {
  const view = mount(PartnersView)
  await flushPromises()
  const entries = view.findAll('li')
  expect(entries).toHaveLength(2)
  expect(entries[0].text()).toContain('https://api.a.example')
  expect(entries[1].text()).toContain('https://www.b.example')
  expect(entries.every(entry => entry.text().includes('partner.reviewRequest'))).toBe(true)
  view.unmount()
})

it('adds a platform hold even when paused by the owner, then lifts only the platform hold', async () => {
  vi.spyOn(window, 'prompt').mockReturnValue('review')
  const view = mount(PartnersView)
  try {
    await flushPromises()
    const row = view.findAll('li')[0]
    const toggle = () => row.findAll('button').find(b => ['partner.admin.suspend', 'partner.admin.resume'].includes(b.text()))!
    expect(toggle().text()).toBe('partner.admin.suspend')
    vi.mocked(setPartnerState).mockResolvedValueOnce({
      state: 'paused', owner_paused: true, admin_paused: true, pause_reason: 'review'
    })
    await toggle().trigger('click')
    await flushPromises()
    expect(setPartnerState).toHaveBeenCalledWith(1, false, 'review')
    expect(toggle().text()).toBe('partner.admin.resume')
    vi.mocked(setPartnerState).mockResolvedValueOnce({
      state: 'paused', owner_paused: true, admin_paused: false, pause_reason: ''
    })
    await toggle().trigger('click')
    await flushPromises()
    expect(setPartnerState).toHaveBeenLastCalledWith(1, true, 'review')
    expect(row.text()).toContain('partner.ownerPaused')
    expect(row.text()).toContain('partner.paused')
    expect(toggle().text()).toBe('partner.admin.suspend')
  } finally {
    view.unmount()
    vi.restoreAllMocks()
  }
})
