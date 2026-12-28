import { apiClient, type SessionRequestOptions } from './client'
import type { PartnerPolicy, SiteBrand, SiteOrigins } from '@/types'

interface SiteStatus {
  state: string
  owner_paused?: boolean
  admin_paused?: boolean
  pause_reason: string
}

export interface PartnerSite extends SiteStatus {
  domain_wait_seconds?: number
  temporary?: string
  domain_proof?: string
  published?: SiteOrigins
  online_payment?: boolean
  addresses?: SiteOrigins
  requested_addresses?: SiteOrigins
  wallet_balance?: number
  id: number
  name: string
  logo: string
  host: string
  site_brand: SiteBrand | null
  created_at: string
  opened_by: 'age' | 'recharge' | 'both'
}

export interface PartnerWorkspace {
  site: PartnerSite | null
  policy: PartnerPolicy
  recharge: number
  age_days: number
  eligible: boolean
  ready?: boolean
}

export async function getWorkspace(create = false) {
  const { data } = await apiClient.request<PartnerWorkspace>({
    method: create ? 'POST' : 'GET',
    url: '/user/partner'
  })
  return data
}

export async function enableDomains(proof: string) {
  const { data } = await apiClient.post<PartnerSite>('/user/partner/domains/enable', { proof }, { timeout: 90000 })
  return data
}

export async function saveBrand(form: Pick<PartnerSite, 'name' | 'logo' | 'site_brand' | 'requested_addresses' | 'online_payment'>) {
  const { data } = await apiClient.put<PartnerSite>('/user/partner/brand', form)
  return data
}

export interface PartnerVerification {
  fields: Record<string, string>
  configured: string[]
  secrets?: Record<string, string>
}

export interface PartnerRegistration {
  password_reset_enabled: boolean
  verification?: PartnerVerification
  registration_enabled: boolean
  email_verify_enabled: boolean
  registration_email_suffix_whitelist: string[]
  registration_email_domain_quota_enabled: boolean
  registration_overseas_verify_enabled: boolean
  registration_overseas_email_verify_enabled: boolean
  registration_repeat_ip_verify_enabled: boolean
  invitation_code_enabled: boolean
  registration_email_blacklist: string[]
  registration_ip_blacklist: string[]
  default_concurrency: number
  default_user_rpm_limit: number
  captcha_scene_policy: import('@/utils/captchaScenes').CaptchaScenePolicy | null
}

export interface PartnerSummary extends SiteStatus {
  requested_addresses?: SiteOrigins
  id: number
  owner_id: number
  email: string
  host: string
  name: string
  customers: number
  created_at: string
}
export interface PartnerDirectory {
  sites: PartnerSummary[]
  total: number
  running: number
  customers: number
}
export interface PartnerCustomer {
  id: number
  site_id: number
  email: string
  username: string
  status: string
  reason: string
  balance: number
  concurrency: number
  rpm: number
  created_at: string
}
export interface PartnerEvent {
  id: number
  actor_id: number
  action: string
  before: Record<string, unknown> | null
  after: Record<string, unknown> | null
  reason: string
  ip: string
  created_at: string
}

export async function checkPartnerSender(verification: PartnerVerification, email: string) {
  await apiClient.post('/user/partner/registration/test-email', { verification, email })
}

export async function getRegistration() {
  return (await apiClient.get<PartnerRegistration>('/user/partner/registration')).data
}

export async function saveRegistration(values: PartnerRegistration) {
  return (await apiClient.put<PartnerRegistration>('/user/partner/registration', values)).data
}

export async function getPartnerDirectory(search = '', page = 1) {
  return (await apiClient.get<PartnerDirectory>('/admin/partners', { params: { search, page } })).data
}

export async function setOwnerState(active: boolean) {
  return (await apiClient.put<SiteStatus>('/user/partner/state', { active })).data
}

export async function setPartnerState(id: number, active: boolean, reason: string) {
  return (await apiClient.put<SiteStatus>('/admin/partners/' + id + '/state', { active, reason })).data
}

function managementPath(adminSiteId?: number) {
  return adminSiteId ? '/admin/partners/' + adminSiteId : '/user/partner'
}


