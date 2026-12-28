<template>
  <section class="card ov">
    <div class="ov-top" :class="{ simple: isSimple && !companyOwner && !$slots.wallet }">
      <slot v-if="$slots.wallet" name="wallet" />
      <div v-else-if="companyOwner || !isSimple" class="hero">
        <div class="hero-l flex-wrap">
          <Icon name="creditCard" size="sm" class="c-emerald" />{{ t(companyOwner ? 'enterprise.balance' : 'profile.accountBalance') }}
          <span v-if="!companyOwner" class="pill">{{ t('common.available') }}</span>
          <span v-else-if="companyName" class="enterprise-name rounded-md px-1.5 py-0.5 font-semibold">{{ companyName }}</span>
        </div>
        <div class="hero-amt big num"><small>¥</small>{{ formatBalance(balance) }}</div>
        <div class="hero-acts">
          <router-link v-if="companyOwner" to="/enterprise" class="btn btn-w btn-sm">{{ t('enterprise.manage') }}</router-link>
          <router-link v-if="canRecharge" to="/purchase" class="btn btn-sm" :class="companyOwner ? 'btn-o' : 'btn-w'">{{ t('dashboard.quickStart.step2') }}</router-link>
          <router-link to="/profile?tab=recharge" class="btn btn-o btn-sm">{{ t('profile.redesign.recharge') }}</router-link>
        </div>
      </div>
      <div class="kpi">
        <div class="kpi-l"><span class="kpi-ic c-purple"><Icon name="dollar" size="sm" /></span>{{ t('dashboard.todayCost') }}</div>
        <div class="kpi-v kpi-cost big num" :title="`¥${stats.today_actual_cost?.toFixed(4) || '0'} / $${stats.today_cost?.toFixed(4) || '0'}`">¥{{ formatBalance(stats.today_actual_cost || 0) }}<span class="std"> / ${{ formatBalance(stats.today_cost || 0) }}</span></div>
        <div class="kpi-s">{{ t('dashboard.redesign.cumulative') }} <span class="num" :title="`¥${(stats.total_actual_cost||0).toFixed(4)} / $${(stats.total_cost||0).toFixed(4)}`">¥{{ formatBalance(stats.total_actual_cost || 0) }} / ${{ formatBalance(stats.total_cost || 0) }}</span></div>
      </div>
      <div class="kpi">
        <div class="kpi-l"><span class="kpi-ic c-green"><Icon name="chart" size="sm" /></span>{{ t('dashboard.todayRequests') }}</div>
        <div class="kpi-v big num">{{ formatNumber(stats.today_requests || 0) }}</div>
        <div class="kpi-s">{{ t('dashboard.redesign.cumulative') }} <span class="num">{{ formatNumber(stats.total_requests || 0) }}</span></div>
      </div>
      <div class="kpi tok hov" :class="{ open: detailOpen }" @mouseleave="detailOpen = false">
        <div class="kpi-l"><span class="kpi-ic c-amber"><Icon name="cube" size="sm" /></span>{{ t('dashboard.todayTokens') }}
          <button class="more" :aria-expanded="detailOpen" type="button" @click="detailOpen = !detailOpen">{{ t('dashboard.redesign.details') }}<Icon name="chevronDown" size="xs" /></button>
        </div>
        <div class="tok-row">
          <div class="tok-main"><div class="kpi-v big num">{{ formatTokens(stats.today_tokens || 0) }}</div><div class="kpi-s">{{ t('dashboard.redesign.cumulative') }} <span class="num">{{ formatTokens(stats.total_tokens || 0) }}</span></div></div>
          <div class="tok-avg"><b class="num">{{ average === null ? '—' : formatTokens(average) }}</b><span>{{ t('dashboard.redesign.avgPerRequest') }}</span></div>
        </div>
        <div class="pop">
          <table><thead><tr><th></th><th>{{ t('dashboard.redesign.today') }}</th><th>{{ t('dashboard.redesign.cumulative') }}</th></tr></thead>
            <tbody><tr v-for="row in details" :key="row.label"><td><i class="dot" :style="{ background: row.color }" />{{ row.label }}</td><td class="num">{{ formatTokens(row.today) }}</td><td class="num">{{ formatTokens(row.total) }}</td></tr></tbody>
          </table>
        </div>
      </div>
    </div>
    <div class="ov-foot">
      <span class="of"><Icon name="key" size="sm" class="c-blue" />{{ t('dashboard.apiKeys') }} <b class="num">{{ stats.total_api_keys || 0 }}</b> {{ t('dashboard.redesign.keyUnit') }} · <span class="ok">{{ stats.active_api_keys || 0 }} {{ t('common.active') }}</span><router-link to="/keys" class="link">{{ t('dashboard.redesign.create') }}</router-link></span>
      <span class="of"><Icon name="bolt" size="sm" class="c-violet" /><b class="num">{{ formatTokens(stats.rpm || 0) }}</b> RPM · <b class="num">{{ formatTokens(stats.tpm || 0) }}</b> TPM</span>
      <span class="of"><Icon name="clock" size="sm" class="c-rose" />{{ t('dashboard.avgResponse') }} <b class="num">{{ formatDuration(stats.average_duration_ms || 0) }}</b></span>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import Icon from '@/components/icons/Icon.vue'
import type { UserDashboardStats } from '@/api/usage'
import { avgPerRequest, formatBalance, formatNumber, formatTokens, formatDuration } from '@/utils/dashboardMetrics'
import { canRechargeBalance } from '@/utils/balanceRecharge'
const props = defineProps<{ stats: UserDashboardStats; balance: number; isSimple: boolean; companyOwner?: boolean; companyName?: string }>()
const { t } = useI18n()
const appStore = useAppStore()
const canRecharge = computed(() => canRechargeBalance(appStore.cachedPublicSettings))
const detailOpen = ref(false)
const average = computed(() => avgPerRequest(props.stats.today_tokens, props.stats.today_requests))
const details = computed(() => [
  { label: t('dashboard.input'), today: props.stats.today_input_tokens || 0, total: props.stats.total_input_tokens || 0, color: 'var(--trend-primary)' },
  { label: t('dashboard.output'), today: props.stats.today_output_tokens || 0, total: props.stats.total_output_tokens || 0, color: 'var(--trend-output)' },
  { label: t('dashboard.cache'), today: (props.stats.today_cache_creation_tokens || 0) + (props.stats.today_cache_read_tokens || 0), total: (props.stats.total_cache_creation_tokens || 0) + (props.stats.total_cache_read_tokens || 0), color: 'var(--trend-detail-cache)' }
])
</script>
