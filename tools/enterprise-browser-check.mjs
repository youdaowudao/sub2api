// CI only. Exercise the built pages with synthetic company data and the existing Chrome runner.
import assert from 'node:assert/strict'
import { runBrowserSession } from './group-picker-browser-check.mjs'
import { groupPickerFixtures } from './group-picker-fixtures.mjs'

const fixture = groupPickerFixtures()
const original = fixture.api
let pendingSummary
const date = '2026-12-01T00:00:00Z'
const company = '星河科技'
const group = { id: 11, name: '研发团队', platform: 'openai' }
const rows = [
  { id: 2, email: 'owner@example.test', role: 'owner', concurrency: 550, effective: 370, group_ids: null },
  { id: 3, email: 'admin@example.test', role: 'admin', concurrency: 0, effective: 50, group_ids: null },
  { id: 4, email: 'member@example.test', role: 'member', concurrency: 80, effective: 80, group_ids: [11], group_names: [group.name] },
  { id: 5, email: 'long-address-'.repeat(4) + 'test@example.test', role: 'member', concurrency: 0, effective: 50, group_ids: null },
].map(row => ({ status: 'active', total_limit: 200, daily_limit: 15, monthly_reset: true, ...row }))
const manager = {
  name: company, created_at: date, balance: 1000, owner_email: rows[0].email,
  member_default: 50, concurrency_limit: 550, remaining: 370,
  counts: { owner: 1, admin: 1, member: 2 }, self: rows[0],
}
const admin = { ...manager, self: rows[1] }
const employee = { name: company, created_at: date, member_default: 50, self: rows[2], groups: [group] }
fixture.api = async (req, res, url) => {
  const path = url.pathname.replace(/^\/api\/v1/, '')
  if (path === '/enterprise/summary' && pendingSummary) {
    await pendingSummary
    pendingSummary = undefined
    res.setHeader('content-type', 'application/json')
    res.end(JSON.stringify({ code: 0, data: { ...manager, name: '旧公司名' } }))
    return
  }
  const data = {
    '/enterprise/summary': ({ owner: manager, admin, member: employee })[fixture.user.enterprise_role],
    '/enterprise/members': { name: company, items: rows, member_default: 50, remaining: 370, total: rows.length },
    '/enterprise/groups': [group],
    '/user/checkin': { enabled: false },
    '/enterprise/invitations': {
      defaults: { uses: 3, hours: 48 }, total: 1,
      items: [{ id: 1, state: 'active', code: 'synthetic-invite', max_uses: 3, used: 1, expires_at: '2100-01-01T00:00:00Z' }],
    },
  }[path]
  if (req.method !== 'GET' || !data) return original(req, res, url)
  fixture.requests.push({ method: req.method, path })
  res.setHeader('content-type', 'application/json')
  res.end(JSON.stringify({ code: 0, data }))
}

