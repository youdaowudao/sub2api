<template>
  <section class="card c-trend relative">
    <div class="card-h">
      <h3>{{ t('dashboard.redesign.tokenTrend') }}</h3>
      <div class="right"><div class="seg">
        <button v-for="m in modes" :key="m" type="button" :class="{ on: mode === m }" @click="setMode(m)">{{ m === 'tok' ? 'Token' : t('dashboard.redesign.' + m) }}</button>
      </div></div>
    </div>
    <div v-if="error" role="alert" class="p-5 text-red-600 dark:text-red-400">{{ t('dashboard.chartsLoadFailed') }}</div>
    <template v-else>
      <div class="trend-legend">
        <div v-for="item in legend" :key="item.label" class="lg-item"><span class="t"><i class="sw" :style="{ background: item.color, height: item.line ? '3px' : undefined }" />{{ item.label }}</span><span class="v num">{{ item.value }}</span></div>
      </div>
      <div ref="chartRef" class="chart" @mouseleave="selected = null">
        <div v-if="!hasData" class="flex min-h-[230px] flex-1 items-center justify-center faint">{{ t('dashboard.noDataAvailable') }}</div>
        <svg v-else :width="width" :height="height" :viewBox="`0 0 ${width} ${height}`" role="img" :aria-label="t('dashboard.redesign.tokenTrend')">
          <defs>
            <pattern id="dashboard-request-hatch" width="6" height="6" patternUnits="userSpaceOnUse" patternTransform="rotate(45)">
              <rect width="6" height="6" fill="rgb(var(--p100) / .9)" /><line x1="0" y1="0" x2="0" y2="6" stroke="rgb(var(--p400) / .75)" stroke-width="2.2" />
            </pattern>
            <linearGradient id="dashboard-trend-area" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="rgb(var(--p500) / .28)" /><stop offset="1" stop-color="rgb(var(--p500) / 0)" /></linearGradient>
          </defs>
          <g v-for="tick in ticks" :key="tick.index">
            <line :x1="left" :x2="width-right" :y1="tick.y" :y2="tick.y" stroke="var(--trend-grid)" :stroke-dasharray="tick.index ? '3 4' : undefined" />
            <text :x="left - 8" :y="tick.y + 4" text-anchor="end">{{ tick.primary }}</text>
            <text v-if="showSecondary && tick.secondary !== null" :x="width-right+8" :y="tick.y+4">{{ tick.secondary }}</text>
          </g>
          <text v-for="label in labels" :key="label.index" :x="x(label.index)" :y="height-6" text-anchor="middle">{{ label.text }}</text>
          <template v-if="mode !== 'cost'">
            <rect v-for="bar in bars" :key="bar.index" :x="x(bar.index)-barWidth/2" :y="y(bar.value)" :width="barWidth" :height="Math.max(0, bottom-y(bar.value))" :rx="Math.min(6,barWidth/2)" :fill="mode === 'req' && bar.date !== activeDate ? 'var(--trend-request-fill)' : 'var(--trend-primary)'" :opacity="mode === 'tok' && selected && selected !== bar.date ? .5 : 1" />
            <template v-if="mode === 'tok'">
              <path :d="linePath(averagePoints)" fill="none" stroke="var(--trend-average)" stroke-width="2.2" stroke-linejoin="round" />
              <circle v-for="point in averagePoints" :key="point.index" :cx="point.x" :cy="point.y" r="2.6" fill="var(--trend-average)" />
            </template>
          </template>
          <template v-else>
            <path :d="areaPath" fill="url(#dashboard-trend-area)" />
            <path :d="linePath(actualPoints)" fill="none" stroke="var(--trend-primary)" stroke-width="2.4" stroke-linejoin="round" />
            <path v-if="!actualOnly" :d="linePath(standardPoints)" fill="none" stroke="var(--trend-standard)" stroke-width="1.8" stroke-dasharray="5 4" />
            <circle v-if="actualPoints.length === 1" data-testid="trend-actual-point" :cx="actualPoints[0].x" :cy="actualPoints[0].y" r="4" fill="var(--trend-primary)" />
            <circle v-if="!actualOnly && standardPoints.length === 1" data-testid="trend-standard-point" :cx="standardPoints[0].x" :cy="standardPoints[0].y" r="6" fill="none" stroke="var(--trend-standard)" stroke-width="1.8" stroke-dasharray="3 2" />
            <template v-if="selectedPoint">
              <line :x1="x(selectedPoint.index)" :x2="x(selectedPoint.index)" :y1="top" :y2="bottom" stroke="rgb(var(--p500) / .5)" stroke-dasharray="3 3" />
              <circle :cx="x(selectedPoint.index)" :cy="y(selectedPoint.point.actual_cost)" r="5" fill="var(--trend-primary)" stroke="white" stroke-width="2" />
            </template>
          </template>
          <rect v-for="bar in bars" :key="'hit-'+bar.index" :x="left+slotWidth*bar.index" :y="top" :width="slotWidth" :height="bottom-top" fill="transparent" @mouseenter="selected = bar.date" @click="selected = bar.date" />
        </svg>
        <div v-if="hasData && selectedPoint" class="tip" :style="tipStyle">
          <b>{{ selectedPoint.point.date.slice(5) }}</b>
          <template v-if="mode === 'tok'">
            <div><span>Token</span><span>{{ formatTokens(selectedPoint.point.total_tokens) }}</span></div>
            <div><span>{{ t('dashboard.redesign.avgPerRequest') }}</span><span>{{ selectedPoint.point.requests ? formatTokens(selectedPoint.point.total_tokens / selectedPoint.point.requests) : '—' }}</span></div>
            <div><span>{{ t('dashboard.requests') }}</span><span>{{ formatNumber(selectedPoint.point.requests) }}</span></div>
          </template>
          <div v-else-if="mode === 'req'"><span>{{ t('dashboard.requests') }}</span><span>{{ formatNumber(selectedPoint.point.requests) }}</span></div>
          <template v-else><div><span>{{ t('dashboard.actual') }}</span><span>¥{{ formatCost(selectedPoint.point.actual_cost) }}</span></div><div v-if="!actualOnly"><span>{{ t('dashboard.standard') }}</span><span>${{ formatCost(selectedPoint.point.cost) }}</span></div></template>
        </div>
      </div>
    </template>
    <div v-if="loading" class="absolute inset-0 z-10 flex items-center justify-center rounded-2xl bg-white/50 backdrop-blur-sm dark:bg-dark-800/50"><LoadingSpinner /></div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import type { TrendDataPoint } from '@/types'
