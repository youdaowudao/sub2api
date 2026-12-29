<script setup lang="ts">
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Pagination from '@/components/common/Pagination.vue'
import { formatDateTimeToMinute } from '@/utils/format'
import { errorText } from './api'
import { invoices, invoiceFee, paymentFees, selectedAmount, type FinancePayment, type FinancePayments, type Invoice, type InvoiceProgress, type InvoiceUndoResult } from './invoice'
import { formatQuotaAmount as money } from './quota'
import UButton from './ui/UButton.vue'
import UAlert from './ui/UAlert.vue'

const props = defineProps<{
  invoice?: Invoice
  companyId?: number
  initialFilter?: { page: number; search: string; status: string }
  reload: number
  saving: boolean
  rejecting?: boolean
}>()
const emit = defineEmits<{ progress: [progress: InvoiceProgress]; submitted: [issued: boolean]; openPayment: [row: FinancePayment] }>()
const { t } = useI18n()
const data = ref<FinancePayments>()
const initial = props.invoice ? undefined : props.initialFilter
const page = ref(initial?.page ?? 1)
const search = ref(initial?.search ?? '')
const appliedSearch = ref('')
const status = ref(initial?.status ?? '')
const busy = ref(false)
const error = ref('')
const selection = ref<Pick<FinancePayment, 'id' | 'method' | 'net'>[]>([])
const profileID = ref(0)
const batchOpen = ref(false)
const companyTab = ref(!props.invoice)
const companyStale = ref(false)
const reviewIds = ref<number[]>([])
const current = computed(() => !!props.invoice && !companyTab.value)
const pending = computed(() => data.value?.selected.filter(row => row.invoice_status === 'pending') ?? [])
const chosen = computed(() => {
  const ids = new Set(reviewIds.value)
  return pending.value.filter(row => ids.has(row.id))
})
const canReview = computed(() => props.invoice?.status === 'pending' && !busy.value && !props.saving &&
  (props.invoice.source === 'redeem' || (data.value?.selected.length === props.invoice.ids.length && pending.value.length > 0)))
const shares = computed(() => props.invoice && data.value
  ? paymentFees(props.invoice, data.value.selected, chosen.value.map(row => row.id))
  : new Map<number, number>())
const rows = computed(() => current.value ? data.value?.selected ?? [] : data.value?.items ?? [])
const matched = computed(() => new Set(selection.value.map(item => item.id)))
const checked = computed(() => current.value ? new Set(reviewIds.value) : matched.value)
const isSelectable = (row: FinancePayment) => current.value ? row.invoice_status === 'pending' : row.invoice_status === 'unissued'
const columns = ['paymentDetails', 'netPaid', 'invoice', 'paymentTime', 'paid', 'credit', 'refunded']
const hasSelection = computed(() => current.value ? props.invoice?.status === 'pending' : data.value?.active)
const locked = (row: FinancePayment) => busy.value || props.saving || (current.value ? props.rejecting :
  search.value !== appliedSearch.value || (!!selection.value.length && (row.method === 'enterprise_bank') !== (source.value === 'bank')))
const layoutKey = computed(() => 'finance-payments-' + (current.value ? 'review' : 'company') + (hasSelection.value ? '' : '-readonly'))
const dirty = computed(() => selection.value.length > 0 || reviewIds.value.length > 0 && (props.invoice?.ids.length ?? 0) > 1)
function applyUndo(result: InvoiceUndoResult) {
  const invoice = props.invoice
  const report = data.value
  if (!invoice || !report) return
  const { progress, balance } = result
  const released = progress.status === 'rejected'
  const restored = new Set(progress.remaining_ids)
  const affected = (row: FinancePayment) => row.invoice_id === invoice.id && restored.has(row.id)
  for (const row of report.selected) {
    if (affected(row)) Object.assign(row, { invoice_status: released ? 'rejected' : 'pending', number: '', reviewed_at: undefined })
  }
  for (const row of report.items) {
    if (!affected(row)) continue
    Object.assign(row, { invoice_status: released ? 'unissued' : 'pending', number: '', reviewed_at: undefined })
    if (released) Object.assign(row, { invoice_id: 0, charge: null })
  }
  companyStale.value = !!status.value || !!appliedSearch.value
  report.progress = progress
  if (balance != null) report.balance = balance
  reviewIds.value = !released && invoice.ids.length === 1 ? [...progress.remaining_ids] : []
  companyTab.value = false
}

