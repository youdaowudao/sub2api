<template>
  <div class="card min-w-0 p-4" data-testid="admin-dashboard-token-bars">
    <div class="flex items-start justify-between gap-4">
      <h3 class="text-sm font-semibold text-gray-900 dark:text-white">{{ t('admin.dashboard.tokenUsageTrend') }}</h3>
      <div class="text-right">
        <div class="text-sm font-semibold tabular-nums text-gray-900 dark:text-white" data-testid="token-bars-total">
          {{ t(textKey('total'), { count: failed ? '—' : formatDashboardTokens(total) }) }}
        </div>
        <div class="text-xs text-gray-500 dark:text-gray-400">{{ rangeLabel }}</div>
      </div>
    </div>
    <div class="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-gray-600 dark:text-gray-300">
      <span v-for="item in legend" :key="item.media" class="inline-flex items-center gap-1">
        <span class="h-2.5 w-2.5 rounded-sm" :style="{ backgroundColor: colors[item.media] }" />
        {{ item.label }}
        <span class="font-medium tabular-nums">{{ failed || !item.hasValue ? '—' : formatDashboardTokens(item.total) }}</span>
        <span v-if="!failed && item.unknown" class="text-gray-400">{{ t(textKey(granularity === 'day' ? 'daysUnrecorded' : 'periodsUnrecorded'), { count: item.unknown }) }}</span>
      </span>
    </div>
    <div v-if="selectedBucket && !failed && !loading" class="mt-2 flex flex-wrap items-center gap-2 text-xs" data-testid="token-bars-selection">
      <span>{{ t(textKey('selected'), { day: bucketTitle(selectedBucket), count: formatDashboardTokens(selectedBucket.total ?? 0) }) }}</span>
      <button type="button" class="btn btn-primary btn-sm" @click="emit('view-day', selectedBucket.key)">{{ t(textKey('viewDay')) }}</button>
      <button type="button" class="btn btn-secondary btn-sm" @click="selectedKey = ''">{{ t('common.cancel') }}</button>
    </div>
    <div class="relative mt-3 h-64">
      <Bar v-if="showChart && !failed" :data="chartData" :options="options" :plugins="[barLabels]" />
      <div v-else-if="failed" class="flex h-full flex-col items-center justify-center gap-1 text-center">
        <p class="text-sm text-gray-700 dark:text-gray-200">{{ t(textKey('failed')) }}</p>
        <p class="text-xs text-gray-500">{{ t(textKey('failedDetail'), { range: rangeLabel }) }}</p>
      </div>
      <div v-else-if="!loading" class="flex h-full items-center justify-center text-sm text-gray-500">
        {{ t(textKey('empty')) }}
      </div>
      <div v-if="loading" class="absolute inset-0 flex items-center justify-center bg-white/60 dark:bg-dark-800/60">
        <LoadingSpinner />
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { Chart as ChartJS, BarElement, CategoryScale, LinearScale, Tooltip } from 'chart.js'
import type { ChartData, ChartOptions, Plugin } from 'chart.js'
import { Bar } from 'vue-chartjs'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { displayAdminWindow } from '@/utils/adminRecentRange'
import type { AdminTrendPoint } from '@/types'
import { buildAdminDashboardTokenBuckets, dashboardMedia, dashboardMediaTokens, formatDashboardTokens } from './adminDashboardTokenBuckets'
import type { AdminDashboardGranularity, AdminDashboardTokenBucket, AdminDashboardTrendRange, DashboardMedia } from './adminDashboardTokenBuckets'

ChartJS.register(BarElement, CategoryScale, LinearScale, Tooltip)

