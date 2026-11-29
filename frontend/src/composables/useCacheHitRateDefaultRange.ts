import { computed, ref, watch } from 'vue'
import { useAdminSettingsStore } from '@/stores/adminSettings'
import { getCacheHitRateRangeDates, type CacheHitRateRange } from '@/utils/dateRange'

export function useCacheHitRateDefaultRange(onChange: () => void, accountInitial = false) {
  const settings = useAdminSettingsStore()
  const accountRange = ref<CacheHitRateRange>()
  const currentRange = () => accountRange.value ?? settings.cacheHitRateDefaultRange
  const dates = { get value() { return getCacheHitRateRangeDates(currentRange()) } }
  if (accountInitial) {
    watch(() => settings.cacheRangePublication, () => { accountRange.value = undefined }, { flush: 'sync' })
  }
  watch(currentRange, onChange)
  void settings.fetch()
  const resolveInitialRange = async () => {
    if (!accountInitial) return
    const publication = settings.cacheRangePublication
    const range = await settings.resolveInitialAccountCacheRange()
    if (publication === settings.cacheRangePublication) accountRange.value = range
  }
  return { dates, resolveInitialRange, loading: computed(() => settings.loading) }
}
