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
  source: 'order' | 'redeem'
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

export interface Invoice {
  has_deductions?: boolean
  id: number
  company: string
  company_id: number
  source: InvoiceSource['source'] | 'bank'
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
  async list(admin: boolean, page: number) {
    const params = { page, page_size: 10 }
    return (await apiClient.get<BasePaginationResponse<Invoice>>(admin ? adminPath : path, { params })).data
  },
  async reject(id: number, note: string) {
    await apiClient.post(`${adminPath}/${id}/reject`, { note })
  },
  async issue(id: number, number: string) {
    await apiClient.post(`${adminPath}/${id}/issue`, { number })
  },
  async register(input: {
    company_id: number; paid: number; credit: number
    title: string; tax_id: string; email: string
  }, requestId: string) {
    return (await apiClient.post<{ id: number }>('/admin/payment/enterprise/bank', input, {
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
export function invoiceFee(amount: number, preview: InvoicePreview) {
  const cents = Math.round(amount * 100)
  const feeCents = Math.ceil(Number((cents * Number(preview.fee_percent) / 100).toPrecision(15)))
  return Number((feeCents / 100 * Number(preview.multiplier)).toFixed(8))
}

export const invoiceItem = '*生产生活服务*信息系统服务'
