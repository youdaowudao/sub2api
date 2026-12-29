import type { BasePaginationResponse } from '@/types'
import { apiClient } from '@/api/client'

export interface InvoiceProfile {
  id: number
  revision: number
  title: string
  tax_id: string
  email: string
}

export interface InvoiceSource {
  reference: string
  method: string
  source: 'order' | 'redeem' | 'bank'
  id: number
  time: string
  amount: string
}

export interface InvoicePreview {
  profiles: InvoiceProfile[]
  balance: string
  fee_percent: string
  multiplier: string
  items: InvoiceSource[]
}

export interface InvoiceProgress {
  status: 'pending' | 'issued' | 'rejected'
  number: string
  note: string
  reviewed_at?: string | null
  can_undo?: boolean
  direct?: boolean
  cancelled?: boolean
  remaining_ids: number[]
  issued_amount: string
  refundable_fee: string
  refunded_fee: string
  batches: { id?: number; ids: number[]; amount: string; number: string; time: string }[]
}

export interface InvoiceUndo {
  batch_id?: number
  remaining_ids?: number[]
  reviewed_at?: string
  direct: boolean
}

export interface InvoiceUndoResult {
  progress: InvoiceProgress
  balance?: number
}

export interface Invoice {
  progress?: InvoiceProgress
  has_deductions?: boolean
  id: number
  company: string
  company_id: number
  applicant?: string
  source: InvoiceSource['source']
  ids: number[]
  purchase_ref: string
  title: string
  tax_id: string
  email: string
  amount: string
  fee: string
  fee_percent: string
  status: 'pending' | 'issued' | 'rejected'
  number: string
  note: string
  created_at: string
}

export type InvoiceStatus = Invoice['status'] | 'unissued' | 'na'
export interface FinancePayment {
  id: number
  method: string
  reference: string
  status: string
  payer: string
  created_at: string
  paid_at: string | null
  completed_at: string | null
  paid: number
  credit: number
  refund: number
  net: number
  reviewed_at?: string
  invoice_status: InvoiceStatus
  number: string
  invoice_id: number
  charge?: { fee: string; rate: string; count: number; refunded: string } | null
}

export interface FinancePayments extends Omit<InvoicePreview, 'items' | 'balance'> {
  progress?: InvoiceProgress
  company_id: number
  company: string
  email: string
  active: boolean
  balance: number
  total: number
  items: FinancePayment[]
  selected: FinancePayment[]
  matches?: Pick<FinancePayment, 'id' | 'net' | 'method'>[]
}

// Match invoiceRefund: round the cumulative retained share up once, then
// subtract successive totals. Never round up each payment independently.
export function feeShare(fee: string, amount: string, issuedCents: number) {
  const [whole, fraction = ''] = fee.split('.')
  const places = Math.max(2, fraction.replace(/0+$/, '').length)
  const units = BigInt(whole + fraction.padEnd(places, '0').slice(0, places))
  const total = BigInt(Math.round(Number(amount) * 100))
  if (total <= 0n || issuedCents <= 0) return 0
  if (BigInt(issuedCents) >= total) return Number(fee)
  const retained = (units * BigInt(issuedCents) + total - 1n) / total
  return Number(retained) / 10 ** places
}

export function invoiceSummary(item: Invoice) {
  const progress = item.progress
  const remaining = progress?.remaining_ids ?? (item.status === 'issued' ? [] : item.ids)
  const partial = !!progress?.batches.length
  const issued = item.ids.length - remaining.length
  const issuedAmount = Number(progress?.issued_amount ?? (item.status === 'issued' ? item.amount : 0))
  const left = (Math.round(Number(item.amount) * 100) - Math.round(issuedAmount * 100)) / 100
  const refunded = Number(progress?.refunded_fee ?? (item.status === 'rejected' ? item.fee : 0))
  const fee = Number(item.fee)
  const refundable = Number(progress?.refundable_fee ?? (item.status === 'pending' ? item.fee : 0))
  const issuedFee = Number((fee - refunded - refundable).toFixed(8))
  const status: Invoice['status'] | 'partial' | 'partialRejected' | 'cancelled' = progress?.cancelled ? 'cancelled' :
    partial && remaining.length ? (item.status === 'pending' ? 'partial' : 'partialRejected') : item.status
  return {
    remaining, issued, issuedAmount, left, refunded, partial,
    refundable, issuedFee,
    retained: Number((fee - refunded).toFixed(8)),
    status,
  }
}

export function batchFees(item: Invoice) {
  let cents = 0
  let previous = 0
  return (item.progress?.batches ?? []).map(batch => {
    cents += Math.round(Number(batch.amount) * 100)
    const cumulative = feeShare(item.fee, item.amount, cents)
    const amount = Number((cumulative - previous).toFixed(8))
    previous = cumulative
    return amount
  })
}

