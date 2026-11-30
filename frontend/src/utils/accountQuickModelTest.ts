import type { Account } from '@/types'

export interface GeminiFallbackRow {
  enabled: boolean
  targets: string[]
  revision?: string
}

export function savedGeminiFallbacks(account: Account | null): Record<string, GeminiFallbackRow> {
  const raw = account?.credentials?.gemini_model_fallbacks
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {}
  const rows: Record<string, GeminiFallbackRow> = {}
  for (const [key, value] of Object.entries(raw)) {
    if (value && typeof value === 'object' && Array.isArray((value as GeminiFallbackRow).targets)) {
      const row = value as GeminiFallbackRow
      rows[key] = { enabled: row.enabled === true, targets: row.targets.filter((v): v is string => typeof v === 'string'), revision: row.revision }
    }
  }
  return rows
}

export function isSavedTestTarget(account: Account, key: string, target: string): boolean {
  if (!key || !target || target.trim() !== target || target.includes('*')) return false
  const mappings = account.credentials?.model_mapping as Record<string, string> | undefined
  if (mappings?.[key] === target) return true
  return account.platform === 'gemini' && account.type === 'apikey' && (savedGeminiFallbacks(account)[key]?.targets.includes(target) ?? false)
}

export type DetailedAccountTestMode = 'text' | 'image' | 'video' | 'tts' | 'stt' | 'realtime'
export function detailedAccountTestMode(platform: string | undefined, model: string): DetailedAccountTestMode {
  const target = model.toLowerCase()
  if (platform === 'grok') {
    if (target.includes('video')) return 'video'
    if (target.includes('image') || target === 'grok-imagine' || target === 'grok-imagine-edit') return 'image'
    if (target.includes('realtime')) return 'realtime'
    if (target.includes('tts')) return 'tts'
    if (target.includes('stt') || target.includes('transcrib')) return 'stt'
  }
  // The ordinary OpenAI account tester has no speech request adapter.
  if (platform === 'openai' && /(^|[-_.:/])tts($|[-_.:/])/.test(target)) return 'tts'
  if (target.includes('image') || target.includes('nano-banana') || target.includes('imagen')) return 'image'
  if (target.includes('video') || target.includes('veo-')) return 'video'
  return 'text'
}
