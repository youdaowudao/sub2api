import { ref, onBeforeUnmount } from 'vue'
import type { Account } from '@/types'
import { probeAccountText, type TextProbeResult } from '@/utils/accountTextProbe'

export function useAccountTextBatch() {
  const results = ref<Record<string, TextProbeResult>>({})
  const running = ref(false)
  let generation = 0
  let stopRequested = false
  function stop() { stopRequested = true }
  function reset() { generation++; stopRequested = true; results.value = {} }
  onBeforeUnmount(reset)
  async function run(account: Account, models: string[], exactTarget: boolean, concurrency = 1) {
    if (running.value || !models.length || !Number.isSafeInteger(concurrency) || concurrency < 1) return
    const current = ++generation
    const accountId = account.id
    const mode = account.platform === 'grok' ? 'text' : account.platform === 'openai' && !exactTarget ? 'default' : undefined
    stopRequested = false
    running.value = true
    const ids = [...new Set(models)]
    for (const model of ids) results.value[model] = { status: 'pending' }
    let next = 0
    async function consume() {
      while (current === generation && !stopRequested && next < ids.length) {
        const model = ids[next++]
        results.value[model] = { status: 'running' }
        let result: TextProbeResult
        try {
          result = await probeAccountText(accountId, model, mode, exactTarget ? model : undefined)
        } catch (error) {
          result = { status: 'unknown', error: error instanceof Error ? error.message : '' }
        }
        if (current === generation) results.value[model] = result
      }
    }
    try {
      await Promise.all(Array.from({ length: Math.min(concurrency, ids.length) }, () => consume()))
    } finally {
      running.value = false
    }
  }
  return { results, running, run, stop, reset }
}
