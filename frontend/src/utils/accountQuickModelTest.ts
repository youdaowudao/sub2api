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
    if (target.includes('realtime') || target === 'grok-voice-latest') return 'realtime'
    if (target.includes('tts')) return 'tts'
    if (target.includes('stt') || target.includes('transcrib')) return 'stt'
  }
  // The ordinary OpenAI account tester has no speech request adapter.
  if (platform === 'openai' && /(^|[-_.:/])tts($|[-_.:/])/.test(target)) return 'tts'
  if (target.includes('image') || target.includes('nano-banana') || target.includes('imagen')) return 'image'
  if (target.includes('video') || target.includes('veo-')) return 'video'
  return 'text'
}

export function quickTestUnavailable(account: Account | null, key: string, target: string, connectionDirty = false, preview = false): 'unsupported' | 'saveFirst' | 'saveConnectionFirst' | '' {
  const mode = detailedAccountTestMode(account?.platform, target)
  if (account?.platform === 'typesafe' || (account?.platform === 'grok' && target.toLowerCase() === 'grok-web-search') ||
      (mode === 'video' && account?.platform !== 'grok') || mode === 'tts' || mode === 'realtime') return 'unsupported'
  if (connectionDirty) return preview ? 'saveConnectionFirst' : 'saveFirst'
  if (preview) return isConcreteTextTestModel(account, target) ? '' : 'unsupported'
  if (!account || !isSavedTestTarget(account, key, target)) return 'saveFirst'
  return ''
}

export function isSavedPrimaryWhitelistModel(account: Account | null, model: string): boolean {
  const mappings = account?.credentials?.model_mapping as Record<string, unknown> | undefined
  return !!model && model === model.trim() && !model.includes('*') && !model.includes('://') && mappings?.[model] === model
}

export function isConcreteTextTestModel(account: Account | null, name: string): boolean {
  return !!account && account.platform !== 'typesafe' && !!name && name === name.trim() && !name.includes('*') && !name.includes('://') &&
    !/(?:^|[-_.:/])(?:audio|tts|stt|realtime|whisper|transcrib(?:e|tion)?|embedding|embeddings)(?:$|[-_.:/])/i.test(name) &&
    !(account.platform === 'grok' && name.toLowerCase() === 'grok-web-search') &&
    detailedAccountTestMode(account.platform, name) === 'text'
}

export function mappedTextTestModel(account: Account | null, model: string): string {
  const mappings = account?.credentials?.model_mapping as Record<string, string> | undefined
  const lookup = (name: string) => {
    if (!mappings) return undefined
    if (typeof mappings[name] === 'string') return mappings[name]
    return Object.entries(mappings)
      .filter(([key, target]) => typeof target === 'string' && key.endsWith('*') && name.startsWith(key.slice(0, -1)))
      .sort(([a], [b]) => b.length - a.length)[0]?.[1]
  }
  // The account test applies exact mappings or the most specific wildcard.
  // A model returned by the live catalog can still resolve to paid media.
  const normalized = (account?.platform === 'gemini' || account?.platform === 'antigravity') && model === 'gemini-3.1-pro-preview-customtools'
    ? 'gemini-3.1-pro-preview' : model
  return lookup(model) ?? lookup(normalized) ?? model
}

export function isTextTestModel(account: Account | null, model: string): boolean {
  const mapped = mappedTextTestModel(account, model)
  return isConcreteTextTestModel(account, model) && isConcreteTextTestModel(account, mapped)
}
