<template>
  <section class="card rec">
    <div class="card-h pb-2"><h3>{{ t('dashboard.recentUsage') }}</h3><span class="chip num">{{ rangeLabel }}</span></div>
    <div ref="list" class="rec-list">
      <div v-if="loading" class="flex items-center justify-center py-12"><LoadingSpinner size="lg" /></div>
      <p v-else-if="error" role="alert" class="p-5 text-sm text-red-600 dark:text-red-400">{{ t('dashboard.recentLoadFailed') }}</p>
      <div v-else-if="data.length === 0" class="py-8"><EmptyState :title="t('dashboard.noUsageRecords')" :description="t('dashboard.startUsingApi')" /></div>
      <template v-else>
        <div v-for="log in data.slice(0, count)" :key="log.id" class="rec-row">
          <div class="rec-m"><span class="rec-ic"><Icon name="beaker" size="md" /></span><div class="min-w-0"><b :title="log.model">{{ log.model }}</b><small>{{ formatDateTime(log.created_at) }}<span class="tok-in"> · {{ (log.input_tokens + log.output_tokens).toLocaleString() }} tokens</span></small></div></div>
          <div class="rec-tok">{{ (log.input_tokens + log.output_tokens).toLocaleString() }} tokens</div>
          <div class="rec-cost"><b :title="t('dashboard.actual')">${{ formatCost(log.actual_cost) }}</b><span :title="t('dashboard.standard')"> / ${{ formatCost(log.total_cost) }}</span></div>
        </div>
      </template>
    </div>
    <div v-if="!loading && !error && data.length" class="rec-foot"><router-link to="/usage" class="link">{{ t('dashboard.viewAllUsage') }} →</router-link></div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref, onMounted, onBeforeUnmount, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import EmptyState from '@/components/common/EmptyState.vue'
import Icon from '@/components/icons/Icon.vue'
import { formatDateTime } from '@/utils/format'
import type { UsageLog } from '@/types'

const props = defineProps<{
  data: UsageLog[]
  loading: boolean
  error?: boolean
  startDate: string
  endDate: string
}>()
const { t } = useI18n()
const rangeLabel = computed(() => props.startDate === props.endDate
  ? props.startDate
  : `${props.startDate} — ${props.endDate}`)
const list = ref<HTMLElement | null>(null)
const count = ref(5)
let observer: ResizeObserver | undefined
function fitRecent() {
  if (!list.value) return
  count.value = getComputedStyle(list.value).contain.includes('size')
    ? Math.max(5, Math.min(15, Math.floor(list.value.clientHeight / 58))) : 5
}
onMounted(() => {
  if (typeof ResizeObserver !== 'undefined') observer = new ResizeObserver(fitRecent)
  if (list.value) observer?.observe(list.value)
  fitRecent()
})
watch(list, (next, old) => { if (old) observer?.unobserve(old); if (next) observer?.observe(next); fitRecent() })
onBeforeUnmount(() => observer?.disconnect())
const formatCost = (c: number) => c.toFixed(4)
</script>
