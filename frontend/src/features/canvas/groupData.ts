import type { SessionRequestOptions } from '@/api/client'
import { keysAPI } from '@/api/keys'
import { userGroupsAPI } from '@/api/groups'
import type { ApiKey, Group, PublicSettings } from '@/types'
import { isLabel, isModelId, isScopeId, type CanvasKeyChoice } from './groupMessages'

export type CanvasKey = CanvasKeyChoice & {
  apiKey: string
  accountId: string
  groupId: string
  groupPlatform?: Group['platform']
  active: boolean
  expiresAt: string | null
  quota: number
  quotaUsed: number
  lastUsedAt: string | null
}

export type CanvasGroupData = {
  groupId: string
  groupName: string
  active: boolean
  bindable: boolean
  platform: Group['platform']
  keys: readonly CanvasKey[]
}

export type CanvasSnapshot = { groups: readonly CanvasGroupData[]; complete: boolean }
export type CanvasConfig = { imageGroupId?: string; gptGroupIds: readonly string[]; modelId?: string }
export interface CanvasDataSource {
  groups(accountId: string, signal: AbortSignal): Promise<CanvasSnapshot>
  keys(accountId: string, signal: AbortSignal, scope: true | string, relevantIds?: readonly string[]): Promise<CanvasKey[]>
  key(accountId: string, keyId: string, signal: AbortSignal): Promise<CanvasKey | null>
  create(accountId: string, groupId: string, signal: AbortSignal, operationId: string,
    beforeDispatch: () => boolean, purpose: 'image' | 'text'): Promise<{ key: CanvasKey | null; replayed: boolean }>
}

type Login = { accountId: number; isCurrent: () => boolean }

export function canvasGroupId(id?: number | null) {
  return Number.isSafeInteger(id) && isScopeId(String(id)) ? String(id) : undefined
}

export function canvasConfig(settings?: Partial<PublicSettings> | null): CanvasConfig {
  const imageGroupId = canvasGroupId(settings?.quick_import_image_group_id)
  const configured = settings?.quick_import_gpt_group_ids
  const gptGroupIds = [...new Set((Array.isArray(configured) ? configured : [])
    .map(canvasGroupId).filter((id): id is string => Boolean(id && id !== imageGroupId)))]
  const modelId = settings?.quick_import_text_model_id
  return { imageGroupId, gptGroupIds, modelId: isModelId(modelId) ? modelId : undefined }
}

function validDate(value: unknown) {
  return typeof value === 'string' && Number.isFinite(Date.parse(value))
}

function projectKey(key: ApiKey, accountId: string, groupId?: string, relevantIds?: readonly string[], created = false): CanvasKey | null {
  const id = canvasGroupId(key.id)
  const owner = canvasGroupId(key.user_id)
  const group = canvasGroupId(key.group_id)
  if (!id || owner !== accountId || (groupId && group !== groupId) ||
      (!group && key.group_id !== null)) throw Error('Invalid key scope')
  if (!group || (relevantIds && !relevantIds.includes(group))) return null
  // A missing or contradictory field is not evidence that a group has no usable key.
  // The server uses "disabled"; older client types also admit "inactive".
  if (typeof key.name !== 'string' || !validDate(key.created_at) ||
      !['active', 'disabled', 'inactive', 'expired', 'quota_exhausted'].includes(key.status) ||
      typeof key.key !== 'string' || !/^\S+$/.test(key.key) ||
      !Number.isFinite(key.quota) || key.quota < 0 ||
      !Number.isFinite(key.quota_used) || key.quota_used < 0 ||
      (key.expires_at !== null && !validDate(key.expires_at)) ||
      (key.last_used_at !== null && !validDate(key.last_used_at)) ||
      (!key.group && !created) ||
      (key.group && (canvasGroupId(key.group.id) !== group || key.group.status !== 'active' ||
        typeof key.group.platform !== 'string' || !key.group.platform))) throw Error('Invalid key record')
  return { keyId: id, accountId, groupId: group, name: isLabel(key.name) ? key.name : '#' + id, createdAt: key.created_at,
    groupPlatform: key.group?.platform, apiKey: key.key, active: key.status === 'active', expiresAt: key.expires_at,
    quota: key.quota, quotaUsed: key.quota_used, lastUsedAt: key.last_used_at }
}

