import { mount, flushPromises } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import PartnersView from '../PartnersView.vue'

vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({}) }))
vi.mock('@/api/partner', () => ({
  getPartnerDirectory: async () => ({
    total: 2, running: 2, customers: 0,
    sites: [
      { id: 1, requested_addresses: { web: null, api: ['https://api.a.example'] } },
      { id: 2, requested_addresses: { web: ['https://www.b.example'], api: null } }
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
