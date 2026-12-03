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
  async function run(account: Account, models: string[], exactTarget: boolean) {
    if (running.value || !models.length) return
    const current = ++generation
    stopRequested = false
    running.value = true
    const ids = [...new Set(models)]
    for (const model of ids) results.value[model] = { status: 'pending' }
    try {
      for (const model of ids) {
        if (current !== generation || stopRequested) break
        results.value[model] = { status: 'running' }
        let result: TextProbeResult
        try {
          result = await probeAccountText(account.id, model, account.platform === 'grok' ? 'text' : account.platform === 'openai' && !exactTarget ? 'default' : undefined, exactTarget ? model : undefined)
        } catch (error) {
          result = { status: 'unknown', error: error instanceof Error ? error.message : '' }
        }
        if (current === generation) results.value[model] = result
      }
    } finally {
      running.value = false
    }
  }
  return { results, running, run, stop, reset }
}