export type CustomerBook = 'usage' | 'orders' | 'balance' | 'errors' | 'keys'

export interface CustomerRecord {
  id: number
  at: string
  kind?: string
  status?: string
  model?: string
  key_id?: number
  request_id?: string
  mask?: string
  input?: number
  output?: number
  cache_write?: number
  cache_read?: number
  images?: number
  duration?: number
  original?: string
  currency?: string | null
  amount?: string
  refunded?: string
  balance?: string
  code_id?: number
  source_id?: number
  order_id?: number
  http?: number
  category?: string
}

export interface CustomerPage {
  customer: PartnerCustomer
  items: CustomerRecord[]
  more: boolean
}

export async function readCustomerRecords(
  id: number, book: CustomerBook, params: { page: number; record?: number; order?: number },
  adminSiteId: number | undefined, opts: SessionRequestOptions
) {
  const uri = managementPath(adminSiteId) + '/customers/' + id + '/records/' + book
  return (await apiClient.get<CustomerPage>(uri, { ...opts, params })).data
}

export async function partnerList(mode: 'customers' | 'events', page: number, search: string, adminSiteId?: number) {
  return (await apiClient.get<{ items: (PartnerEvent | PartnerCustomer)[]; total: number; pages: number }>(
    managementPath(adminSiteId) + '/' + mode, { params: { page, search } }
  )).data
}

export async function setPartnerCustomerState(customer: PartnerCustomer, active: boolean, reason: string, adminSiteId?: number) {
  const uri = managementPath(adminSiteId) + '/customers/' + customer.id + '/state'
  return (await apiClient.put<{ active: boolean }>(uri, { site_id: customer.site_id, active, reason })).data
}

export interface PartnerInvitation {
  id: number
  code: string
  status: string
  used_by: number | null
  used_at: string | null
  created_at: string
}

const invitationURL = '/user/partner/invitations'

export async function listInvitations(page: number) {
  return (await apiClient.get<{ items: PartnerInvitation[]; pages: number }>(invitationURL, { params: { page } })).data
}

export async function exportInvitations() {
  return (await apiClient.get<PartnerInvitation[]>(invitationURL, { params: { export: true } })).data
}

export async function issueInvitations(count: number) {
  return (await apiClient.post<PartnerInvitation[]>(invitationURL, { count })).data
}

export async function voidInvitations(ids: number[]) {
  return (await apiClient.post<{ count: number }>(invitationURL + '/void', { ids })).data
}

export type PartnerPricingMode = 'percent' | 'fixed' | 'manual'

export interface PartnerGroupEdit {
  group_id: number
  enabled: boolean
  display_name: string
  description: string
  position: number
  mode: PartnerPricingMode
  amount: string
  purchase: string
  revision: number
}

export type AssistantTargets = Partial<Record<'codex' | 'image' | 'claude' | 'antigravity', number>>
export interface PartnerGroupRow extends PartnerGroupEdit {
  platform?: string
  image_rate_independent?: boolean
  image_rate_multiplier?: number
  allow_image_generation?: boolean
  group_name: string
  reference_rate: string
  sale: string
  minimum: string
  profit: string
  floor_applied: boolean
}

export async function getPartnerGroups() {
  return (await apiClient.get<{ groups: PartnerGroupRow[]; assistant_groups?: AssistantTargets }>('/user/partner/groups')).data
}

export async function savePartnerGroups(groups: PartnerGroupEdit[], assistant?: { previous: AssistantTargets; next: AssistantTargets }) {
  return (await apiClient.put<PartnerGroupRow[]>('/user/partner/groups', {
    groups, ...(assistant ? { assistant } : {})
  })).data
}

export interface PartnerBalanceCode extends PartnerInvitation {
  value: number
  batch_id: number
}

export interface OwnerTransfer {
  site_id: number
  personal: number
  available: number
  pending: number
  enabled: boolean
  entry_id: number
  amount: number
  wallet: number
  replayed: boolean
}

const ownerTransferURL = '/user/partner/wallet/transfer'

export async function getOwnerTransfer() {
  return (await apiClient.get<OwnerTransfer>(ownerTransferURL)).data
}

