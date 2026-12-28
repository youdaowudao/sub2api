import { apiClient, type SessionRequestOptions } from './client'

export interface TicketSummary {
  open: Record<number, number>
  unread: Record<number, number>
  managed: number
  latest_event: number
  finance?: number
  latest_invoice?: number
  partner_open?: number
}

export interface TicketItem {
  id: number
  title: string
  status: 'open' | 'resolved' | 'closed'
  pending: boolean
  answered: boolean
  version: number
  unread: boolean
  answer_id: number
  preview: string
  updated_at: string
  user_id?: number
  email?: string
  site_id?: number
  site_name?: string
  order_id?: number
  error_id?: number
}

export interface TicketImage {
  id: string
  mime: string
}

export interface TicketMessage {
  id: number
  action: 'create' | 'reply' | 'reply_close' | 'edit' | 'close' | 'resolve' | 'undo' | 'reopen'
  staff: boolean
  body: string
  time: string
  number?: number
  images?: TicketImage[]
  actor_id?: number
  revision_id?: number
  original?: string
  revisions?: { id: number; actor_id: number; body: string; time: string }[]
}

export interface TicketDetail {
  item: TicketItem
  messages: TicketMessage[]
  more: boolean
  read_through?: number
}

export interface TicketPage {
  items: TicketItem[]
  more: boolean
}

export interface TicketCommand {
  action: TicketMessage['action']
  request_id: string
  title?: string
  body?: string
  order_id?: number
  error_id?: number
  version?: number
  target_id?: number
  revision_id?: number
}

export interface TicketResult {
  event?: TicketMessage
  id: number
  status: TicketItem['status']
  version: number
  pending: boolean
  answered: boolean
  partner_open?: number
  replayed?: boolean
  limit?: Pick<TicketItem, 'id' | 'title'>[]
}

export type TicketScope = boolean | 'owner'

function path(admin: TicketScope) {
  if (admin === 'owner') return '/user/partner/tickets'
  return admin ? '/admin/tickets' : '/user/tickets'
}

export const ticketsAPI = {
  async list(admin: TicketScope, params: { archive: number; page: number; status: string; search: string; site_id?: number }, options: SessionRequestOptions) {
    return (await apiClient.get<TicketPage>(path(admin), { ...options, params })).data
  },
  async detail(admin: TicketScope, id: number, before: number | undefined, options: SessionRequestOptions) {
    return (await apiClient.get<TicketDetail>(`${path(admin)}/${id}`, { ...options, params: { before } })).data
  },
  async submit(admin: TicketScope, id: number, command: TicketCommand, files: File[], options: SessionRequestOptions) {
    const url = id ? `${path(admin)}/${id}/actions` : path(admin)
    if (!files.length) return (await apiClient.post<TicketResult>(url, command, options)).data
    const form = new FormData()
    form.append('command', JSON.stringify(command))
    for (const file of files) form.append('images', file)
    return (await apiClient.post<TicketResult>(url, form, { ...options, headers: { 'Content-Type': 'multipart/form-data' } })).data
  },
  async read(id: number, through: number, options: SessionRequestOptions) {
    return (await apiClient.post<{ changed: boolean; unread: boolean }>(`/user/tickets/${id}/read`, { through }, options)).data
  },
  async image(admin: TicketScope, id: number, messageID: number, key: string, options: SessionRequestOptions) {
    const url = `${path(admin)}/${id}/messages/${messageID}/images/${encodeURIComponent(key)}`
    const response = await apiClient.get<Blob>(url, {
      ...options, responseType: 'blob', validateStatus: status => status === 200 || status === 404
    })
    if (response.status === 404) {
      const error = await response.data.text().then(text => JSON.parse(text)).catch(() => null)
      throw new Error(error?.reason || 'TICKET_IMAGE_MISSING')
    }
    return response.data
  }
}