export function paymentFees(item: Invoice, rows: FinancePayment[], selected: number[]) {
  const shares = new Map<number, number>()
  const source = new Map(rows.map(row => [row.id, row]))
  if (item.source !== 'order' || source.size !== item.ids.length ||
      Math.round(selectedAmount(rows) * 100) !== Math.round(Number(item.amount) * 100)) return shares
  const issued = item.progress?.batches.flatMap(batch => batch.ids) ?? []
  const order = new Set([...issued, ...selected, ...rows.map(row => row.id)])
  let cents = 0
  let previous = 0
  for (const id of order) {
    const row = source.get(id)
    if (!row) return new Map<number, number>()
    cents += Math.round(row.net * 100)
    const cumulative = feeShare(item.fee, item.amount, cents)
    shares.set(id, Number((cumulative - previous).toFixed(8)))
    previous = cumulative
  }
  return shares
}

const path = '/payment/enterprise/invoices'
const profilesPath = '/payment/enterprise/invoice-profiles'
const adminPath = '/admin' + path

export const invoices = {
  async profiles() {
    return (await apiClient.get<InvoiceProfile[]>(profilesPath)).data
  },
  async saveProfile(profile: InvoiceProfile) {
    await apiClient.put(profilesPath, profile)
  },
  async deleteProfile(profile: InvoiceProfile) {
    await apiClient.delete(profilesPath, { data: { id: profile.id, revision: profile.revision } })
  },
  async preview() {
    return (await apiClient.get<InvoicePreview>('/payment/enterprise/invoice-sources')).data
  },
  async submit(input: {
    source: InvoiceSource['source']; ids: number[]; purchase_ref: string; amount: number
    fee_percent: string; fee: number; profile_id: number; revision: number
  }) {
    return (await apiClient.post<{ id: number }>(path, input)).data
  },
  async list(admin: boolean, page: number, status = '', search = '') {
    const params = { page, page_size: 10, status, search }
    return (await apiClient.get<BasePaginationResponse<Invoice>>(admin ? adminPath : path, { params })).data
  },
  async payments(params: { company_id?: number; invoice_id?: number; page: number; status: string; search: string; select_all?: 'bank' | 'order' }) {
    return (await apiClient.get<FinancePayments>('/admin/payment/enterprise/payments', { params: { ...params, page_size: 10 } })).data
  },
  async applyForCompany(input: {
    company_id: number; source: 'bank' | 'order'; ids: number[]; amount: number
    fee_percent: string; fee: number; profile_id: number; revision: number; invoice_status: 'pending' | 'issued'; number: string
  }) {
    return (await apiClient.post<{ id: number }>(adminPath, input)).data
  },
  async undo(id: number, input: InvoiceUndo) {
    return (await apiClient.post<InvoiceUndoResult>(`${adminPath}/${id}/undo`, input)).data
  },
  async reject(id: number, note: string, remaining_ids?: number[]) {
    await apiClient.post(`${adminPath}/${id}/reject`, { note, remaining_ids })
  },
  async issue(id: number, number: string, ids?: number[], remaining_ids?: number[]) {
    await apiClient.post(`${adminPath}/${id}/issue`, { number, ids, remaining_ids })
  },
  async register(input: {
    company_id: number; paid: number; credit: number
    invoice_status?: 'pending' | 'issued'; profile_id?: number; revision?: number; number?: string
  }, requestId: string) {
    return (await apiClient.post<{ id: number; invoice_status: InvoiceStatus; number?: string; warning?: string }>('/admin/payment/enterprise/bank', input, {
      headers: { 'Idempotency-Key': requestId },
    })).data
  },
}

// Start with whole cents so 1,024.35 at 90% rounds to 921.92.
export function bankCredit(paid: number, percent: number) {
  const cents = Math.round(paid * 100)
  return Math.round(Number((cents * percent / 100).toPrecision(15))) / 100
}

// Round the fee up to a whole cent before converting to wallet units.
export function invoiceFee(amount: number, preview: Pick<InvoicePreview, 'fee_percent' | 'multiplier'>) {
  const cents = Math.round(amount * 100)
  const feeCents = Math.ceil(Number((cents * Number(preview.fee_percent) / 100).toPrecision(15)))
  return Number((feeCents / 100 * Number(preview.multiplier)).toFixed(8))
}

export function selectedAmount(rows: Pick<FinancePayment, 'net'>[]) {
  return rows.reduce((sum, row) => sum + Math.round(row.net * 100), 0) / 100
}

export const invoiceItem = '*生产生活服务*信息系统服务'
