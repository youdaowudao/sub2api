import { computed, onScopeDispose, ref, shallowRef, watch, type Ref } from 'vue'
import { scheduledTestsAPI } from '@/api/admin/scheduledTests'
import type { ManualWhitelistTestRun, WhitelistDraftTarget } from '@/types'

type Run = ManualWhitelistTestRun
export const whitelistBatch = (run: Run | null) => run?.plan?.batch ?? run?.result?.batch
export const whitelistRunActive = (run: Run | null) => !!run?.plan?.enabled || !!run?.plan?.batch
const runId = (run: Run | null) => whitelistBatch(run)?.run_id ?? null

// Merge whole snapshots only. A cancellation flag from one response must not
// be stitched onto the rows/count of an older, contradictory response.
export function acceptWhitelistControl(current: Run | null, incoming: Run, interleaved: boolean): Run | null {
  if (!current || !runId(current) || runId(current) !== runId(incoming)) return interleaved ? current : incoming
  if (!whitelistRunActive(current)) return current
  if (!whitelistRunActive(incoming)) return incoming
  if (whitelistBatch(current)?.cancelled) return current
  if (whitelistBatch(incoming)?.cancelled) return incoming
  return interleaved ? current : incoming
}

type Control = {
  id: number; account: number; type: 'start' | 'retry' | 'stop'; priorRun: string | null
  readSeq: number; phase: 'pending' | 'slow' | 'unknown' | 'awaiting_result' | 'settled' | 'confirmed'; closed: boolean
  calibrationUsed: boolean; message: string; models: string[]
}

function hasNewRun(snapshot: Run | null, start: Control) {
  const id = runId(snapshot)
  return !!id && id !== start.priorRun
}

type Read = { id: number; epoch: number; account: number; purpose: 'refresh' | 'apply'; abort: AbortController; cancel: () => void }
type API = Pick<typeof scheduledTestsAPI, 'getWhitelistRun' | 'startWhitelistRun' | 'startDraftWhitelistRun' | 'cancelWhitelistRun'>

