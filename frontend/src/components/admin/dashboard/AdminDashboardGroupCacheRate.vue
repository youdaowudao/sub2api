<template>
  <div class="group-cache-card card min-w-0 p-4" data-testid="group-cache-rate">
    <h3 class="mb-1 text-sm font-semibold text-gray-900 dark:text-white">
      {{ t('admin.dashboard.groupCacheHitRate') }}
    </h3>
    <p class="mb-4 text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.dashboard.groupCacheHitRateHint') }}
    </p>
    <p v-if="rangeLabel" class="mb-2 text-xs text-gray-500">{{ t(dateMode ? 'usage.cacheRateDateWindow' : 'usage.cacheRateWindow', { range: rangeLabel }) }}</p>
    <div v-if="loading" class="flex h-48 items-center justify-center">
      <LoadingSpinner />
    </div>
    <ul v-else-if="topGroups.length > 0" class="group-cache-list" :class="{ 'group-cache-list-columns': topGroups.length > 5 }">
      <li v-for="group in topGroups" :key="group.group_id" :data-group-id="group.group_id" class="min-w-0 space-y-1">
        <span
          class="group-cache-name block min-w-0 text-xs font-medium text-gray-900 dark:text-white"
          :title="group.group_name || t('admin.dashboard.noGroup')"
        >
          {{ group.group_name || t('admin.dashboard.noGroup') }}
        </span>
        <div class="flex items-center justify-between gap-2 text-xs">
          <span class="min-w-0 break-words tabular-nums text-gray-500 dark:text-gray-400">
            {{ t('admin.dashboard.requests') }} {{ group.requests.toLocaleString() }}
          </span>
          <span
            class="shrink-0 tabular-nums"
            :class="group.cache_hit_rate == null ? 'text-gray-500 dark:text-gray-400' : 'text-blue-600 dark:text-blue-400'"
          >
            {{ group.cache_hit_rate == null ? '—' : `${group.cache_hit_rate.toFixed(1)}%` }}
          </span>
        </div>
        <div class="h-2 overflow-hidden rounded-full bg-gray-100 dark:bg-dark-700" aria-hidden="true">
          <div
            v-if="group.cache_hit_rate != null"
            class="h-full rounded-full bg-blue-500"
            :style="{ width: `${Math.max(0, Math.min(100, group.cache_hit_rate))}%` }"
          ></div>
        </div>
      </li>
    </ul>
    <div
      v-else
      class="flex h-48 items-center justify-center text-sm text-gray-500 dark:text-gray-400"
    >
      {{ t('admin.dashboard.noDataAvailable') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import type { GroupStat } from '@/types'

const { t } = useI18n()

const props = defineProps<{
  groups: GroupStat[]
  loading: boolean
  rangeLabel?: string
  dateMode?: boolean
}>()

const topGroups = computed(() => [...props.groups].sort((a, b) => b.requests - a.requests).slice(0, 10))
</script>

<style scoped>
.group-cache-card {
  container: group-cache / inline-size;
}

.group-cache-list {
  display: grid;
  grid-template-columns: minmax(0, 1fr);
  gap: 0.75rem;
}

.group-cache-name {
  overflow-wrap: anywhere;
}

@container group-cache (min-width: 520px) {
  .group-cache-list-columns {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    grid-template-rows: repeat(5, auto);
    grid-auto-flow: column;
    column-gap: 1.5rem;
    align-items: start;
  }
}
</style>
