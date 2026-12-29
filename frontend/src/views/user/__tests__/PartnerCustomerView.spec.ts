import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { csvForRecords } from '@/features/partner/customerRecords'
import PartnerCustomerView from '../PartnerCustomerView.vue'

const read = vi.hoisted(() => vi.fn())
const route = reactive({
  path: '/partner/customers/21',
  name: 'PartnerCustomer',
  params: { customerId: '21' } as Record<string, string>,
  query: {} as Record<string, string | null>
})
vi.mock('vue-router', () => ({ useRoute: () => route }))
vi.mock('@/api/partner', () => ({ readCustomerRecords: read }))
vi.mock('@/api', () => ({ authAPI: {} }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: vi.fn() }) }))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/utils/format', () => ({ formatDateTime: (value: string) => value }))
vi.mock('vue-i18n', async importOriginal => ({
  ...await importOriginal<typeof import('vue-i18n')>(),
  useI18n: () => ({ t: (code: string) => code, te: () => false })
}))

const login = (id: number, session = 'browser-session') => {
  localStorage.setItem('auth_token', 'fixture.' + btoa(JSON.stringify({ user_id: id, sid: session })) + '.synthetic')
}

const original = {
  customer: { id: 21, site_id: 7, email: 'one@site.example', balance: 3, status: 'active' },
  items: [{ id: 8, at: '2026-12-27T12:35:00Z', original: '100.00', amount: '98.40000000', status: 'COMPLETED' }],
  more: false
}
function mountBook() {
  return mount(PartnerCustomerView, {
    global: { stubs: { RouterLink: { name: 'RouterLink', props: ['to'], template: '<a><slot /></a>' } } }
  })
}

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
  setActivePinia(createPinia())
  login(11)
  const auth = useAuthStore()
  auth.user = { id: 11, role: 'user' } as NonNullable<typeof auth.user>
  auth.token = localStorage.getItem('auth_token')
  route.path = '/partner/customers/21'
  route.name = 'PartnerCustomer'
  route.params = { customerId: '21' }
  route.query = {}
})

it('loads only the ticket order, then follows that order to its postings without adding an owner site selector', async () => {
  route.query = { book: 'orders', record: '8', site_id: '456' }
  read.mockResolvedValueOnce(original)
  const w = mountBook()
  await flushPromises()
  expect(read).toHaveBeenCalledTimes(1)
  expect(read).toHaveBeenCalledWith(21, 'orders', { page: 1, record: 8 }, undefined, expect.anything())
  expect(w.text()).toContain('98.40000000')
  expect(w.findAllComponents({ name: 'RouterLink' }).some(b => b.props('to')?.query.order === 8)).toBe(true)
  read.mockResolvedValueOnce({ ...original, items: [{ ...original.items[0], order_id: 8, balance: '120.00000000' }] })
  route.query = { book: 'balance', order: '8' }
  await flushPromises()
  expect(read).toHaveBeenCalledTimes(2)
  expect(read).toHaveBeenLastCalledWith(21, 'balance', { page: 1, order: 8 }, undefined, expect.anything())
  expect(w.text()).toContain('120.00000000')
})

it('discards the first request when switching from a customer report to an original error', async () => {
  let late!: (payload: typeof original) => void
  read.mockImplementationOnce(() => new Promise(resolve => { late = resolve }))
  const w = mountBook()
  read.mockResolvedValueOnce({ ...original, items: [{ id: 74, http: 502, category: 'upstream', at: original.items[0].at }] })
  route.query = { book: 'errors', record: '74' }
  await flushPromises()
  late(original)
  await flushPromises()
  expect(w.text()).toContain('502')
  expect(w.text()).not.toContain('98.40000000')
  expect(read.mock.calls[1][2]).toEqual({ page: 1, record: 74 })
})

it('uses the admin route site and clears prior data when a copied link switches to a different site', async () => {
  route.name = 'AdminPartnersCustomer'
  route.params = { siteId: '7', customerId: '21' }
  route.path = '/admin/partners/7/customers/21'
  route.query = { book: 'usage', page: '2' }
  read.mockResolvedValue(original)
  const w = mountBook()
  await flushPromises()
  expect(w.text()).toContain(original.customer.email)
  expect(read).toHaveBeenLastCalledWith(21, 'usage', { page: 2 }, 7, expect.anything())
  route.params.siteId = '8'
  route.path = '/admin/partners/8/customers/21'
  await flushPromises()
  expect(read).toHaveBeenLastCalledWith(21, 'usage', { page: 2 }, 8, expect.anything())
  expect(w.text()).not.toContain(original.customer.email)
  expect(w.find('table').exists()).toBe(false)
})

it.each([{ book: 'oops' }, { record: '-1' }, { page: 'NaN' }, { book: 'orders', record: '0' },
  { book: 'errors', record: '2', order: '3' }])('rejects invalid direct links %j without loading defaults', async bad => {
  route.query = bad
  const w = mountBook()
  await flushPromises()
  expect(read).not.toHaveBeenCalled()
  expect(w.find('[role="alert"]').exists()).toBe(true)
})

it('prevents a late response from crossing session boundaries', async () => {
  read.mockResolvedValueOnce(original)
  const w = mountBook()
  login(30, 'other')
  await flushPromises()
  expect(w.text()).not.toContain(original.customer.email)
})

it('does not query again when the same account refreshes its profile', async () => {
  read.mockResolvedValue(original)
  const w = mountBook()
  await flushPromises()
  const auth = useAuthStore()
  auth.user = { ...auth.user!, balance: 7 }
  await flushPromises()
  expect(read).toHaveBeenCalledTimes(1)
  expect(w.text()).toContain(original.customer.email)
})

it('clears the displayed records and blocks export if another tab changes the login', async () => {
  read.mockResolvedValueOnce(original)
  const w = mountBook()
  await flushPromises()
  expect(w.text()).toContain(original.customer.email)
  login(30, 'other')
  window.dispatchEvent(new StorageEvent('storage', { key: 'auth_token' }))
  await flushPromises()
  expect(w.text()).not.toContain(original.customer.email)
  expect(w.find('table').exists()).toBe(false)
  expect(w.findAll('header button').every(button => button.element.hasAttribute('disabled'))).toBe(true)
  expect(read).toHaveBeenCalledTimes(1)
})

it('checks the login again at export before a queued storage event arrives', async () => {
  read.mockResolvedValueOnce(original)
  const w = mountBook()
  await flushPromises()
  const download = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})
  try {
    login(30, 'other')
    await w.get('header button:nth-child(2)').trigger('click')
    expect(download).not.toHaveBeenCalled()
    expect(w.find('table').exists()).toBe(false)
  } finally {
    download.mockRestore()
  }
})

it('keeps the original payment currency separate from the credited wallet amount', async () => {
  route.query = { book: 'orders' }
  read.mockResolvedValueOnce({ ...original, items: [{ ...original.items[0], currency: 'USD' }, { ...original.items[0], id: 12 }] })
  const w = mountBook()
  await flushPromises()
  expect(w.text()).toContain('USD 100.00')
  expect(w.text()).toContain('CNY 100.00')
  expect(w.text()).toContain('98.40000000')
})

it('keeps precision and escapes formula prefixes, quotes and commas on the client', () => {
  const raw = csvForRecords([['  =draft','-8.01230000', 'a,"b"', ' +run()']])
  expect(raw).toContain('"\'  =draft"')
  expect(raw).toContain('"-8.01230000"')
  expect(raw).toContain('"a,""b"""')
  expect(raw).toContain('"\' +run()"')
})
