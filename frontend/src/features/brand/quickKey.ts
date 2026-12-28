import { sortGroupsForDisplay } from '@/utils/groupDisplayOrder'
import { supportsDSH } from '@/utils/groupDisplay'
import { keysAPI } from '@/api/keys'
import { getPublicSettings } from '@/api/auth'
import { importAppForGroup, type ImportApp } from './config'
import type { ApiKey, Group } from '@/types'

/**
 * 新密钥的默认名：没被用过就用「测试」，否则依次用「测试1」「测试2」……
 * base 跟着界面语言走（中文「测试」，英文「test」）。
 */
export function nextTestKeyName(existingNames: readonly (string | null | undefined)[], base: string): string {
  const used = new Set(existingNames.map((name) => (name ?? '').trim()))
  if (!used.has(base)) return base
  for (let n = 1; ; n++) {
    const candidate = `${base}${n}`
    if (!used.has(candidate)) return candidate
  }
}

/** 按密钥页的分组显示顺序，取第一个适合导入 Codex 的分组。 */
export function pickFirstGptGroup<T extends Pick<Group, 'id' | 'platform'>>(groups: readonly T[], imageGroupId?: number): T | null {
  return sortGroupsForDisplay(groups).find((group) => importAppForGroup(group, imageGroupId) === 'codex') ?? null
}

export function isImportableKey(key: ApiKey & { deleted_at?: string | null }) {
  return !key.deleted_at && (key.status === 'active' || key.status === 'quota_exhausted') &&
    (!key.expires_at || Date.parse(key.expires_at) > Date.now())
}

export function isFullKey(value: unknown): value is string {
  return typeof value === 'string' && /^[A-Za-z0-9_-]{16,128}$/.test(value)
}

export function isImportNetworkError(error: unknown) {
  const failure = error as { status?: number; code?: string } | null
  return failure?.status === 0 && ['ERR_NETWORK', 'ECONNABORTED', 'ETIMEDOUT'].includes(failure.code ?? '')
}

/** 断网只能沿用已加载的选择。另一项检查明确失败时仍然停止。 */
export async function getCurrentQuickImport(selected: ApiKey, target: ImportApp) {
  function offline<T>(error: unknown, fallback: T): T {
    if (!isImportNetworkError(error) || !isFullKey(selected.key)) throw error
    return fallback
  }
  const [key, settings] = await Promise.all([
    keysAPI.getById(selected.id).catch(error => offline(error, selected)),
    target === 'dsh' ? null : getPublicSettings().catch(error => offline(error, 'offline' as const))
  ])
  if (settings !== 'offline' && settings?.partner_customer) return { key, app: null }
  const group = key.group
  if (key.id !== selected.id || !isImportableKey(key) || group?.status !== 'active' ||
      group.platform !== selected.group?.platform || group.id !== selected.group?.id) {
    return { key, app: null }
  }
  if (settings === null) {
    return { key, app: supportsDSH(group) && supportsDSH(selected.group) ? target : null }
  }
  const app = settings === 'offline' ? target : importAppForGroup(group, settings.quick_import_image_group_id)
  return { key, app }
}
