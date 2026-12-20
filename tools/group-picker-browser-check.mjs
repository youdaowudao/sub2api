// CI only: real built pages, synthetic APIs and an isolated project Chrome profile.
// Keep the original-entry geometry assertions before the product layout change.
import assert from 'node:assert/strict'
import { spawn, execFileSync } from 'node:child_process'
import { createServer } from 'node:http'
import { mkdir, readFile, writeFile, lstat, readdir, unlink, rmdir } from 'node:fs/promises'
import { dirname, extname, join, resolve, sep } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { groupPickerFixtures } from './group-picker-fixtures.mjs'

// Executed inside Chrome through Runtime.evaluate. These checks deliberately use
// existing public page elements, never Vue internals or product helper functions.
export function accountFilterGeometry() {
  const button = document.querySelector('.account-filters button.input')
  if (!button) throw new Error('Account group trigger is missing')
  const rect = button.getBoundingClientRect()
  const adjacent = [...document.querySelectorAll('.account-filters .select-trigger')]
    .map(node => node.getBoundingClientRect())
    .filter(other => other.width && other.height && other.top < rect.bottom && other.bottom > rect.top)
  return {
    width: rect.width, height: rect.height, top: rect.top, bottom: rect.bottom,
    right: rect.right, viewport: innerWidth,
    adjacent: adjacent.map(other => ({ top: other.top, bottom: other.bottom })),
    text: button.textContent.trim(), title: button.title,
    arrow: (() => {
      const arrow = button.querySelector(':scope > svg')
      if (!arrow) return null
      const r = arrow.getBoundingClientRect()
      return { width: r.width, height: r.height, left: r.left, right: r.right, top: r.top, bottom: r.bottom }
    })(),
  }
}

export function assertAccountFilterGeometry(result) {
  assert(Math.abs(result.width - 200) <= 1, `Account group width ${result.width} must remain 200`)
  assert(Math.abs(result.height - 36) <= 1, `Long name changed account group height to ${result.height}`)
  assert(result.right <= result.viewport + 1, 'Account group trigger leaves the viewport')
  assert(result.arrow?.width > 0 && result.arrow.height > 0 && result.arrow.right <= result.right + 1 && result.arrow.top >= result.top - 1 && result.arrow.bottom <= result.bottom + 1, 'Actual account group arrow is missing or clipped')
  for (const other of result.adjacent) {
    assert(Math.abs(other.top - result.top) <= 1 && Math.abs(other.bottom - result.bottom) <= 1,
      'Account group trigger is not aligned with the neighboring filters')
  }
}

export function wideBadgeGeometry(selector) {
  const trigger = document.querySelector(selector)
  if (!trigger) throw new Error(`Missing wide group trigger: ${selector}`)
  const badge = trigger.querySelector('.group-badge')
  if (!badge) throw new Error('No selected group badge')
  const nodes = ['.group-badge__name', '.group-badge__rate', '.group-badge__peak'].map(selector => {
    const node = badge.querySelector(selector)
    if (!node) throw new Error('Missing wide badge part: ' + selector)
    return { text: node.textContent, scroll: node.scrollWidth, client: node.clientWidth }
  })
  const clone = badge.cloneNode(true)
  clone.style.cssText = 'position:fixed;left:-10000px;top:0;max-width:none;width:max-content;visibility:hidden'
  for (const node of clone.querySelectorAll('*')) node.style.maxWidth = 'none'
  document.body.append(clone)
  const naturalWidth = clone.getBoundingClientRect().width
  clone.remove()
  const style = getComputedStyle(trigger)
  const available = trigger.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight)
    - [...trigger.children].filter(child => child !== badge && !child.contains(badge))
      .reduce((width, child) => width + child.getBoundingClientRect().width + (parseFloat(style.columnGap) || 0), 0)
  return { nodes, naturalWidth, available }
}

export function assertWideBadgeGeometry({ nodes, naturalWidth, available }) {
  assert(naturalWidth <= available + 1, `Wide fixture does not fit naturally: ${naturalWidth}/${available}`)
  assert.equal(nodes.length, 3, 'Name, main rate and peak must all exist')
  for (const node of nodes) assert(node.client > 0 && node.scroll <= node.client + 1,
    `Enough space must not truncate group text: ${node.text} (${node.scroll}/${node.client})`)
}

async function browserActionPoint(selector, text, index, expectedWidth, validateViewport) {
  const visible = node => {
    if (!node?.getClientRects().length) return false
    for (let parent = node; parent; parent = parent.parentElement) {
      const style = getComputedStyle(parent)
      if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') return false
    }
    return true
  }
  if (validateViewport && (innerWidth > expectedWidth + 1 || Math.abs(visualViewport.scale - 1) > 0.01))
    throw new Error(`Original layout enlarged the requested ${expectedWidth}px viewport to ${innerWidth}px at scale ${visualViewport.scale}`)
  const element = [...document.querySelectorAll(selector)].filter(node => visible(node) && node.textContent.includes(text))[index]
  if (!element || element.disabled) throw new Error('Missing/disabled action')
  function point() {
    const r = element.getBoundingClientRect()
    const left = Math.max(1, r.left), right = Math.min(innerWidth - 1, r.right)
    const top = Math.max(1, r.top), bottom = Math.min(innerHeight - 1, r.bottom)
    for (const x of [(left + right) / 2, left + Math.min(8, (right - left) / 2), right - Math.min(8, (right - left) / 2)])
      for (const y of [(top + bottom) / 2, top + Math.min(8, (bottom - top) / 2), bottom - Math.min(8, (bottom - top) / 2)])
        if (right > left && bottom > top && element.contains(document.elementFromPoint(x, y))) return { x, y }
    return null
  }
  const original = point()
  if (original) return original
  for (const block of ['nearest', 'center']) {
    element.scrollIntoView({ block, inline: 'center', behavior: 'instant' })
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
    const revealed = point()
    if (revealed) return revealed
  }
  throw new Error('No unoccluded point in original action')
}

async function browserMeasure(selector, text, index, { full, native, boundary, clippingBoundary, neighbors, panel, indexFirst, requiredControls = [] }) {
  const visible = (node, allowContents = false) => {
    // A display:contents wrapper has no box of its own, while its text
    // children still have painted Range rectangles. Only permit this for
    // text traversal; controls and measured targets still need real boxes.
    if (!node || (!node.getClientRects().length && !(allowContents && getComputedStyle(node).display === 'contents'))) return false
    for (let p = node; p; p = p.parentElement) {
      const style = getComputedStyle(p)
      if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') return false
    }
    return true
  }
  const candidates = [...document.querySelectorAll(selector)].filter(node => visible(node))
  const target = indexFirst ? candidates[index] : candidates.filter(node => node.textContent.includes(text))[index]
  if (target && !target.textContent.includes(text)) throw new Error('Selected trigger lost its expected value')
  if (!target) throw new Error('Missing visible measured target')
  if (!panel) {
    target.scrollIntoView({ block: 'nearest', inline: 'center', behavior: 'instant' })
    await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve)))
  }
  const rect = node => {
    const r = node.getBoundingClientRect()
    return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height }
  }
  const box = panel ? target : boundary ? target.closest(boundary) : target.closest('td,[data-field],label,fieldset,.card,.modal-content,[role="dialog"]') || target.parentElement
  if (!box) throw new Error('Missing group content boundary')
  const nonInteractive = panel && getComputedStyle(target).pointerEvents === 'none'
  const clipBox = panel ? document.body : clippingBoundary ? target.closest(clippingBoundary) : box
  if (!clipBox) throw new Error('Missing actual clipping boundary')
  const issues = [], ranges = [], visibleRanges = [], scrollRegions = [], controls = []
  const compactControl = !panel && target.matches('button.select-trigger,button.input,[data-tour="key-group"],button.cursor-pointer:has(.group-badge--compact)')
  if (compactControl) {
    const arrow = target.querySelector(':scope > .select-icon, :scope > svg')
    if (!arrow || !visible(arrow) || rect(arrow).width <= 0 || rect(arrow).height <= 0) issues.push('Actual compact trigger arrow is missing')
    for (const badge of target.querySelectorAll('.group-badge--compact')) {
      const rate = badge.querySelector('.group-badge__rate')
      if (!rate || !visible(rate) || rect(rate).width <= 0 || rect(rate).height <= 0) issues.push('Selected rate/subscription label is missing')
    }
  }
  for (let parent = panel ? null : target.parentElement; parent && parent !== document.body; parent = parent.parentElement) {
    const style = getComputedStyle(parent)
    if (/(auto|scroll)/.test(style.overflowY) && parent.scrollHeight > parent.clientHeight + 1) {
      const original = parent.scrollTop
      parent.scrollTop = parent.scrollHeight
      const reached = parent.scrollTop >= parent.scrollHeight - parent.clientHeight - 1
      parent.scrollTop = original
      scrollRegions.push({ class: parent.className, clientHeight: parent.clientHeight, scrollHeight: parent.scrollHeight, reached })
      if (!reached || style.pointerEvents === 'none') issues.push('Original scroll region is not accessible')
    }
  }
  const walker = document.createTreeWalker(target, NodeFilter.SHOW_TEXT)
  if (!native) for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    if (!node.textContent.trim() || !visible(node.parentElement, true)) continue
    if (node.parentElement.closest('.line-clamp-3')) continue // Original description limit, not a name.
    const range = document.createRange()
    range.selectNodeContents(node)
    const pieces = [...range.getClientRects()].filter(r => r.width && r.height)
      .map(r => ({ text: node.textContent.trim(), left: r.left, right: r.right, top: r.top, bottom: r.bottom }))
    ranges.push(...pieces)
    const ink = pieces.map(piece => ({ ...piece }))
    let scrollViewport = null
    for (let parent = node.parentElement; parent; parent = parent.parentElement) {
      const style = getComputedStyle(parent), r = rect(parent)
      if (/(hidden|clip|auto|scroll)/.test(style.overflowX)) {
        if (full) for (const piece of pieces) if (piece.left < r.left - 1 || piece.right > r.right + 1) issues.push('Horizontal text clipping in ' + parent.className)
        for (const piece of ink) { piece.left = Math.max(piece.left, r.left); piece.right = Math.min(piece.right, r.right) }
      }
      if (/(hidden|clip|auto|scroll)/.test(style.overflowY)) {
        for (const piece of ink) { piece.top = Math.max(piece.top, r.top); piece.bottom = Math.min(piece.bottom, r.bottom) }
      }
      if (/(hidden|clip)/.test(style.overflowY) || (nonInteractive && /(auto|scroll)/.test(style.overflowY))) {
        for (const piece of scrollViewport ? [scrollViewport] : pieces) if (piece.top < r.top - 1 || piece.bottom > r.bottom + 1) issues.push('Vertical text/scroll viewport clipping in ' + parent.className)
      }
      if (/(auto|scroll)/.test(style.overflowY) && parent.scrollHeight > parent.clientHeight + 1) {
        const original = parent.scrollTop
        if (!panel) parent.scrollTop = parent.scrollHeight
        const reached = panel ? null : parent.scrollTop >= parent.scrollHeight - parent.clientHeight - 1
        if (!panel) parent.scrollTop = original
        scrollRegions.push({ class: parent.className, clientHeight: parent.clientHeight, scrollHeight: parent.scrollHeight, reached })
        if ((!panel && !reached) || getComputedStyle(parent).pointerEvents === 'none') issues.push('Text cannot be reached with original scrolling')
        scrollViewport ??= r
      }
      if (parent === clipBox) break
    }
    const painted = ink.filter(piece => piece.right > piece.left && piece.bottom > piece.top)
    visibleRanges.push(...painted)
    {
      const row = box
      const adjacent = [...row.querySelectorAll(neighbors || 'input,button,svg,.shrink-0,.select-icon,.group-badge__rate,.group-badge__peak,small,span:not(:has(span))')]
      for (const control of adjacent) {
        if (!visible(control) || control.contains(node.parentElement)) continue
        // An inline span can have several painted line fragments. Its enclosing
        // rectangle also includes blank line ends, which are not adjacent text.
        const fragments = getComputedStyle(control).display === 'inline'
          ? [...control.getClientRects()].map(r => ({ left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height }))
          : [rect(control)]
        for (const r of fragments) {
          if (r.width < 3 || r.height < 3) continue // Original sr-only radio/checkbox.
          if (panel) for (let parent = control.parentElement; parent; parent = parent.parentElement) {
            const style = getComputedStyle(parent), bounds = rect(parent)
            if (/(hidden|clip|auto|scroll)/.test(style.overflowX)) { r.left = Math.max(r.left, bounds.left); r.right = Math.min(r.right, bounds.right) }
            if (/(hidden|clip|auto|scroll)/.test(style.overflowY)) { r.top = Math.max(r.top, bounds.top); r.bottom = Math.min(r.bottom, bounds.bottom) }
            if (parent === clipBox) break
          }
          if (r.right <= r.left || r.bottom <= r.top) continue
          if ((full && !panel ? pieces : painted).some(p => Math.min(p.right, r.right) - Math.max(p.left, r.left) > 1 && Math.min(p.bottom, r.bottom) - Math.max(p.top, r.top) > 1)) issues.push('Text overlaps adjacent ' + control.tagName)
        }
      }
    }
  }
  if (!native && text && !ranges.some(piece => piece.text.includes(text))) issues.push('Requested group name has no visible text Range')
  if (!native && !panel && !full && text && !visibleRanges.some(piece => piece.text.includes(text))) issues.push('Selected group name has no painted text area')
  if (compactControl) for (const name of target.querySelectorAll('.group-badge__name')) {
    if (!visible(name) || name.clientWidth <= 0 || !visibleRanges.some(piece => piece.text.includes(name.textContent.trim()))) issues.push('Selected group name is hidden or collapsed')
  }
  const required = requiredControls.flatMap(selector => {
    const found = [...box.querySelectorAll(selector)]
    if (!found.length) issues.push('Original required control is missing: ' + selector)
    for (const node of found) if (!visible(node) || rect(node).width < 3 || rect(node).height < 3) issues.push('Original required control is hidden or collapsed: ' + selector)
    return found
  })
  if (!native) for (const control of new Set([...target.querySelectorAll('input,svg,.select-icon,.group-badge__rate,.group-badge__peak'), ...required])) {
    if (control.matches('input[type="number"]') && (!visible(control) || rect(control).width < 3 || rect(control).height < 3)) issues.push('Original rate input is hidden or collapsed')
    if (!visible(control)) continue
    const r = rect(control)
    if (control.matches('svg,.select-icon,.group-badge__rate,.group-badge__peak') && (!r.width || !r.height)) issues.push('Visible icon/label collapsed')
    if (r.width < 3 || r.height < 3) continue
    controls.push({ tag: control.tagName, class: control.getAttribute('class'), rect: r })
    if (r.left < rect(box).left - 1 || r.right > rect(box).right + 1) issues.push('Icon/label leaves its option or trigger')
    let scrollViewport = null
    for (let parent = control.parentElement; parent; parent = parent.parentElement) {
      const style = getComputedStyle(parent), p = rect(parent)
      if (/(hidden|clip|auto|scroll)/.test(style.overflowX) && (r.left < p.left - 1 || r.right > p.right + 1)) issues.push('Icon/label is horizontally clipped')
      if (/(hidden|clip)/.test(style.overflowY)) {
        const visiblePart = scrollViewport || r
        if (visiblePart.top < p.top - 1 || visiblePart.bottom > p.bottom + 1) issues.push('Icon/label or its scroll viewport is vertically clipped')
      }
      if (/(auto|scroll)/.test(style.overflowY) && parent.scrollHeight > parent.clientHeight + 1) scrollViewport ??= p
      if (parent === clipBox) break
    }
  }
  // DataTable keeps its original horizontal scrolling. A cell trigger may be
  // wider than the viewport; its bounded scroll region must remain reachable.
  let horizontalTable = null
  if (compactControl && target.closest('td')) for (let parent = target.parentElement; parent && parent !== document.body; parent = parent.parentElement) {
    if (!/(auto|scroll)/.test(getComputedStyle(parent).overflowX) || parent.scrollWidth <= parent.clientWidth + 1) continue
    const original = parent.scrollLeft
    parent.scrollLeft = 0
    const reachedStart = parent.scrollLeft <= 1
    parent.scrollLeft = parent.scrollWidth
    const reachedEnd = parent.scrollLeft >= parent.scrollWidth - parent.clientWidth - 1
    parent.scrollLeft = original
    horizontalTable = { rect: rect(parent), clientWidth: parent.clientWidth, scrollWidth: parent.scrollWidth, reachedStart, reachedEnd }
    break
  }
  return { text: target.textContent.trim(), compact: compactControl, horizontalTable, viewport: { width: innerWidth, height: innerHeight, devicePixelRatio, visualScale: visualViewport.scale, visualWidth: visualViewport.width, visualHeight: visualViewport.height, clientWidth: document.documentElement.clientWidth }, rect: rect(target), parent: rect(box), clippingParent: rect(clipBox), ranges, visibleRanges, issues, scrollRegions, controls,
    full, native, value: target.value ?? null, title: target.title || null,
    selected: target.selectedOptions ? [...target.selectedOptions].map(option => ({ value: option.value, text: option.text })) : null }
}

