// CI only: use the existing real-page Chrome runner and synthetic API fixtures.
import assert from 'node:assert/strict'
import { runBrowserSession } from './group-picker-browser-check.mjs'
import { groupPickerFixtures } from './group-picker-fixtures.mjs'

const blockPath = '/admin/settings/user-account-blocks'
const blockButton = 'button[aria-label^="Block account"]'
const panel = 'section[aria-labelledby="user-account-block-title"]'
const userInput = '#user-account-block-user-id'
const accountInput = '#user-account-block-account-id'
const durationSelect = '#user-account-block-duration'
const fixture = groupPickerFixtures()
const ordinaryAPI = fixture.api
const records = new Map()
let savedHours = 24
let blockSequence = 0
let failNextCreate = false
Object.assign(fixture.settings, { table_default_page_size: 20, table_page_size_options: [10, 20, 50] })

const readBody = async req => {
  let raw = ''
  for await (const chunk of req) raw += chunk
  return raw ? JSON.parse(raw) : {}
}
const reply = (res, data, status = 200) => {
  res.statusCode = status
  res.setHeader('content-type', 'application/json')
  res.end(JSON.stringify({ code: status === 200 ? 0 : status, message: status === 200 ? 'ok' : 'Synthetic failure', data }))
}
const settingsResult = () => ({ ...fixture.settings, user_account_block_duration_hours: savedHours })
fixture.api = async (req, res, url) => {
  const path = url.pathname.replace(/^\/api\/v1/, '')
  const method = req.method
  const record = { method, path }
  if (path === '/admin/settings' && (method === 'GET' || method === 'PUT')) {
    if (method === 'PUT') {
      const body = await readBody(req)
      record.duration = body.user_account_block_duration_hours
      if (record.duration !== undefined) savedHours = record.duration
    }
    fixture.requests.push(record)
    reply(res, settingsResult())
  } else if (path === '/admin/settings/web-search-emulation' && method === 'PUT') {
    await readBody(req)
    fixture.requests.push(record)
    reply(res, { enabled: false, providers: [] })
  } else if (path === blockPath && method === 'GET') {
    fixture.requests.push(record)
    reply(res, { items: [...records.values()].sort((a, b) => b.created_at.localeCompare(a.created_at)) })
  } else if (path === blockPath && method === 'POST') {
    const body = await readBody(req)
    record.body = body
    fixture.requests.push(record)
    assert.deepEqual(Object.keys(body).sort(), ['account_id', 'user_id'])
    if (failNextCreate) { failNextCreate = false; reply(res, null, 500); return }
    const created = Date.UTC(2026, 11, 5) + (++blockSequence) * 60000
    const item = { user_id: body.user_id, account_id: body.account_id, created_at: new Date(created).toISOString(), expires_at: new Date(created + savedHours * 3600000).toISOString() }
    records.set(`${body.user_id}:${body.account_id}`, item)
    reply(res, item)
  } else if (path.startsWith(blockPath + '/') && method === 'DELETE') {
    fixture.requests.push(record)
    const [user, account] = path.slice(blockPath.length + 1).split('/')
    records.delete(`${user}:${account}`)
    reply(res, null)
  } else if (method === 'GET' && path === '/admin/settings/global-access-ip-blacklist') {
    fixture.requests.push(record)
    reply(res, { ips: [], client_ip: '192.0.2.1' })
  } else if (method === 'GET' && path === '/admin/settings/registration-ip-blacklist') {
    fixture.requests.push(record)
    reply(res, { ips: [] })
  } else await ordinaryAPI(req, res, url)
}

const calls = (method, path = blockPath) => fixture.requests.filter(row => row.method === method && row.path === path)
async function until(predicate, message) {
  const deadline = Date.now() + 10000
  while (Date.now() < deadline) {
    if (await predicate()) return
    await new Promise(resolve => setTimeout(resolve, 100))
  }
  throw new Error(message)
}

