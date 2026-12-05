import { ref, onScopeDispose } from 'vue'
import type { Account } from '@/types'
import { probeAccountText, type TextProbeResult } from '@/utils/accountTextProbe'

export function useAccountTextBatch() {
  const results = ref<Record<string, TextProbeResult>>({})
  const running = ref(false)
  const stopping = ref(false)
  const finishingPrevious = ref(false)
  const drainingResults = ref<Record<string, TextProbeResult>>({})
  let generation = 0
  let stopRequested = false
  function stop() { stopRequested = true; stopping.value = running.value }
  function reset() {
    generation++
    stop()
    if (running.value && !finishingPrevious.value) { drainingResults.value = results.value; finishingPrevious.value = true }
    results.value = {}
  }
  onScopeDispose(reset)
  async function run(account: Account, models: string[], exactTarget: boolean, concurrency = 1, testPoolAllowed = false) {
    if (running.value || !models.length || !Number.isSafeInteger(concurrency) || concurrency < 1) return
    const current = ++generation
    const accountId = account.id
    const mode = account.platform === 'grok' ? 'text' : account.platform === 'openai' && !exactTarget ? 'default' : undefined
    stopRequested = false
    stopping.value = false
    running.value = true
    const ids = [...new Set(models)]
    const runResults = results.value
    for (const model of ids) results.value[model] = { status: 'pending' }
    let next = 0
    async function consume() {
      while (current === generation && !stopRequested && next < ids.length) {
        const model = ids[next++]
        runResults[model] = { status: 'running' }
        let result: TextProbeResult
        try {
          result = await probeAccountText(accountId, model, mode, exactTarget ? model : undefined, undefined, testPoolAllowed ? Math.min(concurrency, ids.length) : undefined)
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
      running.value = false
      stopping.value = false
      finishingPrevious.value = false
      drainingResults.value = {}
    }
  }
  return { results, running, stopping, finishingPrevious, drainingResults, run, stop, reset }
}