export function createCanvasDataSource(readLogin: () => Login | null, bridge = false): CanvasDataSource {
  function options(accountId: string, signal: AbortSignal, beforeDispatch?: () => boolean): SessionRequestOptions {
    const login = readLogin()
    if (!login || String(login.accountId) !== accountId || !login.isCurrent()) throw Error('Canvas session changed')
    signal.throwIfAborted()
    return { signal, sessionGuard: () => login.isCurrent(), beforeDispatch,
      ...(bridge ? { passthroughUnauthorized: true } : {}) }
  }

  async function readKeys(accountId: string, signal: AbortSignal, scope: true | string, relevantIds?: readonly string[]) {
    const opts = options(accountId, signal)
    const ids = new Set<string>()
    const keys: CanvasKey[] = []
    let total: number | undefined
    let pages = 1
    for (let page = 1; page <= pages; page++) {
      const result = await keysAPI.list(page, 100, {
        ...(scope === true ? {} : { group_id: scope }), sort_by: 'created_at', sort_order: 'desc',
      }, opts)
      signal.throwIfAborted()
      if (!opts.sessionGuard?.(null) || result.page !== page || result.page_size !== 100 ||
          !Number.isSafeInteger(result.total) || result.total < 0 || (total !== undefined && total !== result.total) ||
          result.pages !== Math.max(1, Math.ceil(result.total / 100)) || !Array.isArray(result.items) ||
          result.items.length !== Math.min(100, result.total - (page - 1) * 100)) throw Error('Incomplete key list')
      total = result.total
      pages = result.pages
      for (const row of result.items) {
        const projected = projectKey(row, accountId, scope === true ? undefined : scope, relevantIds)
        const id = String(row.id)
        if (ids.has(id)) throw Error('Duplicate key')
        ids.add(id)
        if (projected) keys.push(projected)
      }
    }
    return keys
  }

  return {
    async groups(accountId, signal) {
      const opts = options(accountId, signal)
      const available = await userGroupsAPI.getAvailable(opts)
      signal.throwIfAborted()
      if (!opts.sessionGuard?.(null) || !Array.isArray(available)) throw Error('Invalid group list')
      const ids = new Set<string>()
      const groups: CanvasGroupData[] = []
      for (const group of available) {
        const id = canvasGroupId(group.id)
        if (!id || ids.has(id) || !isLabel(group.name) ||
            !['active', 'inactive', 'disabled'].includes(group.status) ||
            typeof group.platform !== 'string' || !group.platform) throw Error('Invalid group')
        ids.add(id)
        if (group.status === 'active') groups.push({
          groupId: id, groupName: group.name, active: true, bindable: true, platform: group.platform, keys: [],
        })
      }
      return { groups, complete: true }
    },
    keys: readKeys,
    async key(accountId, keyId, signal) {
      const opts = options(accountId, signal)
      const id = Number(keyId)
      if (canvasGroupId(id) !== keyId) return null
      const detail = await keysAPI.getById(id, opts)
      signal.throwIfAborted()
      if (!opts.sessionGuard?.(null) || String(detail.id) !== keyId) return null
      return projectKey(detail, accountId)
    },
    async create(accountId, groupId, signal, operationId, beforeDispatch, purpose) {
      const opts = options(accountId, signal, beforeDispatch)
      const result = await keysAPI.createWithIdempotency(purpose === 'image' ? '画图视频' : 'GPT 文本', Number(groupId), operationId, opts)
      signal.throwIfAborted()
      if (!opts.sessionGuard?.(null)) throw Error('Canvas session changed')
      return { replayed: result.replayed, key: result.replayed ? null : projectKey(result.key, accountId, groupId, undefined, true) }
    },
  }
}