export async function postOwnerTransfer(siteID: number, amount: number) {
  return (await apiClient.post<OwnerTransfer>(ownerTransferURL, { site_id: siteID, amount })).data
}

export interface PartnerWalletEntry {
  code_id: number | null
  source_id?: number | null
  customer_id?: number | null
  reason?: string
  id: number
  payment_order_id?: number
  kind: string
  amount: number
  balance_after: number
  created_at: string
}

export async function redeemPartnerStock(code: string) {
  return (await apiClient.post<{ amount: number; balance: number }>('/user/partner/wallet/redeem', { code })).data
}

export async function listWalletEntries(page: number) {
  return (await apiClient.get<{ items: PartnerWalletEntry[]; pages: number }>('/user/partner/wallet/history', { params: { page } })).data
}

const balanceCodeURL = '/user/partner/codes'

export async function listBalanceCodes(page: number) {
  return (await apiClient.get<{ items: PartnerBalanceCode[]; pages: number }>(balanceCodeURL, { params: { page } })).data
}

export async function exportBalanceCodes(batch?: number) {
  return (await apiClient.get<PartnerBalanceCode[]>(balanceCodeURL, { params: { export: true, batch_id: batch } })).data
}

export async function issueBalanceCodes(count: number, value: number) {
  return (await apiClient.post<PartnerBalanceCode[]>(balanceCodeURL, { count, value })).data
}

export async function voidBalanceCodes(ids: number[]) {
  return (await apiClient.post<{ count: number }>(balanceCodeURL + '/void', { ids })).data
}

export interface PartnerCustomerReceipt {
  id: number
  code_id: number | null
  original: number
  recovered: number
  available: number
  created_at: string
}

export interface PartnerTransferInput {
  request_id: string
  action: 'customer_fund' | 'customer_return'
  source_id: number
  amount: number
  reason: string
}

export interface PartnerTransferResult {
  id: number
  balance: number
  customer_balance: number
  replayed: boolean
}

export async function partnerCustomerReceipts(customerId: number, page: number) {
  return (await apiClient.get<{ items: PartnerCustomerReceipt[]; pages: number }>(
    '/user/partner/customers/' + customerId + '/receipts', { params: { page } }
  )).data
}

export async function transferPartnerBalance(customerId: number, input: PartnerTransferInput) {
  return (await apiClient.post<PartnerTransferResult>(
    '/user/partner/customers/' + customerId + '/balance', input
  )).data
}

export interface PartnerPayout {
  id: number
  state: 'requested' | 'approved' | 'paid' | 'rejected'
  amount: string
  destination?: string
  note: string
  created_at: string
  reviewed_at?: string
  reviewed_by?: number
  finished_at?: string
  finished_by?: number
}

export interface PartnerFinance {
  site_id: number
  summary: {
    version: number
    auto: boolean
    hours: number
    balance: string
    earned: string
    income: string
    waiting: string
    debt: string
    pending: string
    paid: string
    transferred: string
    fees: string
    gross: string
    returned: string
    reserved: string
    due: string
    received: string
    wholesale: string
    unposted: string
  }
  history: Array<{
    id: number
    kind: string
    actor_id: number
    payout_id?: number
    created_at: string
    amount: string
    income_after: string
    wallet_delta: string
    wallet_after: string
    settled: string
    reason: string
  }>
  payouts: PartnerPayout[]
  payments: Array<{
    id: number
    order_type: string
    paid_at: string
    pay_amount: string
    amount: string
    fee: string
    status: string
    reserved: string
    returned: string | null
  }>
  check?: Record<string, number | null>
  total: number
  payout_count: number
  payment_count: number
  email_verification: boolean
}

function financeURL(adminSiteId?: number) {
  return adminSiteId === undefined ? '/user/partner/finance' : '/admin/partners/' + adminSiteId + '/finance'
}

export async function readPartnerFinance(adminSiteId: number | undefined, page: number) {
  return (await apiClient.get<PartnerFinance>(financeURL(adminSiteId), { params: { page, page_size: 20 } })).data
}

export async function changePartnerFinance(adminSiteId: number | undefined, payload: Record<string, unknown>) {
  return (await apiClient.post<{ request_id: string }>(financeURL(adminSiteId), payload)).data
}
