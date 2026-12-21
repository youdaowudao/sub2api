// Run only in the frontend CI job with the existing isolated synthetic browser harness.
import assert from 'node:assert/strict'
import { runBrowserSession } from './group-picker-browser-check.mjs'
import { groupPickerFixtures } from './group-picker-fixtures.mjs'
import { groupPickerFixtures as baselineGroupPickerFixtures } from '../.baseline-admin-list/tools/group-picker-fixtures.mjs'

const baseline = new Map()
const amount = 12_345_678

function makeFixture(factory = groupPickerFixtures) {
  const fixture = factory()
  fixture.account.name = 'Long account 名称 ' + 'UnbrokenAccountName'.repeat(12)
  fixture.account.extra = { ...fixture.account.extra, upstream_newapi_detected: fixture.account.credentials.base_url }
  fixture.userTableRows = [{
    ...fixture.user, username: '长用户名' + 'LongUser'.repeat(15),
    balance: 123456.78901234,
    notes: 'Existing long note ' + 'CompleteOriginalText'.repeat(9)
  }]
  const api = fixture.api
  fixture.api = async (req, res, url) => {
    if (fixture.layoutVirtualRows && url.pathname.endsWith('/admin/accounts')) {
      fixture.requests.push({ method: req.method, path: '/admin/accounts', params: Object.fromEntries(url.searchParams) })
      const items = Array.from({ length: 60 }, (_, index) => ({
        ...fixture.account, id: 21 + index, name: fixture.account.name + ' ' + index
      }))
      res.setHeader('content-type', 'application/json')
      res.end(JSON.stringify({ code: 0, message: 'ok', data: { ...fixture.page(items), running_available: true, group_running_count: 0 } }))
      return
    }
    if (url.pathname.endsWith('/admin/usage/cache-hit-rate') && url.searchParams.get('include_window_stats')) {
      fixture.requests.push({ method: req.method, path: '/admin/usage/cache-hit-rate', params: Object.fromEntries(url.searchParams) })
      const stats_window = {
        start_date: url.searchParams.get('start_date') || '2026-12-20',
        end_date: url.searchParams.get('end_date') || '2026-12-20',
        window_start: '2026-12-20T00:00:00Z', window_end: '2026-12-20T23:59:59Z', group_id: 0
      }
      const data = url.searchParams.get('dimension') === 'group'
        ? { groups: fixture.groupStats.map(group => ({ ...group, total_tokens: amount })), stats_window }
        : { stats: Object.fromEntries((url.searchParams.get('account_ids') || '21').split(',').map(id => [id, { requests: 10, tokens: amount, cost: 1, user_cost: 2, cache_hit_rate: 80 }])), stats_window }
      res.setHeader('content-type', 'application/json')
      res.end(JSON.stringify({ code: 0, message: 'ok', data }))
      return
    }
    return api(req, res, url)
  }
  return fixture
}

const scenarios = [
  { path: '/admin/accounts', layout: 'accounts', column: 'name', tokenColumn: 'today_stats' },
  { path: '/admin/accounts', layout: 'accounts', id: 'accounts-virtual', virtual: true, column: 'name', tokenColumn: 'today_stats' },
  { path: '/admin/users', layout: 'users', column: 'username' },
  { path: '/admin/groups', layout: 'groups', column: 'name', tokenColumn: 'cache_hit_rate' },
  { path: '/admin/usage', layout: 'usage-group', column: 'group', native: true }
]

function snapshot(column, native) {
  const selector = native ? `th[data-column-key="${column}"][data-col-key]` : `.table-wrapper th[data-col-key="${column}"]`
  const table = document.querySelector(selector)?.closest('table')
  if (!table) return null
  const headers = [...table.tHead.rows[0].cells]
  const rows = [...table.tBodies].flatMap(body => [...body.rows])
    .filter(row => row.cells.length === headers.length && row.getBoundingClientRect().height > 0 &&
      row.querySelectorAll('td[colspan]').length === 0 && (native || row.hasAttribute('data-row-id')))
  return {
    heights: rows.map((row, index) => [row.dataset.rowId || String(index), row.getBoundingClientRect().height]),
    widths: Object.fromEntries(headers.filter(th => th.dataset.colKey).map(th => [th.dataset.colKey, th.getBoundingClientRect().width])),
    text: rows[0]?.textContent || '',
    fixed: table.hasAttribute('data-admin-fixed'),
    lockedRows: rows.filter(row=>row.hasAttribute('data-admin-row-size')).length
  }
}

