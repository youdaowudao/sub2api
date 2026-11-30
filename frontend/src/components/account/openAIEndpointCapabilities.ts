import type { OpenAIEndpointCapability } from '@/types'

// Internal compatibility marker: never displayed as an endpoint.
export const MEDIA_MULTI_ENDPOINT = 'media_multi_endpoint'
export const ORDINARY_OPENAI_ENDPOINTS: OpenAIEndpointCapability[] = ['chat_completions', 'embeddings', 'seedance']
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

export function readNonVideoCapabilities(credentials?: Record<string, unknown>): OpenAIEndpointCapability[] {
  const raw = readOpenAIEndpointCapabilitySet(credentials?.openai_capabilities)
  if (hasVideoRelayCredentials(credentials)) {
    return hasExplicitMediaCapabilities(credentials) ? MEDIA_OPENAI_ENDPOINTS.filter(value => raw.has(value)) : []
  }
  const existing = ORDINARY_OPENAI_ENDPOINTS.filter(value => raw.has(value))
  return existing.length ? existing : ['chat_completions', 'embeddings']
}

export function applyOrdinaryOpenAICapabilities(credentials: Record<string, unknown>, values: OpenAIEndpointCapability[]) {
  const selected = ORDINARY_OPENAI_ENDPOINTS.filter(value => values.includes(value))
  if (!selected.length || (selected.length === 2 && !selected.includes('seedance'))) delete credentials.openai_capabilities
  else credentials.openai_capabilities = selected
}

export function applyVideoOpenAICapabilities(credentials: Record<string, unknown>, values: OpenAIEndpointCapability[], videos: boolean, keepMarker: boolean) {
  const selected: string[] = MEDIA_OPENAI_ENDPOINTS.filter(value => values.includes(value))
  if (videos) selected.push('videos')
  if (keepMarker || values.some(value => MEDIA_OPENAI_ENDPOINTS.includes(value))) selected.push(MEDIA_MULTI_ENDPOINT)
  if (selected.length) credentials.openai_capabilities = selected
  else delete credentials.openai_capabilities
}
