import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { useAuthStore } from '@/stores/auth'
import { authAPI } from '@/api'
import TicketsView from '../TicketsView.vue'

const api = vi.hoisted(() => ({ list: vi.fn(), detail: vi.fn(), submit: vi.fn(), read: vi.fn(), image: vi.fn() }))
let auth: ReturnType<typeof useAuthStore>
const link = { props: ['to'], template: '<a :href="to"><slot /></a>' }
vi.mock('@/api', () => ({ authAPI: { getCurrentUser: vi.fn(), logout: vi.fn() } }))
vi.mock('@/stores/app', () => ({ useAppStore: vi.fn() }))
vi.mock('@/api/tickets', () => ({ ticketsAPI: api }))
const login = (id: number, session = 'browser-session') => {
  localStorage.setItem('auth_token', 'fixture.' + btoa(JSON.stringify({ user_id: id, sid: session })) + '.synthetic')
}
vi.mock('@/api/auth', () => ({ getAuthToken: () => localStorage.getItem('auth_token') }))
vi.mock('@/stores', async () => await vi.importActual('@/stores/auth'))
vi.mock('@/api/client', () => ({ apiClient: {} }))
vi.mock('vue-i18n', async () => ({
  ...await vi.importActual<typeof import('vue-i18n')>('vue-i18n'),
  useI18n: () => ({ t: (key: string) => key })
}))
vi.mock('@/components/layout/AppLayout.vue', () => ({ default: { template: '<main><slot /></main>' } }))
vi.mock('@/utils/format', () => ({ formatDateTime: (value: string) => value }))
const route = reactive({ path: '/tickets', query: {} as Record<string, string> })
vi.mock('vue-router', () => ({ useRoute: () => route, useRouter: () => ({ replace: vi.fn() }) }))

const ticket = { id: 8, title: 'Order question', status: 'open', pending: true, version: 12, answer_id: 12, preview: 'details', unread: false }
const answer = { id: 12, action: 'reply', staff: true, number: 1, body: 'Please attach a screenshot', time: '2026-12-27' }
const closed = { id: 8, version: 13, status: 'closed', pending: false }

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
  route.query = {}
  login(1)
  setActivePinia(createPinia())
  auth = useAuthStore()
  auth.user = { id: 1, role: 'user' } as NonNullable<typeof auth.user>
  auth.token = localStorage.getItem('auth_token')
  vi.spyOn(auth, 'updateTickets')
  api.list.mockResolvedValue({ items: [{ ...ticket }], more: false })
  api.detail.mockResolvedValue({ item: { ...ticket }, messages: [{ ...answer }], more: false })
})

afterEach(() => auth.logout())

async function start(unread: Record<number, number>, open: Record<number, number>) {
  localStorage.setItem('auth_user', JSON.stringify(auth.user))
  const tickets = { open, unread, managed: 0, latest_event: 0 }
  vi.mocked(authAPI.getCurrentUser).mockResolvedValue({ data: { ...auth.user, tickets } } as never)
  auth.checkAuth()
  await flushPromises()
}

async function page(admin = false, owner = false) {
  const wrapper = mount(TicketsView, {
    props: { admin, owner },
    global: { stubs: {
      RouterLink: link, FinanceTickets: { props: ['companyId'], template: '<div data-testid="finance-tickets">{{ companyId }}</div>' },
      BaseDialog: { props: ['show'], emits: ['close'], template: `<div v-if="show"><button class="test-close" @click="$emit('close')">close</button><slot /></div>` } } }
  })
  await flushPromises()
  const button = (label: string) => wrapper.findAll('button').find(btn => btn.text() === label)!
  return { wrapper, button }
}

describe('finance tickets', () => {
  it('opens the exact company and clears its selection when returning to the finance list', async () => {
    route.query = { tab: 'finance', company_id: '42' }
    const { wrapper } = await page(true)
    expect(wrapper.get('[data-testid=finance-tickets]').text()).toBe('42')
    route.query = { tab: 'finance', company_id: '7' }
    await flushPromises()
    expect(wrapper.get('[data-testid=finance-tickets]').text()).toBe('7')
    route.query = { tab: 'finance' }
    await flushPromises()
    expect(wrapper.get('[data-testid=finance-tickets]').text()).toBe('')
    expect(api.list).not.toHaveBeenCalled()
  })


  it.each([[true, false], [false, true], [false, false]])('shows the finance tab only to site staff (admin %s, owner %s)', async (admin, owner) => {
    route.query = { tab: 'finance' }
    const { wrapper } = await page(admin, owner)
    expect(wrapper.text().includes('enterprise.financeTickets')).toBe(admin)
    expect(wrapper.find('[data-testid=finance-tickets]').exists()).toBe(admin)
    expect(api.list).toHaveBeenCalledTimes(admin ? 0 : 1)
  })
})