async function run({ scenario, evaluate, screenshot, results, click }) {
  const options = { role: 'user', locale: 'zh', width: 1366, height: 900 }
  const mobile = { width: 390, height: 844 }
  async function check(id, path, selector, settings = {}, action) {
    const viewport = { ...options, ...settings }
    await scenario([id], path, null, async () => {
      if (action) await action()
      await evaluate('new Promise(resolve => setTimeout(resolve, 350))')
      const measurements = await evaluate(`(() => {
        const node = document.querySelector(${JSON.stringify(selector)})
        return { width: innerWidth, overflow: document.documentElement.scrollWidth - innerWidth,
          visible: !!node?.getBoundingClientRect().height, text: node?.innerText,
          balance: !!document.querySelector('[data-testid=profile-overview-metric-balance]') }
      })()`)
      assert.ok(measurements.visible, 'Missing ' + selector)
      assert.ok(measurements.overflow <= 2, 'Page overflow: ' + measurements.overflow)
      assert.equal(measurements.width, viewport.width)
      assert.ok(!measurements.text.includes('enterprise.') && !measurements.text.includes('pagination.'))
      if (fixture.user.enterprise_role === 'member') {
        assert.equal(measurements.balance, false)
        for (const value of [company, group.name, '¥200.00', '¥15.00', '80']) {
          assert.ok(measurements.text.includes(value), 'Missing employee detail: ' + value)
        }
      }
      if (id.startsWith('overview')) assert.match(measurements.text, /1000|1,000/)
      if (id.startsWith('members')) {
        assert.ok(measurements.text.includes(company))
        assert.ok(measurements.text.includes(rows[3].email))
        assert.ok(!measurements.text.includes('旧公司名'))
      }
      if (id === 'opening-mobile') {
        assert.ok(await evaluate(`(() => {
          const selected = document.querySelector('[role=tab][aria-selected=true]')
          const bounds = selected.getBoundingClientRect()
          const bar = selected.parentElement.getBoundingClientRect()
          return selected.textContent.includes('企业账号') && bounds.left >= bar.left - 1 && bounds.right <= bar.right + 1
        })()`), 'Active tab outside visible bounds')
      }
      if (id === 'usage-mobile') assert.equal(await evaluate("document.querySelectorAll('th')[3].textContent"), '用量')
      if (id === 'administrator') assert.equal(await evaluate("!!document.querySelector('[data-tour=header-balance]')"), false)
      const image = await screenshot(id)
      results.push({ id, status: 'passed', measurements, screenshot: image })
    }, viewport)
  }
  Object.assign(fixture.user, { enterprise_id: rows[0].id, enterprise_role: 'owner', email: rows[0].email, balance: 1000 })
  await check('overview', '/enterprise', '.ent-wallet')
  await check('overview-dark', '/enterprise', '.ent-wallet', { theme: 'dark' })
  await check('members', '/enterprise?tab=members', '.enterprise-page')
  let release
  pendingSummary = new Promise(resolve => { release = resolve })
  await check('members-after-switch', '/enterprise', '.enterprise-page', {}, async () => {
    try {
      await click('[role=tab]', '成员')
      await evaluate(`new Promise((resolve, reject) => {
        const timeout = setTimeout(() => reject(new Error('Members not loaded')), 3000)
        const observer = new MutationObserver(checkName)
        function checkName() {
          if (document.querySelector('.enterprise-page h2')?.textContent === '星河科技') {
            observer.disconnect()
            clearTimeout(timeout)
            resolve()
          }
        }
        observer.observe(document.body, { childList: true, subtree: true, characterData: true })
        checkName()
      })`)
    } finally {
      release()
    }
  })
  await check('invitation', '/enterprise?tab=members', '[role=dialog] form', {}, () => click('button', '邀请员工'))
  await check('finance', '/enterprise?tab=finance', '.enterprise-page .ent-card')
  await check('settings', '/enterprise?tab=settings', '.enterprise-page .ent-row')
  await check('usage-mobile', '/enterprise?tab=usage', '.enterprise-page .ent-card', mobile)
  await check('overview-mobile', '/enterprise', '.ent-wallet', mobile)
  await check('members-mobile', '/enterprise?tab=members', '.enterprise-page', { ...mobile, theme: 'dark' })
  Object.assign(fixture.user, { id: 3, enterprise_role: 'admin', email: rows[1].email, balance: 0 })
  await check('administrator', '/enterprise?tab=members', '.enterprise-page', {}, async () => {
    assert.ok(await evaluate("!document.body.innerText.includes('任命管理员') && !document.body.innerText.includes('撤销管理员')"))
    assert.ok(await evaluate("[...document.querySelectorAll('[data-row-id] button')].filter(b => b.textContent.includes('设置')).length === 2"))
  })
  Object.assign(fixture.user, { id: 4, enterprise_role: 'member', email: rows[2].email, balance: 0 })
  await check('employee-mobile', '/dashboard', '.enterprise-account', mobile)
  await check('profile-mobile', '/profile?tab=recharge', '.enterprise-account', mobile)
  Object.assign(fixture.user, { id: 6, enterprise_id: null, enterprise_role: null, email: 'personal@example.test' })
  await check('opening-mobile', '/profile?tab=enterprise', 'form input[autocomplete=organization]', mobile)
}

await runBrowserSession(1, { name: 'enterprise-browser', fixture, run })
