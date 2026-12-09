import { computed, inject, onScopeDispose, provide, reactive, shallowRef, watch, type InjectionKey, type Ref } from 'vue'
import type { Account } from '@/types'
import { probeAccountText, type TextProbeResult } from '@/utils/accountTextProbe'
import { detailedAccountTestMode, type DetailedAccountTestMode } from '@/utils/accountQuickModelTest'

export interface QuickDetailedSnapshot {
  status: 'idle' | 'connecting' | 'success' | 'error'
  output: { text: string; class: string }[]
  streaming: string; error: string
  images: { url: string; mimeType?: string }[]
  audios: { url: string; mimeType?: string }[]
  videos: { url: string; mimeType?: string }[]
}
export interface QuickTestRecord {
  key: string; account: Account; mappingKey: string; target: string; mode: DetailedAccountTestMode
  result?: TextProbeResult; elapsed: number; started: number; requestInFlight: boolean
  detailed?: QuickDetailedSnapshot; session: number
  previewProtocol?: string
}
export function quickTestKey(accountID: number, mappingKey: string, target: string, mode: DetailedAccountTestMode, preview = false) {
  return JSON.stringify(preview ? [accountID, mappingKey, target, mode, 'preview'] : [accountID, mappingKey, target, mode])
}
export function createAccountQuickTestSession(account: Readonly<Ref<Account | null>>, translate: (key: string) => string = key => key) {
  const records = reactive<Record<string, QuickTestRecord>>({})
  const detail = shallowRef<{ key: string; account: Account; mappingKey: string; target: string; mode: DetailedAccountTestMode; session: number } | null>(null)
  const detailShow = shallowRef(false)
  const controllers = new Map<string, AbortController>()
  let serial = 0
  let clock: ReturnType<typeof setInterval> | undefined
  const actualInFlight = computed(() => Object.values(records).filter(record => record.requestInFlight))
  function tick() {
    if (clock) return
    clock = setInterval(() => {
      for (const record of actualInFlight.value) record.elapsed = performance.now() - record.started
      if (!actualInFlight.value.length && clock) { clearInterval(clock); clock = undefined }
    }, 100)
  }
  function recordFor(mappingKey: string, target: string, previewProtocol?: string) {
    const a = account.value
    if (!a) return
    const mode = detailedAccountTestMode(a.platform, target)
    const key = quickTestKey(a.id, mappingKey, target, mode, previewProtocol !== undefined)
    records[key] ??= { key, account: a, mappingKey, target, mode, elapsed: 0, started: 0, requestInFlight: false, session: 0, previewProtocol }
    const record = records[key]
    if (!record.requestInFlight) record.previewProtocol = previewProtocol
    return record
  }
  async function startText(record: QuickTestRecord) {
    if (record.requestInFlight || actualInFlight.value.some(row => row.target === record.target)) return
    record.requestInFlight = true
    record.started = performance.now()
    record.elapsed = 0
    record.result = { status: 'running' }
    const abort = new AbortController()
    controllers.set(record.key, abort)
    tick()
    try {
      record.result = await probeAccountText(record.account.id, record.mappingKey, record.account.platform === 'grok' ? 'text' : undefined, record.target, abort.signal, undefined, record.previewProtocol)
      if (record.result.status === 'unknown' && abort.signal.aborted) record.result.error = translate('admin.accounts.quickTest.cancelled')
      else if (record.result.status === 'unknown' && !record.result.error) record.result.error = translate('admin.accounts.batchTest.unknown')
    } catch (cause) {
      record.result = { status: 'unknown', error: abort.signal.aborted ? translate('admin.accounts.quickTest.cancelled') : cause instanceof Error ? cause.message : translate('admin.accounts.batchTest.unknown') }
    } finally {
      record.elapsed = performance.now() - record.started
      record.requestInFlight = false
      if (controllers.get(record.key) === abort) controllers.delete(record.key)
    }
  }
  function openDetailed(record: QuickTestRecord) {
    if (detail.value && records[detail.value.key]?.requestInFlight) { detailShow.value = true; return }
    record.session = ++serial
    detail.value = { key: record.key, account: record.account, mappingKey: record.mappingKey, target: record.target, mode: record.mode, session: record.session }
    detailShow.value = true
  }
  function recordDetailedSnapshot(session: number, value: QuickDetailedSnapshot) {
    const record = Object.values(records).find(row => row.session === session)
    if (record) record.detailed = value
  }
  function detailedBusy(session: number, value: boolean) {
    const record = Object.values(records).find(row => row.session === session)
    if (!record) return
    record.requestInFlight = value
    if (value) { record.started = performance.now(); record.result = { status: 'running' }; tick() }
    else record.elapsed = performance.now() - record.started
  }
  function detailedResult(result: { session?: number; success: boolean; elapsed: number; error?: string; model?: string }) {
    const record = Object.values(records).find(row => row.session === result.session)
    if (record) { record.result = { status: result.success ? 'success' : 'failure', elapsed: result.elapsed, actualModel: result.model, error: result.error }; record.elapsed = result.elapsed }
  }
  function explicitCancel(key: string) { controllers.get(key)?.abort() }
  function clearPreview(model?: string) {
    for (const record of Object.values(records)) {
      if (record.previewProtocol !== undefined && (model === undefined || record.target === model)) {
        explicitCancel(record.key)
        delete records[record.key]
      }
    }
  }
  function closeDetailed() { detailShow.value = false }
  function dispose() {
    clearPreview()
    controllers.clear()
    if (clock) clearInterval(clock)
    clock = undefined
    detailShow.value = false
    detail.value = null
    for (const key of Object.keys(records)) delete records[key]
  }
  let ownerID = account.value?.id
  watch(() => account.value?.id, id => {
    if (id === undefined) return
    if (ownerID !== undefined && id !== ownerID) dispose()
    ownerID = id
  }, { flush: 'sync' })
  onScopeDispose(dispose)
  return { account, records, actualInFlight, detail, detailShow, recordFor, startText, openDetailed, closeDetailed, recordDetailedSnapshot, detailedBusy, detailedResult, explicitCancel, clearPreview, dispose }
}
export type AccountQuickTestSession = ReturnType<typeof createAccountQuickTestSession>
const quickSessionKey: InjectionKey<AccountQuickTestSession> = Symbol('account-quick-test-session')
export function provideAccountQuickTestSession(account: Readonly<Ref<Account | null>>, translate: (key: string) => string = key => key) {
  const session = createAccountQuickTestSession(account, translate)
  provide(quickSessionKey, session)
  return session
}
export const injectAccountQuickTestSession = () => inject(quickSessionKey, null)
