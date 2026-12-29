<script setup lang="ts">
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Pagination from '@/components/common/Pagination.vue'
import { formatDateTimeToMinute } from '@/utils/format'
import { errorText } from './api'
import { invoices, invoiceFee, type FinancePayment, type FinancePayments, type Invoice } from './invoice'
import { formatQuotaAmount as money } from './quota'
import UButton from './ui/UButton.vue'
import UAlert from './ui/UAlert.vue'

const props = defineProps<{ invoice?: Invoice; companyId?: number; reload: number; saving: boolean }>()
const emit = defineEmits<{ ready: [ready: boolean]; submitted: [issued: boolean]; openPayment: [row: FinancePayment] }>()
const { t } = useI18n()
const data = ref<FinancePayments>()
const page = ref(1)
const search = ref('')
const appliedSearch = ref('')
const status = ref('')
const busy = ref(false)
const error = ref('')
const selection = ref<Pick<FinancePayment, 'id' | 'method' | 'net'>[]>([])
const profileID = ref(0)
const batchOpen = ref(false)
const issued = ref(false)
const number = ref('')
const profile = computed(() => data.value?.profiles.find(p => p.id === profileID.value))
const matched = computed(() => new Set(selection.value.map(item => item.id)))
const source = computed(() => selection.value[0]?.method === 'enterprise_bank' ? 'bank' : 'order')
const amount = computed(() => selection.value.reduce((sum, item) => sum + Math.round(item.net * 100), 0) / 100)
const fee = computed(() => data.value && source.value !== 'bank' ? invoiceFee(amount.value, data.value) : 0)
const eligible = computed(() => data.value?.items.filter(item => item.invoice_status === 'unissued') ?? [])
const groups = computed(() => props.invoice && props.invoice.source !== 'redeem' ? ['selected', 'items'] as const : ['items'] as const)
const ready = computed(() => !props.saving && !!data.value?.active && selection.value.length > 0 && !!profile.value &&
  (source.value === 'bank' || fee.value <= data.value.balance))

async function load(next = 1, selectAll?: 'bank' | 'order') {
  if (busy.value || props.saving) return
  busy.value = true
  error.value = ''
  emit('ready', false)
  try {
    const result = await invoices.payments({
      company_id: props.companyId, invoice_id: props.invoice?.id, page: next, status: status.value, search: search.value, select_all: selectAll,
    })
    if (selectAll) selection.value = result.matches ?? []
    appliedSearch.value = search.value
    data.value = result
    page.value = next
    if (!profile.value) profileID.value = result.profiles[0]?.id ?? 0
    emit('ready', !props.invoice || props.invoice.source === 'redeem' || result.selected.length === props.invoice.ids.length)
  } catch (err) {
    data.value = undefined
    selection.value = []
    error.value = errorText(err, t('enterprise.failed'))
  } finally {
    busy.value = false
  }
}
onMounted(() => load())
watch(() => props.reload, () => {
  data.value = undefined
  void load(1)
})

function select(item: FinancePayment, checked: boolean) {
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
  issued.value = false
  number.value = ''
  error.value = ''
}

