<template>
  <div>
    <!-- Loading state -->
    <div v-if="props.loading && !props.stats" class="space-y-0.5">
      <div class="h-3 w-12 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
      <div class="h-3 w-16 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
      <div class="h-3 w-10 animate-pulse rounded bg-gray-200 dark:bg-gray-700"></div>
    </div>

    <!-- Error state -->
    <div v-else-if="props.error && !props.stats" class="text-xs text-red-500">
      {{ props.error }}
    </div>

    <!-- Stats data -->
    <div v-else-if="props.stats" class="space-y-0.5 text-xs">
      <!-- Requests -->
      <div class="flex items-center gap-1">
        <span class="text-gray-500 dark:text-gray-400"
          >{{ t('admin.accounts.stats.requests') }}:</span
        >
        <span class="admin-cell-number font-medium text-gray-700 dark:text-gray-300" :title="props.stats.requests.toLocaleString()">{{
          formatNumber(props.stats.requests)
        }}</span>
      </div>
      <!-- Tokens -->
      <div class="flex items-center gap-1">
        <span class="text-gray-500 dark:text-gray-400"
          >{{ t('admin.accounts.stats.tokens') }}:</span
        >
        <span class="admin-cell-number font-medium text-gray-700 dark:text-gray-300" :title="formatTokensInMillions(props.stats.tokens)">{{
          formatTokensInMillions(props.stats.tokens)
        }}</span>
      </div>
      <!-- Cost (Account) -->
      <div class="flex items-center gap-1">
        <span class="text-gray-500 dark:text-gray-400">{{ t('usage.accountBilled') }}:</span>
        <span class="admin-cell-number font-medium text-emerald-600 dark:text-emerald-400" :title="formatCurrencyDetail(props.stats.cost)">{{
          formatCurrency(props.stats.cost)
        }}</span>
      </div>
      <!-- Cost (User/API Key) -->
      <div v-if="props.stats.user_cost != null" class="flex items-center gap-1">
        <span class="text-gray-500 dark:text-gray-400">{{ t('usage.userBilled') }}:</span>
        <span class="admin-cell-number font-medium text-gray-700 dark:text-gray-300" :title="formatCurrencyDetail(props.stats.user_cost)">{{
          formatCurrency(props.stats.user_cost)
        }}</span>
      </div>
      <!-- Upstream errors (absent when ops monitoring is disabled) -->
      <component
        :is="canOpen ? 'button' : 'div'"
        v-if="props.stats.upstream_errors != null"
        :type="canOpen ? 'button' : undefined"
        :title="props.linkEnabled == null ? undefined : t('admin.accounts.avoidance.' + (canOpen ? 'numbersHint' : 'refresh'))"
        :class="{ 'hover:underline': canOpen }"
        @click="canOpen && emit('history')"
        class="flex items-center gap-1"
        data-testid="today-upstream-errors"
      >
        <span class="text-gray-500 dark:text-gray-400"
          >{{ t(props.grouped ? 'admin.usageTableStats.groupUpstreamErrors' : 'admin.accounts.stats.upstreamErrors') }}:</span
        >
        <span
          :class="[
            'font-medium',
            props.stats.upstream_errors > 0
              ? 'text-red-600 dark:text-red-400'
              : 'text-gray-700 dark:text-gray-300'
          ]"
          >{{ formatNumber(props.stats.upstream_errors) }}</span
        >
      </component>
    </div>

    <!-- No data -->
    <div v-else class="text-xs text-gray-400">-</div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { WindowStats } from '@/types'
import { formatNumber, formatCurrency, formatCurrencyDetail, formatTokensInMillions } from '@/utils/format'

const emit = defineEmits<{ history: [] }>()
const canOpen = computed(() => props.linkEnabled && !props.error && !props.loading && (props.stats?.upstream_errors ?? 0) > 0)
const props = withDefaults(
  defineProps<{
    stats?: WindowStats | null
    loading?: boolean
    error?: string | null
    grouped?: boolean
    linkEnabled?: boolean
  }>(),
  {
    linkEnabled: undefined,
    stats: null,
    loading: false,
    error: null
  }
)

const { t } = useI18n()

</script>
