import type { CustomMenuItem } from '@/types'

export const CANVAS_URL = 'https://canvas.usegoodai.com/'
export const CANVAS_ORIGIN = new URL(CANVAS_URL).origin
export const CANVAS_IMPORT_PATH = '/canvas/import'
export const CANVAS_BRIDGE_PATH = '/canvas/bridge'
export const CANVAS_IMPORT_ORIGIN = 'https://www.usegoodai.com'
export const CANVAS_HOST_ORIGINS = [CANVAS_IMPORT_ORIGIN, 'https://api.usegoodai.com']

export function canvasMenuMode(item?: CustomMenuItem | null, quickStartId?: string) {
  if (!item || item.id === quickStartId || item.page_slug || item.url?.startsWith('md:')) return null
  try {
    const url = new URL(item.url, CANVAS_IMPORT_ORIGIN)
    if (url.hostname.toLowerCase().replace(/\.$/, '') !== new URL(CANVAS_URL).hostname) return null
    return item.visibility === 'user' && url.href === CANVAS_URL && /^https:\/\//i.test(item.url.trim())
      ? 'canvas'
      : 'invalid'
  } catch {
    return null
  }
}
