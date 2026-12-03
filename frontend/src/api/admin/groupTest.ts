import { apiClient, buildApiUrl } from '../client'
import { ADMIN_UI_REQUEST_HEADER } from '../adminUIRequest'

export type GroupTestProtocol = 'messages' | 'responses' | 'chat_completions' | 'gemini'
export type GroupTestTerminal = 'success' | 'retry_success' | 'switch_success' | 'failure' | 'incomplete' | 'not_applicable'
export interface GroupTestModel {
  id: string
  testable: boolean
  reason?: string
}
export interface GroupTestCatalogue {
  protocol: GroupTestProtocol
  models: GroupTestModel[]
}
export interface GroupTestAttempt {
  sequence: number
  group_id: number
  group_name: string
  account_id: number
  account_name: string
  upstream_model?: string
  status: 'dispatching' | 'not_sent' | 'http_accepted' | 'forward_complete' | 'incomplete' | 'transport_unconfirmed' | 'failed' | 'success'
  http_status?: number
  action: 'first' | 'switch' | 'fallback_model' | 'retry' | 'transport_retry'
  elapsed_ms?: number
  error?: string
}
export interface GroupTestComplete {
  status: GroupTestTerminal
  elapsed_ms: number
  account_id?: number
  account_name?: string
  upstream_model?: string
  error?: string
}

export async function getGroupTestModels(id: number, protocol: GroupTestProtocol, signal?: AbortSignal): Promise<GroupTestCatalogue> {
  const { data } = await apiClient.get<GroupTestCatalogue>(`/admin/groups/${id}/test-models`, { params: { protocol }, signal })
  return data
}

const terminalStatuses = new Set<GroupTestTerminal>(['success', 'retry_success', 'switch_success', 'failure', 'incomplete', 'not_applicable'])

export async function testGroupModel(id: number, model: string, protocol: GroupTestProtocol, onAttempt: (attempt: GroupTestAttempt) => void): Promise<GroupTestComplete> {
  const started = performance.now()
  const incomplete = (error?: string): GroupTestComplete => ({ status: 'incomplete', elapsed_ms: performance.now() - started, error })
  try {
    const response = await fetch(buildApiUrl(`/admin/groups/${id}/test`), {
      method: 'POST',
      headers: { Authorization: 'Bearer ' + localStorage.getItem('auth_token'), 'Content-Type': 'application/json', [ADMIN_UI_REQUEST_HEADER]: '1' },
      body: JSON.stringify({ model, protocol })
    })
    if (!response.ok) {
      const error = await response.json().catch(() => null)
      return { status: 'not_applicable', elapsed_ms: performance.now() - started, error: error?.message || `HTTP ${response.status}` }
    }
    const reader = response.body?.getReader()
    if (!reader) return incomplete()
    const decoder = new TextDecoder()
    let buffer = ''
    let terminal: GroupTestComplete | undefined
    const accept = (line: string) => {
      if (!line.startsWith('data:') || terminal) return
      try {
        const event = JSON.parse(line.slice(5).trim())
        if (event.type === 'attempt' && Number.isSafeInteger(event.attempt?.sequence) && event.attempt.sequence > 0) {
          onAttempt(event.attempt as GroupTestAttempt)
        }
        if (event.type === 'complete' && terminalStatuses.has(event.complete?.status)) {
          terminal = event.complete as GroupTestComplete
        }
      } catch { /* malformed events never establish completion */ }
    }
    try {
      while (true) {
        const { done, value } = await reader.read()
        if (done) {
          buffer += decoder.decode()
          if (buffer.trim()) accept(buffer)
          break
        }
        buffer += decoder.decode(value, { stream: true })
        const lines = buffer.split('\n')
        buffer = lines.pop() || ''
        for (const line of lines) accept(line.trimEnd())
      }
    } finally {
      reader.releaseLock?.()
    }
    return terminal ?? incomplete()
  } catch {
    return incomplete()
  }
}

export function groupTestProtocols(platform: string): GroupTestProtocol[] {
  switch (platform) {
    case 'openai': return ['responses']
    case 'anthropic': return ['messages']
    case 'antigravity': return ['messages', 'gemini']
    case 'gemini': return ['gemini']
    case 'composite': return ['chat_completions', 'messages', 'responses', 'gemini']
    default: return ['chat_completions']
  }
}
