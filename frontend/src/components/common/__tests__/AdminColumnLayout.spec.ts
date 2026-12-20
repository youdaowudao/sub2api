import { flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import { createPinia } from 'pinia'
import { nextTick } from 'vue'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import DataTable from '../DataTable.vue'
import AdminColumnTableFixture from './fixtures/AdminColumnTableFixture.vue'
import { resolveColumnOrder } from '@/composables/useColumnLayout'

let pinia = createPinia()
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

const columns = [
  { key: 'select', label: '' },
  { key: 'name', label: 'Name' },
  { key: 'first', label: 'First', sortable: true },
  { key: 'second', label: 'Second' },
  { key: 'third', label: 'Third' },
  { key: 'actions', label: 'Actions' },
]
const row = { select: '', name: 'N', first: 'A', second: 'B', third: 'C', actions: 'ACT' }
const key = (table: string, suffix: string, id = 11) => `admin-table-layout:${id}:${table}:${suffix}`
function rect(left: number, width: number): DOMRect {
  return { x: left, y: 0, top: 0, bottom: 40, left, right: left + width, width, height: 40, toJSON: () => ({}) } as DOMRect
}
function setGeometry(w: VueWrapper, widths: Record<string, number> = {}) {
  let left = 0
  for (const th of w.findAll('thead th[data-col-key]')) {
    const col = th.attributes('data-col-key')
    const width = widths[col] ?? 100
    const x = left
    ;(th.element as HTMLElement).getBoundingClientRect = () => rect(x, width)
    left += width
  }
  const scroller = w.find('.table-wrapper')
  if (scroller.exists()) (scroller.element as HTMLElement).getBoundingClientRect = () => rect(0, left)
}
function drag(w: VueWrapper, col: string, type: 'col-resizer' | 'col-reorder', from: number, to: number, cancel = false) {
  const handle = w.get(`thead th[data-col-key="${col}"] [data-test="${type}"]`).element
  handle.dispatchEvent(new MouseEvent('pointerdown', { clientX: from, button: 0, bubbles: true }))
  window.dispatchEvent(new MouseEvent('pointermove', { clientX: to }))
  window.dispatchEvent(new MouseEvent(cancel ? 'pointercancel' : 'pointerup', { clientX: to }))
}
const order = (w: VueWrapper) => w.findAll('thead th[data-col-key]').map(h => h.attributes('data-col-key'))
function mountData(overrides: Record<string, unknown> = {}) {
  return mount(DataTable, { props: { columns, data: [row], adminLayoutKey: 'accounts', ...overrides }, global: { plugins: [pinia] } })
}
function mountNative(overrides: Record<string, unknown> = {}) {
  return mount(AdminColumnTableFixture, {
    attachTo: document.body,
    props: { layoutKey: 'native', showExtra: true, showDetail: true, rows: ['one','two'], columns: ['first','second'], ...overrides },
    global: { plugins: [pinia] },
  })
}

beforeEach(() => {
  localStorage.clear()
  pinia = createPinia()
  pinia.state.value.auth = { user: { id: 11 } }
  Object.defineProperty(window, 'matchMedia', { configurable: true, value: vi.fn(() => ({ matches: true, addEventListener: vi.fn(), removeEventListener: vi.fn() })) })
})

describe('admin table shared layout', () => {
  it('uses the business direction when changing admin sort columns, then reverses it', async () => {
    const keys = ['created_at', 'schedulable', 'last_used_at', 'priority', 'name', 'balance', 'expires_at']
    const w = mountData({
      columns: keys.map(key => ({ key, label: key, sortable: true })),
      serverSideSort: true
    })
    for (const [key, first] of [['created_at', 'desc'], ['schedulable', 'desc'], ['last_used_at', 'desc'], ['priority', 'asc'], ['name', 'asc'], ['balance', 'desc'], ['expires_at', 'asc']]) {
      const header = w.get(`th[data-col-key="${key}"]`)
      await header.trigger('click')
      expect(w.emitted('sort')?.at(-1)).toEqual([key, first])
      await header.trigger('click')
      expect(w.emitted('sort')?.at(-1)).toEqual([key, first === 'desc' ? 'asc' : 'desc'])
    }
    w.unmount()
  })

  it('captures the original row height before resizing and restores width and order together', async () => {
    const w = mountData()
    const tr = w.get('tbody tr[data-row-id]').element as HTMLElement
    tr.getBoundingClientRect = () => ({ ...rect(0, 650), height: 72, bottom: 72 })
    setGeometry(w)
    drag(w, 'name', 'col-resizer', 100, 200)
    await nextTick()
    expect(tr.style.getPropertyValue('--admin-row-height')).toBe('72px')
    expect(w.get('td[data-col-key="name"] .admin-cell-inner').text()).toBe('N')
    setGeometry(w)
    drag(w, 'first', 'col-reorder', 250, 490)
    await nextTick()
    ;(w.vm as unknown as { resetLayout: () => void }).resetLayout()
    await nextTick()
    expect(JSON.parse(localStorage.getItem(key('accounts', 'widths'))!)).toEqual({})
    expect(JSON.parse(localStorage.getItem(key('accounts', 'order'))!)).toEqual([])
    expect(order(w)).toEqual(columns.map(column => column.key))
    w.unmount()
  })

  it('sizes a newly mounted data row without remeasuring earlier fixed rows', async () => {
    const first = { ...row, id: 1 }
    const second = { ...row, id: 2 }
    const measures: string[] = []
    const geometry = vi.spyOn(HTMLTableRowElement.prototype, 'getBoundingClientRect')
      .mockImplementation(function (this: HTMLTableRowElement) {
        if (this.closest('table')?.hasAttribute('data-admin-fixed') &&
          (this.hasAttribute('data-admin-measuring-row') || !this.hasAttribute('data-admin-row-size'))) measures.push(this.dataset.rowId || '')
        return { ...rect(0, 600), height: this.dataset.rowId === '2' ? 92 : 72 }
      })
    const w = mount(DataTable, {
      attachTo: document.body,
      props: { columns, data: [first], adminLayoutKey: 'accounts' },
      global: { plugins: [pinia] }
    })
    try {
      setGeometry(w)
      drag(w, 'name', 'col-resizer', 100, 200)
      await flushPromises()
      expect(w.get('tr[data-row-id="1"]').element.getAttribute('style')).toContain('--admin-row-height: 72px')
      measures.length = 0
      const originalRow = w.get('tr[data-row-id="1"]').element
      originalRow.setAttribute('class', originalRow.getAttribute('class') || '')
      await flushPromises()
      expect(measures).toEqual([])
      await w.setProps({ data: [first, second] })
      await flushPromises()
      expect(measures).toEqual(['2'])
      expect(w.get('tr[data-row-id="1"]').element.getAttribute('style')).toContain('--admin-row-height: 72px')
      expect(w.get('tr[data-row-id="2"]').element.getAttribute('style')).toContain('--admin-row-height: 92px')
      measures.length = 0
      originalRow.classList.add('height-affecting-content')
      await flushPromises()
      expect(measures).toEqual(['1'])
    } finally {
      w.unmount()
      geometry.mockRestore()
    }
  })

  it('defers new virtual rows until scrolling stops and measures the latest actual content together', async () => {
    class TestResizeObserver {
      observe() {}
      unobserve() {}
      disconnect() {}
    }
    vi.stubGlobal('ResizeObserver', TestResizeObserver)
    const heights = new Map([['1', 72], ['2', 72], ['3', 92], ['4', 102]])
    const measured: string[] = []
    const geometry = vi.spyOn(HTMLTableRowElement.prototype, 'getBoundingClientRect')
      .mockImplementation(function (this: HTMLTableRowElement) {
        const id = this.dataset.rowId || ''
        if (id) measured.push(id)
        return { ...rect(0, 600), height: heights.get(id) ?? 72 }
      })
    const first = { ...row, id: 1 }
    const second = { ...row, id: 2 }
    const w = mount(DataTable, {
      attachTo: document.body,
      props: { columns, data: [first, second], adminLayoutKey: 'accounts', virtualizeThreshold: 1 },
      global: { plugins: [pinia] }
    })
    const appendStats = (element: HTMLTableRowElement) => {
      const stats = document.createElement('div')
      stats.textContent = 'Loaded additional statistics'
      element.querySelector('.admin-cell-inner')!.append(stats)
    }
    try {
      setGeometry(w)
      drag(w, 'name', 'col-resizer', 100, 200)
      await flushPromises()
      const virtualizer = (w.vm as any).virtualizer
      virtualizer.isScrolling = true
      virtualizer.options.onChange(virtualizer, true)
      measured.length = 0
      await w.setProps({ data: [first, second, { ...row, id: 3 }, { ...row, id: 4 }] })
      await flushPromises()
      const added = w.get('tr[data-row-id="3"]').element as HTMLTableRowElement
      const another = w.get('tr[data-row-id="4"]').element as HTMLTableRowElement
      expect(added.hasAttribute('data-admin-row-size')).toBe(false)
      expect(another.hasAttribute('data-admin-row-size')).toBe(false)
      expect(measured).toEqual([])

      // A loading row may acquire additional statistics while it is still
      // unmeasured. Its natural layout remains visible and is locked later.
      heights.set('3', 110.5)
      appendStats(added)
      await flushPromises()
      expect(added.hasAttribute('data-admin-row-size')).toBe(false)
      expect(measured).toEqual([])

      // Already locked rows keep their immediate content-change behavior.
      const locked = w.get('tr[data-row-id="1"]').element as HTMLTableRowElement
      heights.set('1', 120.5)
      appendStats(locked)
      await flushPromises()
      expect(locked.style.getPropertyValue('--admin-row-height')).toBe('120.5px')
      expect(measured).toEqual(['1'])

      measured.length = 0
      virtualizer.isScrolling = false
      virtualizer.options.onChange(virtualizer, false)
      await flushPromises()
      expect(added.style.getPropertyValue('--admin-row-height')).toBe('110.5px')
      expect(another.style.getPropertyValue('--admin-row-height')).toBe('102px')
      expect(measured.sort()).toEqual(['3', '4'])
    } finally {
      w.unmount()
      geometry.mockRestore()
      vi.unstubAllGlobals()
    }
  })

  it('preserves hidden keys while moving visible fields with fixed slots', () => {
    expect(resolveColumnOrder(['select','first','second','actions'], ['third','second','first'], new Set(['select','actions']))).toEqual(['select','second','first','actions'])
  })

  it('resizes fixed selection and data columns, remembers actual widths and order, never emits sort during drag', async () => {
    const w = mountData({ serverSideSort: true })
    setGeometry(w, { select: 52, name: 160 })
    drag(w, 'select', 'col-resizer', 48, 78)
    await nextTick()
    expect(w.get('.table-wrapper').attributes('style')).toContain('--select-col-width: 82px')
    setGeometry(w)
    drag(w, 'first', 'col-reorder', 250, 490)
    await nextTick()
    expect(order(w)).toEqual(['select','name','second','third','first','actions'])
    expect(w.findAll('tbody tr:first-child td[data-col-key]').map(td => td.text())).toEqual(['','N','B','C','A','ACT'])
    expect(w.emitted('sort')).toBeUndefined()
    expect(w.find('[data-col-key="name"] [data-test="col-reorder"]').exists()).toBe(false)
    expect(w.find('[data-col-key="actions"] [data-test="col-resizer"]').exists()).toBe(true)
    const saved = JSON.parse(localStorage.getItem(key('accounts','widths'))!)
    expect(saved.select).toBe(82)
    expect(saved.name).toBe(160)
    w.unmount()
    const again = mountData()
    expect(order(again)).toEqual(['select','name','second','third','first','actions'])
    expect(again.get('th[data-col-key="select"]').attributes('style')).toContain('82px')
    again.unmount()
  })

  it('keeps hidden columns and new columns valid, cancels unfinished gestures and restores one column only', async () => {
    localStorage.setItem(key('accounts','order'), JSON.stringify(['third','first','second']))
    localStorage.setItem(key('accounts','widths'), JSON.stringify({ select: 52, name: 180, first: 200, second: 250, third: 300, actions: 120 }))
    const w = mountData()
    await w.setProps({ columns: columns.filter(c => c.key !== 'second') })
    expect(order(w)).toEqual(['select','name','third','first','actions'])
    await w.setProps({ columns })
    expect(order(w)).toEqual(['select','name','third','first','second','actions'])
    setGeometry(w)
    drag(w, 'first', 'col-resizer', 100, 170, true)
    await nextTick()
    expect(JSON.parse(localStorage.getItem(key('accounts','widths'))!).first).toBe(200)
    await w.get('th[data-col-key="first"] [data-test="col-resizer"]').trigger('dblclick')
    await nextTick(); await nextTick()
    const stored = JSON.parse(localStorage.getItem(key('accounts','widths'))!)
    expect(stored.first).toBe(100)
    expect(stored.second).toBe(250)
    await w.get('th[data-col-key="first"] [data-test="col-resizer"]').trigger('dblclick', { shiftKey: true })
    expect(JSON.parse(localStorage.getItem(key('accounts','widths'))!)).toEqual({})
    w.unmount()
  })

  it('keeps hidden order and widths during another column adjustment, and tolerates unavailable storage', async () => {
    localStorage.setItem(key('accounts','order'), JSON.stringify(['third','first','second']))
    localStorage.setItem(key('accounts','widths'), JSON.stringify({ first: 200, second: 250, third: 300 }))
    const w = mountData()
    await w.setProps({ columns: columns.filter(c => c.key !== 'second') })
    const grip = w.get('th[data-col-key="first"] [data-test="col-reorder"]')
    await grip.trigger('keydown', { key: 'ArrowLeft' })
    expect(order(w)).toEqual(['select','name','first','third','actions'])
    setGeometry(w)
    await w.get('th[data-col-key="first"] [data-test="col-resizer"]').trigger('dblclick')
    await nextTick(); await nextTick()
    expect(JSON.parse(localStorage.getItem(key('accounts','widths'))!).second).toBe(250)
    await w.setProps({ columns })
    expect(order(w)).toEqual(['select','name','first','third','second','actions'])
    w.unmount()

    const read = vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => { throw new Error('unavailable') })
    const write = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => { throw new Error('unavailable') })
    try {
      const pageOnly = mountData()
      setGeometry(pageOnly)
      drag(pageOnly, 'first', 'col-resizer', 100, 130)
      await nextTick()
      expect(pageOnly.get('th[data-col-key="first"]').attributes('style')).toContain('130px')
      await pageOnly.get('th[data-col-key="first"] [data-test="col-reorder"]').trigger('keydown', { key: 'ArrowRight' })
      expect(order(pageOnly)).toEqual(['select','name','second','first','third','actions'])
      pageOnly.unmount()
    } finally { read.mockRestore(); write.mockRestore() }
  })

  it('migrates old widths once, isolates signed-in administrators and resets a different table key', async () => {
    localStorage.setItem('legacy-widths', JSON.stringify({ name: 240 }))
    localStorage.setItem(key('accounts','widths',22), JSON.stringify({ name: 330 }))
    const w = mountData({ columnWidthStorageKey: 'legacy-widths' })
    expect(w.get('th[data-col-key="name"]').attributes('style')).toContain('240px')
    pinia.state.value.auth.user.id = 22
    await nextTick()
    expect(w.get('th[data-col-key="name"]').attributes('style')).toContain('330px')
    await w.get('th[data-col-key="name"] [data-test="col-resizer"]').trigger('dblclick', { shiftKey: true })
    expect(localStorage.getItem(key('accounts','widths',22))).toBe('{}')
    pinia.state.value.auth.user.id = 11
    await nextTick()
    expect(w.get('th[data-col-key="name"]').attributes('style')).toContain('240px')
    await w.setProps({ adminLayoutKey: 'users', columnWidthStorageKey: undefined })
    expect((w.get('th[data-col-key="name"]').element as HTMLElement).style.width).toBe('')
    w.unmount()
  })

  it('reorders compiled native cells, keeps conditional/colspan rows and form state correct through updates', async () => {
    const w = mountNative()
    expect(order(w)).toEqual(['name','first','second','extra','select'])
    setGeometry(w)
    drag(w, 'first', 'col-reorder', 150, 349)
    await nextTick()
    expect(order(w)).toEqual(['name','second','first','extra','select'])
    const input = w.get('tr[data-row="one"] input[data-field="first"]')
    ;(input.element as HTMLInputElement).focus()
    await input.setValue('edited')
    expect((w.get('tr[data-row="two"] input[data-field="first"]').element as HTMLInputElement).value).toBe('edited')
    expect(document.activeElement).toBe(input.element)
    expect(w.get('tr[data-detail="one"] td').attributes('colspan')).toBe('5')
    await w.setProps({ showExtra: false, rows: ['two','one','three'], columns: ['first','second','third'] })
    expect(order(w)).toEqual(['name','second','first','third','select'])
    expect(w.get('tr[data-row="three"] td[data-col-key="first"] input').attributes('data-field')).toBe('first')
    expect(w.get('tr[data-detail="two"] td').attributes('colspan')).toBe('5')
    await w.get('tr[data-row="two"] button').trigger('click')
    expect(w.get('[data-test="clicked"]').text()).toBe('1')
    await w.get('th[data-col-key="name"]').trigger('click')
    expect(w.get('[data-test="sorted"]').text()).toBe('1')
    setGeometry(w)
    drag(w, 'second', 'col-resizer', 200, 170)
    await nextTick()
    const saved = JSON.parse(localStorage.getItem(key('native','widths'))!)
    expect(saved.second).toBe(70)
    // Fixed native widths now use the shared CSS rule, leaving original
    // inline widths available for natural row-height measurement.
    expect(w.get('table').attributes('data-admin-fixed')).toBe('')
    expect(w.get('table').attributes('style')).toContain('--admin-table-width: 470px')
    w.unmount()
    const again = mountNative({ showExtra: false, columns: ['first','second','third'] })
    expect(order(again)).toEqual(['name','second','first','third','select'])
    expect(again.get('th[data-col-key="second"]').attributes('style')).toContain('70px')
    again.unmount()
  })

  it('does not activate a shared native table with no admin key and avoids writes without an identity', async () => {
    const old = mountNative({ layoutKey: undefined })
    expect(old.find('[data-test="col-resizer"]').exists()).toBe(false)
    old.unmount()
    pinia.state.value.auth.user.id = -1
    const pageOnly = mountNative()
    setGeometry(pageOnly)
    drag(pageOnly, 'first', 'col-resizer', 100, 170)
    await nextTick()
    expect(pageOnly.get('th[data-col-key="first"]').attributes('style')).toContain('170px')
    expect(localStorage.length).toBe(0)
    pageOnly.unmount()
  })
})