async function dragTo(column, native, pixels) {
  const selector = native ? `th[data-column-key="${column}"][data-col-key]` : `.table-wrapper th[data-col-key="${column}"]`
  const header = document.querySelector(selector)
  if (!header) throw Error('Missing resize header ' + column)
  const handle = header.querySelector('[data-test="col-resizer"]')
  const startWidth = header.getBoundingClientRect().width
  const start = 200
  const fire = (target, type, x) => target.dispatchEvent(new PointerEvent(type, { pointerId: 7, isPrimary: true, bubbles: true, button: 0, clientX: x }))
  const frame = () => new Promise(done => requestAnimationFrame(done))
  fire(handle, 'pointerdown', start)
  fire(window, 'pointermove', start + pixels - startWidth)
  await frame()
  await frame()
  const table = header.closest('table')
  const heights = [...table.tBodies].flatMap(body => [...body.rows])
    .filter(row => row.cells.length === table.tHead.rows[0].cells.length && row.getBoundingClientRect().height > 0 &&
      row.querySelectorAll('td[colspan]').length === 0 && (native || row.hasAttribute('data-row-id')))
    .map((row, index) => [row.dataset.rowId || String(index), row.getBoundingClientRect().height])
  fire(window, 'pointerup', start + pixels - startWidth)
  await frame()
  await frame()
  return heights
}

async function ready(context, scenario, expectTokens) {
  for (let attempt = 0; attempt < 80; attempt++) {
    const row = await context.call(snapshot, scenario.column, !!scenario.native)
    if (row?.heights.length && (!expectTokens || row.text.includes(expectTokens))) return row
    await new Promise(resolve => setTimeout(resolve, 100))
  }
  throw Error('No settled rows for ' + scenario.layout)
}

function textGeometry(column, selector) {
  const target = document.querySelector(`td[data-col-key="${column}"] ${selector}`)
  const frame = target?.closest('.admin-cell-frame')
  if (!target || !frame) return null
  const range = document.createRange()
  range.selectNodeContents(target)
  const bounds = frame.getBoundingClientRect()
  const rects = [...range.getClientRects()].filter(rect => rect.width > 0 && rect.height > 0)
  return {
    text: target.textContent, title: target.title || target.parentElement.title,
    lines: new Set(rects.map(rect => rect.top)).size,
    full: rects.length > 0 && rects.every(rect => rect.left >= bounds.left - 1 && rect.right <= bounds.right + 1 && rect.top >= bounds.top - 1 && rect.bottom <= bounds.bottom + 1),
    client: target.clientWidth, scroll: target.scrollWidth,
    ellipsis: getComputedStyle(target).textOverflow,
    nowrap: getComputedStyle(target).whiteSpace
  }
}

const preferences = {
  'account-table-sort-v2': JSON.stringify({ key: 'name', order: 'asc' }),
  'user-hidden-columns': JSON.stringify(['usage', 'concurrency', 'usage_anthropic', 'usage_openai', 'usage_gemini', 'usage_antigravity', 'balance_platform_quota']),
  'group-hidden-columns': '[]'
}

function ensureHeights(actual, expected, label) {
  assert.deepEqual(actual.heights, expected.heights, label + ' changed original row heights')
}

function checkNeighbors(actual, previous, column, firstDrag = false) {
  for (const [key, width] of Object.entries(previous.widths)) {
    if (key === column) continue
    // The original first-drag snapshot rounds and clamps all columns once.
    // Once fixed, unrelated columns must retain those exact widths.
    const expected = firstDrag ? Math.min(2000, Math.max(48, Math.ceil(width))) : width
    assert(Math.abs(actual.widths[key] - expected) <= 1, 'Unrelated column width changed: ' + key)
  }
}

await runBrowserSession(1, {
  name: 'admin-list-layout-baseline', dist: '.baseline-admin-list/backend/internal/web/dist', fixture: makeFixture(baselineGroupPickerFixtures),
  run: async context => {
    for (const scenario of scenarios) {
      context.fixture.layoutVirtualRows = !!scenario.virtual
      await context.navigate(scenario.path, { preferences })
      const expectedTokens = scenario.tokenColumn ? (scenario.layout === 'groups' ? '12,345,678' : '12.35M') : undefined
      const original = await ready(context, scenario, expectedTokens)
      baseline.set(scenario.id || scenario.layout, original)
      if (scenario.virtual) {
        const range = await context.call(scrollAccountsToEnd)
        const end = await ready(context, scenario)
        assert(range.top > 0 && range.top >= range.maximum - 2 && end.heights.some(([id]) => id === '80'), 'Baseline did not mount the last virtual row')
        baseline.set('accounts-virtual-end', end)
      }
      context.results.push({ id: scenario.id || scenario.layout, status: 'passed', original })
    }
  }
})