const props = defineProps<{
  trendData: AdminTrendPoint[]
  range: AdminDashboardTrendRange
  granularity: AdminDashboardGranularity
  asOf: string
  loading: boolean
  failed: boolean
}>()
const emit = defineEmits<{ 'view-day': [date: string] }>()
const { t, locale } = useI18n()
const textKey = (key: string) => 'admin.dashboard.tokenBars.' + key
const colors = { other: '#3b82f6', image: '#f59e0b', video: '#8b5cf6' }
const isDarkMode = computed(() => document.documentElement.classList.contains('dark'))
const chartColors = computed(() => ({
  text: isDarkMode.value ? '#e5e7eb' : '#374151',
  grid: isDarkMode.value ? '#374151' : '#e5e7eb'
}))
const selectedKey = ref('')
watch(() => [props.range, props.granularity, props.loading], () => { selectedKey.value = '' })
const asOf = computed(() => new Date(props.asOf))
const buckets = computed(() => buildAdminDashboardTokenBuckets(props.trendData, props.range, props.granularity, asOf.value))
const selectedBucket = computed(() => buckets.value.find(bucket => bucket.key === selectedKey.value))
const periodDate = (value: Date) => String(value.getMonth() + 1).padStart(2, '0') + '-' + String(value.getDate()).padStart(2, '0')
const periodTime = (value: Date) => new Intl.DateTimeFormat(locale.value, { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' }).format(value)
const weekday = (value: Date) => new Intl.DateTimeFormat(locale.value, { weekday: 'short' }).format(value)
const rangeLabel = computed(() => {
  if ('start_time' in props.range) return displayAdminWindow(props.range.start_time, props.range.end_time)
  const start = props.range.start_date.slice(5)
  const end = props.range.end_date.slice(5)
  const label = start === end ? start : t(textKey('dateRange'), { start, end })
  return buckets.value.some(bucket => bucket.incomplete)
    ? label + ' · ' + t(textKey('todayCutoff'), { time: periodTime(asOf.value) })
    : label
})
const total = computed(() => buckets.value.reduce((sum, bucket) => sum + (bucket.total ?? 0), 0))
const showChart = computed(() => buckets.value.some(bucket => bucket.total != null && (bucket.total > 0 || bucket.requests > 0)))

function isMediaUnrecorded(bucket: AdminDashboardTokenBucket, media: 'image' | 'video'): boolean {
  const values = bucket[media]
  return values.tokens == null || (values.tokens === 0 && (values.requests ?? 0) > 0)
}

function mediaLabel(media: DashboardMedia, unclassified: boolean): string {
  return t(textKey(media === 'other' && unclassified ? 'unclassified' : media))
}

const legend = computed(() => dashboardMedia.map(media => {
  let total = 0
  let unknown = 0
  let hasValue = false
  let unclassified = false
  for (const bucket of buckets.value) {
    if (bucket.future) continue
    const amount = dashboardMediaTokens(bucket, media)
    if (amount == null || (media !== 'other' && isMediaUnrecorded(bucket, media))) {
      unknown++
      continue
    }
    total += amount
    hasValue = true
    if (media === 'other' && (bucket.image.tokens == null || bucket.video.tokens == null)) unclassified = true
  }
  return { media, label: mediaLabel(media, unclassified), total, hasValue, unknown }
}))

const widths = {
  day: { categoryPercentage: 0.8, barPercentage: 0.9, maxBarThickness: 48 },
  hour: { categoryPercentage: 0.9, barPercentage: 0.9, maxBarThickness: 24 },
  minute: { categoryPercentage: 0.95, barPercentage: 0.9, maxBarThickness: 12 }
}
const hourLabel = (bucket: AdminDashboardTokenBucket) => String(bucket.start.getHours()).padStart(2, '0')
const sameDate = (a: Date, b: Date) => a.toDateString() === b.toDateString()
const multipleDays = computed(() => {
  const first = buckets.value[0]
  const last = buckets.value[buckets.value.length - 1]
  return first && last ? !sameDate(first.start, last.start) : false
})
const longRecent = computed(() => 'start_time' in props.range && Date.parse(props.range.end_time) - Date.parse(props.range.start_time) > 60 * 60_000)

function axisLabel(bucket: AdminDashboardTokenBucket): string | string[] {
  if (props.granularity === 'day') return bucket.incomplete
    ? [t('dates.today'), t(textKey('cutoff'), { time: periodTime(asOf.value) })]
    : [periodDate(bucket.start), weekday(bucket.start)]
  if (props.granularity === 'hour') {
    if (!multipleDays.value) return hourLabel(bucket)
    if (bucket.start.getHours() === 0) return [hourLabel(bucket), periodDate(bucket.start)]
    return bucket.start.getHours() % 3 === 0 ? hourLabel(bucket) : ''
  }
  if (multipleDays.value && bucket.start.getHours() === 0 && bucket.start.getMinutes() === 0) return ['00:00', periodDate(bucket.start)]
  return bucket.start.getMinutes() % (longRecent.value ? 15 : 5) === 0 ? periodTime(bucket.start) : ''
}

function bucketTitle(bucket: AdminDashboardTokenBucket): string {
  if (props.granularity === 'day') return bucket.key + ' ' + weekday(bucket.start)
  const start = periodTime(bucket.start)
  const end = periodTime(bucket.end)
  return (multipleDays.value || props.granularity === 'hour' ? periodDate(bucket.start) + ' ' : '') + start + '–' + end
}

const chartData = computed<ChartData<'bar', number[], string | string[]>>(() => {
  const selected = selectedKey.value
  return {
    labels: buckets.value.map(axisLabel),
    datasets: dashboardMedia.map(media => ({
    ...widths[props.granularity],
    label: mediaLabel(media, false),
    data: buckets.value.map(bucket => dashboardMediaTokens(bucket, media) ?? 0),
    backgroundColor: context => {
      const bucket = buckets.value[context.dataIndex]
      if (!bucket) return colors[media]
      if (selected && selected !== bucket.key) return colors[media] + '59'
      return colors[media] + (bucket.incomplete ? '73' : '')
    },
    borderSkipped: false,
    borderRadius: context => {
      const bucket = buckets.value[context.dataIndex]
      if (!bucket) return 0
      const radius = props.granularity === 'day' ? 4 : 2
      const top = (['video', 'image', 'other'] as const).find(part => (dashboardMediaTokens(bucket, part) ?? 0) > 0)
      return top === media ? { topLeft: radius, topRight: radius, bottomLeft: 0, bottomRight: 0 } : 0
    }
    }))
  }
})

function compactCost(value: number): string {
  if (value >= 1000) return (value / 1000).toFixed(2) + 'K'
  if (value >= 1) return value.toFixed(2)
  return value.toFixed(4)
}

const options = computed<ChartOptions<'bar'>>(() => ({
  responsive: true,
  maintainAspectRatio: false,
  animation: { duration: 200 },
  layout: { padding: { top: 20 } },
  interaction: { mode: 'index', intersect: false },
  onClick: (_, elements) => {
    if (props.granularity !== 'day' || props.loading || !elements.length) return
    const bucket = buckets.value[elements[0].index]
    if (!bucket || bucket.total == null) return
    selectedKey.value = selectedKey.value === bucket.key ? '' : bucket.key
  },
  scales: {
    x: { stacked: true, grid: { display: false }, ticks: { autoSkip: false, maxRotation: longRecent.value ? 0 : undefined, color: chartColors.value.text, font: { size: 10 } } },
    y: {
      stacked: true,
      beginAtZero: true,
      grid: { color: chartColors.value.grid },
      border: { display: false },
      ticks: { color: chartColors.value.text, maxTicksLimit: 5, callback: value => formatDashboardTokens(Number(value)).replace(/\.0+([BMK])$/, '$1').replace(/(\.\d)0([BMK])$/, '$1$2') }
    }
  },
  plugins: {
    legend: { display: false },
    tooltip: {
      filter: item => !buckets.value[item.dataIndex]?.future,
      backgroundColor: 'rgba(17,24,39,0.92)',
      padding: 10,
      titleFont: { size: 12, weight: 'bold' },
      bodyFont: { size: 12 },
      boxWidth: 8,
      boxHeight: 8,
      callbacks: {
        title: items => {
          const bucket = buckets.value[items[0]?.dataIndex]
          if (!bucket || bucket.total == null) return ''
          return [bucketTitle(bucket), t(textKey('exactTotal'), {
            count: formatDashboardTokens(bucket.total), exact: bucket.total.toLocaleString()
          })]
        },
        label: item => {
          const bucket = buckets.value[item.dataIndex]
          const media = dashboardMedia[item.datasetIndex]
          if (!bucket || bucket.total == null || !media) return ''
          const label = mediaLabel(media, bucket.image.tokens == null || bucket.video.tokens == null)
          if (media === 'other') return label + ' ' + formatDashboardTokens(dashboardMediaTokens(bucket, media) ?? 0)
          const { tokens, requests } = bucket[media]
          return label + ' ' + (isMediaUnrecorded(bucket, media)
            ? (requests ? t(textKey('missingWithRequests'), { count: requests.toLocaleString() }) : t(textKey('unrecorded')))
            : formatDashboardTokens(tokens ?? 0) + (requests ? ' · ' + t(textKey('requestsCount'), { count: requests.toLocaleString() }) : ''))
        },
        afterBody: items => {
          const index = items[0]?.dataIndex
          const bucket = buckets.value[index]
          if (!bucket || bucket.total == null) return []
          const result = [t(textKey('charges'), {
            requests: bucket.requests.toLocaleString(), actual: compactCost(bucket.actualCost), standard: compactCost(bucket.standardCost)
          })]
          if (props.granularity !== 'day') return result
          if (bucket.incomplete) return [...result, t(textKey('noComparisonToday'))]
          const previous = buckets.value[index - 1]?.total
          if (previous && previous > 0) {
            const change = (bucket.total - previous) / previous * 100
            result.push(t(textKey('comparison'), { change: (change >= 0 ? '+' : '') + change.toFixed(1) }))
          }
          return result
        }
      }
    }
  }
}))

const barLabels: Plugin<'bar'> = {
  id: 'adminDashboardTokenBarLabels',
  afterDatasetsDraw(chart) {
    if (props.granularity !== 'day' || !chart.scales.x || !chart.scales.y) return
    const { ctx, chartArea, scales } = chart
    const width = chartArea.width / buckets.value.length - 2
    ctx.save()
    ctx.font = '600 11px ' + ChartJS.defaults.font.family
    ctx.textAlign = 'center'
    ctx.textBaseline = 'bottom'
    ctx.fillStyle = chartColors.value.text
    for (const [index, bucket] of buckets.value.entries()) {
      if (!bucket.total) continue
      let text = formatDashboardTokens(bucket.total)
      if (ctx.measureText(text).width > width) text = formatDashboardTokens(bucket.total, 1)
      if (ctx.measureText(text).width > width) continue
      ctx.fillText(text, scales.x.getPixelForValue(index), scales.y.getPixelForValue(bucket.total) - 4)
    }
    ctx.restore()
  }
}
</script>
