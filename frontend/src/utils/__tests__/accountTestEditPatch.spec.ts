import { describe, expect, it } from 'vitest'
import { preserveUntouchedTestEdit } from '../accountTestEditPatch'
import type { Account } from '@/types'

describe('untouched test credential representation', () => {
  it('preserves explicit false without undoing an adaptive address edit or a new secret', () => {
    const account = { credentials: { intercept_warmup_requests: false, base_url: 'https://old.invalid', api_key: 'synthetic-old' }, extra: { openai_passthrough: false } } as unknown as Account
    const baseline = { credentials: { base_url: 'https://old.invalid' }, extra: {} }
    const built = { credentials: { base_url: 'https://new.invalid', api_base_urls: { chat_completions: 'https://new.invalid' }, api_key: 'synthetic-new' }, extra: {} }
    const result = preserveUntouchedTestEdit(account, baseline, built)
    expect(result.credentials).toEqual({ ...built.credentials, intercept_warmup_requests: false })
    expect(result.extra).toEqual({ openai_passthrough: false })
  })
  it('does not reintroduce mappings omitted under preserve_model_mapping', () => {
    const account = { credentials: { model_mapping: { a: 'a' }, model_mapping_order: ['a'] } } as unknown as Account
    const output = preserveUntouchedTestEdit(account, { credentials: {} }, { credentials: {}, preserve_model_mapping: true })
    expect(output.credentials).toEqual({})
  })
})
