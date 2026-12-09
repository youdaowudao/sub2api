import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { displayAdminWindow, makeRecentRange, recentMinutes, type PreciseAdminRange, type RecentMinutes } from '@/utils/adminRecentRange'
import { getCacheHitRateRangeDates, getTodayRangeDates, type CacheHitRateRange } from '@/utils/dateRange'
import type { AdminStatsWindow } from '@/types'

type StatsPreset = CacheHitRateRange | RecentMinutes
export type AdminTableStatsRange = PreciseAdminRange | { start_date: string; end_date: string }

export function useAdminTableStatsWindow() {
  const { t } = useI18n()
  const preset = ref<StatsPreset>('today')
  let recentRange: PreciseAdminRange | undefined
  const recentLabels: Record<RecentMinutes, string> = {
    30: 'admin.usageTableStats.last30Minutes',
    60: 'admin.usageTableStats.lastHour',
    180: 'admin.usageTableStats.last3Hours'
  }
  const options = computed(() => [
    { value: 'today', label: t('dates.today') },
    ...recentMinutes.map(value => ({
      value,
      label: t(recentLabels[value])
    })),
    { value: 'yesterday', label: t('dates.yesterday') },
    { value: 'yesterdayAndToday', label: t('dates.yesterdayAndToday') }
  ])
  const presetLabel = computed(() => options.value.find(option => option.value === preset.value)?.label ?? '')

  const refreshRecentRange = () => {
    recentRange = typeof preset.value === 'number' ? makeRecentRange(preset.value) : undefined
  }
  const select = (value: string | number | boolean | null) => {
    if (value === preset.value || !options.value.some(option => option.value === value)) return false
    preset.value = value as StatsPreset
    refreshRecentRange()
    return true
  }
  const range = (): AdminTableStatsRange => {
    if (recentRange) return recentRange
    const dates = preset.value === 'today' ? getTodayRangeDates() : getCacheHitRateRangeDates(preset.value.toString())
    return { start_date: dates.start, end_date: dates.end }
  }
  const isCurrent = (requested: AdminTableStatsRange) => {
    const current = range()
    return 'start_time' in requested
      ? 'start_time' in current && requested.start_time === current.start_time && requested.end_time === current.end_time
      : 'start_date' in current && requested.start_date === current.start_date && requested.end_date === current.end_date
  }
  return { preset, options, presetLabel, refreshRecentRange, select, range, isCurrent }
}

export function formatAdminTableStatsWindow(window: AdminStatsWindow) {
  return displayAdminWindow(window.window_start, window.window_end)
}
