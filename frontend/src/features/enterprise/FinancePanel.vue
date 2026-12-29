<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute, useRouter } from 'vue-router'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import { formatPaymentAmount } from '@/components/payment/currency'
import { useAppStore, useAuthStore } from '@/stores'
import { formatQuotaAmount } from './quota'
import { formatBalance } from '@/utils/dashboardMetrics'
import { canRechargeBalance } from '@/utils/balanceRecharge'
import { FeatureFlags, resolveFeatureFlag } from '@/utils/featureFlags'
import { formatDateTimeToMinute } from '@/utils/format'
import { enterprise, type Finance, type EnterpriseStatus } from './api'
import InvoiceApplication from './InvoiceApplication.vue'
import InvoiceHistory from './InvoiceHistory.vue'
import UButton from './ui/UButton.vue'

const props = defineProps<{ period: string }>()
const emit = defineEmits<{ company: [string]; status: [EnterpriseStatus] }>()
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const app = useAppStore()
const auth = useAuthStore()
const invoice = computed(() => route.query.invoice)
function openInvoice(mode?: 'apply' | 'history') {
  void router.replace({ query: { ...route.query, invoice: mode } })
}
function submitted() {
  openInvoice('history')
  void load(1, true)
}
const report = ref<Finance>()
const page = ref(1)
const size = ref(10)
const failed = ref(false)
const loading = ref(false)
let request = 0
const money = (value: number | null) => value == null ? t('enterprise.unknownAmount') : (value < 0 ? '-¥' : '¥') + formatBalance(Math.abs(value))
const columns = computed(() => [
  { key: 'time', label: t('enterprise.time'), formatter: (value: string) => formatDateTimeToMinute(value) },
  { key: 'kind', label: t('enterprise.source') },
  { key: 'email', label: t('enterprise.operator') },
  { key: 'paid', label: t('enterprise.paid') },
  { key: 'amount', label: t('enterprise.walletChange'), formatter: (value: number | null, row: Finance['items'][number]) =>
    value != null && (row.kind === 'invoiceCharge' || row.kind === 'invoiceReturn')
      ? (value < 0 ? '-' : '') + formatQuotaAmount(Math.abs(value)) : money(value) },
])
async function load(next = 1, refresh = false) {
  const current = ++request
  loading.value = true
  failed.value = false
  try {
    const result = await enterprise.finance(props.period, next, size.value, refresh ? undefined : report.value?.cutoff)
    if (request !== current) return
    report.value = { ...result, items: result.items.map(item => ({ ...item, rowKey: item.kind + item.id })) }
    page.value = next
    emit('company', result.name)
    emit('status', result)
  } catch {
    if (request === current) failed.value = true
  } finally {
    if (request === current) loading.value = false
  }
}
watch(() => props.period, () => {
  report.value = undefined
  void load()
}, { immediate: true })
</script>