function scrollPanelGeometry(selector, mode = 'navigation') {
  const panel = [...document.querySelectorAll(selector)].find(node => node.getClientRects().length)
  if (!panel) return { missing: 'panel' }
  const rect = node => {
    if (!node) return null
    const r = node.getBoundingClientRect()
    return { left: r.left, right: r.right, top: r.top, bottom: r.bottom, width: r.width, height: r.height }
  }
  const children = [...panel.children]
  const visible = node => {
    if (!node?.getClientRects().length) return false
    for (let p = node; p; p = p.parentElement) {
      const style = getComputedStyle(p)
      if (style.display === 'none' || style.visibility === 'hidden' || style.opacity === '0') return false
    }
    return true
  }
  const search = children.find(node => node.querySelector('input'))
  const navigation = children.find(node => node.querySelector('button[aria-pressed]'))
  const scrollable = node => /(auto|scroll)/.test(getComputedStyle(node).overflowY)
  const list = children.find(scrollable) || (mode === 'menu' && scrollable(panel) ? panel : null)
  const category = list?.querySelector('.select-option-group,[role="presentation"]')
  const r = rect(list)
  const point = r && { x: r.left + r.width / 2, y: r.top + r.height / 2 }
  const clipping = []
  for (let node = list?.parentElement; node; node = node.parentElement) {
    const style = getComputedStyle(node), bounds = rect(node)
    if (/(hidden|clip|auto|scroll)/.test(style.overflowY) && (r.top < bounds.top - 1 || r.bottom > bounds.bottom + 1)) clipping.push('List viewport is vertically clipped by ' + node.className)
    if (/(hidden|clip|auto|scroll)/.test(style.overflowX) && (r.left < bounds.left - 1 || r.right > bounds.right + 1)) clipping.push('List viewport is horizontally clipped by ' + node.className)
    if (node === panel) break
  }
  return { panel: rect(panel), panelScrollTop: panel.scrollTop, panelClientHeight: panel.clientHeight, panelScrollHeight: panel.scrollHeight,
    search: rect(search), navigation: rect(navigation), category: rect(category),
    header: rect(children.find(node => node !== list)), list: r,
    last: rect(list?.lastElementChild), lastVisible: visible(list?.lastElementChild), listIsPanel: list === panel, clipping,
    scrollTop: list?.scrollTop, maximum: list ? list.scrollHeight - list.clientHeight : null,
    point, hitInside: point && list.contains(document.elementFromPoint(point.x, point.y)), mode }
}

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const pause = ms => new Promise(resolve => setTimeout(resolve, ms))
async function removeOwnedTree(path, owner) {
  assert(path.startsWith(owner + sep), 'Cleanup must stay inside the task directory')
  let info
  try { info = await lstat(path) } catch (error) { if (error.code === 'ENOENT') return; throw error }
  if (info.isDirectory() && !info.isSymbolicLink()) {
    for (const name of await readdir(path)) await removeOwnedTree(join(path, name), owner)
    await rmdir(path)
  } else await unlink(path)
}

