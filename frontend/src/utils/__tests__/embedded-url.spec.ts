// @vitest-environment-options {"url":"https://app.example.com/user/purchase"}
import { afterEach, describe, expect, it, vi } from 'vitest'
import { buildEmbeddedUrl, detectTheme } from '../embedded-url'

describe('embedded-url', () => {
  afterEach(() => {
    vi.unstubAllGlobals()
    document.documentElement.classList.remove('dark')
    vi.restoreAllMocks()
  })

  it('adds embedded query parameters including locale and source context', () => {
    const result = buildEmbeddedUrl(
      'https://pay.example.com/checkout?plan=pro',
      42,
      'token-123',
      'dark',
      'zh-CN',
    )

    const url = new URL(result)
    expect(url.searchParams.get('plan')).toBe('pro')
    expect(url.searchParams.get('user_id')).toBe('42')
    expect(url.searchParams.get('token')).toBe('token-123')
    expect(url.searchParams.get('theme')).toBe('dark')
    expect(url.searchParams.get('lang')).toBe('zh-CN')
    expect(url.searchParams.get('ui_mode')).toBe('embedded')
    expect(url.searchParams.get('src_host')).toBe('https://app.example.com')
    expect(url.searchParams.get('src_url')).toBe('https://app.example.com/user/purchase')
  })

  it('omits optional params when they are empty', () => {
    const result = buildEmbeddedUrl('https://pay.example.com/checkout', undefined, '', 'light')

    const url = new URL(result)
    expect(url.searchParams.get('theme')).toBe('light')
    expect(url.searchParams.get('ui_mode')).toBe('embedded')
    expect(url.searchParams.has('user_id')).toBe(false)
    expect(url.searchParams.has('token')).toBe(false)
    expect(url.searchParams.has('lang')).toBe(false)
  })

  it.each([
    ['https://app.example.com', 'https://app.example.com/guide'],
    ['https://a.co.uk', 'https://docs.shop.a.co.uk/guide'],
    ['https://www.例子.com', 'https://docs.例子.com/guide'],
  ])('keeps login parameters from %s to %s', (source, target) => {
    vi.stubGlobal('window', { location: new URL(source) })
    const url = new URL(buildEmbeddedUrl(target, 42, 'test-token'))
    expect(url.searchParams.get('token')).toBe('test-token')
    expect(url.searchParams.get('user_id')).toBe('42')
  })

  it.each([
    ['https://www.a.co.uk', 'https://shop.b.co.uk/guide'],
    ['https://app.example.com', 'https://example.com.other.net/guide'],
    ['https://a.github.io', 'https://b.github.io/guide'],
    ['https://127.0.0.1', 'https://127.1.0.1/guide'],
  ])('uses only the public address from %s to %s', (source, target) => {
    vi.stubGlobal('window', { location: new URL(source + '/custom/docs?private=sample#section') })
    expect(buildEmbeddedUrl(target, 42, 'test-token', 'dark', 'zh-CN')).toBe(target)
  })

  it('removes copied login and source parameters while preserving the public query and anchor', () => {
    const target = 'https://shop.example.net/guide?token=old&%74oken=second&user_id=7&src_host=old&src_url=old&plan=pro#section'
    expect(buildEmbeddedUrl(target, 42, 'test-token')).toBe('https://shop.example.net/guide?plan=pro#section')
  })

  it('does not attach credentials when no browser origin is available', () => {
    vi.stubGlobal('window', undefined)
    const target = 'https://shop.example.net/guide'
    expect(buildEmbeddedUrl(target, 42, 'test-token')).toBe(target)
  })

  it('returns original string for invalid url input', () => {
    expect(buildEmbeddedUrl('not a url', 1, 'token')).toBe('not a url')
  })

  it('detects dark mode from document root class', () => {
    document.documentElement.classList.add('dark')
    expect(detectTheme()).toBe('dark')
  })
})