<template>
  <section class="ent-card space-y-4">
    <div class="ent-heading">
      <h3>{{ t('enterprise.transactions') }}</h3>
      <div class="flex flex-wrap gap-2">
        <UButton v-if="canRechargeBalance(app.cachedPublicSettings)" :label="t('enterprise.topup')" to="/purchase" />
        <UButton v-if="!auth.isSimpleMode && app.cachedPublicSettings && resolveFeatureFlag(app.cachedPublicSettings, FeatureFlags.redeemPage)" color="neutral" :label="t('enterprise.redeem')" to="/redeem" />
        <UButton v-if="canRechargeBalance(app.cachedPublicSettings)" color="neutral" :label="t('enterprise.transfer')" :to="{ path: '/purchase', query: { tab: 'bank' } }" />
        <UButton :label="t('enterprise.applyInvoice')" color="neutral" @click="openInvoice('apply')" />
        <UButton :label="t('enterprise.invoiceHistory')" color="neutral" @click="openInvoice('history')" />
      </div>
    </div>
    <div class="flex flex-wrap gap-2">
      <select class="input w-full sm:w-auto" :value="period" :aria-label="t('enterprise.period')" @change="router.replace({ query: { ...route.query, period: ($event.target as HTMLSelectElement).value } })">
        <option v-for="item in ['today', 'week', 'month']" :key="item" :value="item">{{ t('enterprise.' + item) }}</option>
      </select>
      <UButton color="neutral" :label="t('enterprise.refresh')" :loading="loading" @click="load(1, true)" />
    </div>
    <button v-if="failed" class="ent-link" role="alert" @click="load(1, true)">{{ t('enterprise.failed') }}</button>
    <template v-if="report">
      <div class="grid gap-3 sm:grid-cols-2">
        <div class="ent-wallet">
          <p class="ent-sub">{{ t('enterprise.balance') }}</p>
          <strong class="ent-amount">{{ money(report.balance) }}</strong>
          <p class="ent-sub">{{ t('enterprise.frozen') }} {{ money(report.frozen) }}</p>
        </div>
        <div class="space-y-2">
          <div class="ent-row"><span>{{ t('enterprise.income') }}</span><b>{{ money(report.income) }}</b></div>
          <div class="ent-row"><span>{{ t('enterprise.refunds') }}</span><b>{{ money(report.refunds) }}</b></div>
          <div class="ent-row"><span>{{ t('enterprise.netInvoiceFees') }}</span><b>{{ report.invoice_fees < 0 ? '-' + formatQuotaAmount(-report.invoice_fees) : formatQuotaAmount(report.invoice_fees ?? 0) }}</b></div>
          <div class="ent-row"><router-link class="ent-link" :to="{ query: { tab: 'usage', period } }">{{ t('enterprise.recordedUsage') }}</router-link><b>{{ money(report.cost) }}</b></div>
        </div>
      </div>
      <p class="ent-sub">{{ t('enterprise.ledgerHint') }} · {{ formatDateTimeToMinute(report.cutoff) }}</p>
      <p v-if="report.unknown" class="text-sm text-amber-700 dark:text-amber-300">{{ t('enterprise.unknownEntries', { count: report.unknown }) }}</p>
      <DataTable :columns="columns" :data="report.items" :loading="loading" row-key="rowKey">
        <template #empty>{{ t('enterprise.emptyLedger') }}</template>
        <template #cell-kind="{ row }">
          <div>{{ t('enterprise.' + row.kind) }}<span v-if="row.order_id"> #{{ row.order_id }}</span>
            <span v-else-if="row.kind === 'invoiceCharge' || row.kind === 'invoiceReturn'"> · {{ t('enterprise.applicationId') }} #{{ row.id }}</span></div>
          <p v-if="row.status && row.order_id" class="ent-sub">{{ t('payment.status.' + row.status.toLowerCase()) }}</p>
        </template>
        <template #cell-email="{ row }"><span class="whitespace-normal [overflow-wrap:anywhere]">{{ row.email || (row.operator == null ? '—' : row.kind === 'invoiceCharge' || row.kind === 'invoiceReturn' ? t('enterprise.siteFinance') : '#' + row.operator) }}</span></template>
        <template #cell-paid="{ row }">
          <span>{{ row.paid == null ? '—' : formatPaymentAmount(row.paid, row.currency) }}</span>
          <p v-if="row.bonus" class="ent-sub">{{ t('enterprise.bonus') }} {{ money(row.bonus) }}</p>
          <p v-if="row.fee" class="ent-sub">{{ t('enterprise.feeRate') }} {{ row.fee }}%</p>
        </template>
      </DataTable>
      <Pagination v-if="report.total" :total="report.total" :page="page" :page-size="size" :persist-page-size="false" @update:page="load($event)" @update:page-size="size = $event; load()" />
    </template>
  </section>
  <InvoiceApplication v-if="invoice === 'apply'" @close="openInvoice()" @submitted="submitted" />
  <InvoiceHistory v-else-if="invoice === 'history'" @close="openInvoice()" />
</template>
