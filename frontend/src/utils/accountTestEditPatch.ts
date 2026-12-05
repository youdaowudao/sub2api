import type { Account } from '@/types'

// Only fields actually constructed by the editor participate. Sensitive and
// server-managed credential fields are deliberately absent from this list.
const credentialKeys = [
  'base_url', 'account_mode', 'api_protocol', 'api_base_urls', 'protocol_rules',
  'zhipu_organization', 'zhipu_project', 'model_mapping', 'model_mapping_order',
  'gemini_model_fallbacks',
  'pool_mode', 'pool_mode_retry_count', 'pool_mode_retry_status_codes',
  'explicit_cache_upstream', 'explicit_cache_upstream_max_ttl_seconds',
  'custom_error_codes_enabled', 'custom_error_codes', 'header_override_enabled', 'header_overrides',
  'intercept_warmup_requests', 'temp_unschedulable_enabled', 'temp_unschedulable_rules',
  'account_scheduling_threshold', 'project_id', 'client_email', 'location', 'tier_id',
  'auth_mode', 'aws_region', 'aws_force_global', 'aws_access_key_id', 'antigravity_project_id', 'plan_type', 'model_whitelist',
  'openai_capabilities', 'openai_videos'
]
const extraKeys = [
  'enable_tls_fingerprint', 'tls_fingerprint_profile_id', 'openai_passthrough',
  'openai_oauth_passthrough', 'openai_passthrough_model_filter', 'openai_responses_mode', 'anthropic_apikey_auth_scheme'
]
type Patch = Record<string, unknown>
const object = (value: unknown): Patch => value && typeof value === 'object' && !Array.isArray(value) ? value as Patch : {}
const has = (value: Patch, key: string) => Object.prototype.hasOwnProperty.call(value, key)
function canonical(value: unknown): string {
  return JSON.stringify(value, (_, item) => item && typeof item === 'object' && !Array.isArray(item)
    ? Object.fromEntries(Object.entries(item).sort(([a], [b]) => a.localeCompare(b))) : item)
}

export function preserveUntouchedTestEdit(account: Account, baseline: Patch, submitted: Patch, protectedCredentials: readonly string[] = []): Patch {
  const output = { ...submitted }
  for (const [group, keys, raw] of [['credentials', credentialKeys, account.credentials], ['extra', extraKeys, account.extra]] as const) {
    if (!has(submitted, group)) continue
    const before = object(baseline[group]), after = object(submitted[group]), original = object(raw)
    const next = { ...after }
    for (const key of keys) {
      if (group === 'credentials' && protectedCredentials.includes(key)) continue
      // An omission required by the original mapping/capability contract must
      // stay omitted; backend merging already preserves those protected fields.
      if (group === 'credentials' && submitted.preserve_model_mapping === true && ['model_mapping', 'model_mapping_order'].includes(key)) continue
      if (group === 'credentials' && !has(after, key) && ['gemini_model_fallbacks', 'openai_capabilities', 'openai_videos'].includes(key)) continue
      if (has(before, key) !== has(after, key) || canonical(before[key]) !== canonical(after[key])) continue
      if (has(original, key)) next[key] = original[key]
      else delete next[key]
    }
    output[group] = next
  }
  return output
}
