import { apiClient } from '@/api/client'
import type { SessionRequestOptions } from '@/api/client'
import type { User } from '@/types'
import type { UsageReport } from './UsagePanel.vue'

export type Role = NonNullable<User['enterprise_role']>
export type Identity = Pick<User, 'enterprise_id' | 'enterprise_role' | 'enterprise_name' | 'enterprise_short_name' | 'balance_notify_enabled'>
export interface Member {
  suspended_by_company?: boolean
  site_disabled?: boolean
  id: number
  email: string
  role: Role
  status: string
  total_limit: number | null
  daily_limit: number | null
  total_used: number
  daily_used: number
  held?: number
  monthly_reset: boolean
  concurrency: number
  effective: number
  group_ids: number[] | null
  group_names?: string[]
}
export interface EnterpriseStatus {
  company_disabled?: boolean
  owner_api_disabled?: boolean
}
export interface AdminEnterpriseControls extends EnterpriseStatus {
  name: string
  concurrency_limit: number
  member_default: number
  remaining: number
  bank_credit_percent: number
  profiles: import('./invoice').InvoiceProfile[]
}
export interface Summary extends EnterpriseStatus {
  login_required?: boolean
  name: string
  short_name?: string
  owner_email?: string
  created_at: string
  balance?: number
  frozen?: number
  allocated?: number
  without_limit?: number
  usage?: UsageReport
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
export type MemberDefaults = Pick<Member, 'daily_limit' | 'total_limit' | 'monthly_reset' | 'concurrency' | 'group_ids'>
export interface Members extends EnterpriseStatus {
  name: string
  items: Member[]
  member_default: number
  member_defaults: MemberDefaults
  site_daily_limit: number
  site_total_limit: number
  concurrency_limit: number
  remaining: number
  total: number
}
export interface InvitationSettings {
  uses: number
  hours: number
}
export interface Invitation {
  id: number
  can_revoke?: boolean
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

const transferKey = 'enterprise.transfer'
export function transferLogin(code: string) {
  sessionStorage.removeItem('register_data')
  sessionStorage.setItem(transferKey, JSON.stringify({ code, expires: Date.now() + 15 * 60 * 1000 }))
  return { path: '/login', query: { redirect: '/enterprise/join' } }
}

export function pendingTransfer() {
  const raw = sessionStorage.getItem(transferKey)
  sessionStorage.removeItem(transferKey)
  if (!raw) return ''
  try {
    const { code, expires } = JSON.parse(raw)
    return expires > Date.now() && typeof code === 'string' ? code : ''
  } catch {
    return ''
  }
}

export interface TransferPreview {
  company_id: number
  company: string
  email: string
  balance: string
  frozen: string
  personal_limit: string
  company_limit: string
  company_remaining: string
  amount: string
  forfeit: string
  wait_seconds: number
  subscription_until: string | null
  rebate: string
  frozen_rebate: string
}

function transferPath(userId?: number) {
  return userId ? `/admin/users/${userId}/enterprise/transfer` : '/enterprise/transfer'
}


export interface Finance extends EnterpriseStatus {
  name: string
  balance: number
  frozen: number
  cost: number
  income: number
  refunds: number
  invoice_fees: number
  unknown: number
  cutoff: string
  total: number
  items: {
    id: number
    time: string
    kind: string
    amount: number | null
    paid: number | null
    currency: string | null
    bonus: number | null
    fee: number | null
    email?: string
    operator: number | null
    order_id?: number
    status?: string
  }[]
}

export const enterprise = {
  async adminControls(ownerId: number) {
    return (await apiClient.get<AdminEnterpriseControls>(`/admin/users/${ownerId}/enterprise`)).data
  },
  async previewTransfer(invitation: string, userId?: number) {
    return (await apiClient.post<TransferPreview>(transferPath(userId), { invitation })).data
  },
  async verifyTransfer(invitation: string, confirmed: TransferPreview, email = false) {
    return (await apiClient.post<{ temp_token: string; email_code: boolean; require_totp?: boolean }>(
      transferPath(), { invitation, confirmed, confirm: true, ...(email && { email: true }) },
    )).data
  },
  async transfer(invitation: string, confirmed: TransferPreview, siteInvitation: string, token: string, code: string, proof: { new_password?: string; totp_code?: string; turnstile_token?: string; tencent_captcha_ticket?: string; tencent_captcha_randstr?: string }, userId?: number) {
    const options: SessionRequestOptions = { passthroughUnauthorized: true }
    return (await apiClient.put<{ member_id: number }>(transferPath(userId), {
      invitation, confirmed, site_invitation: siteInvitation, temp_token: token, code, confirm: true, ...proof,
    }, options)).data
  },
  async check(code: string) {
    return (await apiClient.post<{ name: string }>('/auth/enterprise/invitation', { code })).data
  },
  async switchIdentity(personal: boolean, name: string, shortName: string, password: string, token: string, code: string) {
    const path = personal ? '/enterprise/personal' : '/enterprise/open'
    return (await apiClient.post<(Identity & { login_required?: boolean }) | {
      requires_2fa: true; temp_token: string; email_code: boolean; user_email_masked: string
    }>(path, { name, ...(!personal && { short_name: shortName }), password, temp_token: token, code })).data
  },
  async summary(period?: string) {
    return (await apiClient.get<Summary>('/enterprise/summary', { params: { period } })).data
  },
  async usage(params: Record<string, string | number | undefined>) {
    return (await apiClient.get<{ report: UsageReport | null; records: UsageReport['records'] }>('/enterprise/usage', { params })).data
  },
  async finance(period: string, page: number, size: number, cutoff?: string) {
    return (await apiClient.get<Finance>('/enterprise/finance', { params: { period, page, page_size: size, cutoff } })).data
  },
  async rename(name: string, shortName: string) {
    await apiClient.put('/enterprise/name', { name, short_name: shortName })
  },
  async members(params: { page: number; page_size: number; email: string; role: string; status: string; group_id: number }) {
    return (await apiClient.get<Members>('/enterprise/members', { params })).data
  },
  async groups() {
    return (await apiClient.get<Group[]>('/enterprise/groups')).data
  },
  async saveMemberDefaults(settings: MemberDefaults) {
    await apiClient.put('/enterprise/member-defaults', settings)
  },
  async saveMember(id: number, settings: Partial<Member>) {
    type Spending = Pick<Member, 'daily_limit' | 'daily_used' | 'total_limit' | 'total_used' | 'held'>
    return (await apiClient.put<Spending>(`/enterprise/members/` + id, settings)).data
  },
  async suspend(id: number, suspended: boolean) {
    await apiClient.put(`/enterprise/members/${id}/status`, { suspended })
  },
  async verify(purpose: 'enable' | 'disable' | 'email', password: string) {
    return (await apiClient.post<{ temp_token: string; user_email_masked: string; email_code: boolean }>(
      '/enterprise/verification', { purpose, password },
    )).data
  },
  async changeLogin(purpose: 'enable' | 'disable', temp_token: string, code: string) {
    await apiClient.put('/enterprise/verification', { purpose, temp_token, code })
  },
  async role(id: number, role: Role) {
    await apiClient.put(`/enterprise/members/` + id + '/role', { role })
  },
  async invitations(page: number, size: number, status: 'active' | 'history') {
    return (await apiClient.get<Invitations>('/enterprise/invitations', { params: { page, page_size: size, status } })).data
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
