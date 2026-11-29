import { defineStore } from 'pinia'
import { ref, shallowRef, watch } from 'vue'
import { adminAPI } from '@/api'
import { normalizeCacheHitRateRange, type CacheHitRateRange } from '@/utils/dateRange'
import type { CustomMenuItem } from '@/types'

export const useAdminSettingsStore = defineStore('adminSettings', () => {
  const loaded = ref(false)
  const loading = ref(false)

  const readCachedBool = (key: string, defaultValue: boolean): boolean => {
    try {
      const raw = localStorage.getItem(key)
      if (raw === 'true') return true
      if (raw === 'false') return false
    } catch {
      // ignore localStorage failures
    }
    return defaultValue
  }

  const writeCachedBool = (key: string, value: boolean) => {
    try {
      localStorage.setItem(key, value ? 'true' : 'false')
    } catch {
      // ignore localStorage failures
    }
  }

  const readCachedString = (key: string, defaultValue: string): string => {
    try {
      const raw = localStorage.getItem(key)
      if (typeof raw === 'string' && raw.length > 0) return raw
    } catch {
      // ignore localStorage failures
    }
    return defaultValue
  }

  const writeCachedString = (key: string, value: string) => {
    try {
      localStorage.setItem(key, value)
    } catch {
      // ignore localStorage failures
    }
  }

  // Default open, but honor cached value to reduce UI flicker on first paint.
  const opsMonitoringEnabled = ref(readCachedBool('ops_monitoring_enabled_cached', true))
  const opsRealtimeMonitoringEnabled = ref(readCachedBool('ops_realtime_monitoring_enabled_cached', true))
  const opsQueryModeDefault = ref(readCachedString('ops_query_mode_default_cached', 'auto'))
  const cacheHitRateDefaultRange = ref(normalizeCacheHitRateRange(readCachedString('cache_hit_rate_default_range_cached', 'today')))
  let cacheHitRateDefaultRangeLocalVersion = 0
  const cacheRangePublication = ref(0)
  const cachedRange = readCachedString('cache_hit_rate_default_range_cached', '')
  let hasConfirmedCacheRange = ['today', 'yesterday', 'yesterdayAndToday'].includes(cachedRange)
  const settingsRangeRead = shallowRef<Promise<CacheHitRateRange | undefined>>()

  // Only the account list consumes the settings result before payment completes.
  async function resolveInitialAccountCacheRange(): Promise<CacheHitRateRange> {
    while (!hasConfirmedCacheRange && settingsRangeRead.value) {
      const read = settingsRangeRead.value
      const version = cacheHitRateDefaultRangeLocalVersion
      // A newer fetch or local publication must wake a waiter even when the
      // earlier settings request has not completed.
      let stop: (() => void) | undefined
      const invalidated = new Promise<undefined>(resolve => {
        stop = watch([settingsRangeRead, cacheRangePublication], () => resolve(undefined), { flush: 'sync' })
      })
      const range = await Promise.race([read, invalidated])
      stop?.()
      if (hasConfirmedCacheRange || version !== cacheHitRateDefaultRangeLocalVersion) break
      if (read !== settingsRangeRead.value) continue
      return range ?? cacheHitRateDefaultRange.value
    }
    return cacheHitRateDefaultRange.value
  }
  const paymentEnabled = ref(readCachedBool('payment_enabled_cached', false))
  const customMenuItems = ref<CustomMenuItem[]>([])

  async function fetch(force = false): Promise<void> {
    if (loaded.value && !force) return
    if (loading.value) return

    const rangeVersion = cacheHitRateDefaultRangeLocalVersion
    loading.value = true
    settingsRangeRead.value = undefined
    try {
      const settingsRead = adminAPI.settings.getSettings()
      settingsRangeRead.value = settingsRead.then(
        settings => normalizeCacheHitRateRange(settings.cache_hit_rate_default_range),
        () => undefined
      )
      const [settings, paymentConfigResp] = await Promise.all([
        settingsRead,
        adminAPI.payment.getConfig()
      ])
      opsMonitoringEnabled.value = settings.ops_monitoring_enabled ?? true
      writeCachedBool('ops_monitoring_enabled_cached', opsMonitoringEnabled.value)

      opsRealtimeMonitoringEnabled.value = settings.ops_realtime_monitoring_enabled ?? true
      writeCachedBool('ops_realtime_monitoring_enabled_cached', opsRealtimeMonitoringEnabled.value)

      opsQueryModeDefault.value = settings.ops_query_mode_default || 'auto'
      writeCachedString('ops_query_mode_default_cached', opsQueryModeDefault.value)

      if (rangeVersion === cacheHitRateDefaultRangeLocalVersion) {
        cacheHitRateDefaultRange.value = normalizeCacheHitRateRange(settings.cache_hit_rate_default_range)
        hasConfirmedCacheRange = true
        cacheRangePublication.value++
        writeCachedString('cache_hit_rate_default_range_cached', cacheHitRateDefaultRange.value)
      }

      customMenuItems.value = Array.isArray(settings.custom_menu_items) ? settings.custom_menu_items : []

      paymentEnabled.value = paymentConfigResp.data?.enabled ?? false
      writeCachedBool('payment_enabled_cached', paymentEnabled.value)

      loaded.value = true
    } catch (err) {
      // Keep cached/default value: do not "flip" the UI based on a transient fetch failure.
      console.error('[adminSettings] Failed to fetch settings:', err)
    } finally {
      loading.value = false
    }
  }

  function setOpsMonitoringEnabledLocal(value: boolean) {
    opsMonitoringEnabled.value = value
    writeCachedBool('ops_monitoring_enabled_cached', value)
    loaded.value = true
  }

  function setOpsRealtimeMonitoringEnabledLocal(value: boolean) {
    opsRealtimeMonitoringEnabled.value = value
    writeCachedBool('ops_realtime_monitoring_enabled_cached', value)
    loaded.value = true
  }

  function setPaymentEnabledLocal(value: boolean) {
    paymentEnabled.value = value
    writeCachedBool('payment_enabled_cached', value)
    loaded.value = true
  }

  function setOpsQueryModeDefaultLocal(value: string) {
    opsQueryModeDefault.value = value || 'auto'
    writeCachedString('ops_query_mode_default_cached', opsQueryModeDefault.value)
    loaded.value = true
  }

  function setCacheHitRateDefaultRangeLocal(value: string) {
    cacheHitRateDefaultRangeLocalVersion++
    hasConfirmedCacheRange = true
    cacheHitRateDefaultRange.value = normalizeCacheHitRateRange(value)
    cacheRangePublication.value++
    writeCachedString('cache_hit_rate_default_range_cached', cacheHitRateDefaultRange.value)
    loaded.value = true
  }

  // Keep UI consistent if we learn that ops is disabled via feature-gated 404s.
  // (event is dispatched from the axios interceptor)
  let eventHandlerCleanup: (() => void) | null = null

  function initializeEventListeners() {
    if (eventHandlerCleanup) return

    try {
      const handler = () => {
        setOpsMonitoringEnabledLocal(false)
      }
      window.addEventListener('ops-monitoring-disabled', handler)
      eventHandlerCleanup = () => {
        window.removeEventListener('ops-monitoring-disabled', handler)
      }
    } catch {
      // ignore window access failures (SSR)
    }
  }

  if (typeof window !== 'undefined') {
    initializeEventListeners()
  }

  return {
    loaded,
    loading,
    opsMonitoringEnabled,
    opsRealtimeMonitoringEnabled,
    opsQueryModeDefault,
    cacheHitRateDefaultRange,
    setCacheHitRateDefaultRangeLocal,
    cacheRangePublication,
    resolveInitialAccountCacheRange,
    paymentEnabled,
    customMenuItems,
    fetch,
    setOpsMonitoringEnabledLocal,
    setOpsRealtimeMonitoringEnabledLocal,
    setPaymentEnabledLocal,
    setOpsQueryModeDefaultLocal
  }
})