defineExpose({
  dirty,
  applyUndo,
  canUndo: computed(() => data.value?.active && !busy.value && !batchOpen.value),
  filter: () => ({ page: page.value, search: appliedSearch.value, status: status.value }),
  showRequest: () => { companyTab.value = false },
})
const number = ref('')
const profile = computed(() => data.value?.profiles.find(p => p.id === profileID.value))
const source = computed(() => selection.value[0]?.method === 'enterprise_bank' ? 'bank' : 'order')
const amount = computed(() => selectedAmount(selection.value))
const fee = computed(() => data.value && source.value !== 'bank' ? invoiceFee(amount.value, data.value) : 0)
const feeLabel = computed(() => source.value === 'bank' ? t('enterprise.feeFree') :
  t('enterprise.feeDue', { amount: money(fee.value), rate: data.value?.fee_percent }))
const eligible = computed(() => data.value?.items.filter(item => item.invoice_status === 'unissued') ?? [])
const ready = computed(() => !props.saving && !!data.value?.active && selection.value.length > 0 && !!profile.value &&
  (source.value === 'bank' || fee.value <= data.value.balance))

async function load(next = 1, selectAll?: 'bank' | 'order') {
  if (busy.value || props.saving) return
  busy.value = true
  error.value = ''
  try {
    const query = search.value
    const result = await invoices.payments({
      company_id: props.companyId, invoice_id: props.invoice?.id, page: next, status: status.value, search: query, select_all: selectAll,
    })
    if (selectAll) selection.value = result.matches ?? []
    appliedSearch.value = query
    data.value = result
    companyStale.value = false
    page.value = next
    if (!profile.value) profileID.value = result.profiles[0]?.id ?? 0
    if (result.progress) emit('progress', result.progress)
    reviewIds.value = chosen.value.map(row => row.id)
    if (!props.reload && props.invoice?.ids.length === 1 && pending.value.length === 1) {
      reviewIds.value = [pending.value[0].id]
    }
    const visible = new Map(result.items.map(row => [row.id, row]))
    selection.value = selection.value.filter(row => !visible.has(row.id) || visible.get(row.id)?.invoice_status === 'unissued')
  } catch (err) {
    data.value = undefined
    selection.value = []
    error.value = errorText(err, t('enterprise.failed'))
  } finally {
    busy.value = false
  }
}
onMounted(() => load(page.value))
watch(() => props.reload, () => {
  reviewIds.value = []
  data.value = undefined
  void load(1)
})

function receiptLabel(row: FinancePayment) {
  if (!row.paid_at) return t('enterprise.notReceived')
  if (row.status === 'REFUNDED' || row.refund > 0 && row.net === 0) return t('enterprise.fullyReturned')
  if (row.method === 'enterprise_bank') return t(row.completed_at ? 'enterprise.bankReceived' : 'enterprise.bankAwaitingCredit')
  if (row.refund > 0) return t('enterprise.partlyReturned')
  return t(row.completed_at ? 'enterprise.paymentReceived' : 'enterprise.receivedNotCredited')
}

function paymentFeeLabel(row: FinancePayment) {
  if (row.method === 'enterprise_bank') return t('enterprise.feeFree')
  if (row.invoice_status === 'unissued') return t('enterprise.feeNotPaid')
  if (!row.invoice_id) return ''
  const item = props.invoice
  const home = item && row.invoice_id === item.id && current.value
  const charge = home ? { fee: item.fee, rate: item.fee_percent, count: item.ids.length } : row.charge
  if (!charge) return ''
  if (row.invoice_status === 'rejected' && home) {
    const refund = Number(item.progress?.refunded_fee ?? item.fee)
    return refund === 0 ? t('enterprise.zeroRefund') : t('enterprise.applicationRefund', { amount: money(refund) })
  }
  return t(charge.count === 1 ? 'enterprise.rowCharge' : 'enterprise.groupCharge',
    { amount: money(Number(charge.fee)), rate: charge.rate, count: charge.count })
}

function paymentShare(row: FinancePayment) {
  const part = shares.value.get(row.id) ?? 0
  return t(row.invoice_status === 'rejected' ? 'enterprise.rowRefund' : 'enterprise.rowFee', { amount: money(part) })
}

