<template>
  <section class="card mcard relative">
    <div class="card-h"><h3>{{ t('dashboard.modelDistribution') }}</h3><div v-if="!hideUsageLink" class="right"><router-link to="/usage" class="ic-btn" :title="t('dashboard.viewAllUsage')"><Icon name="externalLink" size="sm" /></router-link></div></div>
    <p v-if="error" role="alert" class="p-5 text-red-600 dark:text-red-400">{{ t('dashboard.chartsLoadFailed') }}</p>
    <div v-else-if="!models.length" class="flex min-h-36 items-center justify-center faint">{{ t('dashboard.noDataAvailable') }}</div>
    <div v-else class="mc-in">
      <div class="mc-sum">
        <div class="donut">
          <svg v-if="total > 0" viewBox="0 0 136 136" width="100%" height="100%">
            <path v-for="arc in arcs" :key="arc.index" :d="arc.path" :style="modelColor(arc.index)" class="model-arc"><title>{{ arc.model.model }} · {{ formatTokens(arc.model.total_tokens) }} · {{ Math.round(arc.model.total_tokens / total * 100) }}%</title></path>
          </svg>
          <div v-else class="flex h-full items-center justify-center text-center faint">{{ t('dashboard.noDataAvailable') }}</div>
        </div>
        <div class="m-total"><span class="big num">{{ formatTokens(total) }} Token</span><span class="muted">{{ t('dashboard.redesign.modelCount', { models: models.length, requests: formatNumber(requests) }) }}</span></div>
      </div>
      <div class="tbl-wrap"><table class="tbl"><thead><tr><th>{{ t('dashboard.model') }}</th><th>{{ t('dashboard.requests') }}</th><th>Token</th><th>{{ t('dashboard.redesign.cost') }}</th></tr></thead>
        <tbody><tr v-for="(model, i) in models" :key="model.model"><td class="mn" :title="model.model"><i class="dot model-dot" :style="modelColor(i)" />{{ model.model }}</td><td>{{ formatNumber(model.requests) }}</td><td>{{ formatTokens(model.total_tokens) }}</td><td :title="actualOnly ? '¥' + model.actual_cost.toFixed(4) : `¥${model.actual_cost.toFixed(4)} / $${model.cost.toFixed(4)}`"><b class="act">¥{{ formatBalance(model.actual_cost) }}</b><span v-if="!actualOnly" class="faint"> / ${{ formatBalance(model.cost) }}</span></td></tr></tbody>
      </table></div>
    </div>
    <div v-if="loading" class="absolute inset-0 z-10 flex items-center justify-center rounded-2xl bg-white/50 backdrop-blur-sm dark:bg-dark-800/50"><LoadingSpinner /></div>
  </section>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelStat } from '@/types'
import Icon from '@/components/icons/Icon.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { formatBalance, formatNumber, formatTokens } from '@/utils/dashboardMetrics'
const props = defineProps<{ models: ModelStat[]; loading: boolean; error: boolean; hideUsageLink?: boolean; actualOnly?: boolean }>()
const { t } = useI18n()
const lightColors = ['rgb(var(--p600))', 'rgb(var(--p400))', 'var(--aux1)', 'var(--aux2)', 'var(--aux3)']
const darkColors = ['#3b82f6', '#10b981', '#f59e0b', '#ef4444', '#8b5cf6', '#ec4899', '#06b6d4', '#84cc16']
const modelColor = (index: number) => ({ '--model-light': lightColors[index % lightColors.length], '--model-dark': darkColors[index % darkColors.length] })
const total = computed(() => props.models.reduce((sum, model) => sum + model.total_tokens, 0))
const requests = computed(() => props.models.reduce((sum, model) => sum + model.requests, 0))
const arcs = computed(() => {
  if (total.value <= 0) return []
  let angle = -Math.PI / 2
  const point = (radius: number, a: number) => `${68 + radius * Math.cos(a)},${68 + radius * Math.sin(a)}`
  return props.models.flatMap((model, index) => {
    if (model.total_tokens <= 0) return []
    const size = model.total_tokens / total.value * Math.PI * 2
    const gap = Math.min(.012, size / 4)
    const start = angle + gap, end = angle + size - gap
    angle += size
    const big = end - start > Math.PI ? 1 : 0
    const path = `M${point(66,start)} A66,66 0 ${big} 1 ${point(66,end)} L${point(40.92,end)} A40.92,40.92 0 ${big} 0 ${point(40.92,start)} Z`
    return [{ model, index, path }]
  })
})
</script>
