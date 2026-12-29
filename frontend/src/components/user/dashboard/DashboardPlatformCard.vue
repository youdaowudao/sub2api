<template>
  <section class="card plats">
    <div class="card-h pb-1.5"><h3>{{ t('dashboard.platformBreakdown') }}</h3><span class="chip">{{ t('dashboard.platformCount', { count: cards.filter(c => !c.isOther).length }) }}</span></div>
    <div class="pshare">
      <div class="pshare-t"><span>{{ t(periodOnly ? 'usage.totalCost' : 'dashboard.redesign.totalActualCost') }}</span><b class="num">¥{{ formatBalance(total) }}</b></div>
      <div class="pshare-bar"><i v-for="p in used" :key="p.platform" :style="{ flex: p.total_actual_cost, background: platformAccentColor(p.platform) }" :title="`${label(p)} ¥${formatCost(p.total_actual_cost)} · ${share(p)}%`" /></div>
      <div class="pshare-lg"><span v-for="p in used" :key="p.platform"><i class="dot" :style="{ background: platformAccentColor(p.platform) }" />{{ label(p) }} <b class="num">{{ share(p) }}%</b></span></div>
    </div>
    <div class="plat-list">
      <div v-for="item in cards" :key="item.platform" class="pl" data-testid="platform-card" :data-platform="item.platform">
        <div class="pl-h"><span class="plat-logo" :style="{ color: platformAccentColor(item.platform), background: `color-mix(in srgb,${platformAccentColor(item.platform)} 14%,transparent)` }">{{ label(item).slice(0,1) }}</span><b>{{ label(item) }}</b><span class="pl-tot num" :title="t(periodOnly ? 'usage.totalCost' : 'dashboard.redesign.totalActualCost')">¥{{ formatBalance(item.total_actual_cost) }}</span></div>
        <div class="pl-s num"><template v-if="!periodOnly">{{ t('dashboard.redesign.today') }} ¥{{ formatBalance(item.today_actual_cost) }} · </template> {{ t('dashboard.requests') }} {{ item.total_requests > 0 ? formatNumber(item.total_requests) : '—' }} · Token {{ item.total_tokens > 0 ? formatTokens(item.total_tokens) : '—' }}</div>
        <template v-if="hasAnyLimit(item.quota) && !item.isOther">
          <template v-for="w in windows" :key="w">
            <div v-if="quotaVal(item.quota, `${w}_limit_usd`) != null" class="pq">
              <template v-if="limit(item, w) === 0">
                <div class="pq-t"><span>{{ t(`dashboard.platformQuota.${w}`) }}</span><span class="q-off">{{ t('dashboard.platformQuota.disabled') }}</span></div>
                <div class="q-bar"><i class="quota-red" style="width:100%" /></div>
              </template>
              <template v-else>
                <div class="pq-t"><span>{{ t(`dashboard.platformQuota.${w}`) }}</span><span class="num">${{ formatUsd(usage(item, w)) }} / ${{ formatUsd(limit(item, w)) }}</span>
                  <span v-if="quotaVal(item.quota, `${w}_window_resets_at`)" class="pq-r">{{ t('dashboard.platformQuota.resetsAt', { time: formatResetTime(quotaVal(item.quota, `${w}_window_resets_at`) as string) }) }}</span>
                </div>
                <div class="q-bar hatch"><i :class="barClass(percent(item,w))" :style="{ width: percent(item,w) + '%' }" /></div>
              </template>
            </div>
          </template>
        </template>
      </div>
    </div>
  </section>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { platformAccentColor } from '@/utils/platformColors'
import { formatBalance, formatCost, formatNumber, formatTokens } from '@/utils/dashboardMetrics'
import { type FusedPlatformCard, dashboardPlatformLabel, hasAnyLimit, quotaVal, calcPercent, formatUsd, formatResetTime } from '@/utils/dashboardPlatforms'
const props = defineProps<{ cards: FusedPlatformCard[]; periodOnly?: boolean }>()
const { t } = useI18n()
const total = computed(() => props.cards.reduce((sum, c) => sum + c.total_actual_cost, 0))
const used = computed(() => props.cards.filter(c => c.total_actual_cost > 0))
const label = (item: FusedPlatformCard) => item.isOther ? t('dashboard.platformOther') : dashboardPlatformLabel(item.platform)
const share = (item: FusedPlatformCard) => total.value > 0 ? Math.round(item.total_actual_cost / total.value * 100) : 0
const windows = ['daily', 'weekly', 'monthly'] as const
type Window = typeof windows[number]
const limit = (item: FusedPlatformCard, w: Window) => Number(quotaVal(item.quota, `${w}_limit_usd`) ?? 0)
const usage = (item: FusedPlatformCard, w: Window) => Number(quotaVal(item.quota, `${w}_usage_usd`) ?? 0)
const percent = (item: FusedPlatformCard, w: Window) => calcPercent(usage(item,w),limit(item,w))
const barClass = (p: number) => p >= 95 ? 'quota-red' : p >= 75 ? 'quota-warn' : 'quota-good'
</script>
