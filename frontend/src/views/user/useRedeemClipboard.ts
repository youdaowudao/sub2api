import { onBeforeUnmount, onMounted, ref, type Ref } from 'vue'

// Both bulk generation (32 hex digits) and grouped service codes exist.
// Custom codes may be pasted manually without these pattern restrictions.
function copiedRedeemCode(text: string) {
  const codes = text.match(/(?<![\w-])(?:[\da-f]{8}(?:-[\da-f]{8}){3}|[\da-f]{32})(?![\w-])/gi)
  if (!codes) return ''
  return codes.every(code => code === codes[0]) ? codes[0] : null
}

export function useRedeemClipboard(code: Ref<string>, busy: Ref<boolean>, seen: (value: string) => boolean) {
  const enabled = ref(false)
  const canWatch = ref(false)
  const notice = ref('')
  const pulse = ref(false)
  const clipboard = navigator.clipboard
  let last = ''
  let request = 0
  let disposed = false
  let timer: ReturnType<typeof setTimeout> | undefined

  function showFill() {
    notice.value = 'autoFilled'
    pulse.value = true
    clearTimeout(timer)
    timer = setTimeout(() => { pulse.value = false }, 850)
  }

  function pasted(event: ClipboardEvent) {
    const text = event.clipboardData?.getData('text/plain')
    if (!text || busy.value) return
    const match = copiedRedeemCode(text)
    if (match === null || (!match && /[\r\n]/.test(text.trim()))) {
      event.preventDefault()
      notice.value = 'multiple'
    } else if (match && !code.value) {
      event.preventDefault()
      code.value = last = match
      showFill()
    } else {
      notice.value = ''
    }
  }

  async function read(explicit: boolean) {
    if (busy.value || code.value || disposed) return
    const id = ++request
    try {
      const raw = await clipboard.readText()
      if (id !== request || disposed || code.value || busy.value) return
      if (!explicit && (document.hidden || !document.hasFocus())) return
      const match = copiedRedeemCode(raw)
      if (match === null || (!match && /[\r\n]/.test(raw.trim()))) {
        notice.value = 'multiple'
        return
      }
      const candidate = explicit ? match || raw.trim() : match
      if (!candidate || (!explicit && (candidate === last || seen(candidate)))) return
      code.value = last = candidate
      showFill()
    } catch {
      if (id === request && !disposed) {
        if (!explicit) stop()
        notice.value = 'manualPaste'
      }
    }
  }

  function changed() {
    if (enabled.value && !document.hidden && document.hasFocus()) void read(false)
  }

  function stop() {
    request++
    enabled.value = false
    notice.value = ''
    clipboard?.removeEventListener?.('clipboardchange', changed)
    window.removeEventListener('focus', changed)
    document.removeEventListener('visibilitychange', changed)
  }

  // Opt in per visit. Never prefill the previous clipboard or poll in the background.
  async function toggle() {
    if (enabled.value) return stop()
    const id = ++request
    try {
      const initial = await clipboard.readText()
      if (disposed || id !== request) return
      last = copiedRedeemCode(initial) || ''
      notice.value = ''
      enabled.value = true
      clipboard.addEventListener?.('clipboardchange', changed)
      window.addEventListener('focus', changed)
      document.addEventListener('visibilitychange', changed)
    } catch {
      if (!disposed && id === request) notice.value = 'manualPaste'
    }
  }

  onMounted(async () => {
    if (!clipboard?.readText || !navigator.permissions?.query) return
    try {
      const permission = await navigator.permissions.query({ name: 'clipboard-read' as PermissionName })
      if (!disposed) canWatch.value = permission.state !== 'denied'
    } catch {
      // Safari and Firefox can still paste on a user gesture.
    }
  })
  onBeforeUnmount(() => {
    disposed = true
    stop()
    clearTimeout(timer)
  })

  return { enabled, canWatch, notice, pulse, toggle, changed, pasted, paste: () => read(true) }
}
