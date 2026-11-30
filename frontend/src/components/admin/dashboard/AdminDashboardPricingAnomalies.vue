<template>
  <section class="card min-w-0" data-testid="pricing-anomalies">
    <button
      type="button"
      class="flex w-full items-center gap-3 rounded-xl px-4 py-3 text-left focus-visible:outline focus-visible:outline-2 focus-visible:outline-primary-500"
      :aria-expanded="expanded"
      aria-controls="dashboard-pricing-anomaly-details"
      data-testid="pricing-anomaly-toggle"
      @click="expanded = !expanded"
    >
      <Icon
        v-if="hasAnomaly || !data"
        name="exclamationTriangle"
        size="md"
        class="shrink-0 text-amber-600 dark:text-amber-400"
      />
      <div class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-3 gap-y-1">
        <span class="text-sm font-semibold" :class="hasAnomaly || !data ? 'text-amber-700 dark:text-amber-400' : 'text-gray-900 dark:text-white'">
          {{ t('admin.dashboard.pricingAnomalies.title') }}
        </span>
        <template v-if="data">
          <span class="text-sm tabular-nums" :class="todayCount > 0 ? 'font-semibold text-amber-700 dark:text-amber-400' : 'text-gray-600 dark:text-gray-400'" data-testid="pricing-anomaly-today-count">
            {{ t('admin.dashboard.pricingAnomalies.dayCount', { day: t('admin.dashboard.pricingAnomalies.today'), count: formatCount(todayCount) }) }}
          </span>
          <span class="text-sm tabular-nums" :class="yesterdayCount > 0 ? 'font-semibold text-amber-700 dark:text-amber-400' : 'text-gray-600 dark:text-gray-400'" data-testid="pricing-anomaly-yesterday-count">
            {{ t('admin.dashboard.pricingAnomalies.dayCount', { day: t('admin.dashboard.pricingAnomalies.yesterday'), count: formatCount(yesterdayCount) }) }}
          </span>
          <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.pricingAnomalies.scopeShort') }}</span>
        </template>
        <span v-else class="text-sm text-amber-700 dark:text-amber-400" data-testid="pricing-anomaly-unavailable">
          {{ t('admin.dashboard.pricingAnomalies.unavailable') }}
        </span>
      </div>
      <Icon name="chevronDown" size="sm" class="shrink-0 text-gray-500" :class="{ 'rotate-180': expanded }" />
    </button>
    <div v-if="expanded" id="dashboard-pricing-anomaly-details" class="space-y-4 border-t border-gray-200 px-4 py-4 dark:border-dark-700" data-testid="pricing-anomaly-details">
      <template v-if="data">
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.dashboard.pricingAnomalies.asOf', { timezone: data.timezone, time: localTimestamp(data.as_of) }) }}
        </p>
        <section v-for="day in days" :key="day.key" :data-testid="'pricing-anomaly-' + day.key">
          <h3 class="mb-2 text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('admin.dashboard.pricingAnomalies.dayTitle', { day: t('admin.dashboard.pricingAnomalies.' + day.key), date: day.value.date, count: formatCount(sumCalls(day.value)) }) }}
          </h3>
          <p v-if="day.value.items.length === 0" class="rounded-lg bg-gray-50 p-3 text-sm text-gray-500 dark:bg-dark-800 dark:text-gray-400" data-testid="pricing-anomaly-empty">
            {{ t('admin.dashboard.pricingAnomalies.empty') }}
          </p>
          <div v-else class="overflow-x-auto">
            <AdminColumnTable :layout-key="`dashboard-pricing-anomalies:${day.key}`" class="w-full table-fixed text-left text-sm">
              <thead class="text-xs text-gray-500 dark:text-gray-400">
                <tr>
                  <th data-column-key="pricing-model" scope="col" class="w-2/5 pb-2 pr-2 font-medium">{{ t('admin.dashboard.pricingAnomalies.model') }}</th>
                  <th data-column-key="group" scope="col" class="w-1/4 pb-2 pr-2 font-medium">{{ t('admin.dashboard.pricingAnomalies.group') }}</th>
                  <th data-column-key="calls" scope="col" class="pb-2 pr-2 text-right font-medium">{{ t('admin.dashboard.pricingAnomalies.calls') }}</th>
                  <th data-column-key="last-seen" scope="col" class="pb-2 text-right font-medium">{{ t('admin.dashboard.pricingAnomalies.lastSeen') }}</th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 dark:divide-dark-700">
                <tr v-for="item in day.value.items" :key="JSON.stringify([item.pricing_model, item.group_id])" data-testid="pricing-anomaly-row">
                  <td class="break-all py-2 pr-2 align-top text-gray-900 dark:text-white">{{ item.pricing_model || t('admin.dashboard.pricingAnomalies.unknownModel') }}</td>
                  <td class="break-words py-2 pr-2 align-top text-gray-600 dark:text-gray-400">{{ groupLabel(item) }}</td>
                  <td class="break-words py-2 pr-2 text-right align-top tabular-nums text-amber-700 dark:text-amber-400">{{ formatCount(item.count) }}</td>
                  <td class="break-all py-2 text-right align-top tabular-nums text-gray-600 dark:text-gray-400" :title="localTimestamp(item.last_seen)">{{ item.last_seen.slice(11, 19) }}</td>
                </tr>
              </tbody>
            </AdminColumnTable>
          </div>
        </section>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.pricingAnomalies.scope') }}</p>
      </template>
      <p v-else class="text-sm text-gray-500 dark:text-gray-400">{{ t('admin.dashboard.pricingAnomalies.unavailable') }}</p>
    </div>
  </section>
</template>

<script setup lang="ts">
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import type { PricingAnomalyDay, PricingAnomalyDays, PricingAnomalyItem } from '@/api/admin/dashboard'

const props = defineProps<{ data: PricingAnomalyDays | null }>()
const { t } = useI18n()
const expanded = ref(false)
const sumCalls = (day?: PricingAnomalyDay) => day?.items.reduce((sum, item) => sum + item.count, 0) ?? 0
const todayCount = computed(() => sumCalls(props.data?.today))
const yesterdayCount = computed(() => sumCalls(props.data?.yesterday))
const hasAnomaly = computed(() => todayCount.value > 0 || yesterdayCount.value > 0)
const days = computed(() => props.data ? [
  { key: 'today' as const, value: props.data.today },
  { key: 'yesterday' as const, value: props.data.yesterday }
] : [])
const formatCount = (count: number) => count.toLocaleString()
// These timestamps already carry the server-local offset. Do not reinterpret them in browser time.
const localTimestamp = (value: string) => value.slice(0, 19).replace('T', ' ')
const groupLabel = (item: PricingAnomalyItem) => item.group_id == null
  ? t('admin.dashboard.pricingAnomalies.noGroup')
  : item.group_name || t('admin.dashboard.pricingAnomalies.groupID', { id: item.group_id })
</script>