async function apply() {
  if (busy.value || !data.value || !profile.value || !ready.value || search.value !== appliedSearch.value) return
  busy.value = true
  error.value = ''
  try {
    const alreadyIssued = issued.value
    await invoices.applyForCompany({
      company_id: data.value.company_id, source: source.value, ids: selection.value.map(item => item.id),
      amount: amount.value, fee_percent: source.value === 'bank' ? '0' : data.value.fee_percent, fee: fee.value,
      profile_id: profile.value.id, revision: profile.value.revision,
      invoice_status: alreadyIssued ? 'issued' : 'pending', number: alreadyIssued ? number.value.trim() : '',
    })
    emit('submitted', alreadyIssued)
    selection.value = []
  } catch (err) {
    error.value = errorText(err, t('enterprise.failed'))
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
      <div v-if="invoice?.source === 'redeem'" class="space-y-1">
        <h3 class="font-medium">{{ t('enterprise.purchaseRef') }} {{ invoice.purchase_ref }}</h3>
        <p class="ent-sub">{{ t('enterprise.purchaseHint') }}</p>
      </div>
      <template v-for="group in groups" :key="group">
        <slot v-if="group === 'items'" name="review" />
        <h3 class="font-semibold">{{ t(group === 'selected' ? 'enterprise.requestPayments' : 'enterprise.companyPayments') }}</h3>
        <UAlert v-if="group === 'selected' && data.selected.length !== invoice?.ids.length" color="warning" :description="t('enterprise.sourceMissing')" />
        <form v-if="group === 'items'" class="flex flex-wrap gap-2" @submit.prevent="load()">
          <input v-model.trim="search" class="input min-w-0 flex-1" type="search" @input="selection = []" :disabled="busy || props.saving" :placeholder="t('enterprise.paymentSearch')" :aria-label="t('enterprise.paymentSearch')" />
          <select v-model="status" class="input w-auto" :aria-label="t('enterprise.invoice')" @change="selection = []; load()" :disabled="busy || props.saving">
            <option value="">{{ t('enterprise.all') }}</option>
            <option v-for="state in ['unissued', 'pending', 'issued', 'na']" :key="state" :value="state">{{ t('enterprise.invoiceStatus.' + state) }}</option>
          </select>
          <UButton type="submit" color="neutral" :disabled="busy || props.saving" :label="t('common.search')" />
        </form>
        <div v-if="group === 'items' && data.active && (data.total || search !== appliedSearch) && (!status || status === 'unissued')" class="flex flex-wrap items-center gap-2">
          <UButton v-for="kind in ['order', 'bank']" :key="kind" size="sm" variant="soft"
            :disabled="busy || props.saving || (!!selection.length && source !== kind)" :label="t(kind === 'bank' ? 'enterprise.selectBank' : 'enterprise.selectOrders')"
            @click="selectAll(kind === 'bank')" />
          <UButton size="sm" color="neutral" :disabled="busy || props.saving || !selection.length" :label="t('enterprise.clearSelection')" @click="selection = []" />
          <span v-if="selection.length" class="text-sm tabular-nums sm:ml-auto">
            {{ t('enterprise.invoiceSelected', { count: selection.length }) }} · {{ t('enterprise.invoiceAmount') }} <b>{{ money(amount) }}</b> · {{ t('enterprise.fee') }} {{ money(fee) }}
          </span>
          <UButton size="sm" :disabled="busy || props.saving || !selection.length || !profile || search !== appliedSearch"
            :label="t('enterprise.batchInvoice')" @click="error = ''; batchOpen = true" />
        </div>
        <div class="overflow-x-auto rounded-xl border border-gray-200 dark:border-dark-600">
          <AdminColumnTable :layout-key="'finance-payments-' + group" class="w-full whitespace-nowrap text-left text-sm tabular-nums">
            <thead class="bg-gray-50 dark:bg-dark-700">
              <tr>
                <th v-if="group === 'items' && data.active" data-column-key="select" data-column-locked class="p-3">{{ t('enterprise.select') }}</th>
                <th v-for="column in ['paymentDetails', 'paymentTime', 'paid', 'credit', 'refunded', 'netPaid', 'invoice']" :key="column" :data-column-key="column" class="p-3 font-medium">{{ t('enterprise.' + column) }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in (group === 'selected' ? data.selected : data.items)" :key="row.id" class="border-t border-gray-100 dark:border-dark-600"
                :class="{ 'bg-primary-50 dark:bg-primary-900/20': matched.has(row.id) }">
                <td v-if="group === 'items' && data.active" class="p-3">
                  <input v-if="row.invoice_status === 'unissued'" type="checkbox" :checked="matched.has(row.id)" :aria-label="'#' + row.id"
                    :disabled="busy || props.saving || search !== appliedSearch || (!!selection.length && (row.method === 'enterprise_bank') !== (source === 'bank'))"
                    @change="select(row, ($event.target as HTMLInputElement).checked)" />
                </td>
                <td class="p-3">
                  <b>#{{ row.id }} · {{ row.method === 'enterprise_bank' ? t('enterprise.transfer') : t('payment.methods.' + row.method, row.method) }}</b>
                  <p v-if="row.payer" class="ent-sub">{{ row.payer }}</p>
                  <p class="ent-sub">{{ t('payment.status.' + row.status.toLowerCase(), row.status) }}</p>
                  <p v-if="row.method !== 'enterprise_bank'" class="ent-sub font-mono">{{ row.reference }}</p>
                </td>
                <td class="p-3">
                  <p>{{ t('enterprise.paidTime') }} {{ row.paid_at ? formatDateTimeToMinute(row.paid_at) : '—' }}</p>
                  <p class="ent-sub">{{ t('enterprise.creditTime') }} {{ row.completed_at ? formatDateTimeToMinute(row.completed_at) : '—' }}</p>
                </td>
                <td class="p-3">{{ row.paid_at ? money(row.paid) : '—' }}</td>
                <td class="p-3">{{ row.completed_at ? money(row.credit) : '—' }}</td>
                <td class="p-3">{{ money(row.refund) }}</td>
                <td class="p-3 font-semibold">{{ money(row.net) }}</td>
                <td class="p-3">
                  <button v-if="group === 'items' && row.invoice_status === 'pending' && row.invoice_id" type="button"
                    class="ent-link disabled:opacity-50" :disabled="busy || props.saving || !!selection.length" @click="emit('openPayment', row)">
                    {{ t('enterprise.invoiceStatus.pending') }} · {{ t('enterprise.handleInvoice') }} →
                  </button>
                  <span v-else :class="{ 'text-emerald-700 dark:text-emerald-300': row.invoice_status === 'issued', 'text-amber-700 dark:text-amber-300': row.invoice_status === 'pending' }">{{ t('enterprise.invoiceStatus.' + row.invoice_status) }}</span>
                  <p v-if="row.number" class="font-mono text-xs">{{ row.number }}</p>
                  <p v-if="row.invoice_id" class="ent-sub">{{ t('enterprise.applicationId') }} #{{ row.invoice_id }}</p>
                </td>
              </tr>
            </tbody>
          </AdminColumnTable>
        </div>
        <p v-if="group === 'items' && !data.items.length" class="ent-empty">{{ t('enterprise.noPayments') }}</p>
        <fieldset v-if="group === 'items' && data.total > 10" :disabled="busy || props.saving">
          <Pagination :page="page" :page-size="10" :total="data.total" :persist-page-size="false" :show-page-size-selector="false" @update:page="load" />
        </fieldset>
      </template>
      <UAlert v-if="!data.active || !profile" color="warning" :description="t(data.active ? 'enterprise.bankNoProfile' : 'enterprise.inactiveCompany')" />
      <BaseDialog v-if="batchOpen && profile" :show="true" :title="t('enterprise.batchInvoice')" @close="closeBatch">
        <form class="space-y-3" @submit.prevent="apply">
          <p class="enterprise-name font-medium">{{ data.company }}</p>
          <details>
            <summary class="cursor-pointer font-medium">{{ t('enterprise.invoiceSelected', { count: selection.length }) }}</summary>
            <p class="font-mono break-words">#{{ selection.map(item => item.id).join(', #') }}</p>
          </details>
          <div class="grid gap-2 text-sm sm:grid-cols-3">
            <p>{{ t('enterprise.invoiceAmount') }} <b>{{ money(amount) }}</b></p>
            <p>{{ t('enterprise.fee') }} <b>{{ money(fee) }}</b></p>
            <p>{{ t('enterprise.balance') }} <b>{{ money(data.balance) }}</b></p>
          </div>
          <p class="ent-sub">{{ t(source === 'bank' ? 'enterprise.bankInvoiceNote' : 'enterprise.invoiceNote', { rate: data.fee_percent }) }}</p>
          <label class="block">{{ t('enterprise.title') }}
            <select v-model="profileID" class="input mt-1" :disabled="busy">
              <option v-for="item in data.profiles" :key="item.id" :value="item.id">{{ item.title }}</option>
            </select>
          </label>
          <p class="break-all text-sm">{{ t('enterprise.tax') }} {{ profile.tax_id }} · {{ t('enterprise.invoiceEmail') }} {{ profile.email }}</p>
          <label class="flex items-center gap-2"><input v-model="issued" type="checkbox" :disabled="busy" />{{ t('enterprise.invoiceStatus.issued') }}</label>
          <label v-if="issued" class="block">{{ t('enterprise.invoiceNumberOptional') }} <input v-model.trim="number" class="input mt-1" :disabled="busy" /></label>
          <p v-if="source !== 'bank' && fee > data.balance" class="text-amber-700 dark:text-amber-300">{{ t('enterprise.invoiceShort', { amount: money(fee - data.balance) }) }}</p>
          <UAlert v-if="error" color="error" role="alert" :description="error" />
          <div class="flex flex-wrap justify-end gap-2">
            <UButton color="neutral" variant="outline" :disabled="busy" :label="t('enterprise.cancel')" @click="closeBatch" />
            <UButton type="submit" :disabled="!ready" :loading="busy" :label="t(issued ? 'enterprise.completeInvoice' : 'enterprise.applyInvoice')" />
          </div>
        </form>
      </BaseDialog>
    </template>
  </section>
</template>
