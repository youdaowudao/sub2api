import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import { it, expect, vi } from 'vitest'
import ConnectHint from '../components/ConnectHint.vue'

const copy = vi.hoisted(() => vi.fn())
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copyToClipboard: copy }) }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ cachedPublicSettings: {} }) }))
vi.mock('../components/QqGroupDialog.vue', () => ({ default: { template: '<div/>' } }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (name: string) => name }) }))

it('offers recovery immediately and closes after five seconds without taking focus', async () => {
  vi.useFakeTimers()
  const view = mount(ConnectHint)
  try {
    view.vm.open('')
    await nextTick()
    expect(document.querySelector('dialog, [role="dialog"]')).toBeNull()
    let hint = document.querySelector('[data-testid="connect-hint"]')!
    expect(hint.textContent).toContain('5s')
    expect(hint.textContent).toContain(window.location.origin)
    expect(hint.textContent).not.toContain('dashboard.autoConnect.retryOpen')
    const other = mount(ConnectHint)
    other.vm.open('')
    await nextTick()
    expect(document.querySelectorAll('[data-testid="connect-hint"]')).toHaveLength(1)
    other.unmount()
    view.vm.open('')
    await nextTick()
    hint = document.querySelector('[data-testid="connect-hint"]')!
    const button = hint.querySelector<HTMLButtonElement>('[data-testid="copy-site-address"]')!
    button.click()
    expect(copy).toHaveBeenCalledWith(window.location.origin, expect.any(String))
    vi.advanceTimersByTime(4000)
    await nextTick()
    expect(hint.textContent).toContain('1s')
    vi.advanceTimersByTime(1000)
    await nextTick()
    expect(document.querySelector('[data-testid="connect-hint"]')).toBeNull()
  } finally {
    view.unmount()
    vi.useRealTimers()
  }
})