import { avgPerRequest, axisMaximum, axisRatio, axisLabel, completeTrend, findPeak, formatBalance, formatCost, formatNumber, formatTokens, type Granularity } from '@/utils/dashboardMetrics'

const props = defineProps<{ trend: TrendDataPoint[]; startDate: string; endDate: string; granularity: Granularity; loading: boolean; error: boolean; actualOnly?: boolean }>()
const { t } = useI18n()
const modes = ['tok', 'req', 'cost'] as const
type Mode = typeof modes[number]
const mode = ref<Mode>('tok')
const selected = ref<string | null>(null)
const chartRef = ref<HTMLElement | null>(null)
const width = ref(280)
const height = ref(230)
let observer: ResizeObserver | undefined
function measure() {
  if (!chartRef.value) return
  width.value = Math.max(1, chartRef.value.clientWidth - 22)
  height.value = Math.max(230, Math.min(470, chartRef.value.clientHeight - 20))
}
onMounted(() => {
  if (typeof ResizeObserver !== 'undefined') observer = new ResizeObserver(measure)
  if (chartRef.value) observer?.observe(chartRef.value)
  measure()
})
watch(chartRef, (next, previous) => {
  if (previous) observer?.unobserve(previous)
  if (next) observer?.observe(next)
  measure()
})
onBeforeUnmount(() => observer?.disconnect())
watch(() => props.trend, () => { selected.value = null })
function setMode(m: Mode) { mode.value = m; selected.value = null }
function highlightPeak(date: string) { mode.value = 'req'; selected.value = date }
defineExpose({ highlightPeak })
const slots = computed(() => completeTrend(props.trend, props.startDate, props.endDate, props.granularity))
const value = (point: TrendDataPoint) => mode.value === 'tok' ? point.total_tokens : mode.value === 'req' ? point.requests : point.actual_cost
const secondary = (point: TrendDataPoint) => mode.value === 'tok' ? avgPerRequest(point.total_tokens, point.requests) ?? 0 : point.cost
const max = computed(() => axisMaximum(props.trend.map(value)))
const showSecondary = computed(() => mode.value === 'tok' || (mode.value === 'cost' && !props.actualOnly))
const maxSecond = computed(() => !showSecondary.value ? 0 : axisMaximum(props.trend.map(secondary)))
const hasData = computed(() => props.trend.length > 0 && (max.value > 0 || (mode.value === 'cost' && maxSecond.value > 0)))
const left = 46, top = 18
const right = computed(() => showSecondary.value ? 44 : 12)
const bottom = computed(() => height.value - 26)
const slotWidth = computed(() => Math.max(1, width.value - left - right.value) / Math.max(1, slots.value.length))
const barWidth = computed(() => Math.min(26, slotWidth.value * .6))
const x = (i: number) => left + slotWidth.value * (i + .5)
const y = (v: number, second = false) => bottom.value - axisRatio(v, (second ? maxSecond.value : max.value) * 1.12) * (bottom.value - top)
const bars = computed(() => slots.value.map((point, index) => ({ date: point.date, value: value(point), index, point })).filter(b => b.point.visible))
const activeDate = computed(() => selected.value ?? findPeak(props.trend)?.point.date)
const selectedPoint = computed(() => bars.value.find(b => b.date === selected.value))
const ticks = computed(() => Array.from({ length: 5 }, (_, index) => {
  const a = max.value * index / 4, b = maxSecond.value * index / 4
  const primary = index && !max.value ? '' : mode.value === 'cost' ? '¥' + a.toFixed(2) : mode.value === 'req' ? Math.round(a).toString() : formatTokens(a)
  const secondaryLabel = index && !maxSecond.value ? null : mode.value === 'cost' ? '$' + b.toFixed(2) : formatTokens(b)
  const yy = bottom.value - (bottom.value - top) * index / 4 / 1.12
  return { index, y: yy, primary, secondary: secondaryLabel }
}))
const labels = computed(() => {
  const crossDay = slots.value[0]?.date.slice(0, 10) !== slots.value.at(-1)?.date.slice(0, 10)
  const count = Math.max(1, Math.floor((width.value - left - right.value) / (crossDay && props.granularity === 'hour' ? 100 : 64)))
  const rawStep = Math.ceil(slots.value.length / count)
  const step = props.granularity === 'hour' && slots.value.length === 24 && !crossDay ? (width.value < 520 ? 6 : 3) : Math.max(1, rawStep)
  return slots.value.map((p, index) => ({ index, text: axisLabel(p.date, props.granularity, crossDay) })).filter(p => p.index % step === 0)
})
type Point = { index: number; x: number; y: number }
const averagePoints = computed(() => bars.value.filter(b => b.point.requests > 0).map(b => ({ index: b.index, x: x(b.index), y: y(secondary(b.point), true) })))
const actualPoints = computed(() => bars.value.map(b => ({ index: b.index, x: x(b.index), y: y(b.point.actual_cost) })))
const standardPoints = computed(() => bars.value.map(b => ({ index: b.index, x: x(b.index), y: y(b.point.cost, true) })))
const linePath = (points: Point[]) => points.map((p, i) => `${i ? 'L' : 'M'}${p.x},${p.y}`).join(' ')
const areaPath = computed(() => actualPoints.value.length ? `${linePath(actualPoints.value)} L${actualPoints.value.at(-1)!.x},${bottom.value} L${actualPoints.value[0].x},${bottom.value} Z` : '')
const tipStyle = computed(() => {
  const point = selectedPoint.value
  if (!point) return {}
  const tipWidth = 166, tipHeight = mode.value === 'tok' ? 96 : 68
  const pos = x(point.index)
  const rightSide = pos + barWidth.value / 2 + 10
  return { left: Math.max(8, Math.min(width.value - tipWidth, rightSide + tipWidth <= width.value ? rightSide + 8 : pos - tipWidth - 10)) + 'px',
    top: Math.max(top, Math.min(bottom.value - tipHeight, y(point.value) - tipHeight / 2)) + 'px' }
})
const legend = computed(() => {
  const totals = props.trend.reduce((sum, d) => ({ tok: sum.tok + d.total_tokens, req: sum.req + d.requests, actual: sum.actual + d.actual_cost, cost: sum.cost + d.cost }), { tok: 0, req: 0, actual: 0, cost: 0 })
  const item = (label: string, value: string, color = 'var(--trend-primary)', line = false) => ({ label: t('dashboard.redesign.' + label), value, color, line })
  return mode.value === 'tok' ? [item('tokenTotal', formatTokens(totals.tok)), item('avgPerRequest', totals.req ? formatTokens(totals.tok / totals.req) : '—', 'var(--trend-average)', true)] :
    mode.value === 'req' ? [item('requestTotal', formatNumber(totals.req))] :
    [item('actualCost', '¥' + formatBalance(totals.actual)), ...(props.actualOnly ? [] : [item('standardCost', '$' + formatBalance(totals.cost), 'var(--trend-standard)', true)])]
})
</script>
