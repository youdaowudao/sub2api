import { computed, onScopeDispose, reactive, watch } from 'vue'
import type { Account } from '@/types'
import { probeAccountText, type TextProbeResult } from '@/utils/accountTextProbe'

export function useAccountTextBatch(accountId: () => number | undefined) {
  type Slot = {
    results: Record<string, TextProbeResult>
    running: boolean
    stopping: boolean
    stopRequested: boolean
    backgroundRunId?: string
  }
  const slots = reactive<Record<number, Slot>>({})

  function ensure(id: number) {
    if (!slots[id]) slots[id] = { results: {}, running: false, stopping: false, stopRequested: false }
    return slots[id]
  }

  function halt(id: number) {
    const slot = slots[id]
    if (slot?.running) {
      slot.stopRequested = true
      slot.stopping = true
    }
  }

  let lastId = accountId()
  watch(accountId, id => {
    if (id === undefined) return
    if (lastId !== undefined && id !== lastId) halt(lastId)
    lastId = id
  }, { flush: 'sync' })

  const results = computed<Record<string, TextProbeResult>>({
    get: () => {
      const id = accountId()
      return id === undefined ? {} : slots[id]?.results ?? {}
    },
    set: value => {
      const id = accountId()
      if (id !== undefined) ensure(id).results = value
    }
  })
  const running = computed(() => {
    const id = accountId()
    return id !== undefined && (slots[id]?.running ?? false)
  })
  const stopping = computed(() => {
    const id = accountId()
    return id !== undefined && (slots[id]?.stopping ?? false)
  })
  const backgroundRunId = computed(() => {
    const id = accountId()
    return id === undefined ? undefined : slots[id]?.backgroundRunId
  })

  function stop() {
    if (lastId !== undefined) halt(lastId)
  }
  onScopeDispose(() => Object.keys(slots).forEach(id => halt(Number(id))))

  async function run(account: Account, models: string[], exactTarget: boolean, concurrency = 1, testPoolAllowed = false, options?: {
    previewModels: ReadonlyMap<string, string>; backgroundRunId?: string
  }) {
    const slot = ensure(account.id)
    if (slot.running || !models.length || !Number.isSafeInteger(concurrency) || concurrency < 1) return
    const mode = account.platform === 'grok' ? 'text' : account.platform === 'openai' && !exactTarget ? 'default' : undefined
    slot.stopRequested = false
    slot.stopping = false
    slot.running = true
    slot.backgroundRunId = options?.backgroundRunId
    const ids = [...new Set(models)]
    const runResults = slot.results
    for (const model of ids) runResults[model] = { status: 'pending' }
    const probeAccountId = account.id
    let next = 0
    async function consume() {
      while (!slot.stopRequested && next < ids.length) {
        const model = ids[next++]
        runResults[model] = { status: 'running' }
        let result: TextProbeResult
        try {
          const previewProtocol = options?.previewModels.get(model)
          result = previewProtocol === undefined
            ? await probeAccountText(probeAccountId, model, mode, exactTarget ? model : undefined, undefined, testPoolAllowed ? Math.min(concurrency, ids.length) : undefined)
            : await probeAccountText(probeAccountId, model, undefined, undefined, undefined, undefined, previewProtocol, true)
        } catch (error) {
          result = { status: 'unknown', error: error instanceof Error ? error.message : '' }
        }
        runResults[model] = result
      }
    }
    try {
      await Promise.all(Array.from({ length: Math.min(concurrency, ids.length) }, () => consume()))
    } finally {
      for (const model of ids) if (runResults[model]?.status === 'pending') runResults[model] = { status: 'not_started' }
      slot.running = false
      slot.stopping = false
    }
  }
  return { results, running, stopping, backgroundRunId, run, stop }
}
