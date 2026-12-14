import { apiClient } from '../client'

export interface AccessRule {
  video_official_models?: string[]
  video_sale_models?: string[]
  video_note_models?: string[]
  permissions: string[]
  group_ids: number[]
  all_groups: boolean
  include_ungrouped: boolean
  account_types: string[]
  platforms: string[]
}
export interface AccessPolicy { full_access?: boolean; account_full_access?: boolean; rules: AccessRule[]; global_permissions: string[] }
export interface Permission { id: string; label: string; category: string; scope: 'account' | 'group' | 'global' }
export interface AdminKeyInput {
  confirm_full_access?: boolean
  confirm_account_full_access?: boolean
  expected_updated_at?: string
  name: string
  description: string
  enabled: boolean
  expires_at: string | null
  allowed_ips: string[]
  policy: AccessPolicy
}
export interface AdminKey extends AdminKeyInput {
  id: string
  enabled_until?: string | null
  key_prefix: string
  created_by: number
  created_at: string
  updated_at: string
  last_used_at: string | null
  last_used_ip: string
  revoked_at: string | null
}
const base = '/admin/settings/admin-api-keys'
export async function list() { return (await apiClient.get<{ items: AdminKey[]; permissions: Permission[] }>(base)).data }
export async function create(input: AdminKeyInput) { return (await apiClient.post<{ key: string; item: AdminKey }>(base, input)).data }
export async function update(id: string, input: AdminKeyInput) { return (await apiClient.put<AdminKey>(`${base}/${encodeURIComponent(id)}`, input)).data }
export async function rotate(id: string) { return (await apiClient.post<{ key: string; item: AdminKey }>(`${base}/${encodeURIComponent(id)}/rotate`)).data }
export async function revoke(id: string) { return (await apiClient.delete<{ message: string }>(`${base}/${encodeURIComponent(id)}`)).data }
export async function deleteRecord(id: string) { return (await apiClient.delete<{ message: string }>(`${base}/${encodeURIComponent(id)}/record`)).data }

export async function updateStatus(id: string, input: { enabled: boolean; hours?: number; expected_updated_at: string }) { return (await apiClient.patch<AdminKey>(`${base}/${encodeURIComponent(id)}/status`, input)).data }