export async function runBrowserSession(zoom = 1, customCheck) {
  assert(process.env.GITHUB_ACTIONS === 'true', 'The multi-page browser matrix runs in CI only')
  const fixture = customCheck?.fixture ?? groupPickerFixtures()
  const taskDir = join(root, '.local', customCheck?.name ?? 'group-picker-browser')
  const artifacts = join(taskDir, 'artifacts')
  const profile = join(taskDir, 'profile-' + zoom * 100)
  const dist = resolve(root, customCheck?.dist ?? 'backend/internal/web/dist')
  assert(dist.startsWith(root + sep), 'Browser fixture build must belong to this project')
  let server, base, chrome, chromeError, ownedProfile = false
  const results = []
  const runtimeErrors = []
  const pending = new Map()
  let ws, sequence = 0, shotSequence = 0, bootstrap, current = {}, activeFailure, fatalError
  const until = async (fn, message, timeout = 15000) => {
    const end = Date.now() + timeout
    while (Date.now() < end) { if (chromeError) throw chromeError; const value = await fn(); if (value) return value; await pause(100) }
    throw new Error(message)
  }
  const send = (method, params = {}) => new Promise((resolve, reject) => {
    const id = ++sequence
    const timer = setTimeout(() => { pending.delete(id); reject(new Error('CDP timeout: ' + method)) }, 20000)
    pending.set(id, msg => { clearTimeout(timer); msg.error ? reject(new Error(method + ': ' + msg.error.message)) : resolve(msg.result) })
    ws.send(JSON.stringify({ id, method, params }))
  })
  const evaluate = async expression => {
    const value = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true })
    if (value.exceptionDetails) throw new Error(value.exceptionDetails.exception?.description || value.exceptionDetails.text)
    return value.result.value
  }
  const call = (fn, ...args) => evaluate('(' + fn.toString() + ')(' + args.map(arg => JSON.stringify(arg)).join(',') + ')')
  const visibleFunction = `function visible(e){if(!e||!e.getClientRects().length)return false;for(let p=e;p;p=p.parentElement){const s=getComputedStyle(p);if(s.display==='none'||s.visibility==='hidden'||s.opacity==='0')return false}return true}`
  async function find(selector, text = '', index = 0) {
    return evaluate(`(()=>{${visibleFunction};return [...document.querySelectorAll(${JSON.stringify(selector)})].filter(e=>visible(e)&&e.textContent.includes(${JSON.stringify(text)})).length>${index}})()`)
  }
  async function actionPoint(selector, text = '', index = 0) {
    return call(browserActionPoint, selector, text, index, current.requestedViewport.width, zoom === 1)
  }
  async function click(selector, text = '', index = 0) {
    await until(() => find(selector, text, index), 'Missing action: ' + selector + ' ' + text)
    await until(() => evaluate(`(()=>{${visibleFunction};const e=[...document.querySelectorAll(${JSON.stringify(selector)})].filter(e=>visible(e)&&e.textContent.includes(${JSON.stringify(text)}))[${index}];return e&&!e.disabled&&e.getAttribute('aria-disabled')!=='true'&&!e.closest('[inert]')})()`), 'Action did not become enabled: ' + selector)
    const point = await actionPoint(selector, text, index)
    if (zoom === 1 && current.requestedViewport.width < 768) {
      await send('Input.dispatchTouchEvent', { type: 'touchStart', touchPoints: [point] })
      await send('Input.dispatchTouchEvent', { type: 'touchEnd', touchPoints: [] })
    } else {
      await send('Input.dispatchMouseEvent', { type: 'mousePressed', button: 'left', clickCount: 1, ...point })
      await send('Input.dispatchMouseEvent', { type: 'mouseReleased', button: 'left', clickCount: 1, ...point })
    }
    await pause(250)
  }
  async function key(key, code, windowsVirtualKeyCode, modifiers = 0) {
    await send('Input.dispatchKeyEvent', { type: 'keyDown', key, code, windowsVirtualKeyCode, modifiers })
    await send('Input.dispatchKeyEvent', { type: 'keyUp', key, code, windowsVirtualKeyCode, modifiers })
    await pause(100)
  }
  async function input(selector, value) {
    await until(() => find(selector), 'Missing field: ' + selector)
    await evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});e.value=${JSON.stringify(value)};e.dispatchEvent(new Event('input',{bubbles:true}));e.dispatchEvent(new Event('change',{bubbles:true}))})()`)
    await pause(100)
  }
  async function hover(selector) {
    await until(() => find(selector), 'Missing hover target')
    const point = await actionPoint(selector)
    await send('Input.dispatchMouseEvent', { type: 'mouseMoved', ...point })
    await pause(250)
  }
  async function choose(selector, name) {
    await click(selector)
    await click('[role="option"]:not([aria-disabled="true"])', name)
  }
  async function navigate(path, { role = 'admin', width = 1366, height = 900, locale = 'en', theme = 'light', group = '11', userUsage = false, preferences = {} } = {}) {
    fixture.role = role
    fixture.userUsage = userUsage
    current = { role, entry: path, requestedViewport: { width, height }, viewport: { width, height }, rootFont: 16, zoom, locale, theme }
    if (bootstrap) await send('Page.removeScriptToEvaluateOnNewDocument', { identifier: bootstrap })
    const who = role === 'admin' ? fixture.admin : fixture.user
    const token = 'fixture.' + Buffer.from(JSON.stringify({ user_id: who.id, sid: 'group-layout' })).toString('base64url') + '.synthetic'
    const values = {
      sub2api_locale: locale, theme, 'account-filter-values': JSON.stringify({ platform: '', status: '', default_group: group }),
      'account-hidden-columns': '[]', 'account-hidden-columns-version': 'scheduler-score-hidden-by-default',
      'account-auto-refresh': JSON.stringify({ enabled: false, interval: 30 }),
      admin_guide_1_admin_v4_interactive: 'true',
      'user-visible-filters': JSON.stringify(['group', 'apiKeyGroup']),
      'user-hidden-columns': JSON.stringify(['notes', 'usage', 'concurrency', 'usage_anthropic', 'usage_openai', 'usage_gemini', 'usage_antigravity', 'balance_platform_quota']),
      ...(userUsage ? { 'user-hidden-columns': JSON.stringify(['notes', 'concurrency', 'usage_anthropic', 'usage_openai', 'usage_gemini', 'usage_antigravity', 'balance_platform_quota']) } : {}),
      'user-column-settings-version': '3',
      ...(path === '/admin/ops' ? { 'admin-ops-error-records:1:hidden-columns': JSON.stringify(['api_key', 'platform', 'endpoint', 'type', 'category', 'status', 'user_agent', 'client_ip']) } : {}),
      ...preferences,
      ...(role === 'public' ? {} : { auth_token: token, auth_user: JSON.stringify(who) }),
    }
    bootstrap = (await send('Page.addScriptToEvaluateOnNewDocument', { source: `if(location.origin===${JSON.stringify(base)}){localStorage.clear();for(const [k,v] of Object.entries(${JSON.stringify(values)}))localStorage.setItem(k,v)}` })).identifier
    if (zoom === 1) await send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: width < 768 })
    else await send('Emulation.clearDeviceMetricsOverride')
    await send('Emulation.setTouchEmulationEnabled', { enabled: zoom === 1 && width < 768 })
    const previous = await evaluate('performance.timeOrigin')
    await send('Page.navigate', { url: base + path })
    await until(() => evaluate('performance.timeOrigin!==' + JSON.stringify(previous) + '&&!!document.querySelector("main")'), 'Page did not render: ' + path, 30000)
    await pause(450)
    await evaluate('document.fonts.ready')
    current.rootFont = await evaluate('parseFloat(getComputedStyle(document.documentElement).fontSize)')
    current.viewport = await evaluate('({width:innerWidth,height:innerHeight,devicePixelRatio,layoutDeviceWidth:Math.round(innerWidth*devicePixelRatio),layoutDeviceHeight:Math.round(innerHeight*devicePixelRatio),visualScale:visualViewport.scale,visualWidth:visualViewport.width,visualHeight:visualViewport.height})')
    if (zoom === 2) {
      current.viewport.physicalWidth = current.viewport.layoutDeviceWidth
      current.viewport.physicalHeight = current.viewport.layoutDeviceHeight
      assert(Math.abs(current.viewport.devicePixelRatio - 2) < 0.01, 'Chrome did not apply native 200% page zoom')
      assert(Math.abs(current.viewport.physicalWidth - 1366) <= 4, 'Unexpected physical window at native 200% zoom')
    }
  }
  async function measure(selector, text = '', index = 0, options = {}) {
    await until(() => find(selector, options.indexFirst ? '' : text, index), 'Missing visible target: ' + selector + ' ' + text)
    const measurements = await call(browserMeasure, selector, text, index, options)
    // Original html scroll-smooth and picker scroll listeners must settle before the next real click.
    await pause(100)
    return measurements
  }
  async function record(ids, selector, { text = '', index = 0, indexFirst = false, full = true, native = false, height, rule = 'V4', boundary, clippingBoundary, neighbors, requiredControls, selectedValue, title, evidence, verify } = {}) {
    let measurements
    try {
      measurements = await measure(selector, text, index, { full, native, boundary, clippingBoundary, neighbors, requiredControls, indexFirst, panel: rule.startsWith('V5') })
      current.viewport = { ...measurements.viewport, layoutDeviceWidth: Math.round(measurements.viewport.width * measurements.viewport.devicePixelRatio), layoutDeviceHeight: Math.round(measurements.viewport.height * measurements.viewport.devicePixelRatio),
        ...(zoom === 2 ? { physicalWidth: Math.round(measurements.viewport.width * measurements.viewport.devicePixelRatio), physicalHeight: Math.round(measurements.viewport.height * measurements.viewport.devicePixelRatio) } : {}) }
      verify?.(measurements)
      if (zoom === 1) assert(current.viewport.width <= current.requestedViewport.width + 1 && Math.abs(current.viewport.visualScale - 1) < 0.01,
        `Original layout enlarged the requested ${current.requestedViewport.width}px viewport to ${current.viewport.width}px at scale ${current.viewport.visualScale}`)
      if (measurements.compact) {
        const table = measurements.horizontalTable
        if (table) assert(table.rect.left >= -1 && table.rect.right <= current.viewport.width + 1 && table.reachedStart && table.reachedEnd,
          'Original table horizontal scrolling must remain bounded and reachable')
        else assert(measurements.rect.left >= -1 && measurements.rect.right <= current.viewport.width + 1, 'Compact group trigger leaves the actual viewport')
      }
      assert(measurements.rect.width > 0 && measurements.rect.height > 0, 'Target is not rendered')
      if (!rule.startsWith('V5')) assert(measurements.rect.left >= measurements.parent.left - 1 && measurements.rect.right <= measurements.parent.right + 1,
        'Group content leaves its container')
      if (!rule.startsWith('V5') && clippingBoundary) assert(measurements.rect.left >= measurements.clippingParent.left - 1 && measurements.rect.right <= measurements.clippingParent.right + 1,
        'Group row/card leaves its original outer container')
      if (native) assert(text && measurements.text.includes(text), 'Native group options must contain the full fixture name')
      if (selectedValue != null) assert(measurements.selected?.some(option => option.value === String(selectedValue)), 'Original native selection was not applied')
      if (title) assert(measurements.title?.includes(title), 'Original full-name title was lost')
      assert.deepEqual(measurements.issues, [], 'Group text is clipped or overlaps an adjacent control: ' + measurements.issues.join('; '))
      if (rule.startsWith('V5')) {
        const viewport = await evaluate('({width:innerWidth,height:innerHeight})')
        assert(measurements.rect.left >= 8 - 1 && measurements.rect.right <= viewport.width - 8 + 1, 'Group panel leaves the viewport')
        const inset = selector === userGroupTooltip || selector === userGroupMenu ? 8 : 0
        assert(measurements.rect.top >= inset - 1 && measurements.rect.bottom <= viewport.height - inset + 1,
          'Group panel needs its original supported scrolling or viewport inset')
      }
      if (height) assert(Math.abs(measurements.rect.height - height) <= 1, 'Group trigger height differs: ' + measurements.rect.height)
      if (full && !native) for (const rect of measurements.ranges) {
        assert(rect.left >= measurements.rect.left - 1 && rect.right <= measurements.rect.right + 1, 'Group text is truncated or overflows: ' + rect.text)
      }
      if (!full && !native) for (const rect of measurements.visibleRanges) {
        assert(rect.left >= measurements.rect.left - 1 && rect.right <= measurements.rect.right + 1, 'Painted compact text leaves its actual container: ' + rect.text)
      }
      for (const id of ids) results.push({ id, ...current, fixture: text || measurements.text, rule, assertion: full ? 'complete text in container' : 'original compact value and bounds', status: 'passed', measurements, evidence })
    } catch (error) {
      const screenshotFile = await screenshot(ids.join('-') + '-' + rule)
      for (const id of ids) results.push({ id, ...current, fixture: text || measurements?.text || fixture.groups.map(({ id, name }) => ({ id, name })), selector, rule, status: 'failed', measurements, evidence, screenshot: screenshotFile, error: error.message })
    }
  }
  async function screenshot(name) {
    const filename = name.replace(/[^\w-]/g, '_') + '-' + ++shotSequence + '-' + zoom * 100 + '-' + current.viewport?.width + '-' + current.role + '.png'
    try {
      const shot = await send('Page.captureScreenshot', { format: 'png' })
      await writeFile(join(artifacts, filename), Buffer.from(shot.data, 'base64'))
      return filename
    } catch (error) {
      results.push({ id: 'artifact', ...current, status: 'failed', error: 'Required screenshot failed: ' + filename + ': ' + error.message })
    }
  }
  async function checkNavigation(ids, selector, { mode = 'navigation', requireScroll = false } = {}) {
    let opened, before, after, error
    try {
      opened = await call(scrollPanelGeometry, selector, mode)
      if (opened.list && opened.maximum > 0) {
        assert(opened.hitInside, 'Original list has no reachable wheel target')
        if (opened.scrollTop > 1) {
          await send('Input.dispatchMouseEvent', { type: 'mouseWheel', ...opened.point, deltaX: 0, deltaY: -(opened.maximum + opened.list.height) })
          await until(async () => (await call(scrollPanelGeometry, selector, mode)).scrollTop <= 1, 'Original list did not reach its start', 3000)
        }
      }
      before = await call(scrollPanelGeometry, selector, mode)
      if (before.list && before.maximum > 0) {
        assert(before.hitInside, 'Original list has no reachable wheel target')
        await send('Input.dispatchMouseEvent', { type: 'mouseWheel', ...before.point, deltaX: 0, deltaY: before.maximum + before.list.height })
        await until(async () => {
          after = await call(scrollPanelGeometry, selector, mode)
          return after.scrollTop >= before.maximum - 1
        }, 'Original list did not reach its end', 3000)
      } else after = await call(scrollPanelGeometry, selector, mode)
    } catch (caught) { error = caught.message }
    await record(ids, selector, { full: mode === 'menu', rule: 'V5-scroll-' + mode, evidence: { opened, before, after, error }, verify: () => {
      assert(!error, error)
      assert(opened?.panel && before?.panel && after?.panel, 'Original popup structure is missing')
      if (mode === 'menu' && !before.list) {
        assert(before.panelScrollHeight <= before.panelClientHeight + 1, 'Interactive menu clips content without usable scrolling')
        return
      }
      assert(before.list && after.list, 'Original list structure is missing')
      assert.deepEqual(before.clipping, [], 'Original list viewport is clipped')
      assert.deepEqual(after.clipping, [], 'Scrolled list viewport is clipped')
      if (requireScroll) assert(before.maximum > 0, 'Scroll fixture did not overflow')
      if (before.maximum > 0) {
        assert(after.scrollTop > before.scrollTop + 1, 'The original list did not actually move')
        assert(after.lastVisible, 'The final original row is hidden')
        assert(after.last && after.last.bottom <= after.list.bottom + 1 && after.last.bottom <= after.panel.bottom + 1,
          'The final original row remains clipped after scrolling to the end')
        assert(Math.min(after.last.bottom, after.list.bottom) > Math.max(after.last.top, after.list.top), 'The final original row is not visible')
        if (mode === 'categories') {
          assert(before.category && after.category, 'Original in-list category header is missing')
          assert(Math.abs((after.category.top - before.category.top) + after.scrollTop - before.scrollTop) <= 1,
            'An in-list category header stopped moving with its original list')
        }
      }
      if (!before.listIsPanel) assert.equal(after.panelScrollTop, opened.panelScrollTop, 'The popup itself scrolled')
      const parts = mode === 'navigation' ? ['panel', 'search', 'navigation'] : mode === 'header' ? ['panel', 'header'] : ['panel', ...(before.search ? ['search'] : [])]
      for (const part of parts) {
        assert(opened[part] && before[part] && after[part], 'Missing original popup region: ' + part)
        for (const axis of ['left', 'top', 'width', 'height']) {
          assert(Math.abs(opened[part][axis] - before[part][axis]) <= 1 && Math.abs(before[part][axis] - after[part][axis]) <= 1, 'List scrolling moved ' + part)
        }
      }
    } })
  }
  async function scenario(ids, path, setup, body, options) {
    try { await navigate(path, options); if (setup) await setup(); await body() }
    catch (error) {
      const screenshotFile = await screenshot(ids.join('-') + '-scenario')
      for (const id of ids) results.push({ id, ...current, fixture: fixture.groups.map(({ id, name }) => ({ id, name })), status: 'failed', rule: 'scenario-completion', screenshot: screenshotFile, error: error.message })
    }
  }
  try {
    await mkdir(artifacts, { recursive: true })
    const previousProfile = await lstat(profile).catch(error => { if (error.code === 'ENOENT') return null; throw error })
    if (previousProfile) {
      assert(previousProfile.isDirectory() && !previousProfile.isSymbolicLink(), 'Refusing unknown profile path')
      assert.equal((await readdir(profile)).length, 0, 'Existing nonempty Chrome profile must not be overwritten')
    } else await mkdir(profile)
    ownedProfile = true
    // Chrome's own persisted page zoom, applied before this isolated profile starts.
    // x is the current default storage partition; 0 supports older installed Chrome.
    await mkdir(join(profile, 'Default'), { recursive: true })
    await writeFile(join(profile, 'Default/Preferences'), JSON.stringify({ partition: {
      default_zoom_level: { x: Math.log(zoom) / Math.log(1.2), 0: Math.log(zoom) / Math.log(1.2) },
    } }))
    const mime = { '.html': 'text/html', '.js': 'text/javascript', '.css': 'text/css', '.svg': 'image/svg+xml', '.png': 'image/png', '.woff2': 'font/woff2', '.json': 'application/json' }
    server = createServer(async (req, res) => {
      try {
        const url = new URL(req.url, 'http://127.0.0.1')
        if ((url.pathname.startsWith('/api/v1/') || url.pathname.startsWith('/v1/') || url.pathname === '/setup/status')) { await fixture.api(req, res, url); return }
        let file = resolve(dist, '.' + url.pathname)
        assert(file.startsWith(dist + sep) || file === dist, 'Invalid fixture asset path')
        try { if (!(await lstat(file)).isFile()) file = join(dist, 'index.html') } catch { file = join(dist, 'index.html') }
        let body = await readFile(file)
        if (file.endsWith('index.html')) body = Buffer.from(body.toString().replace('</head>', '<script>window.__APP_CONFIG__=' + JSON.stringify(fixture.settings) + '</script></head>'))
        res.setHeader('content-type', mime[extname(file)] ?? 'application/octet-stream')
        res.end(body)
      } catch (error) { fixture.unknown.push({ method: req.method, path: req.url, error: error.message }); res.statusCode = 500; res.end('Synthetic fixture failure') }
    })
    await new Promise((resolve, reject) => { server.once('error', reject); server.listen(0, '127.0.0.1', resolve) })
    base = 'http://127.0.0.1:' + server.address().port
    chrome = spawn(process.env.CHROME_BIN || process.env.CHROME_PATH || 'google-chrome', [
      '--headless=new', '--no-sandbox', '--disable-gpu', '--no-first-run', '--disable-dev-shm-usage',
      '--no-default-browser-check', '--remote-debugging-port=0', '--user-data-dir=' + profile,
      '--window-size=1366,1000', '--force-device-scale-factor=1',
      '--host-resolver-rules=MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1', 'about:blank',
    ], { stdio: 'ignore', detached: true })
    chrome.on('error', error => { chromeError = error })
    const port = await until(async () => { try { return (await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0] } catch { return null } }, 'Chrome did not start')
    const socket = await until(async () => { try { return (await (await fetch('http://127.0.0.1:' + port + '/json/list')).json()).find(page => page.type === 'page')?.webSocketDebuggerUrl } catch { return null } }, 'Chrome page did not start')
    ws = new WebSocket(socket)
    await new Promise((resolve, reject) => { ws.addEventListener('open', resolve, { once: true }); ws.addEventListener('error', reject, { once: true }) })
    ws.addEventListener('message', event => {
      const msg = JSON.parse(event.data)
      if (pending.has(msg.id)) { pending.get(msg.id)(msg); pending.delete(msg.id) }
      if (msg.method === 'Runtime.exceptionThrown') runtimeErrors.push(msg.params.exceptionDetails.exception?.description || msg.params.exceptionDetails.text)
      if (msg.method === 'Runtime.consoleAPICalled' && msg.params.type === 'error') {
        const message = msg.params.args.map(arg => arg.value ?? arg.description ?? '').join(' ')
        if (!activeFailure || !activeFailure.console || Date.now() > activeFailure.until || !message.includes(activeFailure.console)) runtimeErrors.push(message)
      }
    })
    await send('Page.enable'); await send('Runtime.enable')
    const resize = async (width, height) => {
      await send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 1, mobile: width < 768 })
      await pause(150)
      current.viewport = await evaluate('({width:innerWidth,height:innerHeight})')
    }
    const context = { fixture, navigate, call, evaluate, click, input, hover, choose, key, record, scenario, screenshot, checkNavigation, resize, results, setExpectedFailure: value => { activeFailure = value && { ...value, until: Date.now() + 5000 }; fixture.fail = value } }
    if (customCheck) {
      await customCheck.run(context)
      assert(fixture.unknown.length === 0, 'Unexpected fixture API calls: ' + JSON.stringify(fixture.unknown))
      assert(runtimeErrors.length === 0, 'Unexpected browser errors: ' + runtimeErrors.join('\n'))
      assert(results.length > 0 && results.every(row => row.status === 'passed'), 'Custom browser checks failed; inspect result.json')
      console.log('PASS', customCheck.name, results.length, 'checks')
      return
    }
    if (zoom === 1) await runPageScenarios(context)
    else {
      await scenario(['S04'], '/admin/accounts', null, async () => {
        const geometry = await call(accountFilterGeometry)
        await record(['S04'], '.account-filters button.input', { text: fixture.groups[0].name, requiredControls: ['.group-badge__name', '.group-badge__rate'], height: 36, full: false, rule: 'V1-native-200%', evidence: geometry, verify: () => { assert.equal(geometry.title, fixture.groups[0].name); assertAccountFilterGeometry(geometry) } })
      }, { locale: 'zh', theme: 'dark' })
      await scenario(['S40'], '/keys', () => click('[data-tour="key-edit"]'), async () => {
        await record(['S40'], '#key-form-group', { height: 42, full: false, rule: 'V2-native-200%' })
        await click('#key-form-group')
        await record(['S40'], '[role="option"]', { text: fixture.groups[0].name, rule: 'V3-native-200%' })
      }, { role: 'user', locale: 'zh', theme: 'dark' })
      await scenario(['T05'], '/admin/users', null, () => checkUserGroupPanels(context, 'native-200%', fixture.groups[0].name, fixture.groups[3].name), { locale: 'zh', theme: 'dark' })
      await checkUserUsage(context, { locale: 'zh', theme: 'dark' })
      for (const part of ['exclusive-hover', 'public-hover', 'replace-menu']) {
        assert(results.some(row => row.id === 'T05' && row.rule === 'V5-' + part + '-native-200%' && row.measurements),
          'Missing T05 native 200% geometry: ' + part)
      }
    }
    const expected = zoom === 2 ? ['S04', 'S40', 'T05'] : [...Array.from({ length: 46 }, (_, i) => 'S' + String(i + 1).padStart(2, '0')),
      ...Array.from({ length: 12 }, (_, i) => 'B' + String(i + 1).padStart(2, '0')),
      ...Array.from({ length: 39 }, (_, i) => 'T' + String(i + 1).padStart(2, '0'))]
    for (const id of expected) if (!results.some(row => row.id === id)) results.push({ id, status: 'failed', error: 'Missing real-page coverage' })
    if (zoom === 1) {
      const userIds = new Set(['S12', 'S38', 'S39', 'S40', 'S41', 'S42', 'B07', 'B08', 'B09', 'B10', 'T27', 'T28', 'T29', 'T31', 'T32', 'T33', 'T38'])
      const bothIds = new Set(['S13', 'T11', 'T12', 'T30'])
      for (const id of expected) {
        const roles = ['S46', 'B11'].includes(id) ? ['public', 'user'] : bothIds.has(id) ? ['admin', 'user'] : [userIds.has(id) ? 'user' : 'admin']
        for (const role of roles) assert(results.some(row => row.id === id && row.role === role && row.measurements), 'Missing required role rendering: ' + id + '/' + role)
        if (['B07', 'B08', 'B09', 'B10'].includes(id)) assert(results.some(row => row.id === id && row.viewport?.width === (['B07', 'B08'].includes(id) ? 1366 : 390)), 'Missing required content layout: ' + id)
      }
      for (const variant of ['long', 'short', 'all']) assert(results.some(row => row.id === 'S04' && row.rule === 'V1-' + variant), 'Missing account state: ' + variant)
      for (const id of ['S40', 'S42']) for (const variant of ['G', 'LongGroupName']) assert(results.some(row => row.id === id && row.rule === 'V2-wide-peak-' + variant && row.evidence), 'Missing wide peak fixture: ' + id + '/' + variant)
    }
    for (const row of results.filter(row => row.status !== 'passed')) console.log('FAIL', row.id, row.entry, row.viewport?.width, row.error)
    assert(fixture.unknown.length === 0, 'Unexpected fixture API calls: ' + JSON.stringify(fixture.unknown))
    assert(runtimeErrors.length === 0, 'Unexpected browser errors: ' + runtimeErrors.join('\n'))
    assert(results.every(row => row.status === 'passed'), 'Group layout assertions failed; inspect result.json')
    console.log('PASS group picker real-page matrix:', zoom * 100 + '%', expected.length, 'source locations,', results.length, 'checks')
  } catch (error) {
    fatalError = error.message
    throw error
  } finally {
    const cleanupErrors = []
    try {
      await writeFile(join(artifacts, 'result-' + zoom * 100 + '.json'), JSON.stringify({ head: execFileSync('git', ['rev-parse', 'HEAD'], { cwd: root, encoding: 'utf8' }).trim(), zoom, results, requests: fixture.requests, unexpectedApi: fixture.unknown, runtimeErrors, fatalError }, null, 2))
    } catch (error) { cleanupErrors.push(error) }
    try { ws?.close() } catch (error) { cleanupErrors.push(error) }
    const groupAlive = () => { if (!chrome?.pid) return false; try { process.kill(-chrome.pid, 0); return true } catch (error) { if (error.code === 'ESRCH') return false; throw error } }
    let stopped = !chrome?.pid
    try {
      if (chrome?.pid) {
        try { process.kill(-chrome.pid, 'SIGTERM') } catch (error) { if (error.code !== 'ESRCH') throw error }
        for (let i = 0; i < 30 && groupAlive(); i++) await pause(100)
        if (groupAlive()) { try { process.kill(-chrome.pid, 'SIGKILL') } catch (error) { if (error.code !== 'ESRCH') throw error } }
        for (let i = 0; i < 30 && groupAlive(); i++) await pause(100)
        stopped = !groupAlive()
        assert(stopped, 'Owned Chrome process group did not exit; profile preserved')
      }
    } catch (error) { cleanupErrors.push(error) }
    try { if (server?.listening) { server.closeAllConnections(); await new Promise(resolve => server.close(resolve)) } } catch (error) { cleanupErrors.push(error) }
    if (stopped && ownedProfile) try { await removeOwnedTree(profile, taskDir) } catch (error) { cleanupErrors.push(error) }
    if (cleanupErrors.length) throw new AggregateError(cleanupErrors, 'Group layout evidence/cleanup failed')
  }
}

export async function runGroupPickerChecks() {
  const failures = []
  for (const zoom of [1, 2]) try { await runBrowserSession(zoom) } catch (error) { failures.push(error); console.error(error); if (error instanceof AggregateError) break }
  const artifacts = join(root, '.local/group-picker-browser/artifacts')
  const sessions = []
  for (const zoom of [100, 200]) try { sessions.push(JSON.parse(await readFile(join(artifacts, 'result-' + zoom + '.json'), 'utf8'))) } catch (error) { failures.push(error) }
  await writeFile(join(artifacts, 'result.json'), JSON.stringify({ sessions, results: sessions.flatMap(session => session.results), failures: failures.map(error => error.message) }, null, 2))
  assert.equal(failures.length, 0, 'Group layout sessions failed; inspect result.json')
}

async function runPageScenarios(context) {
  await checkCodexCCSwitchImport(context)
  for (const width of [320, 390, 768, 1366]) await checkUserUsage(context, { width })
  for (const width of [1366, 390]) {
    await groupScenarios({ ...context,
      navigate: (path, options) => context.navigate(path, { width, ...options }),
      scenario: (ids, path, setup, body, options) => context.scenario(ids, path, setup, body, { width, ...options }),
    })
  }
}

const exclusiveGroupTrigger = '[class~="group/ex"]'
const publicGroupTrigger = '[class~="group/pub"]'
const userGroupTooltip = '.user-group-tooltip'
const userGroupMenu = '.user-group-replace-menu'

async function checkUserGroupPanels(c, variant, exclusiveName, publicName) {
  const { hover, click, record, call, fixture } = c
  const requestsBefore = fixture.requests.length
  await hover(exclusiveGroupTrigger)
  const tooltipHit = await call(function (selector) {
    const tooltip = document.querySelector(selector)
    if (!tooltip) return null
    const rect = tooltip.getBoundingClientRect()
    const hit = document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2)
    return { attachedToBody: tooltip.parentElement === document.body, interactive: tooltip.contains(hit), pointerEvents: getComputedStyle(tooltip).pointerEvents }
  }, userGroupTooltip)
  await record(['T05'], userGroupTooltip, {
    text: exclusiveName, rule: 'V5-exclusive-hover-' + variant, evidence: tooltipHit,
    verify: () => assert.deepEqual(tooltipHit, { attachedToBody: true, interactive: false, pointerEvents: 'none' }),
  })
  await hover(publicGroupTrigger)
  await record(['T05'], userGroupTooltip, { text: publicName, rule: 'V5-public-hover-' + variant })
  await click(exclusiveGroupTrigger)
  await record(['T05'], userGroupMenu, {
    text: exclusiveName, rule: 'V5-replace-menu-' + variant,
    verify: () => assert.equal(fixture.requests.length, requestsBefore, 'Opening group panels must reuse loaded data'),
  })
}

async function checkTallUserGroupPanels(c, userAction) {
  const { fixture: f, resize, hover, click, call, evaluate, checkNavigation, record, scenario } = c
  const originalAllowedGroups = f.user.allowed_groups
  const originalGroupsLength = f.groups.length
  const extraGroups = Array.from({ length: 30 }, (_, index) => ({
    ...f.groups[2], id: 2000 + index, name: 'Long list exclusive ' + (index + 1), sort_order: 2000 + index, display_order: 2000 + index,
  }))
  const last = extraGroups.at(-1)
  f.groups.push(...extraGroups)
  f.user.allowed_groups = [...originalAllowedGroups, ...extraGroups.map(group => group.id)]
  f.omittedPermissionGroupId = last.id
  try {
    await scenario(['T05'], '/admin/users', null, async () => {
      const start = f.requests.length
      await hover(exclusiveGroupTrigger)
      const naturalHeight = await call(selector => Math.ceil(document.querySelector(selector).getBoundingClientRect().height), userGroupTooltip)
      const viewportWidth = await evaluate('innerWidth')
      await resize(viewportWidth, naturalHeight + 17)
      await hover(exclusiveGroupTrigger)
      await record(['T05'], userGroupTooltip, {
        text: last.name, rule: 'V5-tooltip-fit-boundary',
        verify: geometry => assert(geometry.viewport.height - 16 - geometry.rect.height < 3, 'Full tooltip does not exercise the fit boundary'),
      })
      await resize(viewportWidth, naturalHeight + 13)
      await hover(exclusiveGroupTrigger)
      await record(['T05'], userGroupTooltip, {
        text: 'Select Cancel when finished.', rule: 'V5-tooltip-overflow-boundary', evidence: { naturalHeight },
        verify: geometry => assert(naturalHeight > geometry.viewport.height - 16, 'Overflow tooltip did not cross the fit boundary'),
      })
      await resize(viewportWidth, naturalHeight + 17)
      await record(['T05'], userGroupTooltip, { text: last.name, rule: 'V5-tooltip-restore-full-names' })

      await click(exclusiveGroupTrigger)
      await checkNavigation(['T05'], userGroupMenu, { mode: 'menu', requireScroll: true })
      const lastItemHit = await call(function (selector, name) {
        const menu = document.querySelector(selector)
        const item = [...menu.children].find(child => child.textContent.trim() === name)
        const rect = item.getBoundingClientRect()
        return item.contains(document.elementFromPoint(rect.left + rect.width / 2, rect.top + rect.height / 2))
      }, userGroupMenu, last.name)
      assert(lastItemHit, 'The real wheel did not make the final replacement item clickable')
      await click(userGroupMenu + ' .cursor-pointer', last.name)
      await record(['T05'], '[role="dialog"] .bg-gray-50', { text: last.name, rule: 'V4-replace-last-item' })
      await click('[role="dialog"] button', 'Cancel')
      assert.equal(f.requests.length, start, 'Hover, resize and navigating the original replacement list must issue no requests')

      await userAction('^\\s*Groups\\s*$')
      const readOnly = '[role="dialog"] section[aria-label="Other group names shown in the user list (read-only)"]'
      await record(['T05'], readOnly + ' li', {
        text: last.name, boundary: readOnly, clippingBoundary: '.modal-body', rule: 'V4-permission-read-only-last',
        verify: geometry => {
          assert(geometry.ranges.every(range => range.top >= Math.max(0, geometry.clippingParent.top) - 1
            && range.bottom <= Math.min(geometry.viewport.height, geometry.clippingParent.bottom) + 1),
          'The last read-only group name did not scroll fully into the dialogue viewport')
        },
      })
      const readOnlyNames = await call(function (selector, name) {
        const matches = [...document.querySelectorAll('[role="dialog"] li, [role="dialog"] span')]
          .filter(element => element.childElementCount === 0 && element.textContent.trim() === name)
        return matches.length === 1 && !!matches[0].closest(selector) && !document.querySelector(selector + ' input')
      }, readOnly, last.name)
      assert(readOnlyNames, 'The listed name must appear once, in the read-only section')
      await click('[role="dialog"] button', 'Cancel')
      const requests = f.requests.slice(start)
      const timezone = await evaluate('Intl.DateTimeFormat().resolvedOptions().timeZone')
      assert.deepEqual(requests, [{ method: 'GET', path: '/admin/groups', params: { page: '1', page_size: '1000', view: 'options', timezone } }],
        'The existing permission view and cancel must reuse the original one read and issue no write')
    }, { width: 1366, height: 1200 })

    const shortGroups = f.groups.filter(group => f.user.allowed_groups.includes(group.id))
    const names = shortGroups.map(group => group.name)
    try {
      shortGroups.forEach((group, index) => { group.name = index.toString(36) })
      await scenario(['T05'], '/admin/users', null, async () => {
        await hover(exclusiveGroupTrigger)
        await record(['T05'], userGroupTooltip, {
          text: 'Select Cancel when finished.', rule: 'V5-overflow-notice-short-names',
          verify: geometry => assert(geometry.rect.width > 100, 'The notice inherited the tiny width of the original names'),
        })
      }, { width: 1366, height: 540 })
    } finally {
      shortGroups.forEach((group, index) => { group.name = names[index] })
    }
  } finally {
    f.groups.splice(originalGroupsLength)
    f.user.allowed_groups = originalAllowedGroups
    f.omittedPermissionGroupId = null
  }
}

async function checkUserGroupTableScroll(c) {
  const { fixture: f, click, record, call, scenario } = c
  f.userTableRows = [f.user, ...Array.from({ length: 101 }, (_, index) => ({
    ...f.user, id: 3000 + index, username: 'Scroll fixture ' + index, email: 'scroll-' + index + '@example.invalid',
  }))]
  f.settings.table_default_page_size = 200
  f.settings.table_page_size_options = [20, 100, 200]
  try {
    await scenario(['T05'], '/admin/users', null, async () => {
      const trigger = '[data-row-id="2"] ' + exclusiveGroupTrigger
      await click(trigger)
      const start = f.requests.length
      assert(f.requests.some(request => request.path === '/admin/users' && request.params.page_size === '200'),
        'The Users page must use its supported large-page setting for this fixture')
      const scroll = covered => call(async function (anchorSelector, menuSelector, covered) {
        const anchor = document.querySelector(anchorSelector)
        const table = anchor.closest('.table-wrapper')
        if (!table.classList.contains('is-virtualized') || table.scrollHeight <= table.clientHeight) {
          throw new Error('The real table must support internal vertical scrolling')
        }
        const head = table.querySelector('.table-header').getBoundingClientRect()
        const rect = anchor.getBoundingClientRect()
        const menu = document.querySelector(menuSelector)
        const before = { anchorTop: rect.top, menuTop: menu?.getBoundingClientRect().top }
        const target = covered ? head.top + (head.height - rect.height) / 2 : head.bottom + 5
        table.scrollTop += rect.top - target
        await new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(resolve))))
        const anchorRect = anchor.getBoundingClientRect()
        const tableRect = table.getBoundingClientRect()
        const x = anchorRect.left + anchorRect.width / 2
        const y = anchorRect.top + anchorRect.height / 2
        const hit = document.elementsFromPoint(x, y).find(element => !menu?.contains(element))
        return { ...before, currentAnchorTop: anchorRect.top, currentMenuTop: menu?.getBoundingClientRect().top,
          inTable: anchorRect.bottom > tableRect.top && anchorRect.top < tableRect.bottom, hitAnchor: anchor.contains(hit),
          hitHeader: !!hit?.closest('.table-header'), menuOpen: menu?.isConnected }
      }, trigger, userGroupMenu, covered)
      const followed = await scroll(false)
      await record(['T05'], userGroupMenu, { rule: 'V5-table-scroll-follow', evidence: followed, verify: () => {
        assert(followed.hitAnchor && followed.menuOpen, 'The scrolling anchor must remain visibly clickable and keep its menu')
        const anchorDelta = followed.currentAnchorTop - followed.anchorTop
        const menuDelta = followed.currentMenuTop - followed.menuTop
        assert(Math.abs(anchorDelta) > 1 && Math.abs(anchorDelta - menuDelta) <= 1, 'Open menu did not follow the scrolled anchor')
      } })
      const hidden = await scroll(true)
      assert(hidden.inTable && hidden.hitHeader && !hidden.hitAnchor && !hidden.menuOpen,
        'The actual sticky header should dismiss a menu whose anchor still intersects the table')
      await record(['T05'], trigger, { text: 'exclusive', full: false, rule: 'V5-sticky-header-closed', evidence: hidden })
      assert.equal(f.requests.length, start, 'Table scroll must not make layout-related requests')
    }, { width: 1366, height: 690 })
  } finally {
    f.userTableRows = [f.user]
    delete f.settings.table_default_page_size
    delete f.settings.table_page_size_options
  }
}

async function groupScenarios(c) {
  const { fixture: f, evaluate, navigate, call, click, input, hover, choose, key, record, scenario, screenshot, checkNavigation } = c
  const long = f.groups[0].name
  const dialog = '[role="dialog"]'
  const redeemDialog = '.fixed > .relative.z-10'
  const pickerPanel = '.fixed[style*="pointer-events: auto"]'
  const cell = key => `:is([data-col-key="${key}"],[data-field="${key}"])`
  const groupText = '.group-badge__name'
  const optionRate = '.shrink-0 > .flex-col > span.rounded-full:not([title])'
  const optionPeak = '.shrink-0 > .flex-col > span.rounded-full[title]'
  const optionCheck = '.shrink-0 > svg'
  async function press(pattern, selector = 'button') {
    const expression = `(()=>{const match=new RegExp(${JSON.stringify(pattern)},'i');return [...document.querySelectorAll(${JSON.stringify(selector)})].filter(e=>{if(!e.getClientRects().length)return false;for(let p=e;p;p=p.parentElement){const s=getComputedStyle(p);if(s.display==='none'||s.visibility==='hidden'||s.opacity==='0')return false}return true}).findIndex(e=>match.test([e.textContent,e.title,e.getAttribute('aria-label')].join(' ')))})()`
    for (let i = 0; i < 100; i++) {
      const index = await evaluate(expression)
      if (index >= 0) { await click(selector, '', index); return }
      await pause(100)
    }
    throw new Error('Missing visible action /' + pattern + '/ in ' + selector)
  }
  async function selectCheck(ids, selector, name = long, index = 0, navigationOptions = {}) {
    const source = f.groups.find(group => group.name === name)
    const hasBadgeOption = ids.some(id => ['S06', 'S23', 'S27', 'S28', 'S31', 'S40'].includes(id))
    const labels = hasBadgeOption ? [optionRate, ...(ids.includes('S40') && source?.peak_rate_enabled ? [optionPeak] : [])] : []
    await record(ids, selector, { index, full: false, height: 42, rule: 'V2-initial' })
    await click(selector, '', index)
    await record(ids, '.select-dropdown-portal[role="listbox"]', { text: name, full: false, rule: 'V5-select-panel' })
    await record(ids, '[role="option"]:not(.select-option-group)', { text: name, boundary: '[role="option"]', clippingBoundary: '.select-dropdown-portal[role="listbox"]', requiredControls: labels, rule: 'V3' })
    await checkNavigation(ids, '.select-dropdown-portal[role="listbox"]', { mode: 'categories', ...navigationOptions })
    await click('[role="option"]:not(.select-option-group)', name)
    const actionOnly = selector.includes('-copy-source')
    await record(ids, selector, { index, indexFirst: true, text: actionOnly ? '' : name, full: false, height: 42, rule: 'V2-long-selected' })
    if (actionOnly) return
    await click(selector, '', index)
    await record(ids, '[role="option"][aria-selected="true"]', { text: name, boundary: '[role="option"]', clippingBoundary: '.select-dropdown-portal[role="listbox"]', requiredControls: [...labels, hasBadgeOption ? optionCheck : ':scope > svg'], rule: 'V3-selected-mark' })
    const short = source && f.groups.find(group => group.id === source.id + 1000)
    if (short) {
      await click('[role="option"]:not(.select-option-group)', short.name)
      await record(ids, selector, { index, indexFirst: true, text: short.name, full: false, height: 42, rule: 'V2-short-selected' })
    } else await click(selector, '', index)
  }
  async function groupList(ids, name = long) { await record(ids, dialog + ' .grid.max-h-32 label', { text: name, boundary: 'label', clippingBoundary: '.grid.max-h-32', requiredControls: ['input[type="checkbox"]', ':scope > span.shrink-0'], rule: 'V3' }) }
  async function toggleSection(text) {
    const index = await evaluate(`(()=>{const e=[...document.querySelectorAll('label')].find(e=>e.getClientRects().length&&e.textContent.includes(${JSON.stringify(text)}));if(!e)throw new Error('Missing toggle label');for(let p=e.parentElement;p;p=p.parentElement){const toggle=p.querySelector('[role="switch"]');if(toggle)return [...document.querySelectorAll('[role="switch"]')].filter(e=>e.getClientRects().length).indexOf(toggle)}throw new Error('Missing toggle')})()`)
    await click('[role="switch"]', '', index)
  }
  async function pickerCheck(ids, selector, height = 42, navigationOptions) {
    await record(ids, selector, { full: false, height, rule: 'V2-picker' })
    await click(selector)
    await record(ids, pickerPanel, { text: long, full: false, rule: 'V5-picker-panel' })
    await record(ids, pickerPanel + ' button:has(.groupOptionItemBadge)', { text: long, boundary: 'button', clippingBoundary: pickerPanel, requiredControls: [optionRate, optionPeak, ...(ids.includes('S04') ? [optionCheck] : [])], rule: 'V3-picker' })
    await checkNavigation(ids, pickerPanel, navigationOptions)
    await click(pickerPanel + ' button:has(.groupOptionItemBadge)', long)
    const short = f.groups.find(group => group.id === f.groups[0].id + 1000)
    assert(short, 'Missing short fixture for original picker')
    async function selected(name, variant) {
      const geometry = await call(function (selector) {
        const trigger = document.querySelector(selector)
        const name = trigger.querySelector('.group-badge__name'), rate = trigger.querySelector('.group-badge__rate'), peak = trigger.querySelector('.group-badge__peak')
        if (!name || !rate || !peak) throw new Error('Missing selected original picker content')
        const style = getComputedStyle(peak)
        return { nameWidth: name.getBoundingClientRect().width, rateFits: rate.scrollWidth <= rate.clientWidth + 1,
          peakContentWidth: peak.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight) }
      }, selector)
      await record(ids, selector, { text: name, title: name, full: false, height, rule: 'V2-picker-selected-' + variant,
        requiredControls: ['.group-badge__name', '.group-badge__rate', '.group-badge__peak'], evidence: geometry, verify: () => {
          assert(geometry.nameWidth >= 11, 'Original picker name must keep at least one name/ellipsis glyph')
          assert(geometry.rateFits, 'Original single 1x rate must fit the selected picker')
          assert(geometry.peakContentWidth >= 9, 'Peak label must keep an ellipsis area')
        } })
    }
    await selected(long, 'long')
    await click(selector)
    await click(pickerPanel + ' button:has(.groupOptionItemBadge)', short.name)
    await selected(short.name, 'short')
    await click(selector)
    await click(pickerPanel + ' button:has(.groupOptionItemBadge)', long)
    await selected(long, 'long-restored')
  }
  async function nativeCheck(ids, selector, name, value) {
    const index = await evaluate(`(()=>{const select=document.querySelector(${JSON.stringify(selector)});return [...select.options].filter(option=>!option.disabled).findIndex(option=>option.value===${JSON.stringify(String(value))})})()`)
    assert(index >= 0, 'Original native option value is missing')
    await click(selector)
    await key('Home', 'Home', 36)
    for (let i = 0; i < index; i++) await key('ArrowDown', 'ArrowDown', 40)
    await key('Enter', 'Enter', 13)
    await record(ids, selector, { text: name, native: true, selectedValue: value, rule: 'V6-native-selected', verify: measurements => assert(measurements.selected?.some(option => option.value === String(value) && option.text.includes(name)), 'The selected original native option must retain the full fixture name') })
  }
  async function userAction(pattern) {
    await click('[data-row-id="2"] :is([data-col-key="actions"],.border-t) button:last-child')
    await press(pattern, '.fixed button')
  }

  // Critical original account entry: same dimensions for long, short and special values.
  for (const [variant, name, selected] of [['long', long, '11'], ['short', 'Short', '11'], ['all', long, '']]) {
    const before = f.groups[0].name
    f.groups[0].name = name
    await scenario(['S04'], '/admin/accounts', null, async () => {
      const measurements = await call(accountFilterGeometry)
      await record(['S04'], '.account-filters button.input', { text: selected ? name : 'All Groups', requiredControls: selected ? ['.group-badge__name', '.group-badge__rate'] : [], full: false, height: 36, rule: 'V1-' + variant, evidence: measurements, verify: () => { assert.equal(measurements.title, selected ? name : 'Click to change group', 'Wrong account selected state'); assertAccountFilterGeometry(measurements) } })
      if (variant === 'long') { await screenshot('accounts-long-200x36'); await pickerCheck(['S04'], '.account-filters button.input', 36) }
    }, { group: selected })
    f.groups[0].name = before
  }
  const namesBeforePopoverComparison = f.groups.map(group => group.name)
  try {
    f.groups.forEach(group => { group.name = 'Short ' + group.id })
    await scenario(['B02'], '/admin/accounts', () => click(cell('groups') + ' button'), async () => {
      await record(['B02'], 'body > .fixed:has(> .max-h-64 > .group-badge)', { text: f.groups[0].name, full: false, rule: 'V5-account-popover-short' })
      await checkNavigation(['B02'], 'body > .fixed:has(> .max-h-64 > .group-badge)', { mode: 'header' })
    })
  } finally { f.groups.forEach((group, index) => { group.name = namesBeforePopoverComparison[index] }) }
  await scenario(['B01', 'B02', 'T37'], '/admin/accounts', null, async () => {
    await record(['B01'], cell('groups') + ' .group-badge', { text: long, rule: 'V4' })
    await record(['T37'], cell('scheduler_score') + ' [title]', { text: f.groups[0].name, full: false, title: f.groups[0].name, rule: 'V4' })
    await click(cell('groups') + ' button')
    await record(['B02'], 'body > .fixed:has(> .max-h-64 > .group-badge)', { text: long, full: false, rule: 'V5-account-popover' })
    await record(['B02'], 'body > .fixed:has(> .max-h-64 > .group-badge) .group-badge', { text: long, rule: 'V4' })
    await checkNavigation(['B02'], 'body > .fixed:has(> .max-h-64 > .group-badge)', { mode: 'header' })
  })
  await scenario(['S02'], '/admin/accounts', () => press('Add Account|Create Account', 'main .btn-primary'), () => groupList(['S02'], f.groups[2].name))
  await scenario(['S03'], '/admin/accounts', () => click('[data-testid="account-edit"]'), () => groupList(['S03'], f.groups[0].name))
  await scenario(['S01'], '/admin/accounts', async () => { await click('[data-row-id="21"] input[type="checkbox"]'); await click('[data-testid="account-bulk-edit-selected"]'); await click('#bulk-edit-groups-enabled') }, () => groupList(['S01']))

  await scenario(['S39'], '/keys', null, () => selectCheck(['S39'], 'main .select-trigger-group'), { role: 'user' })
  await scenario(['S42'], '/keys', null, async () => {
    await record(['S42'], '[data-tour="key-group"]', { full: false, rule: 'V2' })
    await click('[data-tour="key-group"]')
    await record(['S42'], '[data-tour="key-group-dropdown"]', { text: long, full: false, rule: 'V5-key-panel' })
    await record(['S42'], '[data-tour="key-group-option"]', { text: long, boundary: 'button', clippingBoundary: '[data-tour="key-group-dropdown"]', requiredControls: [optionRate, optionPeak, optionCheck], rule: 'V3' })
    await checkNavigation(['S42'], '[data-tour="key-group-dropdown"]')
  }, { role: 'user' })
  await scenario(['S40'], '/keys', () => click('[data-tour="key-edit"]'), () => selectCheck(['S40'], '#key-form-group'), { role: 'user' })
  await scenario(['S12'], '/keys', async () => { await click('[data-test="select-row"]'); await click('[data-test="bulk-edit-keys"]'); await click('[data-test="enable-group"]') }, () => selectCheck(['S12'], '[data-test="group-input"] .select-trigger'), { role: 'user' })
  for (const name of ['G', 'LongGroupName']) {
    const old = f.groups[0].name
    f.groups[0].name = name
    await scenario(['S40', 'S42'], '/keys', null, async () => {
      const inlineGeometry = await call(wideBadgeGeometry, '[data-tour="key-group"]')
      await record(['S42'], '[data-tour="key-group"]', { full: true, rule: 'V2-wide-peak-' + name, evidence: inlineGeometry, verify: () => assertWideBadgeGeometry(inlineGeometry) })
      await click('[data-tour="key-edit"]')
      const formGeometry = await call(wideBadgeGeometry, '#key-form-group')
      await record(['S40'], '#key-form-group', { full: true, height: 42, rule: 'V2-wide-peak-' + name, evidence: formGeometry, verify: () => assertWideBadgeGeometry(formGeometry) })
    }, { role: 'user', width: 1920 })
    f.groups[0].name = old
  }

  await scenario(['S32', 'S33'], '/admin/users', null, async () => {
    await selectCheck(['S32'], 'main .select-trigger-group')
    await selectCheck(['S33'], 'main .select-trigger-group', long, 1)
  })
  await scenario(['B03'], '/admin/users', null, () => record(['B03'], cell('subscriptions') + ' .group-badge', { text: f.groups[1].name }))
  await scenario(['S43'], '/admin/users', () => userAction('API Keys'), async () => {
    await record(['S43'], dialog + ' button.cursor-pointer', { text: long, full: false })
    await click(dialog + ' button.cursor-pointer')
    await record(['S43'], 'body > .fixed:has(> .overflow-y-auto)', { text: long, full: false, rule: 'V5-admin-key-panel' })
    await record(['S43'], 'body > .fixed:has(> .overflow-y-auto) button:has(.groupOptionItemBadge)', { text: long, boundary: 'button', clippingBoundary: 'body > .fixed:has(> .overflow-y-auto)', requiredControls: [optionRate, optionPeak, optionCheck], rule: 'V3' })
    await checkNavigation(['S43'], 'body > .fixed:has(> .overflow-y-auto)', { mode: 'categories', requireScroll: true })
  })
  await scenario(['S10', 'S11'], '/admin/users', () => userAction('Groups|Group Access'), async () => {
    const card = dialog + ' .rounded-xl.border-2:has(input[type="number"])'
    await record(['S10'], card, { text: f.groups[0].name, boundary: '.rounded-xl.border-2', clippingBoundary: '.modal-content', requiredControls: ['label:has(input[type="checkbox"]) > div'] })
    await record(['S11'], card, { text: f.groups[3].name, boundary: '.rounded-xl.border-2', clippingBoundary: '.modal-content', requiredControls: [':scope > .flex > .flex-shrink-0:first-child > div'] })
    const start = f.requests.length
    await click(dialog + ' label.ml-auto input[type="checkbox"]')
    await record(['S11'], card, { text: f.groups[3].name, boundary: '.rounded-xl.border-2', clippingBoundary: '.modal-content', requiredControls: [':scope > .flex > .flex-shrink-0:first-child > input[type="checkbox"]'], rule: 'V4-public-authorization', verify: () => assert.equal(f.requests.length, start, 'Local authorization toggle must not submit a business change') })
    const checkboxSelector = card + ' > .flex > .flex-shrink-0:first-child > input[type="checkbox"]'
    const checkboxState = () => call(function (selector, name) {
      const nodes = [...document.querySelectorAll(selector)].filter(node => node.getClientRects().length)
      const index = nodes.findIndex(node => node.closest('.rounded-xl.border-2').textContent.includes(name))
      if (index < 0) throw new Error('Missing original public authorization checkbox')
      return { index, checked: nodes[index].checked }
    }, checkboxSelector, f.groups[3].name)
    const before = await checkboxState()
    await click(checkboxSelector, '', before.index)
    const after = await checkboxState()
    await record(['S11'], card, { text: f.groups[3].name, boundary: '.rounded-xl.border-2', clippingBoundary: '.modal-content', requiredControls: [':scope > .flex > .flex-shrink-0:first-child > input[type="checkbox"]'], rule: 'V6-public-authorization-local', evidence: { before, after }, verify: () => {
      assert.equal(after.checked, !before.checked, 'The original public authorization checkbox did not toggle')
      assert.equal(f.requests.length, start, 'Local checkbox change must not submit a business change')
    } })
  })
  const originalNames = f.groups.map(group => group.name)
  try {
    for (const group of f.groups) group.name = 'Short ' + group.id
    await scenario(['T05'], '/admin/users', null, async () => {
      await checkUserGroupPanels(c, 'short', f.groups[0].name, f.groups[3].name)
      await checkNavigation(['T05'], userGroupMenu, { mode: 'menu' })
      const start = f.requests.length
      await click(exclusiveGroupTrigger)
      assert.equal(await evaluate('Boolean(document.querySelector(".user-group-replace-menu"))'), false, 'Clicking the same count did not close its menu')
      await click(exclusiveGroupTrigger)
      await click(userGroupMenu + ' > div:first-child')
      assert.equal(await evaluate('Boolean(document.querySelector(".user-group-replace-menu"))'), false, 'Clicking the menu heading did not close it')
      await click(exclusiveGroupTrigger)
      await click('main input[placeholder="Search by email, username, notes, or API key"]')
      assert.equal(await evaluate('Boolean(document.querySelector(".user-group-replace-menu"))'), false, 'Clicking outside did not close the menu')
      assert.equal(f.requests.length, start, 'Closing or toggling group panels must reuse loaded data')
    }, { width: 1366 })
  } finally { f.groups.forEach((group, index) => { group.name = originalNames[index] }) }
  await scenario(['T05', 'S09', 'T35'], '/admin/users', null, async () => {
    await checkUserGroupPanels(c, 'long', long, f.groups[3].name)
    await checkNavigation(['T05'], userGroupMenu, { mode: 'menu' })
    await click(userGroupMenu + ' .cursor-pointer', long)
    await record(['S09'], dialog + ' label', { text: f.groups[2].name, boundary: 'label', clippingBoundary: '.max-h-64', requiredControls: ['input[type="radio"] + div'] })
    await click(dialog + ' label', f.groups[2].name)
    await record(['T35'], dialog + ' .bg-gray-50', { text: long, boundary: '.bg-gray-50', clippingBoundary: '.modal-content', requiredControls: ['svg.ml-auto'] })
    await record(['T35'], dialog + ' .bg-gray-50', { text: f.groups[2].name, boundary: '.bg-gray-50', clippingBoundary: '.modal-content', requiredControls: ['svg.ml-auto'] })
  }, { width: 1366 })
  await checkTallUserGroupPanels(c, userAction)
  await checkUserGroupTableScroll(c)

  for (const mode of ['create', 'edit']) {
    const ids = mode === 'create' ? ['S17', 'S18', 'S19', 'T03'] : ['S20', 'S21', 'S22', 'T04']
    await scenario(ids, '/admin/groups', async () => {
      if (mode === 'create') await press('Add Group|Create Group|New Group', 'main button')
      else await click('[data-row-id="13"] [data-testid="group-edit"]')
    }, async () => {
      await selectCheck([ids[0]], '#' + mode + '-copy-source', f.groups[3].name)
      await record([ids[3]], dialog + ' .rounded-full', { text: f.groups[3].name, boundary: 'span.rounded-full', clippingBoundary: '.modal-content', requiredControls: [':scope > button', ':scope > button svg'] })
      if (!(await evaluate('!!document.getElementById(' + JSON.stringify(mode + '-fallback') + ')'))) await toggleSection('Claude Code')
      await selectCheck([ids[1]], '#' + mode + '-fallback', f.groups[3].name)
      await toggleSection('Claude Code')
      await selectCheck([ids[2]], '#' + mode + '-invalid-fallback', f.groups[3].name)
    })
  }
  await scenario(['T01'], '/admin/groups', null, () => record(['T01'], cell('name'), { text: long }))
  await scenario(['T02'], '/admin/groups', () => press('Group.*Order|Sort.*Group', 'main button'), () => record(['T02'], '[data-sort-id="11"] .truncate[title]', { text: long, full: false, title: long, boundary: '[data-sort-id="11"]', clippingBoundary: '.modal-content' }))
  await scenario(['S06', 'T26'], '/admin/groups', () => press('Delete', '[data-row-id="13"] button'), async () => {
    await record(['T26'], dialog + ' p', { text: f.groups[2].name })
    await click('[data-testid="deletion-migrate"]')
    await selectCheck(['S06'], '#group-deletion-target', long, 0, { mode: 'list' })
  })
  await scenario(['T24'], '/admin/groups', () => press('Rate|Multiplier', '[data-row-id="13"] button'), () => record(['T24'], dialog + ' .font-medium', { text: f.groups[2].name }))
  await scenario(['T25'], '/admin/groups', () => press('RPM', '[data-row-id="13"] button'), () => record(['T25'], dialog + ' .font-medium', { text: f.groups[2].name }))
  let groupTestRequestStart
  await scenario(['T22', 'T23'], '/admin/groups', async () => {
    groupTestRequestStart = f.requests.length
    await press('Test', '[data-row-id="13"] button')
  }, async () => {
    await record(['T22'], dialog + ' p', { text: f.groups[2].name })
    const requests = () => f.requests.slice(groupTestRequestStart).filter(row => /^\/admin\/groups\/13\/test(?:-models)?$/.test(row.path))
    assert.deepEqual(requests().map(row => [row.method, row.path]), [['GET', '/admin/groups/13/test-models']], 'Opening must only read the original directory; never start a paid test')
    await record(['T22'], '[data-testid="group-test-start"]', { full: false, rule: 'V6-original-test-ready', verify: () => assert.equal(requests().length, 1) })
    await click('[data-testid="group-test-start"]')
    await click('[data-testid="group-test-model"] summary')
    await record(['T23'], '[data-testid="group-test-attempt"] p.break-all', { text: f.groups[2].name, evidence: requests(), verify: () => {
      assert.deepEqual(requests().map(row => [row.method, row.path]), [['GET', '/admin/groups/13/test-models'], ['POST', '/admin/groups/13/test']], 'One explicit selected model must use one original test POST')
      assert.deepEqual(requests()[1].body, { model: 'fixture-model', protocol: 'messages' }, 'The test POST must contain only the original model and protocol')
    } })
  })

  await scenario(['S30'], '/admin/subscriptions', null, () => selectCheck(['S30'], 'main .select-trigger-group', f.groups[1].name))
  await scenario(['B04'], '/admin/subscriptions', null, () => record(['B04'], cell('group') + ' .group-badge', { text: f.groups[1].name }))
  await scenario(['S31'], '/admin/subscriptions', () => press('Assign Subscription', 'main button'), () => selectCheck(['S31'], dialog + ' .select-trigger-group', f.groups[1].name))
  await scenario(['T36'], '/admin/subscriptions', async () => { await click('[data-test="select-row"]'); await click('[data-test="bulk-extend"]') }, () => record(['T36'], dialog + ' li', { text: f.groups[1].name }))
  await scenario(['S23'], '/admin/redeem', async () => { await press('Generate|Create', 'main .btn-primary'); await choose(redeemDialog + ' .select-trigger', 'Subscription') }, () => selectCheck(['S23'], redeemDialog + ' .select-trigger-group', f.groups[1].name))
  await scenario(['T06', 'S24'], '/admin/redeem', async () => {
    await record(['T06'], cell('value'), { text: f.groups[1].name })
    await click('[data-test="select-code"]'); await press('Batch Update|Bulk Edit', 'main button')
    await press('Group', redeemDialog + ' label')
  }, () => selectCheck(['S24'], redeemDialog + ' .select-trigger-group', f.groups[1].name))

  await scenario(['S29'], '/admin/settings', null, () =>
    selectCheck(['S29'], '[data-testid="quick-import-image-group"] .select-trigger', long))
  for (const width of [1366, 390]) {
    await scenario(['S44'], '/admin/settings', null, async () => {
      const rows = '[data-testid="quick-import-gpt-groups"]'
      const picker = '[data-testid="quick-import-gpt-add"] .select-trigger'
      const selected = () => evaluate(`Array.from(document.querySelectorAll('${rows} > li'), row => row.dataset.testid)`)
      const added = f.groups[2]
      await click(picker)
      const optionNames = await evaluate('Array.from(document.querySelectorAll(".select-dropdown-portal [role=option]:not(.select-option-group)"), option => option.textContent.trim())')
      assert(!optionNames.includes(long) && !optionNames.includes(f.groups[1].name), 'Image and already selected groups must be excluded')
      await input('.select-dropdown-portal input[type="text"]', added.name)
      await record(['S44'], '[role="option"]:not(.select-option-group)', { text: added.name, boundary: '[role="option"]', clippingBoundary: '.select-dropdown-portal[role="listbox"]', rule: 'V3-canvas-add' })
      await click('[role="option"]:not(.select-option-group)', added.name)
      assert.deepEqual(await selected(), ['gpt-selected-12', 'gpt-selected-13'])
      await click('[data-testid="gpt-move-up-13"]')
      assert.deepEqual(await selected(), ['gpt-selected-13', 'gpt-selected-12'])
      const row = '[data-testid="gpt-selected-12"]'
      await record(['S44'], row, { text: f.groups[1].name, boundary: row, clippingBoundary: rows,
        requiredControls: ['[data-testid="gpt-move-up-12"]', '[data-testid="gpt-move-down-12"]', '[data-testid="gpt-remove-12"]'], rule: 'V4-canvas-ordered-row' })
      await click('[data-testid="gpt-move-down-13"]')
      assert.deepEqual(await selected(), ['gpt-selected-12', 'gpt-selected-13'])
      await click('[data-testid="gpt-remove-13"]')
      assert.deepEqual(await selected(), ['gpt-selected-12'])
    }, { width })
  }
  await scenario(['S27', 'S28'], '/admin/settings', () => press('User', '[role="tab"]'), async () => {
    await selectCheck(['S27'], '.default-sub-group-select .select-trigger', f.groups[1].name)
    await selectCheck(['S28'], '[data-testid="auth-source-email-panel"] .default-sub-group-select .select-trigger', f.groups[1].name)
  })
  await scenario(['S07'], '/admin/settings?tab=security', async () => { await click('[data-test="create"]'); await click('[data-test="add-rule"]') }, () => nativeCheck(['S07'], 'select[data-test="groups-0"]', long, 11))
  await scenario(['B05'], '/admin/orders/plans', null, () => record(['B05'], 'main .group-badge', { text: f.groups[1].name }))
  await scenario(['S37', 'B06'], '/admin/orders/plans', () => press('Create|Add', 'main .btn-primary'), async () => {
    await selectCheck(['S37'], dialog + ' .select-trigger-group', f.groups[1].name)
    await choose(dialog + ' .select-trigger-group', f.groups[1].name)
    await record(['B06'], dialog + ' .group-badge', { text: f.groups[1].name })
  })

  await scenario(['S16', 'S45'], '/admin/channels/pricing', async () => { await press('Edit', 'main button'); await press('OpenAI', dialog + ' .channel-tab') }, async () => {
    await record(['S16'], dialog + ' label', { text: f.groups[1].name, boundary: 'label', clippingBoundary: '.modal-content', requiredControls: ['input[type="checkbox"]'] })
    await record(['S45'], dialog + ' label', { text: f.groups[0].name, index: 1, boundary: 'label', clippingBoundary: '.modal-content', requiredControls: ['input[type="checkbox"]'] })
  })
  await scenario(['S05'], '/admin/announcements', async () => {
    await press('Create|Add', 'main .btn-primary'); await click('input[name="announcement-targeting-mode"][value="custom"]')
    await press('OR', dialog + ' button'); await press('condition', dialog + ' button')
    // Custom mode creates an existing subscription condition; no unrelated status Select.
    await record(['S05'], dialog + ' .rounded-2xl .select-trigger', { text: 'Subscription', full: false, rule: 'V6-original-condition' })
  }, () => groupList(['S05'], f.groups[1].name))
  await scenario(['S14'], '/admin/channels/monitor', () => press('V2|Configuration|Settings', '[role="tab"],main button'), () => record(['S14'], 'main label', { text: long, boundary: 'label', clippingBoundary: '.card', requiredControls: ['input[type="checkbox"]'] }))

  await scenario(['S25'], '/admin/risk-control', null, () => selectCheck(['S25'], 'main .select-trigger-group'))
  await scenario(['T07', 'T08'], '/admin/risk-control', null, async () => {
    await record(['T07'], 'td', { text: long })
    await press('Input|Detail|View', 'tbody button')
    await record(['T08'], dialog + ' span', { text: long })
  })
  await scenario(['S26'], '/admin/risk-control', async () => { await press('Settings', 'main .btn-primary'); await press('Scope', dialog + ' button') }, () => record(['S26'], dialog + ' button', { text: long, boundary: 'button', clippingBoundary: '.modal-content', requiredControls: [':scope > span.rounded-full'] }))
  await scenario(['S15'], '/admin/prompt-audit', () => click('[data-test="tab-config"]'), () => record(['S15'], 'main label', { text: long, boundary: 'label', clippingBoundary: '[aria-labelledby="prompt-policy-title"]', requiredControls: ['input[type="checkbox"]'] }))
  await scenario(['T20', 'T21'], '/admin/prompt-audit', () => click('[data-test="tab-events"]'), async () => {
    await record(['T20'], 'td', { text: long })
    await press('Detail|View', 'tbody button')
    await record(['T21'], dialog + ' dd', { text: long })
  })

  await scenario(['S08', 'T11', 'T12', 'T34'], '/admin/usage', null, async () => {
    await record(['T11'], 'td[title]', { text: long, full: false, title: long })
    await record(['T12'], '[data-row-id="101"] ' + cell('group'), { text: long })
    await click('.group-filter button.input')
    await record(['S08'], pickerPanel, { text: long, full: false, rule: 'V5-usage-picker' })
    await record(['S08'], pickerPanel + ' button:has(.groupOptionItemBadge)', { text: long, boundary: 'button', clippingBoundary: pickerPanel, requiredControls: [optionRate, optionPeak], rule: 'V3' })
    await click(pickerPanel + ' button', f.groups[0].name)
    await record(['S08'], '.group-filter button.input', { full: false, height: 42 })
    await record(['T34'], 'main button.rounded-full', { text: long, verify: measurements => assert(measurements.visibleRanges.some(piece => piece.text.includes('×')), 'The original clear symbol is missing or hidden') })
  })
  await scenario(['S08'], '/admin/usage', () => press('Cleanup|Clean Up', 'main button'), () => record(['S08'], dialog + ' .group-filter button.input', { full: false, height: 42 }))
  await scenario(['T13'], '/admin/usage', () => press('Running|In Progress', 'main button'), () => record(['T13'], cell('group_name') + ' button', { text: long }))
  await scenario(['T09', 'T10'], '/admin/dashboard', () => click('[data-testid="pricing-anomalies"] button'), async () => {
    await record(['T09'], '[data-testid="pricing-anomaly-row"] td', { text: long })
    await record(['T10'], '[data-testid="group-cache-rate"] [data-group-id="11"] .group-cache-name', { text: long, title: long })
  })

  await scenario(['S35', 'S36', 'T17', 'T18', 'T14', 'T15', 'T16'], '/admin/ops', null, async () => {
    await pickerCheck(['S35'], 'button.input')
    await pickerCheck(['S36'], '#ops-error-group')
    await record(['T17'], cell('group'), { text: long })
    await press('Detail|View', '[data-row-id="101"] button'); await record(['T18'], dialog + ' .rounded-xl.bg-gray-50 > .mt-1.text-sm.font-medium', { text: long })
    await press('Close', dialog + ' button')
    await record(['T14'], 'div:has(> [data-testid="throughput-chart-header"]) > .custom-scrollbar button span.truncate', { text: long, full: false })
    // T15 is the original unscoped group view; T16 below selects a group for its account view.
    await click('button.input')
    await click(pickerPanel + ' button:not(:has(.groupOptionItemBadge))', 'All')
    await record(['S35'], 'button.input', { text: 'All', height: 42, full: false, rule: 'V6-original-all-scope' })
    await press('All', '.rounded-3xl:has(> .border-b) .select-trigger'); await click('[role="option"]', 'OpenAI')
    await press('Platform', 'button[aria-pressed]')
    await record(['T15'], '.rounded-3xl:has(> .mb-3 button[aria-pressed]) .custom-scrollbar div[title]', { text: long, full: false, title: long, boundary: '.mb-2.flex.items-center.justify-between', clippingBoundary: '.custom-scrollbar', requiredControls: ['span.font-mono', 'button'] })
    await click('button.input'); await click(pickerPanel + ' button', f.groups[0].name)
    await record(['T16'], '.rounded-3xl:has(> .mb-3 button[aria-pressed]) .custom-scrollbar .min-w-0 > div.mt-0\\.5', { text: long, boundary: '[class~="mb-1.5"].flex.items-center.justify-between', clippingBoundary: '.custom-scrollbar', requiredControls: ['span.font-mono', 'button'] })
  })
  await scenario(['S34'], '/admin/ops', async () => { await press('Alert Rules', 'main button'); await press('Add Rule|Create Rule|New Rule', dialog + ' button') }, () => pickerCheck(['S34'], dialog + ' button.input'))

  await scenario(['S41'], '/usage', null, () => selectCheck(['S41'], 'main .select-trigger-group'), { role: 'user' })
  await scenario(['T11', 'T12', 'T32'], '/usage', null, async () => {
    await record(['T11'], 'td[title]', { text: long, full: false, title: long })
    await record(['T12'], '[data-row-id="101"] ' + cell('group'), { text: long })
    await press('Error', 'button.tab'); await record(['T32'], cell('group'), { text: long })
  }, { role: 'user' })
  for (const width of [1366, 390]) {
    const ids = width === 1366 ? ['B07', 'B08'] : ['B09', 'B10']
    await scenario(ids, '/available-channels', null, async () => {
      await record([ids[0]], 'main .group-badge', { text: f.groups[0].name })
      await record([ids[1]], 'main .group-badge', { text: f.groups[1].name })
    }, { role: 'user', width })
  }
  for (const role of ['public', 'user']) await scenario(['S46', 'B11'], '/model-plaza', null, async () => {
    const visibleGroup = role === 'public' ? f.groups[3] : f.groups[0]
    await record(['S46'], 'main button', { text: visibleGroup.name })
    await record(['B11'], 'main .group-badge', { text: visibleGroup.name })
  }, { role })
  await scenario(['T27'], '/subscriptions', null, () => record(['T27'], 'main h3', { text: f.groups[1].name }), { role: 'user', width: 390 })
  await scenario(['T28'], '/purchase?tab=subscription', null, () => record(['T28'], 'main span', { text: f.groups[1].name, boundary: '.min-w-0' }), { role: 'user' })
  const namesBeforeSubscriptionComparison = f.groups.map(group => group.name)
  try {
    f.groups.forEach(group => { group.name = 'Short ' + group.id })
    for (const role of ['admin', 'user']) await scenario(['T30'], role === 'admin' ? '/admin/groups' : '/keys', () => click('.header-subscription button'), async () => {
      await record(['T30'], '.header-subscription .absolute', { text: f.groups[1].name, rule: 'V5-subscription-short' })
      await checkNavigation(['T30'], '.header-subscription .absolute', { mode: 'header' })
    }, { role, width: 390 })
  } finally { f.groups.forEach((group, index) => { group.name = namesBeforeSubscriptionComparison[index] }) }
  for (const role of ['admin', 'user']) await scenario(['T30'], role === 'admin' ? '/admin/groups' : '/keys', () => click('.header-subscription button'), async () => {
    await record(['T30'], '.header-subscription .absolute', { text: f.groups[1].name, rule: 'V5-subscription-long' })
    await checkNavigation(['T30'], '.header-subscription .absolute', { mode: 'header' })
  }, { role, width: 390 })
  await scenario(['T29'], '/redeem', async () => { await input('main input', 'SYNTHETIC-ONLY'); await click('main button[type="submit"]') }, () => record(['T29'], 'main span', { text: f.groups[1].name }), { role: 'user' })
  await scenario(['S38', 'T38'], '/monitor', null, async () => {
    const trigger = '.filter-menu button[aria-label="Group"]'
    const initialLabel = await evaluate('document.querySelector(' + JSON.stringify(trigger) + ').textContent.trim()')
    await record(['S38'], '.filter-menu button[aria-label="Group"]', { height: 32, full: false, rule: 'V2-compact32' })
    await press('Group', '.filter-menu button')
    await record(['S38'], '.filter-dropdown', { text: long, full: false, rule: 'V5-v2-panel' })
    await record(['S38'], '[role="option"]', { text: long, boundary: 'button', clippingBoundary: '.filter-dropdown', requiredControls: ['.checkbox'], rule: 'V3' })
    await click('[role="option"]', long)
    await record(['S38'], '[role="option"][aria-selected="true"]', { text: long, boundary: 'button', clippingBoundary: '.filter-dropdown', requiredControls: ['.checkbox svg'], rule: 'V6-v2-selected' })
    await press('Group', '.filter-menu button')
    await record(['S38'], trigger, { text: long, height: 32, full: false, rule: 'V2-compact32-selected' })
    await press('Group', '.filter-menu button')
    await click('.filter-dropdown > button.select-option-group')
    await press('Group', '.filter-menu button')
    await record(['S38'], trigger, { text: initialLabel, height: 32, full: false, rule: 'V6-v2-cleared' })
    await record(['T38'], '.dimension-cell', { text: long, full: false, title: long })
  }, { role: 'user' })
  f.settings.channel_monitor_mode = 'v1'
  await scenario(['T31'], '/monitor', null, () => record(['T31'], 'main span', { text: long, boundary: 'button', clippingBoundary: 'main', requiredControls: ['.font-mono', ':scope > div.flex.items-start > span:last-child'] }), { role: 'user' })
  f.settings.channel_monitor_mode = 'v2'
  await scenario(['B12'], '/admin/channels/monitor', async () => {
    await press('V1', '[role="tab"]')
    await press('Add|Create', 'main .btn-primary'); await press('OpenAI', dialog + ' button'); await press('Use my key', dialog + ' button')
  }, () => record(['B12'], dialog + ' .group-badge', { text: long }))
  await scenario(['T33'], '/batch-image', () => press('Create.*job', 'main .btn-primary'), () => nativeCheck(['T33'], dialog + ' select', f.groups[4].name, 24), { role: 'user' })
  await scenario(['T19', 'S13', 'T39'], '/admin/video-tasks', null, async () => {
    await record(['T19'], cell('group_id'), { text: long })
    await click('[data-testid="video-models-tab"]')
    await nativeCheck(['S13'], '[data-testid="video-catalog-group"]', f.groups[1].name, 12)
    await press('Manage|Edit', '[data-testid="video-specs-table"] button')
    await press('Spec|Specification', dialog + ' [role="tab"]')
    await record(['T39'], dialog + ' p', { text: long })
  })
  await scenario(['S13'], '/my-videos', () => click('[data-testid="video-models-tab"]'), () => nativeCheck(['S13'], '[data-testid="video-catalog-group"]', f.groups[1].name, 12), { role: 'user' })

  await scenario(['S40'], '/keys', () => click('[data-tour="key-edit"]'), () => selectCheck(['S40'], '#key-form-group', long, 0, { requireScroll: true }), { role: 'user', width: 320, locale: 'zh', theme: 'dark' })

  await scenario(['S04'], '/admin/accounts', null, () => pickerCheck(['S04'], '.account-filters button.input', 36, { requireScroll: true }), { width: 768, height: 480 })
  await scenario(['S42'], '/keys', () => click('[data-tour="key-group"]'), async () => {
    await record(['S42'], '[data-tour="key-group-dropdown"]', { text: long, full: false, rule: 'V5-key-short-viewport' })
    await checkNavigation(['S42'], '[data-tour="key-group-dropdown"]', { requireScroll: true })
  }, { role: 'user', width: 768, height: 480 })

  // A small additional matrix checks the shared rules without multiplying all 97 entries.
  for (const options of [
    { width: 320, locale: 'zh', theme: 'light' },
    { width: 768, locale: 'en', theme: 'dark' },
  ]) await scenario(['S04'], '/admin/accounts', null, async () => {
    const geometry = await call(accountFilterGeometry)
    await record(['S04'], '.account-filters button.input', { text: f.groups[0].name, requiredControls: ['.group-badge__name', '.group-badge__rate'], full: false, height: 36, rule: 'V1-responsive', evidence: geometry, verify: () => assertAccountFilterGeometry(geometry) })
  }, options)
  await scenario(['S42'], '/keys', null, () => assertOriginalKeyUpdate(c), { role: 'user' })
}

async function assertOriginalKeyUpdate(c) {
  const { fixture: f, navigate, click, input, evaluate, record, setExpectedFailure } = c
  const trigger = '[data-row-id="23"] [data-tour="key-group"]'
  const popup = '[data-tour="key-group-dropdown"]'
  const count = (start, method, path) => f.requests.slice(start).filter(request => request.method === method && request.path === path).length
  async function select(group, category) {
    const start = f.requests.length
    await click(trigger)
    await click(popup + ' button[aria-pressed]', category)
    await input(popup + ' input', group.name)
    assert.equal(f.requests.length, start, 'Opening, switching category and searching must reuse loaded group data')
    await click('[data-tour="key-group-option"]', group.name)
    return start
  }
  async function recordUpdate(rule, expectedGroup, start, reloads, failedFeedback) {
    if (reloads) for (let attempt = 0; attempt < 100; attempt++) {
      if (count(start, 'POST', '/usage/dashboard/api-keys-usage') >= reloads) break
      await pause(20)
    }
    const requests = f.requests.slice(start)
    await record(['S42'], trigger, { text: expectedGroup.name, full: false, rule, evidence: { groupId: f.key.group_id, requests, failedFeedback }, verify: () => {
      assert.equal(f.key.group_id, expectedGroup.id, 'Original saved group differs')
      assert.equal(count(start, 'PUT', '/keys/23'), 1, 'One selection must produce one original update')
      assert.equal(count(start, 'GET', '/keys'), reloads, 'Original list reload count differs')
      assert.equal(count(start, 'POST', '/usage/dashboard/api-keys-usage'), reloads, 'Original usage batch read count differs')
      assert.equal(requests.length, 1 + reloads * 2, 'Selection added an unexpected business request')
      if (failedFeedback != null) assert(failedFeedback, 'Failed save must show the original error feedback')
    } })
  }
  f.allowKeyUpdate = true
  try {
    await navigate('/keys', { role: 'user' })
    let start = await select(f.groups[4], 'Gemini')
    await recordUpdate('V6-selected', f.groups[4], start, 1)
    await navigate('/keys', { role: 'user' })
    await record(['S42'], trigger, { text: f.groups[4].name, full: false, rule: 'V6-reloaded' })
    setExpectedFailure({ method: 'PUT', path: '/keys/23', status: 500, console: null })
    start = await select(f.groups[0], 'OpenAI')
    await pause(300)
    const failedFeedback = await evaluate('document.body.textContent.includes("Failed to change group")')
    await recordUpdate('V6-failed-save-retains-value', f.groups[4], start, 0, failedFeedback)
    setExpectedFailure(null)
    start = await select(f.groups[0], 'OpenAI')
    await recordUpdate('V6-retry', f.groups[0], start, 1)
    await navigate('/keys', { role: 'user' })
    await record(['S42'], trigger, { text: f.groups[0].name, full: false, rule: 'V6-retry-reloaded' })
  } finally {
    setExpectedFailure(null)
    f.allowKeyUpdate = false
  }
}

if (process.argv[1] && import.meta.url === pathToFileURL(resolve(process.argv[1])).href) {
  runGroupPickerChecks().catch(error => { console.error(error); process.exitCode = 1 })
}

async function checkUserUsage(context, options) {
  const { fixture, scenario, click, key, evaluate, record } = context
  const originalEmail = fixture.user.email
  const trigger = 'main [class~="group/usage"] button'
  const panel = 'main [class~="group/usage"] > div:last-child'
  // The official wrapping fix targets mobile cards. Keep this fixture separate
  // from the ordinary usage interaction so a desktop table's long cell does
  // not hide the detail button behind its existing sticky action column.
  if (options.width < 768) {
    fixture.user.email = 'verylongunbrokensyntheticemail'.repeat(7) + '@example.invalid'
    try {
      await scenario(['A1'], '/admin/users', null, async () => {
        const geometry = await evaluate(`(()=>{
          const el=document.querySelector('main [data-field="email"]');
          if(!el)throw new Error('Mobile email field missing');
          return {text:el.textContent,width:el.clientWidth,scrollWidth:el.scrollWidth,viewport:innerWidth,pageWidth:document.documentElement.scrollWidth}
        })()`)
        assert(geometry.text.includes(fixture.user.email), 'Long email was lost')
        assert(geometry.scrollWidth <= geometry.width + 1, 'Long email leaves its mobile field')
        assert(geometry.pageWidth <= geometry.viewport + 1, 'Long email made the page overflow')
        await record(['A1'], 'main [data-field="email"]', { full: false, rule: 'A1-mobile-email', evidence: geometry })
      }, options)
    } finally { fixture.user.email = originalEmail }
  }
  await scenario(['A1'], '/admin/users', null, async () => {
    // Scroll the original page/table before tapping; the official tooltip is
    // positioned next to its trigger and does not reposition at viewport edges.
    await evaluate(`(async()=>{
      const end=Date.now()+15000;
      while(!document.querySelector('${trigger}')){
        if(Date.now()>end)throw new Error('Usage trigger missing');
        await new Promise(resolve=>setTimeout(resolve,50));
      }
      document.querySelector('${trigger}').scrollIntoView({block:'center',inline:'center',behavior:'instant'});
      await new Promise(resolve=>requestAnimationFrame(()=>requestAnimationFrame(resolve)));
    })()`)
    await click(trigger)
    assert(await evaluate(`!!document.querySelector('${trigger}[aria-expanded="true"]')`), 'Usage details did not open after tapping')
    const geometry = await evaluate(`(()=>{
      const el=[...document.querySelectorAll('${panel}')].find(e=>e.getClientRects().length && getComputedStyle(e).display!=='none');
      if(!el)throw new Error('Usage panel missing');
      const r=el.getBoundingClientRect();return {left:r.left,right:r.right,top:r.top,bottom:r.bottom,width:r.width,viewport:innerWidth,viewportHeight:innerHeight,pageWidth:document.documentElement.scrollWidth,text:el.textContent}
    })()`)
    assert(geometry.text.includes('OpenAI'), 'Usage fixture did not reach platform details')
    assert(geometry.pageWidth <= geometry.viewport + 1, 'Usage details made the page overflow')
    assert(geometry.left >= -1 && geometry.right <= geometry.viewport + 1 && geometry.top >= -1 && geometry.bottom <= geometry.viewportHeight + 1, 'Usage panel leaves viewport after scrolling')
    if (geometry.viewport < 768) {
      await record(['A1'], panel, { full: false, rule: 'V5-usage-details', evidence: geometry })
    } else {
      // Official desktop table styles can leave the header text a few pixels
      // beyond the tooltip box. Check its controls/content without inventing
      // a new desktop wrapping requirement; mobile bounds remain asserted.
      await record(['A1'], trigger, { full: false, rule: 'A1-desktop-usage-controls', evidence: geometry })
    }
    await key('Escape', 'Escape', 27)
    assert(!await evaluate(`!!document.querySelector('${trigger}[aria-expanded="true"]')`), 'Escape did not close usage details')
    if (geometry.viewport < 768) assert(await evaluate(`getComputedStyle(document.querySelector('${panel}')).display === 'none'`), 'Touch details remained visible after Escape')
    await click(trigger)
    await click('main input')
    assert(!await evaluate(`!!document.querySelector('${trigger}[aria-expanded="true"]')`), 'Blur did not close usage details')
    if (geometry.viewport < 768) assert(await evaluate(`getComputedStyle(document.querySelector('${panel}')).display === 'none'`), 'Touch details remained visible after blur')
  }, { ...options, userUsage: true })
}

// Fourth official batch: exercise the existing import button and dialog in the
// real built page. Intercept the custom protocol; no external application runs.
async function checkCodexCCSwitchImport({ fixture, scenario, click, evaluate, record }) {
  const originalGroup = fixture.key.group
  const originalGroupID = fixture.key.group_id
  fixture.key.group = fixture.groups.find(group => group.platform === 'openai')
  fixture.key.group_id = fixture.key.group.id
  try {
    await scenario(['B4-CCSwitch'], '/keys', null, async () => {
      await evaluate('window.__ccSwitchImports=[];window.open=(url)=>{window.__ccSwitchImports.push(url);return null}')
      const trigger = 'button[title="Import to CC Switch in one click"]'
      await click(trigger)
      assert(await evaluate('document.body.textContent.includes("Select Codex Transport")'), 'Codex transport choice was not shown')
      await click('[role="dialog"] button', 'Cancel')
      assert.equal(await evaluate('window.__ccSwitchImports.length'), 0, 'Cancel must not import')
      const evidence = []
      for (const [label, enabled] of [['Codex CLI (HTTP)', false], ['Codex CLI (WebSocket)', true]]) {
        await click(trigger)
        await click('[role="dialog"] button', label)
        const result = await evaluate(`(()=>{const url=new URL(window.__ccSwitchImports.at(-1));const config=JSON.parse(atob(url.searchParams.get('config'))).config;return {app:url.searchParams.get('app'),config}})()`)
        assert.equal(result.app, 'codex')
        const provider = result.config.split('[model_providers.sub2api]')[1]
        assert(provider?.includes('supports_websockets = ' + enabled), 'Transport must be a provider option')
        assert(provider?.includes('experimental_bearer_token = "fixture-only-placeholder-key"'), 'Original API-key authentication must remain')
        assert(!result.config.includes('[features]'), 'Import must not write global feature flags')
        evidence.push({ transport: label, supportsWebSockets: enabled, authPreserved: true })
      }
      assert.equal(await evaluate('window.__ccSwitchImports.length'), 2, 'Exactly one import per selection')
      await record(['B4-CCSwitch'], trigger, { full: false, rule: 'V10-real-import', evidence })
    }, { role: 'user', locale: 'en', width: 1366 })
  } finally {
    fixture.key.group = originalGroup
    fixture.key.group_id = originalGroupID
  }
}
