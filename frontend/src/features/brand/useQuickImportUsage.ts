import { computed, onMounted, onUnmounted, ref, watch, type Ref } from 'vue'
import type { ApiKey } from '@/types'

const usageStorageKey = (accountId: number) => `quick-import-key-used:${accountId}`

export function hasUsedQuickImportKey(keys: readonly ApiKey[], accountId: number | undefined) {
  return accountId !== undefined && keys.some(key =>
    key.user_id === accountId && key.last_used_at && Number.isFinite(Date.parse(key.last_used_at))
  )
}

export function useQuickImportUsage(accountId: Ref<number | undefined>, hasUsed: Ref<boolean>) {
  const knownAccount = ref<number>()

  watch([accountId, hasUsed], ([id, used]) => {
    if (id === undefined || knownAccount.value === id) return
    const key = usageStorageKey(id)
    try {
      if (localStorage.getItem(key) === '1') {
        knownAccount.value = id
        return
      }
    } catch {
      // A blocked browser store still allows this page to use its own evidence.
    }
    if (!used) return
    knownAccount.value = id
    try {
      localStorage.setItem(key, '1')
    } catch {
      // The current page still remembers the positive evidence.
    }
  }, { immediate: true })

  function onStorage(event: StorageEvent) {
    const id = accountId.value
    if (id !== undefined && event.key === usageStorageKey(id) && event.newValue === '1') knownAccount.value = id
  }

  onMounted(() => window.addEventListener('storage', onStorage))
  onUnmounted(() => window.removeEventListener('storage', onStorage))

  return computed(() => accountId.value !== undefined && (knownAccount.value === accountId.value || hasUsed.value))
}