describe('staff links to customer records', () => {
  it.each([
    [false, true, '/partner/customers/47'],
    [true, false, '/admin/partners/9/customers/47'],
    [false, false, '']
  ] as const)('restricts original records to staff (admin %s, owner %s)', async (admin, owner, target) => {
    api.detail.mockResolvedValueOnce({
      item: { ...ticket, user_id: 47, site_id: 9, order_id: 82 }, messages: []
    })
    const { wrapper } = await page(admin, owner)
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    const links = wrapper.findAll('a').map(el => el.attributes('href')).filter(href => href?.includes('customers/'))
    expect(links).toEqual(target ? [target, target + '?book=orders&record=82'] : [])
  })

  it('opens an exact error link for the owner and leaves main-site tickets on their own page', async () => {
    for (const site of [9, undefined]) {
      api.detail.mockResolvedValueOnce({
        item: { ...ticket, user_id: 47, site_id: site, error_id: 87 }, messages: []
      })
      const { wrapper } = await page(!site, !!site)
      await wrapper.get('button.min-w-0').trigger('click')
      await flushPromises()
      expect(wrapper.find('a[href="/partner/customers/47?book=errors&record=87"]').exists()).toBe(!!site)
      wrapper.unmount()
    }
  })
})

describe('tickets', () => {
  it('clears open conversations and drafts when another account becomes current', async () => {
    const { wrapper } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    await wrapper.get('textarea').setValue('private')
    api.list.mockResolvedValueOnce({ items: [], more: false })
    login(2, 'another-tab')
    auth.user!.id = 2
    await flushPromises()
    expect(wrapper.text()).not.toContain(answer.body)
    expect(wrapper.text()).not.toContain(ticket.title)
    expect(wrapper.find('textarea').exists()).toBe(false)
  })

  it('blocks a draft in an old tab before the next user refresh has run', async () => {
    const { wrapper, button } = await page()
    await button('tickets.create').trigger('click')
    await wrapper.get('input[required]').setValue('Private title')
    await wrapper.get('textarea').setValue('Private draft')
    login(2, 'new-session')
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    expect(api.submit).not.toHaveBeenCalled()
    expect(wrapper.find('textarea').exists()).toBe(false)
    expect(wrapper.text()).not.toContain(ticket.title)
  })

  it('binds the outgoing ticket to the original session across retries', async () => {
    const { wrapper, button } = await page()
    await button('tickets.create').trigger('click')
    await wrapper.get('input[required]').setValue('Ticket')
    await wrapper.get('textarea').setValue('Details')
    api.submit.mockRejectedValueOnce({ message: 'Retry' })
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    const options = api.submit.mock.calls[0][4]
    expect(options.sessionGuard(localStorage.getItem('auth_token'))).toBe(true)
    login(1, 'different-session')
    expect(options.sessionGuard(localStorage.getItem('auth_token'))).toBe(false)
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    expect(api.submit).toHaveBeenCalledTimes(1)
  })

  it('ignores late conversation data after an account change in another tab', async () => {
    const { wrapper } = await page()
    let resolve!: (value: unknown) => void
    api.detail.mockReturnValueOnce(new Promise(r => { resolve = r }))
    await wrapper.get('button.min-w-0').trigger('click')
    login(2, 'new-session')
    window.dispatchEvent(new StorageEvent('storage', { key: 'auth_token' }))
    resolve({ item: ticket, messages: [answer], more: false })
    await flushPromises()
    expect(wrapper.text()).not.toContain(answer.body)
    expect(wrapper.text()).not.toContain(ticket.title)
  })

  it.each(['order', 'error'])('retains the %s link after solving a waiting ticket and returning to the draft', async key => {
    route.query = { [key]: '101' }
    const { wrapper, button } = await page()
    api.submit.mockResolvedValueOnce({ limit: [1, 2, 3].map(id => ({ id, title: 'Waiting' })) })
    await wrapper.get('textarea').setValue('Details')
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    await button('#1 Waiting').trigger('click')
    await flushPromises()
    api.submit.mockResolvedValueOnce({ ...closed, status: 'resolved' })
    await button('tickets.resolve').trigger('click')
    await flushPromises()
    await button('tickets.create').trigger('click')
    expect(wrapper.text()).toContain('#101')
    expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe('Details')
    api.submit.mockResolvedValueOnce({ ...ticket, id: 9, version: 15 })
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    expect(api.submit.mock.lastCall?.[2]).toMatchObject({ [key + '_id']: 101, body: 'Details' })
  })

  it('does not mix archived records with new tickets', async () => {
    const { wrapper, button } = await page()
    api.list.mockResolvedValueOnce({ items: [{ ...ticket, ...closed }], more: true })
    await button('tickets.archive').trigger('click')
    await flushPromises()
    await button('tickets.create').trigger('click')
    await wrapper.get('input[required]').setValue('New topic')
    await wrapper.get('textarea').setValue('Question')
    api.submit.mockResolvedValueOnce({ ...ticket, id: 19, version: 31 })
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    expect(wrapper.text()).toContain('New topic')
    expect(wrapper.text()).not.toContain(ticket.title)
    expect(wrapper.text()).not.toContain('tickets.next')
  })

  it('retains a pending unread indicator when solving the last ticket from its list row', async () => {
    api.list.mockResolvedValueOnce({ items: [{ ...ticket, unread: true }], more: false })
    const { wrapper } = await page()
    api.submit.mockResolvedValueOnce({ ...closed, status: 'resolved' })
    await wrapper.get('[aria-label="tickets.resolve #8"]').trigger('click')
    await flushPromises()
    expect(auth.unreadTickets).toBe(1)
  })

  it.each(['retry', 'listing', 'retry before summary', 'listing before summary'])(
    'checks the next summary after recovering the first ticket via %s', async how => {
      const firstPending = how.endsWith('before summary')
      const user = { ...auth.user }
      const initial = { open: {}, managed: 0, latest_event: 0, unread: {} }
      let finish!: (response: unknown) => void
      localStorage.setItem('auth_user', JSON.stringify(user))
      vi.mocked(authAPI.getCurrentUser).mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
      auth.checkAuth()
      if (!firstPending) {
        finish({ data: { ...user, tickets: initial } })
        await flushPromises()
      }
      api.list.mockResolvedValueOnce({ items: [], more: false })
        .mockResolvedValueOnce({ items: [{ ...ticket, answer_id: 0 }], more: false })
      const { wrapper, button } = await page()
      await button('tickets.create').trigger('click')
      await wrapper.get('input[required]').setValue('First ticket')
      await wrapper.get('textarea').setValue('Details')
      api.submit.mockRejectedValueOnce({ message: 'Lost response' })
      await wrapper.findAll('form')[1].trigger('submit')
      await flushPromises()
      if (how.startsWith('retry')) {
        api.submit.mockResolvedValueOnce({ ...ticket, replayed: true })
        await wrapper.findAll('form')[1].trigger('submit')
        await flushPromises()
        expect(api.submit.mock.calls[1][2].request_id).toBe(api.submit.mock.calls[0][2].request_id)
      } else {
        await wrapper.get('.test-close').trigger('click')
        await wrapper.get('[aria-label="common.refresh"]').trigger('click')
        await flushPromises()
      }
      expect(wrapper.text()).toContain(ticket.title)
      if (firstPending) {
        finish({ data: { ...user, tickets: initial } })
        await flushPromises()
      }
      vi.mocked(authAPI.getCurrentUser).mockResolvedValue({
        data: { ...user, tickets: { ...initial, open: { 8: 15 }, unread: { 8: 15 } } }
      } as never)
      const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
      try {
        await auth.refreshUser()
        expect(authAPI.getCurrentUser).toHaveBeenLastCalledWith(undefined, true)
        expect(auth.unreadTickets).toBe(1)
      } finally {
        clock.mockRestore()
      }
    }
  )

  it.each(['create', 'reopen', 'resolve'])('tracks a successful %s response even after leaving the page', async action => {
    const closing = action === 'resolve'
    const creating = action === 'create'
    await start({}, closing ? { 8: 12 } : {})
    api.list.mockResolvedValueOnce({ items: closing ? [{ ...ticket }] : [], more: false })
    let complete!: (value: unknown) => void
    api.submit.mockReturnValueOnce(new Promise(resolve => { complete = resolve }))
    const { wrapper, button } = await page()
    if (creating) {
      await button('tickets.create').trigger('click')
      await wrapper.get('input[required]').setValue('First ticket')
      await wrapper.get('textarea').setValue('Details')
      await wrapper.findAll('form')[1].trigger('submit')
    } else if (closing) {
      await wrapper.get('[aria-label="tickets.resolve #8"]').trigger('click')
    } else {
      api.list.mockResolvedValueOnce({ items: [{ ...ticket, ...closed }], more: false })
      await button('tickets.archive').trigger('click')
      await flushPromises()
      await button('tickets.reopen').trigger('click')
    }
    await flushPromises()
    expect(api.submit).toHaveBeenCalledTimes(1)
    wrapper.unmount()
    complete(closing ? { ...closed, status: 'resolved' } : { ...ticket, version: 16 })
    await flushPromises()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
    try {
      await auth.refreshUser()
      expect(authAPI.getCurrentUser).toHaveBeenLastCalledWith(undefined, !closing)
    } finally {
      clock.mockRestore()
    }
  })

  it.each(['close', 'reopen'])('keeps the newer status when an older %s response arrives after a page change', async action => {
    const closing = action === 'close'
    await start({}, closing ? { 8: 12 } : {})
    const firstItem = closing ? { ...ticket } : { ...ticket, ...closed }
    const secondItem = closing ? { ...ticket, ...closed } : { ...ticket, version: 14 }
    let finish!: (value: unknown) => void
    api.submit.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    api.list.mockResolvedValueOnce({ items: closing ? [firstItem] : [], more: false })
    const first = await page()
    if (closing) {
      await first.wrapper.get('[aria-label="tickets.resolve #8"]').trigger('click')
    } else {
      api.list.mockResolvedValueOnce({ items: [firstItem], more: false })
      await first.button('tickets.archive').trigger('click')
      await flushPromises()
      await first.button('tickets.reopen').trigger('click')
    }
    await flushPromises()
    first.wrapper.unmount()

    api.list.mockResolvedValueOnce({ items: closing ? [] : [secondItem], more: false })
    api.submit.mockResolvedValueOnce(closing ? { ...ticket, version: 14 } : { ...closed, version: 15 })
    const next = await page()
    if (closing) {
      api.list.mockResolvedValueOnce({ items: [secondItem], more: false })
      await next.button('tickets.archive').trigger('click')
      await flushPromises()
      await next.button('tickets.reopen').trigger('click')
    } else {
      await next.wrapper.get('[aria-label="tickets.resolve #8"]').trigger('click')
    }
    await flushPromises()
    expect(api.submit).toHaveBeenCalledTimes(2)
    finish(closing ? { ...closed } : { ...ticket, version: 14 })
    await flushPromises()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
    try {
      await auth.refreshUser()
      expect(authAPI.getCurrentUser).toHaveBeenLastCalledWith(undefined, closing)
    } finally {
      clock.mockRestore()
    }
  })

  it('ignores an old account’s successful submission after switching accounts', async () => {
    let complete!: (value: unknown) => void
    api.submit.mockReturnValueOnce(new Promise(resolve => { complete = resolve }))
    const { wrapper, button } = await page()
    await button('tickets.create').trigger('click')
    await wrapper.get('input[required]').setValue('Account one')
    await wrapper.get('textarea').setValue('Details')
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    expect(api.submit).toHaveBeenCalledTimes(1)
    api.list.mockResolvedValue({ items: [], more: false })
    login(2, 'new-session')
    auth.user!.id = 2
    await start({}, [])
    complete({ ...ticket, id: 19 })
    await flushPromises()
    expect(wrapper.text()).not.toContain('Account one')
    const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
    try {
      await auth.refreshUser()
      expect(authAPI.getCurrentUser).toHaveBeenLastCalledWith(undefined, false)
    } finally {
      clock.mockRestore()
    }
  })

  it('does not count a closure twice when the first summary already includes it', async () => {
    localStorage.setItem('auth_user', JSON.stringify(auth.user))
    let summary!: (value: unknown) => void
    let result!: (value: unknown) => void
    vi.mocked(authAPI.getCurrentUser).mockReturnValueOnce(new Promise(resolve => { summary = resolve }))
    auth.checkAuth()
    api.list.mockResolvedValueOnce({ items: [{ ...ticket }, { ...ticket, id: 9, version: 11 }], more: false })
    api.submit.mockReturnValueOnce(new Promise(resolve => { result = resolve }))
    const { wrapper } = await page()
    await wrapper.get('[aria-label="tickets.resolve #8"]').trigger('click')
    await flushPromises()
    const response = { data: { ...auth.user, tickets: { open: { 9: 11 }, managed: 0, latest_event: 0, unread: {} } } }
    vi.mocked(authAPI.getCurrentUser).mockResolvedValue(response as never)
    summary(response)
    await flushPromises()
    result({ ...closed, status: 'resolved' })
    await flushPromises()
    expect(wrapper.find('[aria-label="tickets.resolve #9"]').exists()).toBe(true)
    const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
    try {
      await auth.refreshUser()
      expect(authAPI.getCurrentUser).toHaveBeenLastCalledWith(undefined, true)
    } finally {
      clock.mockRestore()
    }
  })

  it('shows the remaining managed ticket after closing one before the first summary', async () => {
    auth.user!.role = 'admin'
    localStorage.setItem('auth_user', JSON.stringify(auth.user))
    let finish!: (response: unknown) => void
    vi.mocked(authAPI.getCurrentUser).mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    auth.checkAuth()
    api.list.mockResolvedValueOnce({ items: [{ ...ticket }, { ...ticket, id: 9, version: 11 }], more: false })
    const { wrapper } = await page(true)
    api.submit.mockResolvedValueOnce(closed)
    await wrapper.get('[aria-label="tickets.close #8"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[aria-label="tickets.close #8"]').exists()).toBe(false)
    expect(wrapper.find('[aria-label="tickets.close #9"]').exists()).toBe(true)
    finish({ data: { ...auth.user, tickets: { open: {}, managed: 1, latest_event: 11, unread: {} } } })
    await flushPromises()
    expect(auth.tickets?.managed).toBe(1)
  })

  it.each([1, 2, 3])('checks for replies only while tickets remain after resolving one of %i visible tickets', async count => {
    await start({}, count === 3 ? {} : { 8: 12 })
    api.list.mockResolvedValueOnce({
      items: Array.from({ length: count }, (_, i) => ({ ...ticket, id: ticket.id + i, answer_id: 0 })),
      more: false
    })
    const { wrapper } = await page()
    api.submit.mockResolvedValueOnce({ ...closed, status: 'resolved' })
    await wrapper.get('[aria-label="tickets.resolve #8"]').trigger('click')
    await flushPromises()
    expect(wrapper.find('[aria-label="tickets.resolve #9"]').exists()).toBe(count > 1)
    const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
    try {
      await auth.refreshUser()
      expect(authAPI.getCurrentUser).toHaveBeenLastCalledWith(undefined, count > 1)
    } finally {
      clock.mockRestore()
    }
  })

  it('reloads the saved response after a retry', async () => {
    const { wrapper, button } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    await wrapper.get('textarea').setValue('Follow-up')
    api.submit.mockRejectedValueOnce({ message: 'Lost response' })
    await button('tickets.reply').trigger('click')
    await flushPromises()
    api.submit.mockResolvedValueOnce({ ...ticket, version: 13, replayed: true })
    api.detail.mockResolvedValueOnce({ item: { ...ticket, version: 13 }, messages: [{ ...answer, id: 13, staff: false, body: 'Follow-up' }, answer], more: false })
    await button('tickets.reply').trigger('click')
    await flushPromises()
    expect(api.submit.mock.calls[1][2].request_id).toBe(api.submit.mock.calls[0][2].request_id)
    expect(wrapper.text()).toContain('Follow-up')
    expect(api.detail).toHaveBeenCalledTimes(2)
  })
  it('submits the linked order and keeps the fourth draft with the three waiting tickets', async () => {
    route.query = { order: '101' }
    const { wrapper } = await page()
    const waiting = [1, 2, 3].map(id => ({ id, title: 'Waiting' }))
    api.submit.mockResolvedValueOnce({ limit: waiting })
    await wrapper.get('textarea').setValue('Missing credit')
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    expect(api.submit).toHaveBeenCalledWith(false, 0, expect.objectContaining({
      action: 'create', order_id: 101, body: 'Missing credit'
    }), [], expect.objectContaining({ sessionGuard: expect.any(Function) }))
    expect(wrapper.text()).toContain('tickets.limit')
    expect(wrapper.text()).toContain('#3 Waiting')
    expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe('Missing credit')
    expect(auth.updateTickets).not.toHaveBeenCalled()
  })

  it('allows a customer to resolve or an admin to close and immediately undo from the list', async () => {
    const { wrapper, button } = await page(true)
    api.submit.mockResolvedValueOnce(closed).mockResolvedValueOnce({ ...ticket, version: 14 })
    await wrapper.get('[aria-label="tickets.close #8"]').trigger('click')
    await flushPromises()
    expect(api.submit).toHaveBeenCalledWith(true, 8, expect.objectContaining({ action: 'close', version: 12 }), [], expect.objectContaining({ sessionGuard: expect.any(Function) }))
    expect(wrapper.find('[aria-label="tickets.close #8"]').exists()).toBe(false)
    expect(auth.updateTickets).toHaveBeenCalledWith({ managed: -1 })
    await button('tickets.undo').trigger('click')
    await flushPromises()
    expect(api.submit).toHaveBeenLastCalledWith(true, 8, expect.objectContaining({ action: 'undo', version: 13 }), [], expect.objectContaining({ sessionGuard: expect.any(Function) }))
    expect(wrapper.find('[aria-label="tickets.close #8"]').exists()).toBe(true)
    expect(auth.updateTickets).toHaveBeenCalledWith({ managed: 1 })
  })

  it('refreshes a stale customer close and keeps the draft if the ticket was closed while replying', async () => {
    const { wrapper } = await page()
    api.submit.mockRejectedValueOnce({ reason: 'TICKET_CHANGED', message: 'New reply' })
    await wrapper.get('[aria-label="tickets.resolve #8"]').trigger('click')
    await flushPromises()
    expect(api.list).toHaveBeenCalledTimes(2)
    expect(wrapper.text()).toContain('New reply')
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    await wrapper.get('textarea').setValue('Still broken')
    api.detail.mockResolvedValueOnce({ item: { ...ticket, ...closed }, messages: [answer], more: false })
    api.submit.mockRejectedValueOnce({ reason: 'TICKET_CLOSED', message: 'Reopen first' })
    await wrapper.findAll('button').find(btn => btn.text() === 'tickets.reply')!.trigger('click')
    await flushPromises()
    expect(wrapper.text()).toContain('Reopen first')
    api.submit.mockResolvedValueOnce({ ...ticket, version: 14 })
    await wrapper.findAll('button').find(btn => btn.text() === 'tickets.reopen')!.trigger('click')
    await flushPromises()
    expect((wrapper.get('textarea').element as HTMLTextAreaElement).value).toBe('Still broken')
  })

  it('only sends a read receipt for the displayed customer reply and never exposes edit history there', async () => {
    const { wrapper } = await page()
    api.detail.mockResolvedValueOnce({
      item: { ...ticket, unread: true }, messages: [{ ...answer, body: 'Updated' }], read_through: 12
    })
    api.read.mockResolvedValue({ changed: true, unread: false })
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(api.read).toHaveBeenCalledWith(8, 12, expect.objectContaining({ sessionGuard: expect.any(Function) }))
    expect(wrapper.text()).toContain('Updated')
    expect(wrapper.text()).not.toContain('tickets.edited')
    expect(wrapper.text()).not.toContain('tickets.edit')
    expect(auth.unreadTickets).toBe(0)
  })

  it('marks the staff reply only when paging back far enough to show it', async () => {
    const item = { ...ticket, version: 32, unread: true }
    const followUps = Array.from({ length: 20 }, (_, i) => ({
      id: 32 - i, action: 'reply', body: 'Follow-up', staff: false, time: answer.time
    }))
    api.list.mockResolvedValueOnce({ items: [item], more: false })
    api.detail.mockResolvedValueOnce({ item, messages: followUps, more: true })
      .mockResolvedValueOnce({ item, messages: [answer], read_through: answer.id, more: false })
    api.read.mockResolvedValueOnce({ changed: true, unread: false })
    const { wrapper, button } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(api.read).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('tickets.unread')
    await button('tickets.older').trigger('click')
    await flushPromises()
    expect(api.detail).toHaveBeenLastCalledWith(false, 8, 13, expect.objectContaining({ sessionGuard: expect.any(Function) }))
    expect(wrapper.text()).toContain(answer.body)
    expect(api.read).toHaveBeenCalledTimes(1)
    expect(api.read).toHaveBeenCalledWith(8, 12, expect.objectContaining({ sessionGuard: expect.any(Function) }))
    expect(auth.unreadTickets).toBe(0)
    expect(wrapper.text()).not.toContain('tickets.unread')
  })

  it('keeps a newer reply unread while showing a previously read page', async () => {
    const item = { ...ticket, version: 32, unread: false }
    const followUps = Array.from({ length: 20 }, (_, i) => ({
      id: 32 - i, action: 'reply', body: 'Follow-up', staff: false, time: answer.time
    }))
    api.list.mockResolvedValueOnce({ items: [item], more: false })
    api.detail.mockResolvedValueOnce({ item, messages: followUps, more: true })
      .mockResolvedValueOnce({ item: { ...item, version: 33, answer_id: 33, unread: true }, messages: [answer], more: false })
    const { wrapper, button } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    await button('tickets.older').trigger('click')
    await flushPromises()
    expect(api.read).not.toHaveBeenCalled()
    expect(wrapper.text()).toContain('tickets.unread')
    api.submit.mockResolvedValueOnce({ ...closed, status: 'resolved' })
    await button('tickets.resolve').trigger('click')
    await flushPromises()
    expect(api.submit.mock.calls[0][2].version).toBe(32)
  })

  it.each([false, true])('preserves the other archived ticket when two receipts arrive, reverse=%s', async reverse => {
    await start({ 8: 12, 9: 14 }, {})
    const a = { ...ticket, ...closed, unread: true }
    api.list.mockResolvedValueOnce({ items: [], more: false })
      .mockResolvedValueOnce({ items: [a, { ...a, id: 9, version: 15, answer_id: 14 }], more: false })
    api.detail.mockResolvedValue({ item: { ...a }, messages: [answer], read_through: 12 })
    const receipts: ((value: unknown) => void)[] = []
    api.read.mockImplementation(() => new Promise(resolve => { receipts.push(resolve) }))
    const { wrapper, button } = await page()
    await button('tickets.archive').trigger('click')
    await flushPromises()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    await wrapper.get('.test-close').trigger('click')
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(receipts).toHaveLength(2)
    for (const i of reverse ? [1, 0] : [0, 1]) {
      receipts[i]({ changed: !i, unread: false })
      await flushPromises()
      expect(auth.unreadTickets).toBe(1)
    }
    expect(wrapper.text()).toContain('tickets.unread')
  })

  it('preserves another unread ticket when resolving a newly answered one before the next refresh', async () => {
    await start({ 9: 10 }, { 8: 12 })
    api.list.mockResolvedValueOnce({ items: [{ ...ticket, answer_id: 0, version: 11 }], more: false })
    api.detail.mockResolvedValue({ item: { ...ticket, unread: true }, messages: [answer], read_through: 12 })
    api.read.mockResolvedValue({ changed: true, unread: false })
    api.submit.mockResolvedValue({ ...closed, status: 'resolved' })
    const { wrapper, button } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(auth.unreadTickets).toBe(1)
    await button('tickets.resolve').trigger('click')
    await flushPromises()
    const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
    try {
      await auth.refreshUser()
      expect(authAPI.getCurrentUser).toHaveBeenLastCalledWith(undefined, false)
    } finally {
      clock.mockRestore()
    }
    expect(auth.unreadTickets).toBe(1)
  })

  it('clears a stale badge from an already read detail without a second receipt', async () => {
    await start({ 8: 12 }, {})
    const archived = { ...ticket, ...closed }
    api.list.mockResolvedValueOnce({ items: [], more: false })
      .mockResolvedValueOnce({ items: [{ ...archived, unread: true }], more: false })
    api.detail.mockResolvedValueOnce({ item: archived, messages: [answer], more: false })
    const { wrapper, button } = await page()
    await button('tickets.archive').trigger('click')
    await flushPromises()
    expect(auth.unreadTickets).toBe(1)
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(api.read).not.toHaveBeenCalled()
    expect(auth.unreadTickets).toBe(0)
  })

  it('does not clear a personal reply when a staff member views the same ticket', async () => {
    await start({ 8: 12 }, { 8: 12 })
    auth.user!.role = 'admin'
    const { wrapper } = await page(true)
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(auth.unreadTickets).toBe(1)
    expect(api.read).not.toHaveBeenCalled()
  })

  it('clears the local unread badge once when a second tab has already marked an archived reply', async () => {
    api.list.mockResolvedValueOnce({ items: [], more: false })
    const { wrapper, button } = await page()
    const archived = { ...ticket, ...closed, unread: true }
    api.list.mockResolvedValueOnce({ items: [archived], more: false })
    api.detail.mockResolvedValueOnce({ item: { ...archived }, messages: [answer], read_through: 12, more: false })
      .mockResolvedValueOnce({ item: { ...archived, unread: false }, messages: [answer], more: false })
    api.read.mockResolvedValueOnce({ changed: false, unread: false })
    await button('tickets.archive').trigger('click')
    await flushPromises()
    expect(auth.unreadTickets).toBe(1)
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(wrapper.text()).not.toContain('tickets.unread')
    expect(auth.unreadTickets).toBe(0)
    await button('common.refresh').trigger('click')
    await flushPromises()
    expect(auth.unreadTickets).toBe(0)
    expect(api.read).toHaveBeenCalledTimes(1)
  })

  it('keeps a different unread ticket when the list row is older than the detail', async () => {
    const first = { ...ticket, unread: true }
    api.list.mockResolvedValueOnce({ items: [first, { ...first, id: 9 }], more: false })
    api.detail.mockResolvedValueOnce({ item: { ...first, unread: false }, messages: [answer], more: false })
    const { wrapper } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(api.read).not.toHaveBeenCalled()
    expect(auth.unreadTickets).toBe(1)
    expect(wrapper.text()).toContain('tickets.unread')
  })

  it.each(['navigation', 'account switch'])('handles a pending receipt during %s', async reason => {
    await start({ 8: 12 }, {})
    api.list.mockResolvedValueOnce({ items: [{ ...ticket, ...closed, unread: true }], more: false })
    let resolve!: (receipt: { changed: boolean; unread: boolean }) => void
    api.detail.mockResolvedValueOnce({
      item: { ...ticket, ...closed, unread: true }, messages: [answer], read_through: 12
    })
    api.read.mockReturnValueOnce(new Promise(r => { resolve = r }))
    const { wrapper } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(api.read).toHaveBeenCalledTimes(1)
    expect(auth.unreadTickets).toBe(1)
    if (reason === 'navigation') wrapper.unmount()
    else {
      login(2, 'new-session')
      api.list.mockResolvedValueOnce({ items: [], more: false })
      auth.user!.id = 2
      await start({ 9: 22 }, {})
    }
    resolve({ changed: true, unread: false })
    await flushPromises()
    expect(auth.unreadTickets).toBe(reason === 'navigation' ? 0 : 1)
  })

  it('keeps the latest unread indicator when a new answer races with an older receipt', async () => {
    api.list.mockResolvedValueOnce({ items: [{ ...ticket, answer_id: 0, version: 11 }], more: false })
    api.detail.mockResolvedValueOnce({
      item: { ...ticket, unread: true }, messages: [answer], read_through: 12
    })
    api.read.mockResolvedValueOnce({ changed: true, unread: true })
    const { wrapper } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(auth.unreadTickets).toBe(1)
    expect(wrapper.text()).toContain('tickets.unread')
  })

  it('preserves a newer reply when an old receipt arrives after a new list', async () => {
    const first = { ...ticket, ...closed, unread: true }
    api.list.mockResolvedValueOnce({ items: [first], more: false })
      .mockResolvedValueOnce({ items: [{ ...first, version: 16, answer_id: 15 }], more: false })
    api.detail.mockResolvedValueOnce({ item: { ...first }, messages: [answer], read_through: 12 })
    let resolve!: (value: unknown) => void
    api.read.mockReturnValueOnce(new Promise(r => { resolve = r }))
    const { wrapper } = await page()
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    await wrapper.get('.test-close').trigger('click')
    await wrapper.get('[aria-label="common.refresh"]').trigger('click')
    await flushPromises()
    resolve({ changed: true, unread: false })
    await flushPromises()
    expect(auth.unreadTickets).toBe(1)
    expect(wrapper.text()).toContain('tickets.unread')
  })

  it('keeps the management count in sync for an admin using the personal entry', async () => {
    auth.user!.role = 'admin'
    const { wrapper } = await page()
    api.submit.mockResolvedValueOnce({ ...closed, status: 'resolved' })
    await wrapper.get('[aria-label="tickets.resolve #8"]').trigger('click')
    await flushPromises()
    expect(auth.updateTickets).toHaveBeenCalledWith({ managed: -1 })
  })

  it('shows station IDs for unnamed stations and uses an exact staff site filter', async () => {
    api.list.mockResolvedValue({ items: [{ ...ticket, site_id: 45 }], more: false })
    const { wrapper } = await page(true)
    expect(wrapper.text()).toContain('#45')
    expect(wrapper.text()).not.toContain('tickets.main')
    await wrapper.get('input[aria-label="tickets.siteNumber"]').setValue('45')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(api.list).toHaveBeenLastCalledWith(true, expect.objectContaining({ site_id: 45 }), expect.anything())
  })

  it('a partial owner list restores activity, and closing a ticket keeps the server queue total', async () => {
    auth.ownerQueueReceipt('list')(0)
    api.list.mockResolvedValue({ items: [{ ...ticket, site_id: 45 }], more: true })
    api.submit.mockResolvedValueOnce({ ...ticket, ...closed, partner_open: 1 })
    const { wrapper } = await page(false, true)
    expect(auth.tickets?.partner_open).toBe(2)
    expect(wrapper.find('input[aria-label="tickets.siteNumber"]').exists()).toBe(false)
    await wrapper.get('[aria-label="tickets.close #8"]').trigger('click')
    await flushPromises()
    expect(auth.tickets?.partner_open).toBe(1)
  })

  it('checks personal activity once even when the owner opens an empty queue before the first refresh', async () => {
    api.list.mockResolvedValueOnce({ items: [], more: false })
    await page(false, true)
    vi.mocked(authAPI.getCurrentUser).mockResolvedValue({ data: { ...auth.user, tickets: {
      open: { 8: 12 }, unread: { 8: 12 }, managed: 0, latest_event: 0
    } } } as never)
    await auth.refreshUser()
    expect(vi.mocked(authAPI.getCurrentUser).mock.calls.at(-1)?.[1]).toBe('initial')
    expect(auth.activeUnreadTickets).toBe(1)
  })

  it('does not use a pending search result as a full owner queue when the search is erased', async () => {
    await start({}, {})
    const { wrapper } = await page(false, true)
    expect(auth.tickets?.partner_open).toBe(1)
    let finish!: (result: unknown) => void
    api.list.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    const search = wrapper.get('input[type="search"]')
    await search.setValue('no such question')
    await wrapper.get('form').trigger('submit')
    await search.setValue('')
    finish({ items: [], more: false })
    await flushPromises()
    expect(auth.tickets?.partner_open).toBe(1)
  })

  it('does not let an empty tab reload cancel the owner reopen still being saved', async () => {
    await start({}, {})
    let finish!: (response: unknown) => void
    api.submit.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    api.list.mockResolvedValueOnce({ items: [], more: false })
    const first = await page(false, true)
    api.list.mockResolvedValueOnce({ items: [{ ...ticket, ...closed }], more: false })
    await first.button('tickets.archive').trigger('click')
    await flushPromises()
    await first.button('tickets.reopen').trigger('click')
    await flushPromises()
    expect(api.submit).toHaveBeenCalledOnce()
    first.wrapper.unmount()
    api.list.mockResolvedValueOnce({ items: [], more: false })
    await page(false, true)
    expect(auth.tickets?.partner_open).toBe(0)
    finish({ ...ticket, version: 14, partner_open: 1 })
    await flushPromises()
    expect(auth.tickets?.partner_open).toBe(1)
    const clock = vi.spyOn(Date, 'now').mockReturnValue(Date.now() + 60000)
    try {
      await auth.refreshUser()
      expect(authAPI.getCurrentUser).toHaveBeenLastCalledWith(undefined, true)
    } finally {
      clock.mockRestore()
    }
  })

  it.each([true, false])('ignores an older owner receipt after a later action, close first=%s', async closeFirst => {
    await start({}, {})
    const firstItem = closeFirst ? { ...ticket } : { ...ticket, ...closed }
    const secondItem = closeFirst ? { ...ticket, ...closed } : { ...ticket, version: 14 }
    let finish!: (response: unknown) => void
    api.submit.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    async function submit(item: typeof ticket, close: boolean) {
      api.list.mockResolvedValueOnce({ items: close ? [item] : [], more: false })
      const { wrapper, button } = await page(false, true)
      if (close) {
        await wrapper.get('[aria-label="tickets.close #8"]').trigger('click')
      } else {
        api.list.mockResolvedValueOnce({ items: [item], more: false })
        await button('tickets.archive').trigger('click')
        await flushPromises()
        await button('tickets.reopen').trigger('click')
      }
      await flushPromises()
      return wrapper
    }
    const first = await submit(firstItem, closeFirst)
    first.unmount()
    api.submit.mockResolvedValueOnce(closeFirst
      ? { ...ticket, version: 14, partner_open: 1 }
      : { ...closed, version: 15, partner_open: 0 })
    await submit(secondItem, !closeFirst)
    expect(api.submit).toHaveBeenCalledTimes(2)
    expect(auth.tickets?.partner_open).toBe(Number(closeFirst))
    finish({ ...firstItem, partner_open: Number(!closeFirst) })
    await flushPromises()
    expect(auth.tickets?.partner_open).toBe(Number(closeFirst))
  })

  it.each([true, false])('updates owner counts on the same session after tab change, reopen=%s', async reopen => {
    await start({}, {})
    api.list.mockResolvedValueOnce({ items: reopen ? [] : [{ ...ticket }], more: false })
    const { wrapper, button } = await page(false, true)
    let finish!: (result: unknown) => void
    api.submit.mockReturnValueOnce(new Promise(resolve => { finish = resolve }))
    if (reopen) {
      api.list.mockResolvedValueOnce({ items: [{ ...ticket, ...closed }], more: false })
      await button('tickets.archive').trigger('click')
      await flushPromises()
      await button('tickets.reopen').trigger('click')
    } else {
      await wrapper.get('[aria-label="tickets.close #8"]').trigger('click')
    }
    expect(api.submit).toHaveBeenCalledTimes(1)
    wrapper.unmount()
    finish({ ...ticket, ...closed, status: reopen ? 'open' : 'closed', partner_open: Number(reopen) })
    await flushPromises()
    expect(auth.tickets?.partner_open).toBe(Number(reopen))
  })

  it('uses the owner inbox for site conversations without reading as a customer or editing as an admin', async () => {
    const { wrapper } = await page(false, true)
    expect(api.list).toHaveBeenCalledWith('owner', expect.anything(), expect.anything())
    expect(wrapper.text()).not.toContain('tickets.create')
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    expect(api.detail).toHaveBeenCalledWith('owner', ticket.id, undefined, expect.anything())
    expect(wrapper.text()).not.toContain('tickets.edit')
    expect(wrapper.text()).toContain('tickets.reply_close')
    expect(api.read).not.toHaveBeenCalled()
  })

  it('edits a staff reply in place and shows the original only to the admin', async () => {
    const { wrapper, button } = await page(true)
    api.detail.mockResolvedValueOnce({
      item: { ...ticket }, messages: [{ ...answer, actor_id: 2, revision_id: 12 }], more: false
    })
    api.submit.mockResolvedValueOnce({ ...ticket, version: 13, event: { id: 13, actor_id: 3, body: 'Corrected', time: '2026-12-27' } })
    await wrapper.get('button.min-w-0').trigger('click')
    await flushPromises()
    await button('tickets.edit').trigger('click')
    await wrapper.get('textarea').setValue('Corrected')
    await wrapper.findAll('form')[1].trigger('submit')
    await flushPromises()
    expect(api.submit).toHaveBeenCalledWith(true, 8, expect.objectContaining({ action: 'edit', version: 12, revision_id: 12, target_id: 12 }), [], expect.objectContaining({ sessionGuard: expect.any(Function) }))
    expect(wrapper.text()).toContain('tickets.edited')
    expect(wrapper.get('details').text()).toContain(answer.body)
    expect(wrapper.get('details').text()).toContain('#3')
    expect(api.read).not.toHaveBeenCalled()
  })
})
