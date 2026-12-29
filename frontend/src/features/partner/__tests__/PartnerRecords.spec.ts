import { mount, flushPromises } from '@vue/test-utils'
import { expect, it, vi } from 'vitest'
import { partnerList, setPartnerCustomerState } from '@/api/partner'
import PartnerRecords from '../components/PartnerRecords.vue'

const link = { props: ['to'], template: '<a :href="to"><slot /></a>' }
vi.mock('@/api/partner', () => ({ partnerList: vi.fn(), setPartnerCustomerState: vi.fn() }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showError: vi.fn() }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

it('shows the selected customer email before changing their status on this site', async () => {
  const customer = {
    id: 47, site_id: 9, email: 'customer@example.org', username: 'Example',
    status: 'active', reason: '', balance: 0, concurrency: 4, rpm: 0, created_at: ''
  }
  vi.mocked(partnerList).mockResolvedValueOnce({ items: [customer], total: 1, pages: 1 })
  vi.mocked(setPartnerCustomerState).mockResolvedValueOnce({ active: false })
  const prompt = vi.spyOn(window, 'prompt').mockReturnValueOnce(null).mockReturnValueOnce('hold')
  const wrapper = mount(PartnerRecords, { global: { stubs: { RouterLink: link } }, props: { mode: 'customers', adminSiteId: 9 } })
  try {
    await flushPromises()
    expect(wrapper.get('li a').attributes('href')).toBe('/admin/partners/9/customers/47')
    const action = wrapper.get('li button')
    await action.trigger('click')
    expect(prompt).toHaveBeenCalledWith(expect.stringContaining(customer.email))
    expect(setPartnerCustomerState).not.toHaveBeenCalled()
    await action.trigger('click')
    await flushPromises()
    expect(setPartnerCustomerState).toHaveBeenCalledWith(expect.objectContaining({ id: 47, site_id: 9 }), false, 'hold', 9)
    expect(wrapper.get('li').text()).toContain('hold')
  } finally {
    prompt.mockRestore()
    wrapper.unmount()
  }
})
