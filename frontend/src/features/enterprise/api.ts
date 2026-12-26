import { apiClient } from '@/api/client'
import type { User } from '@/types'

export type Role = NonNullable<User['enterprise_role']>
export type Identity = Pick<User, 'enterprise_id' | 'enterprise_role'>
export interface Member {
  id: number
  email: string
  role: Role
  status: string
  total_limit: number | null
  daily_limit: number | null
  monthly_reset: boolean
  concurrency: number
  effective: number
  group_ids: number[] | null
  group_names?: string[]
}
export interface Summary {
  name: string
  owner_email?: string
  created_at: string
  balance?: number
  frozen?: number
  concurrency_limit?: number
  member_default: number
  remaining?: number
  counts?: Record<Role, number>
  self: Member
  groups?: Group[]
}
export interface Group {
  id: number
  name: string
  platform: string
}
export interface Members {
  name: string
  items: Member[]
  member_default: number
  remaining: number
  total: number
}
export interface InvitationSettings {
  uses: number
  hours: number
}
export interface Invitation {
  id: number
  code?: string
  max_uses: number
  used: number
  expires_at: string
  state: 'revoked' | 'full' | 'active' | 'expired' | 'invalid'
}
export interface Invitations {
  defaults: InvitationSettings | null
  items: Invitation[]
  total: number
}

export function invitationPath(code: string) {
  return `/register#enterprise=` + encodeURIComponent(code)
}

export const enterprise = {
  async check(code: string) {
    return (await apiClient.post<{ name: string }>('/auth/enterprise/invitation', { code })).data
  },
  async open(name: string, password: string) {
    return (await apiClient.post<Identity>('/enterprise/open', { name, password })).data
  },
  async summary() {
    return (await apiClient.get<Summary>('/enterprise/summary')).data
  },
  async rename(name: string) {
    await apiClient.put('/enterprise/name', { name })
  },
  async members(params: { page: number; page_size: number; email: string; role: string; status: string; group_id: number }) {
    return (await apiClient.get<Members>('/enterprise/members', { params })).data
  },
  async groups() {
    return (await apiClient.get<Group[]>('/enterprise/groups')).data
  },
  async saveMember(id: number, settings: Partial<Member>) {
    await apiClient.put(`/enterprise/members/` + id, settings)
  },
  async role(id: number, role: Role) {
    await apiClient.put(`/enterprise/members/` + id + '/role', { role })
  },
  async invitations(page: number, size: number) {
    return (await apiClient.get<Invitations>('/enterprise/invitations', { params: { page, page_size: size } })).data
  },
  async defaults(settings: InvitationSettings) {
    await apiClient.put('/enterprise/invitations/defaults', settings)
  },
  async create(settings: InvitationSettings) {
    return (await apiClient.post<Invitation>('/enterprise/invitations', settings)).data
  },
  async revoke(id: number) {
    await apiClient.delete(`/enterprise/invitations/` + id)
  },
}

export function errorText(error: unknown, fallback: string) {
  const issue = error as { message?: string; reason?: string }
  return issue?.message || fallback
}