async function run({ navigate, click, input, choose, evaluate, results, screenshot }) {
  const passed = id => results.push({ id, status: 'passed' })
  const exists = selector => evaluate(`!!document.querySelector(${JSON.stringify(selector)})`)
  const textIncludes = text => evaluate(`document.body.innerText.includes(${JSON.stringify(text)})`)
  const addDisabled = () => evaluate(`(()=>{const e=[...document.querySelectorAll(${JSON.stringify(panel + ' button')})].find(x=>x.textContent.trim()==='Add block');return !!e?.disabled})()`)
  const add = () => click(panel + ' button', 'Add block')
  const enterIDs = async (user, account) => { await input(userInput, user); await input(accountInput, account) }
  const rowCount = () => evaluate(`document.querySelectorAll(${JSON.stringify(panel + ' tbody tr')}).length`)
  const openGateway = async (width = 1366) => {
    await navigate('/admin/settings', { width })
    await click('#settings-tab-gateway')
    await until(() => exists(userInput), 'Block form is missing')
    await until(() => textIncludes('Current blocks'), 'Block list is missing')
  }

  await navigate('/admin/usage')
  await click(blockButton)
  await until(() => calls('POST').length === 1, 'Normal usage block was not submitted')
  assert.deepEqual(calls('POST')[0].body, { user_id: 2, account_id: 21 })
  await until(() => textIncludes('Blocked until'), 'Normal usage success notice is missing')
  assert.equal(calls('GET').length, 0, 'Usage action fetched the block list')
  passed('admin-normal-record')

  await click('[data-testid="usage-detail-tab"]', 'Error Requests')
  await click(blockButton)
  await until(() => calls('POST').length === 2, 'Original error action did not submit')
  assert.deepEqual(calls('POST')[1].body, { user_id: 2, account_id: 21 })
  assert.equal(records.size, 1)
  passed('admin-error-record')

  await navigate('/usage', { role: 'user' })
  await until(() => textIncludes('fixture-model'), 'Ordinary usage page did not load')
  assert.equal(await exists(blockButton), false, 'Ordinary usage exposed a block action')
  assert.equal(calls('POST').length, 2)
  passed('ordinary-user')

  await openGateway()
  await until(async () => await rowCount() === 1, 'Existing record not shown')
  await enterIDs('77', '78')
  await choose(durationSelect, '7 days')
  assert.equal(await addDisabled(), true, 'Unsaved duration allowed a block')
  await click('.settings-save-dock button')
  await until(() => calls('PUT', '/admin/settings').length === 1 && savedHours === 168, 'Seven-day duration was not saved')
  assert.equal(calls('PUT', '/admin/settings')[0].duration, 168)
  await until(async () => !await addDisabled(), 'Saved duration did not enable adding')
  const reads = calls('GET').length
  await add()
  await until(async () => await rowCount() === 2, 'New tuple was not shown')
  assert.deepEqual(calls('POST').at(-1).body, { user_id: 77, account_id: 78 })
  assert.equal(calls('GET').length, reads, 'Creation reloaded the whole list')
  assert.equal(calls('PUT', '/admin/settings').length, 1, 'Creation submitted the settings form')
  const item = records.get('77:78')
  assert.equal(Date.parse(item.expires_at) - Date.parse(item.created_at), 168 * 3600000)
  const expiryLabel = await evaluate(`document.querySelector(${JSON.stringify(panel + ' tbody tr:first-child td:nth-child(4)')}).textContent.trim()`)
  await until(() => textIncludes('Blocked until ' + expiryLabel), 'Success notice and list expiry differ')
  await enterIDs('77', '78'); await add()
  await until(() => calls('POST').length === 4, 'Renewal was not submitted')
  await until(async () => await rowCount() === 2, 'Renewal duplicated the tuple')
  assert.equal(calls('GET').length, reads)
  await click(panel + ' tbody tr:first-child button', 'Remove')
  await until(async () => await rowCount() === 1 && calls('DELETE', blockPath + '/77/78').length === 1, 'Removal did not update the list')
  assert.equal(calls('GET').length, reads)
  passed('settings-save-add-renew-remove')

  await enterIDs('79', '80'); failNextCreate = true; await add()
  await until(() => textIncludes('confirm the result'), 'Unconfirmed write notice is missing')
  assert.equal(await rowCount(), 1, 'Failure changed confirmed list')
  assert.equal(await evaluate(`document.querySelector(${JSON.stringify(userInput)}).value`), '79')
  assert.equal(calls('GET').length, reads)
  assert.equal(calls('PUT', '/admin/settings').length, 1)
  passed('settings-failed-write')

  await openGateway(390)
  await until(async () => await rowCount() === 1, 'Narrow list not shown')
  await choose(durationSelect, '1 day')
  await choose(durationSelect, '7 days')
  await enterIDs('81', '82')
  const bounds = await evaluate(`(()=>{const selectors=${JSON.stringify([userInput, accountInput, durationSelect])};return selectors.map(selector=>{const r=document.querySelector(selector).getBoundingClientRect();return {left:r.left,right:r.right,width:r.width,viewport:innerWidth}})})()`)
  assert(bounds.every(r => r.width > 0 && r.left >= -1 && r.right <= r.viewport + 1), 'Narrow input/selector overflow')
  await add()
  await until(async () => await rowCount() === 2, 'Narrow creation did not complete')
  await screenshot('user-account-block-narrow')
  passed('settings-narrow')
}

await runBrowserSession(1, { name: 'user-account-block-browser', fixture, run })
