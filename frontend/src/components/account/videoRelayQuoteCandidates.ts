import type { ChannelModelPricing } from '@/api/admin/channels'
import type { VideoRelayQuoteGroup } from '@/types/videoRelay'

export interface VideoRelayQuoteCandidate {
  name: string
  base: string
  card: ChannelModelPricing
  restricted: boolean
}
export interface VideoRelayGroupCandidates {
  group: VideoRelayQuoteGroup
  concrete: VideoRelayQuoteCandidate[]
  unknown: string[]
}

// Keep these matching rules aligned with matchGroupModelPricingForRelay,
// resolveMapping and Account.ResolveMappedModel; price from the public name,
// never the model serving as the key of a provider specification override.
function normalizePriceName(model: string): string {
  const name = model.trim().toLowerCase()
  return name.startsWith('claude-') ? name.replace(/\./g, '-') : name
}
function matches(pattern: string, name: string): boolean {
  return pattern === name || (pattern.endsWith('*') && name.startsWith(pattern.slice(0, -1)))
}
function mappedAccount(mapping: Record<string, string>, model: string): string {
  const entries = Object.entries(mapping)
  const resolve = (name: string) => {
    const exact = entries.find(([key]) => key === name)
    if (exact) return exact[1]
    const wildcards = entries.filter(([key]) => matches(key, name)).sort((a, b) => b[0].length - a[0].length)
    return wildcards[0]?.[1]
  }
  return resolve(model) ?? resolve(model.trim()) ?? model
}
function mappedChannel(mapping: Record<string, string>, model: string): string | undefined {
  const key = model.toLowerCase()
  const entries = Object.entries(mapping).map(([source, target]) => [source.toLowerCase(), target] as const)
  const exact = entries.filter(([source]) => source === key)
  const matching = exact.length ? exact : entries.filter(([source]) => matches(source, key))
  // The server's channel snapshot is a map, not an ordered wildcard list.
  // Overlapping channel patterns with different targets cannot be proven here.
  if (new Set(matching.map(([, target]) => target)).size > 1) return undefined
  return matching[0]?.[1] || model
}
function pricing(cards: ChannelModelPricing[], model: string): ChannelModelPricing | undefined {
  const key = normalizePriceName(model)
  return cards.find(card => card.models.some(p => normalizePriceName(p) === key))
    ?? cards.find(card => card.models.some(p => matches(normalizePriceName(p), key)))
}
export function channelAllowsVideoQuote(group: VideoRelayQuoteGroup, model: string): boolean {
  const key = normalizePriceName(model)
  return (group.channel?.pricing ?? []).some(card => card.platform === 'openai'
    && card.models.some(pattern => matches(normalizePriceName(pattern), key)))
}
function channelPermits(group: VideoRelayQuoteGroup, requested: string, channel: string, base: string): boolean {
  if (!group.channel?.restrict_models) return true
  const source = group.channel.billing_model_source
  return channelAllowsVideoQuote(group, source === 'upstream' ? base : source === 'requested' ? requested : channel)
}

function wildcardProbe(pattern: string, exactKeys: Set<string>, prefixes: string[]): string | undefined {
  // Exact exceptions and narrower prefix regions are considered separately.
  const prefix = pattern.slice(0, -1)
  const normalizedPrefix = normalizePriceName(prefix)
  const narrower = prefixes.filter(p => p.length > normalizedPrefix.length)
  for (const suffix of 'abcdefghijklmnopqrstuvwxyz0123456789-_.') {
    const probe = prefix + suffix + 'video-relay-price-check'
    const normalized = normalizePriceName(probe)
    if (!exactKeys.has(normalized) && !narrower.some(p => normalized.startsWith(p))) return probe
  }
  return undefined
}

export function collectVideoRelayQuoteCandidates(
  groups: VideoRelayQuoteGroup[], mappings: Array<{ from: string; to: string }>, allowedModels: string[], unrestrictedModels = false,
  overrideNames: string[] = []
): VideoRelayGroupCandidates[] {
  const accountMapping: Record<string, string> = Object.create(null)
  for (const name of allowedModels) accountMapping[name] = name
  for (const { from, to } of mappings) if (from.trim() && to.trim()) accountMapping[from.trim()] = to.trim()
  const accountKeys = Object.keys(accountMapping)
  const supported = (name: string) => unrestrictedModels || accountKeys.length === 0
    || accountKeys.some(pattern => matches(pattern, name) || matches(pattern, name.trim()))
  return groups.map(group => {
    const concrete: VideoRelayQuoteCandidate[] = []
    const unknown: string[] = []
    const cards = group.model_pricing ?? []
    const hasRelayPrice = group.platform === 'composite'
      ? cards.some(card => card.video_rules != null)
      : group.platform === 'openai' && cards.some(card => card.billing_mode === 'video')
    if (!hasRelayPrice) return { group, concrete, unknown }
    const channelMapping = group.channel?.mapping?.openai ?? {}
    const exact = new Set<string>()
    const patterns = new Set<string>()
    const exactKeys = new Set<string>()
    const add = (name: string) => {
      if (name.endsWith('*')) patterns.add(name)
      else if (name) { exact.add(name); exactKeys.add(normalizePriceName(name)) }
    }
    for (const card of cards) for (const name of card.models) {
      if (name.trim().endsWith('*')) add(normalizePriceName(name))
      else if (card.billing_mode === 'video') add(name)
      else exactKeys.add(normalizePriceName(name))
    }
    accountKeys.forEach(add)
    Object.keys(channelMapping).forEach(add)
    if (group.channel?.restrict_models) for (const card of group.channel.pricing) if (card.platform === 'openai') card.models.forEach(add)
    overrideNames.forEach(add)
    const candidates = new Map([...exact].map(name => [name, name]))
    const videoPrefixes = cards.filter(card => card.billing_mode === 'video').flatMap(card => card.models)
      .map(normalizePriceName).filter(name => name.endsWith('*')).map(name => name.slice(0,-1))
    const prefixes = [...patterns].map(pattern => normalizePriceName(pattern.slice(0,-1)))
    for (const pattern of [...patterns].sort()) {
      const prefix = normalizePriceName(pattern.slice(0, -1))
      if (!videoPrefixes.some(other => prefix.startsWith(other) || other.startsWith(prefix))) continue
      const probe = wildcardProbe(pattern, exactKeys, prefixes)
      if (!probe) { unknown.push(pattern); continue }
      if (pricing(cards, probe)?.billing_mode !== 'video') continue
      const channel = mappedChannel(channelMapping, probe)
      if (channel === undefined) { unknown.push(pattern); continue }
      if (!supported(channel)) continue
      const base = mappedAccount(accountMapping, channel)
      if (channel !== probe || base !== probe) { candidates.set(probe, pattern); exactKeys.add(normalizePriceName(probe)) }
      else unknown.push(pattern)
    }
    for (const [requested, name] of [...candidates].sort(([a], [b]) => a < b ? -1 : a > b ? 1 : 0)) {
      const card = pricing(cards, requested)
      if (!card || card.billing_mode !== 'video') continue
      const channel = mappedChannel(channelMapping, requested)
      if (channel === undefined) { unknown.push(name); continue }
      if (!supported(channel)) continue
      const base = mappedAccount(accountMapping, channel).trim()
      if (!base) continue
      concrete.push({ name, card, base, restricted: !channelPermits(group, requested, channel, base) })
    }
    return { group, concrete, unknown: [...new Set(unknown)] }
  })
}