await runBrowserSession(1, {
  name: 'admin-list-layout-candidate', fixture: makeFixture(),
  run: async context => {
    for (const scenario of scenarios) {
      context.fixture.layoutVirtualRows = !!scenario.virtual
      await context.navigate(scenario.path, { preferences })
      const original = await ready(context, scenario, scenario.tokenColumn ? '12.35M' : undefined)
      ensureHeights(original, baseline.get(scenario.id || scenario.layout), scenario.layout + ' natural')
      const midDrag = await context.call(dragTo, scenario.column, !!scenario.native, 48)
      assert.deepEqual(midDrag, original.heights, scenario.layout + ' during drag changed row heights')
      const extreme = await ready(context, scenario)
      ensureHeights(extreme, original, scenario.layout + ' extreme')
      checkNeighbors(extreme, original, scenario.column, true)
      await context.call(dragTo, scenario.column, !!scenario.native, 90)
      const narrow = await ready(context, scenario)
      ensureHeights(narrow, original, scenario.layout + ' narrow')
      assert(narrow.widths[scenario.column] < 100, 'Column did not shrink')
      await context.call(dragTo, scenario.column, !!scenario.native, 1200)
      const wide = await ready(context, scenario)
      ensureHeights(wide, original, scenario.layout + ' wide')
      checkNeighbors(wide, narrow, scenario.column)
      assert(wide.widths[scenario.column] >= 1190, 'Column did not expand')
      const storageKey = `admin-table-layout:${context.fixture.admin.id}:${scenario.layout}:widths`
      const saved = await context.call(key => localStorage.getItem(key), storageKey)
      assert(saved, 'Column width was not saved: ' + scenario.layout)
      await context.navigate(scenario.path, { preferences: { ...preferences, [storageKey]: saved } })
      const restored = await ready(context, scenario, scenario.tokenColumn ? '12.35M' : undefined)
      ensureHeights(restored, original, scenario.layout + ' restored')
      checkNeighbors(restored, wide, scenario.column)
      if (scenario.virtual) {
        const range = await context.call(scrollAccountsToEnd)
        const end = await ready(context, scenario)
        assert(range.top > 0 && range.top >= range.maximum - 2 && end.heights.some(([id]) => id === '80'), 'Candidate did not mount the last virtual row')
        assert.equal(end.lockedRows,end.heights.length,'Virtual rows did not lock when scrolling stopped')
        const expected = new Map(baseline.get('accounts-virtual-end').heights)
        const common = end.heights.filter(([id]) => expected.has(id))
        assert(common.length > 0, 'No shared virtual rows after scrolling')
        for (const [id, height] of common) assert.equal(height, expected.get(id), 'New virtual row changed height: ' + id)
        context.results.push({ id: 'accounts-virtual-end', status: 'passed', end })
      } else if (scenario.layout === 'accounts') {
        await context.call(dragTo, scenario.column, false, 260)
        ensureHeights(await ready(context, scenario), original, 'account-name marker at normal width')
        const marker = await context.call(() => {
          const name = document.querySelector('[data-testid="account-name-primary"]')
          const foot = name?.nextElementSibling
          const tag = foot?.querySelector('span')
          const area = name?.closest('.admin-cell-frame')?.getBoundingClientRect()
          const box = tag?.getBoundingClientRect()
          return !!area && !!box && tag.textContent.includes('New API') && box.width > 0 && box.height > 0 &&
            box.top >= name.getBoundingClientRect().bottom - 1 && box.left >= area.left - 1 && box.right <= area.right + 1 && box.bottom <= area.bottom + 1
        })
        assert(marker, 'New API marker missing below the account name')
        for (const [key, dir] of [['schedulable', 'desc'], ['priority', 'asc'], ['last_used_at', 'desc'], ['created_at', 'desc']]) {
          const before = context.fixture.requests.length
          await context.call(key => document.querySelector(`th[data-col-key="${key}"]`)?.click(), key)
          for (let tries = 0; tries < 50 && !context.fixture.requests.slice(before).some(request => request.path === '/admin/accounts' && request.params.sort_by === key); tries++) {
            await new Promise(resolve => setTimeout(resolve, 100))
          }
          assert(context.fixture.requests.slice(before).some(request => request.path === '/admin/accounts' && request.params.sort_by === key && request.params.sort_order === dir), key + ' first direction incorrect')
        }
      } else if (scenario.layout === 'users') {
        await context.call(dragTo, 'notes', false, 90)
        const shortNote = await context.call(textGeometry, 'notes', '.admin-fixed-text')
        assert(shortNote?.lines > 1 && shortNote.text === context.fixture.userTableRows[0].notes, 'Narrow note did not wrap the original text')
        ensureHeights(await ready(context, scenario), original, 'narrow notes')
        await context.call(dragTo, 'notes', false, 1200)
        const wideNote = await context.call(textGeometry, 'notes', '.admin-fixed-text')
        assert(wideNote?.full && wideNote.text === shortNote.text, 'Widening did not restore the original note')
        await context.call(dragTo, 'balance', false, 100)
        const smallAmount = await context.call(textGeometry, 'balance', 'button.admin-cell-number')
        assert(smallAmount && smallAmount.client > 0 && smallAmount.scroll > smallAmount.client && smallAmount.ellipsis === 'ellipsis' && smallAmount.nowrap === 'nowrap', 'Narrow balance has no numeric ellipsis')
        assert(smallAmount.title.includes('123,456.78901234'), 'Full balance precision unavailable')
        await context.call(dragTo, 'balance', false, 600)
        const wideAmount = await context.call(textGeometry, 'balance', 'button.admin-cell-number')
        assert(wideAmount?.full && wideAmount.scroll <= wideAmount.client + 1 && wideAmount.text.includes('123456.79'), 'Widening did not restore the balance')
        ensureHeights(await ready(context, scenario), original, 'widened notes and balance')
      }
      context.results.push({ id: scenario.id || scenario.layout, status: 'passed', original, extreme, narrow, wide, restored })
    }
    // A desktop column preference must not override the existing mobile card layout.
    await context.navigate('/admin/video-tasks', { preferences })
    await context.click('[data-testid="video-models-tab"]')
    await ready(context, { layout: 'video-specs-sale', column: 'spec', native: true })
    await context.call(dragTo, 'spec', true, 1200)
    const key = `admin-table-layout:${context.fixture.admin.id}:video-specs-sale:widths`
    const saved = await context.call(key => localStorage.getItem(key), key)
    assert(saved, 'Video table width preference was not saved')
    await context.navigate('/admin/video-tasks', { width: 760, preferences: { ...preferences, [key]: saved } })
    await context.click('[data-testid="video-models-tab"]')
    const card = await context.call(() => {
      const table = document.querySelector('[data-testid="video-specs-table"]')
      const row = table?.querySelector('.vm-row')
      return table && row && { width: table.getBoundingClientRect().width, parent: table.parentElement.clientWidth, layout: getComputedStyle(table).tableLayout, row: getComputedStyle(row).display }
    })
    assert(card && card.row === 'grid' && card.layout === 'auto' && card.width <= card.parent + 1, 'Saved desktop width broke video cards')
    context.results.push({ id: 'video-responsive', status: 'passed', card })
  }
})

async function scrollAccountsToEnd() {
  const wrapper = document.querySelector('.accounts-table.table-wrapper')
  let scroller = wrapper
  while (scroller && !(scroller.scrollHeight > scroller.clientHeight + 1 && /auto|scroll/.test(getComputedStyle(scroller).overflowY))) scroller = scroller.parentElement
  scroller ||= document.scrollingElement
  if (!scroller || scroller.scrollHeight <= scroller.clientHeight) throw Error('Virtual accounts have no scroll range')
  scroller.scrollTop = scroller.scrollHeight
  for (let i = 0; i < 8; i++) await new Promise(resolve => requestAnimationFrame(resolve))
  scroller.scrollTop = scroller.scrollHeight
  for (let i = 0; i < 4; i++) await new Promise(resolve => requestAnimationFrame(resolve))
  await new Promise(resolve => setTimeout(resolve,300))
  for (let i = 0; i < 2; i++) await new Promise(resolve => requestAnimationFrame(resolve))
  return { top: scroller.scrollTop, maximum: scroller.scrollHeight - scroller.clientHeight }
}
