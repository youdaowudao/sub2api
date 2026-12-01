import type { Account, OpenAIEndpointCapability } from '@/types'

// Internal compatibility marker: never displayed as an endpoint.
export const MEDIA_MULTI_ENDPOINT = 'media_multi_endpoint'
export const ORDINARY_OPENAI_ENDPOINTS: OpenAIEndpointCapability[] = ['chat_completions', 'embeddings', 'seedance', 'audio_speech']
export const MEDIA_OPENAI_ENDPOINTS: OpenAIEndpointCapability[] = [...ORDINARY_OPENAI_ENDPOINTS, 'images']

export function readOpenAIEndpointCapabilitySet(raw: unknown): Set<string> {
  const values = Array.isArray(raw) ? raw.filter((item): item is string => typeof item === 'string')
    : raw && typeof raw === 'object' ? Object.entries(raw).filter(([, enabled]) => enabled === true).map(([key]) => key) : []
  return new Set(values.map(value => value.trim().toLowerCase()))
}

export function hasVideoRelayCredentials(credentials?: Record<string, unknown>): boolean {
  return Object.prototype.hasOwnProperty.call(credentials ?? {}, 'openai_videos')
}

export function hasExplicitMediaCapabilities(credentials?: Record<string, unknown>): boolean {
  const raw = credentials?.openai_capabilities
  return hasVideoRelayCredentials(credentials) && credentials?.openai_videos != null && typeof credentials?.base_url === 'string' && !!credentials.base_url.trim()
    && Array.isArray(raw) && raw.includes(MEDIA_MULTI_ENDPOINT)
    && raw.every(value => value === MEDIA_MULTI_ENDPOINT || value === 'videos' || MEDIA_OPENAI_ENDPOINTS.includes(value))
}

function ordinaryCapabilitiesDefault(raw: unknown): boolean {
  return raw == null || (typeof raw === 'object' && Object.keys(raw).length === 0)
}

export function readNonVideoCapabilities(credentials?: Record<string, unknown>): OpenAIEndpointCapability[] {
  const config = credentials?.openai_capabilities
  const raw = readOpenAIEndpointCapabilitySet(config)
  if (hasVideoRelayCredentials(credentials)) {
    return hasExplicitMediaCapabilities(credentials) ? MEDIA_OPENAI_ENDPOINTS.filter(value => raw.has(value)) : []
  }
  // Only a real legacy default is unrestricted. An explicit restriction with
  // no visible choices must not be expanded when speech is added.
  if (ordinaryCapabilitiesDefault(config)) return ['chat_completions', 'embeddings']
  return ORDINARY_OPENAI_ENDPOINTS.filter(value => raw.has(value))
}

export function applyOrdinaryOpenAICapabilities(credentials: Record<string, unknown>, values: OpenAIEndpointCapability[]) {
  const raw = readOpenAIEndpointCapabilitySet(credentials.openai_capabilities)
  const selected: string[] = ORDINARY_OPENAI_ENDPOINTS.filter(value => values.includes(value))
  // Alpha Search has no separate checkbox and is not always implicit in old
  // explicitly restricted accounts. Keep any explicitly enabled legacy flag.
  if (raw.has('alpha_search')) selected.push('alpha_search')
  if (!selected.length) return // retain an existing explicit restriction
  if (selected.length === 2 && selected.includes('chat_completions') && selected.includes('embeddings')) {
    // An omitted field preserves an existing protected speech configuration;
    // explicit null is the operator's intentional return to ordinary defaults.
    if (raw.has('audio_speech')) credentials.openai_capabilities = null
    else delete credentials.openai_capabilities
  } else {
    credentials.openai_capabilities = selected
  }
}

export function applyVideoOpenAICapabilities(credentials: Record<string, unknown>, values: OpenAIEndpointCapability[], videos: boolean, keepMarker: boolean) {
  const selected: string[] = MEDIA_OPENAI_ENDPOINTS.filter(value => values.includes(value))
  if (videos) selected.push('videos')
  if (keepMarker || values.some(value => MEDIA_OPENAI_ENDPOINTS.includes(value))) selected.push(MEDIA_MULTI_ENDPOINT)
  if (selected.length) credentials.openai_capabilities = selected
  else delete credentials.openai_capabilities
}


// Standalone search scheduling is separate from the underlying endpoint list.
export type OpenAIAlphaSearchMode = 'default' | 'disabled' | 'only'

export function normalizeOpenAIAlphaSearchMode(value: unknown): OpenAIAlphaSearchMode {
  return value === 'disabled' || value === 'only' ? value : 'default'
}

export function isOrdinaryOpenAIAlphaSearchAccount(account?: Account | null): boolean {
  return account?.platform === 'openai' && account.type === 'apikey' &&
    account.parent_account_id == null && !hasVideoRelayCredentials(account.credentials)
}

export function applyOpenAIAlphaSearchMode(extra: Record<string, unknown>, mode: OpenAIAlphaSearchMode) {
  if (mode === 'default') delete extra.openai_alpha_search_mode
  else extra.openai_alpha_search_mode = mode
}