function showCompany() {
  companyTab.value = true
  if (companyStale.value) void load(page.value)
}

function select(item: FinancePayment, checked: boolean) {
  if (current.value) {
    reviewIds.value = checked ? [...reviewIds.value, item.id] : reviewIds.value.filter(id => id !== item.id)
    return
  }
  if (!checked) selection.value = selection.value.filter(row => row.id !== item.id)
  else if (!matched.value.has(item.id)) selection.value.push(item)
}

function selectAll(bank: boolean) {
  if (data.value && (data.value.total > 10 || search.value !== appliedSearch.value)) {
    void load(1, bank ? 'bank' : 'order')
    return
  }
  selection.value = eligible.value.filter(row => (row.method === 'enterprise_bank') === bank)
}

function closeBatch() {
  if (busy.value) return
  batchOpen.value = false
  number.value = ''
  error.value = ''
}

async function apply(alreadyIssued: boolean) {
  if (busy.value || !data.value || !profile.value || !ready.value || search.value !== appliedSearch.value || (!alreadyIssued && number.value.trim())) return
  busy.value = true
  error.value = ''
  try {
    await invoices.applyForCompany({
      company_id: data.value.company_id, source: source.value, ids: selection.value.map(item => item.id),
      amount: amount.value, fee_percent: source.value === 'bank' ? '0' : data.value.fee_percent, fee: fee.value,
      profile_id: profile.value.id, revision: profile.value.revision,
      invoice_status: alreadyIssued ? 'issued' : 'pending', number: alreadyIssued ? number.value.trim() : '',
    })
    emit('submitted', alreadyIssued)
    selection.value = []
  } catch (err) {
    error.value = (err as { reason?: string }).reason === 'ENTERPRISE_INVOICE_DUPLICATE'
      ? t('enterprise.numberUsed') : errorText(err, t('enterprise.failed'))
    return
  } finally {
    busy.value = false
  }
  closeBatch()
  data.value = undefined
  await load(1)
}
</script>