export function useManualWhitelistRun(account: Readonly<Ref<number | undefined>>, visible: Readonly<Ref<boolean>>, api: API = scheduledTestsAPI, translate: (key: string, values?: Record<string, string>) => string = key => key) {
  const message = (key: string, values?: Record<string, string>) => translate(`admin.accounts.batchTest.control.${key}`, values)
  const snapshot = shallowRef<Run | null>(null)
  const error = ref('')
  const reading = ref(false)
  const applying = ref(false)
  const writeSeq = ref(0)
  const nextReadAt = ref<number | null>(null)
  const controls = shallowRef<Control[]>([])
  let epoch = 0, readID = 0, controlID = 0
  let readFlight: Read | null = null
  let timer: ReturnType<typeof setTimeout> | undefined
  let disposed = false
  let needsCalibration = false
  let snapshotAccount = account.value
  const operations = () => controls.value.filter(op => op.account === account.value)
  const pending = computed(() => operations().some(op => !op.closed))
  const latestStart = () => operations().filter(op => op.type !== 'stop').at(-1)
  const startingModels = computed(() => {
    const start = latestStart()
    const starting = start && (['pending', 'slow', 'unknown', 'awaiting_result'].includes(start.phase) || (!start.closed && start.phase === 'confirmed'))
    return starting ? start.models : null
  })
  const unknownStart = computed(() => {
    const start = latestStart()
    return start && (start.phase === 'unknown' || start.phase === 'slow') ? start : undefined
  })
  const awaitingStartResult = computed(() => latestStart()?.phase === 'awaiting_result')
  const startNotice = computed(() => latestStart()?.message ?? '')
  const stopNotice = computed(() => {
    const last = operations().at(-1)
    return last?.type === 'stop' && last.message ? { runId: last.priorRun, message: last.message } : null
  })
  const showingPreviousResult = computed(() => {
    return !!runId(snapshot.value) && (awaitingStartResult.value || (startingModels.value !== null && !whitelistRunActive(snapshot.value)))
  })
  const canRead = computed(() => !operations().some(op => !op.closed && op.phase === 'pending'))
  const explicitRestart = computed(() => !!unknownStart.value?.closed && writeSeq.value > unknownStart.value.readSeq && !whitelistRunActive(snapshot.value))
  const notify = () => { controls.value = [...controls.value] }
  function cancelTimer() { if (timer !== undefined) clearTimeout(timer); timer = undefined; nextReadAt.value = null }
  function barrier() {
    epoch++
    if (readFlight) {
      const old = readFlight
      readFlight = null
      old.abort.abort()
      old.cancel()
    }
    reading.value = false
    applying.value = false
    cancelTimer()
  }
  function schedule() {
    cancelTimer()
    if (disposed || !visible.value || !account.value || !canRead.value || error.value || readFlight) return
    if (needsCalibration && !pending.value) {
      needsCalibration = false
      timer = setTimeout(() => { void read() }, 0)
      return
    }
    const batch = whitelistBatch(snapshot.value)
    if (!whitelistRunActive(snapshot.value)) return
    let delay = 5_000
    if (!batch?.models.some(row => row.status === 'running')) {
      // The persisted due time is picked up at :10 by the existing minute scan.
      const times = [snapshot.value?.plan?.next_run_at, ...(batch?.models.map(row => row.retry_at) ?? [])]
        .filter((value): value is string => !!value).map(value => Date.parse(value)).filter(Number.isFinite)
      const due = Math.max(Date.now(), times.length ? Math.min(...times) : Date.now())
      const tick = Math.ceil((due - 10_000) / 60_000) * 60_000 + 10_000
      delay = Math.max(5_000, Math.min(60_000, tick + 500 - Date.now()))
    }
    nextReadAt.value = Date.now() + delay
    timer = setTimeout(() => { void read() }, delay)
  }
  function acceptRead(value: Run) {
    const start = latestStart()
    snapshot.value = value
    error.value = ''
    writeSeq.value++
    if (!start || !hasNewRun(value, start)) return
    if (start.phase === 'awaiting_result') {
      start.phase = 'settled'
      start.message = ''
      notify()
    } else if (start === unknownStart.value) {
      start.phase = 'confirmed'
      if (start.closed) start.message = message('newRound')
      notify()
    }
  }
  async function read(purpose: 'refresh' | 'apply' = 'refresh'): Promise<Run | null> {
    if (disposed || !visible.value || !account.value || readFlight || !canRead.value) return null
    const id = ++readID, capturedEpoch = epoch, accountID = account.value
    const abort = new AbortController()
    let timeout: ReturnType<typeof setTimeout> | undefined
    let cancelRead!: () => void
    const cancelled = new Promise<never>((_, reject) => { cancelRead = () => reject(new Error(message('readObsolete'))) })
    const bounded = new Promise<never>((_, reject) => {
      timeout = setTimeout(() => {
        const timeoutMessage = message('readTimeout')
        if (readFlight?.id === id && epoch === capturedEpoch && account.value === accountID) { error.value = timeoutMessage; barrier() }
        else abort.abort()
        reject(new Error(timeoutMessage))
      }, 30_000)
    })
    readFlight = { id, epoch: capturedEpoch, account: accountID, purpose, abort, cancel: cancelRead }
    reading.value = true
    applying.value = purpose === 'apply'
    cancelTimer()
    needsCalibration = false
    const owns = () => !disposed && readFlight?.id === id && epoch === capturedEpoch && account.value === accountID
    try {
      const value = await Promise.race([api.getWhitelistRun(accountID, { signal: abort.signal, beforeDispatch: owns }), bounded, cancelled])
      if (!owns()) return null
      if (!value || typeof value !== 'object' || !Array.isArray(value.remove_models)) throw new Error(message('invalidRead'))
      acceptRead(value)
      return value
    } catch (cause) {
      if (owns()) { const detail = (cause as { message?: string })?.message; error.value = message('readFailed') + (detail ? ': ' + detail : '') }
      return null
    } finally {
      if (timeout !== undefined) clearTimeout(timeout)
      if (readFlight?.id === id) { readFlight = null; reading.value = false; applying.value = false; schedule() }
    }
  }
  async function control(type: Control['type'], options: { concurrency?: number; runId?: string; explicit?: boolean; models?: WhitelistDraftTarget[] } = {}) {
    const accountID = account.value
    if (!accountID || disposed || applying.value) return
    if (operations().some(op => !op.closed && op.type === type)) return
    if (type !== 'stop' && (pending.value || awaitingStartResult.value || (unknownStart.value && !(options.explicit && explicitRestart.value)))) return
    if (type !== 'start' && !options.runId) return
    if (type === 'stop' && awaitingStartResult.value) return
    if (type === 'stop') {
      const start = latestStart()
      if (start?.closed && startingModels.value === null) start.message = ''
    }
    barrier()
    needsCalibration = false
    const batch = whitelistBatch(snapshot.value)
    const draft = type === 'start' ? options.models !== undefined : options.runId === batch?.run_id && batch?.draft === true
    const models = type === 'retry'
      ? batch?.models.filter(row => ['unknown', 'pending', 'waiting_retry'].includes(row.status)).map(row => row.model) ?? []
      : options.models?.map(row => row.model) ?? [...(snapshot.value?.testable_models ?? batch?.models.filter(row => row.status !== 'skipped').map(row => row.model) ?? [])]
    const priorRun = type === 'stop' ? options.runId ?? null : runId(snapshot.value)
    const op: Control = { id: ++controlID, account: accountID, type, priorRun, readSeq: writeSeq.value, phase: 'pending', closed: false, calibrationUsed: false, message: type === 'stop' ? message('stopping') : message('starting'), models }
    controls.value = [...controls.value, op]
    const soft = setTimeout(() => {
      if (op.closed) return
      op.phase = 'slow'
      op.message = type === 'stop' ? message('stopUnconfirmed') : message('startUnconfirmed')
      notify()
      if (account.value === accountID) { barrier(); schedule() }
    }, 5_000)
    let hard: ReturnType<typeof setTimeout> | undefined
    const bound = new Promise<never>((_, reject) => { hard = setTimeout(() => reject(new Error(message('unconfirmed'))), 30_000) })
    const requestOptions = { beforeDispatch: () => !op.closed }
    const concurrency = options.concurrency ?? 10
    const request = type === 'stop'
      ? api.cancelWhitelistRun(accountID, options.runId!, requestOptions)
      : draft
        ? api.startDraftWhitelistRun(accountID, type === 'retry' ? { concurrency, retry_run_id: options.runId! } : { concurrency, models: options.models! }, requestOptions)
        : api.startWhitelistRun(accountID, { concurrency, ...(type === 'retry' ? { retry_run_id: options.runId } : {}) }, requestOptions)
    // A response after local closure is evidence to refresh, never a snapshot
    // write or a reason to replay a chargeable POST.
    void request.then(() => {
      if (!['unknown', 'confirmed'].includes(op.phase) || !op.closed || account.value !== accountID || op.calibrationUsed) return
      op.calibrationUsed = true
      needsCalibration = true
      schedule()
    }, () => undefined)
    try {
      const value = await Promise.race([request, bound])
      const responseRunId = runId(value)
      op.phase = 'settled'
      op.message = type === 'stop' ? (whitelistRunActive(value) ? message('draining') : message('stopped')) : ''
      if (account.value === accountID) {
        const interleaved = writeSeq.value !== op.readSeq || operations().some(other => other.id > op.id)
        const accepted = acceptWhitelistControl(snapshot.value, value, interleaved)
        snapshot.value = accepted
        if (accepted === value) error.value = ''
        if (accepted !== value && runId(accepted) !== responseRunId) { needsCalibration = true; op.calibrationUsed = true }
      }
      if (type !== 'stop' && responseRunId && (account.value !== accountID || runId(snapshot.value) !== responseRunId)) {
        op.phase = 'awaiting_result'
        op.message = message('accepted')
      }
    } catch (cause) {
      // Transport closure cannot prove whether a server transaction committed.
      const failure = cause as { status?: number; reason?: string; code?: string | number; message?: string; metadata?: Record<string, string>; response?: { status?: number } }
      const status = failure?.status ?? failure?.response?.status
      const reason = failure?.reason || (typeof failure?.code === 'string' ? failure.code : '')
      const draftRouteUnavailable = draft && type !== 'stop' && status === 404 && !reason
      const definitelyRejected = draftRouteUnavailable || ['WHITELIST_RUNNER_BUSY', 'WHITELIST_RUNNER_UNAVAILABLE', 'WHITELIST_START_TIMEOUT', 'WHITELIST_TEST_BUSY', 'WHITELIST_TEST_NO_MODELS', 'WHITELIST_TEST_STOPPING', 'WHITELIST_TEST_STALE', 'WHITELIST_TEST_ADMIN_REQUIRED', 'INVALID_TEST_CONCURRENCY', 'INVALID_MANUAL_TEST', 'ACCOUNT_NOT_FOUND'].includes(reason)
      op.phase = definitelyRejected && !!status ? 'settled' : op.phase === 'confirmed' ? 'confirmed' : 'unknown'
      const summary = op.phase === 'confirmed' ? message('newRound') : type === 'stop' ? message('stopUnconfirmed') : message('unconfirmed')
      if (draftRouteUnavailable) op.message = message('draftRouteUnavailable')
      else if (draft && reason === 'WHITELIST_TEST_STALE' && type !== 'start') op.message = message(type === 'stop' ? 'draftStopStale' : 'draftRetryStale')
      else if (draft && reason === 'WHITELIST_TEST_NO_MODELS') {
        if (failure.metadata?.reason === 'draft_preview_protocol_unknown') {
          op.message = failure.metadata.model
            ? message('draftProtocolUnknownModel', { model: failure.metadata.model })
            : message('draftProtocolUnknownList')
        } else op.message = translate('admin.accounts.batchTest.noTestableModels')
      }
      else op.message = op.phase === 'settled' ? failure?.message || summary : summary + (failure?.message && failure.message !== summary ? ': ' + failure.message : '')
      if (account.value === accountID) {
        if (op.phase === 'unknown') { needsCalibration = true; op.calibrationUsed = true }
        // A rejected control does not invalidate an already successful read.
        // Its direct reason stays in the operation notice.
      }
    } finally {
      clearTimeout(soft)
      if (hard !== undefined) clearTimeout(hard)
      op.closed = true
      if (op.phase === 'unknown') op.readSeq = writeSeq.value
      notify()
      if (account.value === accountID) { barrier(); schedule() }
    }
  }
  watch(account, id => {
    barrier()
    if (id === undefined) return
    if (snapshotAccount !== id) snapshot.value = null
    snapshotAccount = id
    error.value = ''
    needsCalibration = true
    schedule()
  }, { flush: 'sync' })
  watch(visible, value => { if (!value) barrier(); else { needsCalibration = true; schedule() } }, { flush: 'sync' })
  onScopeDispose(() => { disposed = true; barrier() })
  return { snapshot, known: computed(() => snapshot.value !== null && !error.value), error, startNotice, stopNotice, reading, applying, pending, startingModels, awaitingStartResult, showingPreviousResult, canRead, unknownStart, explicitRestart, writeSeq, nextReadAt, read, control, cancelApply: () => { if (readFlight?.purpose === 'apply') barrier() }, pauseReads: barrier }
}