<template>
  <section class="card space-y-4 p-4">
    <UAlert v-if="error && !batchOpen" color="error" role="alert" :description="error">
      <template #actions><UButton size="sm" color="neutral" :label="t('enterprise.refresh')" @click="load(1)" /></template>
    </UAlert>
    <p v-if="busy && !batchOpen" class="ent-sub" role="status">{{ t('enterprise.load') }}</p>
    <template v-if="data">
      <div class="flex flex-wrap items-center gap-2">
        <b class="enterprise-name break-all">{{ data.company }}</b>
        <span class="ent-sub break-all">{{ data.email }}</span>
      </div>
      <div v-if="invoice" class="flex flex-wrap gap-2 border-b border-gray-200 pb-3 dark:border-dark-600">
        <UButton :label="t('enterprise.requestPayments') + (invoice.status === 'pending' && invoice.source !== 'redeem' ? ' · ' + t('enterprise.pendingCount', { count: pending.length }) : '')" :color="current ? 'primary' : 'neutral'" :aria-pressed="current"
          :disabled="busy || saving" @click="companyTab = false" />
        <UButton :label="t('enterprise.companyPayments') + (selection.length ? ' · ' + t('enterprise.invoiceSelected', { count: selection.length }) : '')" :color="current ? 'neutral' : 'primary'" :aria-pressed="!current"
          :disabled="busy || saving" @click="showCompany" />
      </div>
      <div v-if="current && invoice?.source === 'redeem'" class="space-y-1">
        <h3 class="font-medium">{{ t('enterprise.purchaseRef') }} {{ invoice.purchase_ref }}</h3>
        <p class="ent-sub">{{ t('enterprise.purchaseHint') }}</p>
      </div>
      <template v-else>
        <h3 v-if="!invoice" class="font-semibold">{{ t('enterprise.companyPayments') }}</h3>
        <UAlert v-if="current && data.selected.length !== invoice?.ids.length" color="warning" :description="t('enterprise.sourceMissing')" />
        <div v-if="current && invoice?.status === 'pending'" class="flex flex-wrap items-center gap-2">
          <UButton size="sm" variant="soft" :disabled="!canReview || rejecting" :label="t('enterprise.selectPending', { count: pending.length })"
            @click="reviewIds = pending.map(row => row.id)" />
          <UButton size="sm" color="neutral" :disabled="!canReview || rejecting || !chosen.length" :label="t('enterprise.clearSelection')" @click="reviewIds = []" />
          <span v-if="!rejecting" class="ent-sub sm:ml-auto">{{ t('enterprise.choosePayments') }}</span>
        </div>
        <form v-if="!current" class="flex flex-wrap gap-2" @submit.prevent="load()">
          <input v-model.trim="search" class="input min-w-0 flex-1" type="search" @input="selection = []" :disabled="busy || props.saving" :placeholder="t('enterprise.paymentSearch')" :aria-label="t('enterprise.paymentSearch')" />
          <select v-model="status" class="input w-auto" :aria-label="t('enterprise.invoice')" @change="selection = []; load()" :disabled="busy || props.saving">
            <option value="">{{ t('enterprise.all') }}</option>
            <option v-for="state in ['unissued', 'pending', 'issued', 'na']" :key="state" :value="state">{{ t('enterprise.invoiceStatus.' + state) }}</option>
          </select>
          <UButton type="submit" color="neutral" :disabled="busy || props.saving" :label="t('common.search')" />
          <UButton v-if="search || status || appliedSearch" size="sm" color="neutral" variant="ghost" :disabled="busy || saving"
            :label="t('enterprise.resetPaymentSearch')" @click="search = ''; status = ''; selection = []; load()" />
        </form>
        <p v-if="!current && data.active" class="ent-sub">{{ t('enterprise.feeGroups', { rate: data.fee_percent }) }}</p>
        <div v-if="!current && data.active && (data.total || search !== appliedSearch) && (!status || status === 'unissued')" class="flex flex-wrap items-center gap-2">
          <UButton v-for="kind in ['order', 'bank']" :key="kind" size="sm" variant="soft"
            :disabled="busy || props.saving || (!!selection.length && source !== kind)" :label="t(kind === 'bank' ? 'enterprise.selectBank' : 'enterprise.selectOrders')"
            @click="selectAll(kind === 'bank')" />
          <UButton size="sm" color="neutral" :disabled="busy || props.saving || !selection.length" :label="t('enterprise.clearSelection')" @click="selection = []" />
          <span v-if="selection.length" class="text-sm tabular-nums sm:ml-auto">
            {{ t('enterprise.invoiceSelected', { count: selection.length }) }} · {{ t('enterprise.invoiceAmount') }} <b>{{ money(amount) }}</b> · <b>{{ feeLabel }}</b>
            <span v-if="selection.length > rows.filter(row => matched.has(row.id)).length" class="ent-sub">
              {{ t('enterprise.acrossPages', { count: rows.filter(row => matched.has(row.id)).length }) }}
            </span>
          </span>
          <UButton size="sm" :disabled="busy || props.saving || !selection.length || !profile || search !== appliedSearch"
            :label="t('enterprise.batchInvoice')" @click="error = ''; batchOpen = true" />
        </div>
        <div class="overflow-x-auto rounded-xl border border-gray-200 dark:border-dark-600">
          <AdminColumnTable :key="layoutKey" :layout-key="layoutKey"
            class="payment-table w-full text-left text-sm tabular-nums md:whitespace-nowrap">
            <thead class="hidden bg-gray-50 md:table-header-group dark:bg-dark-700">
              <tr>
                <th v-if="hasSelection" data-column-key="select" data-column-locked class="p-3">{{ t('enterprise.select') }}</th>
                <th v-for="column in columns" :key="column" :data-column-key="column" class="p-3 font-medium">{{ t('enterprise.' + column) }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in rows" :key="row.id" class="border-t border-gray-100 dark:border-dark-600"
                :class="{ 'bg-primary-50 dark:bg-primary-900/20': checked.has(row.id) && !rejecting, 'bg-gray-50 dark:bg-dark-700': current && !isSelectable(row) }">
                <td v-if="hasSelection" class="p-3">
                  <label v-if="isSelectable(row)" class="flex size-11 cursor-pointer items-center justify-center md:size-6">
                    <input type="checkbox" :checked="checked.has(row.id)" :aria-label="'#' + row.id" :disabled="locked(row)"
                      @change="select(row, ($event.target as HTMLInputElement).checked)" />
                  </label>
                </td>
                <td data-field="payment" class="break-all p-3">
                  <b>#{{ row.id }} · {{ row.method === 'enterprise_bank' ? t('enterprise.transfer') : t('payment.methods.' + row.method, row.method) }}</b>
                  <p v-if="row.payer" class="ent-sub">{{ row.payer }}</p>
                  <p class="text-sm font-medium" :class="row.paid_at ? 'text-emerald-700 dark:text-emerald-300' : 'text-amber-700 dark:text-amber-300'">
                    {{ receiptLabel(row) }}
                  </p>
                  <p class="ent-sub">{{ t('payment.status.' + row.status.toLowerCase(), row.status) }}</p>
                  <p v-if="row.reference" class="ent-sub font-mono">{{ row.reference }}</p>
                </td>
                <td data-field="net" class="p-3 font-semibold"><span class="ent-sub block md:hidden">{{ t('enterprise.netPaid') }}</span>{{ row.paid_at ? money(row.net) : '—' }}</td>
                <td data-field="invoice" class="p-3">
                  <button v-if="!current && row.invoice_id && (row.invoice_status === 'pending' || row.invoice_status === 'issued')" type="button"
                    class="ent-link disabled:opacity-50" :disabled="busy || props.saving" @click="emit('openPayment', row)">
                    {{ t('enterprise.invoiceStatus.' + row.invoice_status) }} · {{ t(row.invoice_status === 'pending' ? 'enterprise.handleInvoice' : 'enterprise.viewInvoice') }} →
                  </button>
                  <span v-else :class="{ 'text-emerald-700 dark:text-emerald-300': row.invoice_status === 'issued', 'text-amber-700 dark:text-amber-300': row.invoice_status === 'pending' }">{{ t(current && invoice?.progress?.cancelled ? 'enterprise.invoiceStatus.cancelled' : 'enterprise.invoiceStatus.' + row.invoice_status) }}</span>
                  <p v-if="row.number" class="font-mono text-xs">{{ row.number }}</p>
                  <p v-if="row.reviewed_at && row.invoice_status === 'issued'" class="ent-sub">{{ formatDateTimeToMinute(row.reviewed_at) }}</p>
                  <p v-if="row.invoice_id" class="ent-sub">{{ t('enterprise.applicationId') }} #{{ row.invoice_id }}</p>
                  <p class="font-medium">{{ paymentFeeLabel(row) }}</p>
                  <p v-if="current && shares.has(row.id)" class="text-sm text-emerald-700 dark:text-emerald-300">{{ paymentShare(row) }}</p>
                  <p v-if="!current && row.charge && row.method !== 'enterprise_bank' && Number(row.charge.refunded) > 0" class="ent-sub">
                    {{ t('enterprise.applicationRefund', { amount: money(Number(row.charge.refunded)) }) }}
                  </p>
                </td>
                <td data-field="time" class="p-3">
                  <p>{{ t('enterprise.paidTime') }} {{ row.paid_at ? formatDateTimeToMinute(row.paid_at) : '—' }}</p>
                  <p class="ent-sub">{{ t('enterprise.creditTime') }} {{ row.completed_at ? formatDateTimeToMinute(row.completed_at) : '—' }}</p>
                </td>
                <td class="p-3"><span class="ent-sub block md:hidden">{{ t('enterprise.paid') }}</span>{{ row.paid_at ? money(row.paid) : '—' }}</td>
                <td class="p-3"><span class="ent-sub block md:hidden">{{ t('enterprise.credit') }}</span>{{ row.completed_at ? money(row.credit) : '—' }}</td>
                <td class="p-3"><span class="ent-sub block md:hidden">{{ t('enterprise.refunded') }}</span>{{ money(row.refund) }}</td>
              </tr>
            </tbody>
          </AdminColumnTable>
        </div>
        <div v-if="!current && !data.items.length && data.total > 0" class="flex flex-wrap items-center justify-center gap-2 py-4">
          <span class="ent-sub">{{ t('enterprise.emptyPaymentPage', { count: data.total }) }}</span>
          <UButton size="sm" :disabled="busy || saving" :label="t('enterprise.firstPaymentPage')" @click="load(1)" />
        </div>
        <p v-else-if="!current && !data.items.length" class="ent-empty">{{ t(appliedSearch || status ? 'enterprise.noMatchingPayments' : 'enterprise.noPayments') }}</p>
        <fieldset v-else-if="!current && data.total > 10" :disabled="busy || props.saving">
          <Pagination :page="page" :page-size="10" :total="data.total" :persist-page-size="false" :show-page-size-selector="false" @update:page="load" />
        </fieldset>
      </template>
      <slot v-if="current" name="review" :chosen="chosen" :ready="canReview" />
      <UAlert v-if="!current && (!data.active || !profile)" color="warning" :description="t(data.active ? 'enterprise.bankNoProfile' : 'enterprise.inactiveCompany')" />
      <BaseDialog v-if="batchOpen && profile" :show="true" :title="t('enterprise.batchInvoice')" @close="closeBatch">
        <div class="space-y-3">
          <p class="enterprise-name font-medium">{{ data.company }}</p>
          <details>
            <summary class="cursor-pointer font-medium">{{ t('enterprise.invoiceSelected', { count: selection.length }) }}</summary>
            <div class="max-h-40 overflow-y-auto py-2">
              <p v-for="row in selection" :key="row.id" class="flex justify-between font-mono">#{{ row.id }} <b>{{ money(row.net) }}</b></p>
            </div>
          </details>
          <div class="grid gap-2 text-sm sm:grid-cols-2">
            <p>{{ t('enterprise.invoiceAmount') }} <b>{{ money(amount) }}</b></p>
            <p>{{ t('enterprise.balance') }} <b>{{ money(data.balance) }}</b></p>
          </div>
          <p class="rounded-xl p-3 font-medium" :class="source === 'bank' ? 'bg-gray-50 dark:bg-dark-700' : 'bg-amber-50 text-amber-800 dark:bg-amber-900/20 dark:text-amber-200'">{{ feeLabel }}</p>
          <p v-if="source !== 'bank'" class="ent-sub">{{ t('enterprise.batchChargeNote') }}</p>
          <p v-if="source !== 'bank' && Number(data.multiplier) !== 1" class="ent-sub">{{ t('enterprise.invoiceConversion', { multiplier: data.multiplier }) }}</p>
          <label class="block">{{ t('enterprise.title') }}
            <select v-model="profileID" class="input mt-1" :disabled="busy">
              <option v-for="item in data.profiles" :key="item.id" :value="item.id">{{ item.title }}</option>
            </select>
          </label>
          <p class="break-all text-sm">{{ t('enterprise.tax') }} {{ profile.tax_id }} · {{ t('enterprise.invoiceEmail') }} {{ profile.email }}</p>
          <label class="block">{{ t('enterprise.directNumber') }} <input v-model.trim="number" type="text" class="input mt-1" :disabled="busy" /></label>
          <p v-if="number" class="ent-sub">{{ t('enterprise.clearNumber') }}</p>
          <p v-if="source !== 'bank' && fee > data.balance" class="text-amber-700 dark:text-amber-300">{{ t('enterprise.financeShort', { amount: money(Number((fee - data.balance).toFixed(8))) }) }}</p>
          <UAlert v-if="error" color="error" role="alert" :description="error" />
          <div class="flex flex-wrap justify-end gap-2">
            <UButton color="neutral" variant="outline" :disabled="busy" :label="t('enterprise.cancel')" @click="closeBatch" />
            <UButton color="neutral" variant="outline" :disabled="!ready || busy || !!number" :label="t('enterprise.queueInvoice')" @click="apply(false)" />
            <UButton :disabled="!ready" :loading="busy" :label="t('enterprise.directInvoice')" @click="apply(true)" />
          </div>
        </div>
      </BaseDialog>
    </template>
  </section>
</template>

<style scoped>
@media (max-width: 767px) {
  .payment-table, .payment-table tbody { display: block; width: 100% !important; }
  .payment-table tr { height: auto !important; display: grid; grid-template-columns: auto minmax(0, 1fr) auto; align-items: start; }
  .payment-table td { display: block; padding: 0.5rem; }
  .payment-table td[data-field="invoice"], .payment-table td[data-field="time"] { grid-column: 1 / -1; }
  .payment-table td[data-field="payment"]:first-child { grid-column: 1 / 3; }
  .payment-table td[data-field="payment"] { min-width: 0; }
  .payment-table td[data-field="net"] { text-align: right; }
  .payment-table :deep(colgroup) { display: none; }
  .payment-table :deep(.admin-cell-frame), .payment-table :deep(.admin-cell-inner) {
    position: static !important;
    display: contents !important;
    white-space: normal !important;
  }
}
</style>
