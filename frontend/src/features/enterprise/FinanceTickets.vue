<script setup lang="ts">
import { computed, nextTick, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import { list as listUsers } from '@/api/admin/users'
import type { AdminUser } from '@/types'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import { formatDateTimeToMinute } from '@/utils/format'
import { errorText } from './api'
import { invoiceItem, invoices, invoiceSummary, selectedAmount, type FinancePayment, type Invoice, type InvoiceProgress } from './invoice'
import { formatQuotaAmount as money } from './quota'
import InvoiceDetails from './InvoiceDetails.vue'
import FinancePayments from './FinancePayments.vue'
import UAlert from './ui/UAlert.vue'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'

const props = defineProps<{ companyId?: number }>()
const emit = defineEmits<{ closeCompany: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const app = useAppStore()
const status = ref<Invoice['status']>('pending')
const search = ref('')
let appliedSearch = ''
const page = ref(1)
const total = ref(0)
const items = ref<Invoice[]>([])
const companies = ref<AdminUser[]>([])
const finding = ref(false)
const companyId = ref(props.companyId)
let needsRefresh = false
const selected = ref<Invoice>()
const loadingRequest = ref(false)
const reviewForm = ref<HTMLElement>()
const payments = ref<InstanceType<typeof FinancePayments>>()
const leave = ref<(() => void)>()
const summary = computed(() => selected.value && invoiceSummary(selected.value))
const number = ref('')
const note = ref('')
const reject = ref(false)
const busy = ref(false)
const error = ref('')
const reload = ref(0)
const refreshing = ref(false)

async function load(next = 1) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  const query = search.value
  try {
    const result = finding.value
      ? await listUsers(next, 10, { search: query, company_list: true, search_company: true, include_subscriptions: false })
      : await invoices.list(true, next, status.value, query)
    if (finding.value) companies.value = result.items as AdminUser[]
    else {
      items.value = result.items as Invoice[]
      appliedSearch = query
      if (status.value === 'pending' && !appliedSearch && (next === 1 || result.total)) auth.updateFinance(result.total)
    }
    page.value = next
    total.value = result.total
  } catch (err) {
    error.value = errorText(err, t('enterprise.failed'))
  } finally {
    busy.value = false
  }
}
onMounted(() => {
  if (!companyId.value) void load()
})

function changeList(lookup: boolean, state: Invoice['status'] = 'pending') {
  finding.value = lookup
  status.value = state
  search.value = ''
  items.value = []
  companies.value = []
  page.value = 1
  total.value = 0
  void load()
}

function open(item?: Invoice) {
  selected.value = item
  number.value = note.value = error.value = ''
  reject.value = false
  reload.value = 0
  refreshing.value = false
}

async function openPayment(row: FinancePayment) {
  const company = selected.value?.company_id ?? companyId.value
  if (busy.value || loadingRequest.value) return
  if (selected.value?.id === row.invoice_id) {
    payments.value?.showRequest()
    await nextTick()
    reviewForm.value?.focus()
    return
  }
  loadingRequest.value = true
  error.value = ''
  try {
    const matches = (item: Invoice) => item.status === 'pending' && item.source !== 'redeem' &&
      item.id === row.invoice_id && item.company_id === company && item.ids.includes(row.id)
    const cached = items.value.find(matches)
    const item = cached ?? (await invoices.list(true, 1, 'pending', '#' + row.id)).items.find(matches)
    if (!item) {
      error.value = t('enterprise.invoiceChanged')
      return
    }
    confirmLeave(() => open(item))
  } catch (err) {
    error.value = errorText(err, t('enterprise.failed'))
  } finally {
    loadingRequest.value = false
  }
}

function confirmLeave(action: () => void) {
  if (payments.value?.dirty || number.value || note.value) leave.value = action
  else action()
}

function close() {
  if (selected.value && companyId.value) {
    open()
    return
  }
  if (props.companyId) {
    emit('closeCompany')
    return
  }
  const retryList = needsRefresh || refreshing.value
  open()
  companyId.value = undefined
  if (!finding.value && page.value > 1 && !items.value.length) void load(page.value - 1)
  else if (retryList) void load(page.value)
  needsRefresh = false
}

function removePending(id: number) {
  items.value = items.value.filter(row => row.id !== id)
  total.value = Math.max(0, total.value - 1)
}

function updateProgress(progress: InvoiceProgress) {
  const item = selected.value
  if (!item) return
  if (item.status === 'pending' && progress.status !== 'pending' && items.value.some(row => row.id === item.id)) {
    // A concurrent reviewer may already have been counted by the regular
    // summary refresh. Only reconcile a matching, unfiltered list.
    const sameCount = !appliedSearch && status.value === 'pending' && total.value === auth.tickets?.finance
    removePending(item.id)
    if (sameCount) auth.updateFinance(total.value)
  }
  refreshing.value = false
  Object.assign(item, { progress, status: progress.status, number: progress.number, note: progress.note })
  const index = items.value.findIndex(row => row.id === item.id)
  if (index >= 0) items.value[index] = item
}

function reviewAmount(rows: FinancePayment[]) {
  return selected.value?.source === 'redeem' ? Number(selected.value.amount) : selectedAmount(rows)
}

async function save(rows: FinancePayment[]) {
  const item = selected.value
  const state = summary.value
  if (!item || !state || busy.value || loadingRequest.value || item.status !== 'pending') return
  if (reject.value ? !note.value.trim() : !rows.length && item.source !== 'redeem') return
  const complete = reject.value || item.source === 'redeem' || rows.length === state.remaining.length
  const amount = reviewAmount(rows)
  busy.value = true
  error.value = ''
  try {
    if (reject.value) await invoices.reject(item.id, note.value, state.remaining)
    else if (item.ids.length === 1 || item.source === 'redeem') await invoices.issue(item.id, number.value)
    else await invoices.issue(item.id, number.value, rows.map(row => row.id), state.remaining)
    // Keep the last confirmed snapshot intact until the payments query
    // returns the new batches and refund together.
    refreshing.value = !!item.progress
    if (complete) {
      const result = reject.value && !state.partial ? 'rejected' : 'issued'
      if (!item.progress) {
        item.status = result
        item.note = reject.value ? note.value : ''
        item.number = reject.value ? '' : number.value
      }
      if (items.value.some(row => row.id === item.id)) {
        removePending(item.id)
      } else {
        if (!finding.value && !companyId.value && (status.value === 'pending' || status.value === result)) needsRefresh = true
      }
      auth.updateFinance(Math.max(0, (auth.tickets?.finance ?? 1) - 1))
      app.showSuccess(t('enterprise.saved'))
    } else {
      app.showSuccess(t('enterprise.partialSaved', { count: rows.length, amount: money(amount), left: state.remaining.length - rows.length, balance: money(Number((state.left - amount).toFixed(2))) }))
    }
    number.value = note.value = ''
    reject.value = false
    reload.value++
  } catch (err) {
    const code = (err as { reason?: string }).reason
    error.value = code === 'ENTERPRISE_INVOICE_DUPLICATE' ? t('enterprise.numberUsed') : errorText(err, t('enterprise.failed'))
    if (code === 'ENTERPRISE_INVOICE_CHANGED') {
      needsRefresh = true
      refreshing.value = true
      reload.value++
    }
  } finally {
    busy.value = false
  }
}

function submitted(issued: boolean) {
  if (!finding.value && status.value === (issued ? 'issued' : 'pending')) needsRefresh = true
  if (!issued) auth.updateFinance((auth.tickets?.finance ?? 0) + 1)
  app.showSuccess(t(issued ? 'enterprise.invoiceStatus.issued' : 'enterprise.invoiceStatus.pending'))
}
</script>

<template>
  <section class="space-y-4">
    <template v-if="selected || companyId">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <UButton variant="outline" color="neutral" :label="t(selected && companyId ? 'enterprise.companyPayments' : 'enterprise.backToList')"
          :disabled="busy || loadingRequest" @click="confirmLeave(close)" />
        <span class="ent-sub">{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</span>
      </div>
      <p v-if="refreshing" class="ent-sub" role="status">{{ t('enterprise.refreshingInvoice') }}</p>
      <InvoiceDetails v-else-if="selected" :item="selected" admin />
      <UAlert v-if="error" role="alert" color="error" :description="error">
        <template #actions>
          <UButton size="sm" color="neutral" :label="t('enterprise.refresh')" @click="error = ''; reload++" />
        </template>
      </UAlert>
      <FinancePayments ref="payments" :key="selected?.id ?? 'company'" :invoice="selected" :company-id="companyId" :reload="reload"
        :saving="busy || loadingRequest" :rejecting="reject" @progress="updateProgress" @submitted="submitted" @open-payment="openPayment">
        <template #review="{ chosen, ready }">
          <section v-if="!refreshing && selected?.status === 'pending' && summary" ref="reviewForm" tabindex="-1"
            class="md:sticky md:bottom-0 md:z-10 space-y-3 rounded-xl border border-gray-200 bg-white p-4 shadow-sm dark:border-dark-600 dark:bg-dark-800">
            <template v-if="reject">
              <p class="font-medium text-red-700 dark:text-red-300">{{ t('enterprise.rejectScope', { count: summary.remaining.length,
                ids: '#' + summary.remaining.join(', #'), amount: money(summary.left) }) }}</p>
              <p v-if="selected.source !== 'bank'">{{ t('enterprise.rejectHint', { amount: money(summary.refundable) }) }}</p>
              <p v-else>{{ t('enterprise.releaseBank') }}</p>
              <p v-if="summary.partial">{{ t(selected.source === 'bank' ? 'enterprise.keepBankIssued' : 'enterprise.keepIssued', { count: summary.issued, amount: money(Number((Number(selected.fee) - summary.refundable).toFixed(8))) }) }}</p>
              <UFormField :label="t('enterprise.rejectReason')" required><UInput v-model.trim="note" :disabled="busy" class="w-full" /></UFormField>
            </template>
            <template v-else>
              <p class="ent-sub">{{ t('enterprise.issueHint') }}</p>
              <div class="flex flex-wrap items-end justify-between gap-3">
                <UFormField class="min-w-0 flex-1" :label="t(selected.source === 'redeem' ? 'enterprise.invoiceNumberOptional' : 'enterprise.batchNumber')"><UInput v-model.trim="number" :disabled="busy" class="w-full" /></UFormField>
                <div class="tabular-nums" aria-live="polite">
                  <p class="font-medium">{{ t('enterprise.fee') }} · {{ t(selected.source === 'bank' ? 'enterprise.feeFree' : 'enterprise.alreadyPaid', { amount: money(Number(selected.fee)) }) }}</p>
                  <p v-if="chosen.length && chosen.length < summary.remaining.length" class="ent-sub">
                    {{ t('enterprise.leavePending', { count: summary.remaining.length - chosen.length, amount: money(Number((summary.left - reviewAmount(chosen)).toFixed(2))) }) }}
                  </p>
                </div>
              </div>
            </template>
            <div class="flex flex-wrap justify-end gap-2">
              <UButton :disabled="busy || loadingRequest || (!reject && !ready)" color="neutral" variant="outline"
                :label="reject ? t('common.cancel') : t(summary.partial ? 'enterprise.rejectRest' : 'enterprise.rejectAll', { count: summary.remaining.length })"
                @click="reject = !reject; error = ''" />
              <UButton :loading="busy" :disabled="!ready || (reject ? !note.trim() : selected.source !== 'redeem' && !chosen.length)"
                :color="reject ? 'error' : 'primary'" @click="save(chosen)"
                :label="reject ? t('enterprise.confirmReject', { count: summary.remaining.length }) :
                  !chosen.length && selected.source !== 'redeem' ? t('enterprise.pickFirst') :
                  t(chosen.length && chosen.length < summary.remaining.length ? 'enterprise.issueSelected' : 'enterprise.issueAll',
                  { count: chosen.length || summary.remaining.length, amount: money(reviewAmount(chosen)) })" />
            </div>
          </section>
        </template>
      </FinancePayments>
    </template>
    <template v-else>
      <div class="card space-y-3 p-4">
        <div class="flex flex-wrap items-center gap-2">
          <UButton v-for="state in (['pending', 'issued', 'rejected'] as const)" :key="state"
            :color="!finding && status === state ? 'primary' : 'neutral'" :disabled="busy"
            :label="t('enterprise.workStatus.' + state)" @click="changeList(false, state)" />
          <UButton class="sm:ml-auto" :color="finding ? 'primary' : 'neutral'" :disabled="busy" :label="t('enterprise.findPayment')" @click="changeList(true)" />
        </div>
        <form class="flex flex-wrap gap-2" @submit.prevent="load()">
          <input v-model.trim="search" class="input min-w-0 flex-1" type="search" :disabled="busy"
            :placeholder="t(finding ? 'enterprise.companySearch' : 'enterprise.financeSearch')"
            :aria-label="t(finding ? 'enterprise.companySearch' : 'enterprise.financeSearch')" />
          <UButton type="submit" :disabled="busy" :label="t('common.search')" />
          <UButton :disabled="busy" variant="outline" color="neutral" :label="t('enterprise.refresh')" @click="load(page)" />
        </form>
      </div>
      <UAlert v-if="error" role="alert" color="error" :description="error" />
      <p v-else-if="busy" class="ent-empty" role="status">{{ t('enterprise.load') }}</p>
      <template v-else-if="finding">
        <p v-if="!companies.length" class="ent-empty">{{ t('enterprise.noPayments') }}</p>
        <button v-for="user in companies" :key="user.id" type="button" class="card flex w-full flex-wrap items-center gap-3 p-4 text-left hover:bg-gray-50 dark:hover:bg-dark-700" @click="companyId = user.id">
          <b class="enterprise-name break-all">{{ user.enterprise_name }}</b>
          <span class="break-all text-sm">{{ user.email }}</span>
          <span class="ent-link ml-auto">{{ t('enterprise.findPayment') }} →</span>
        </button>
      </template>
      <template v-else>
        <p v-if="!items.length" class="ent-empty">{{ t('enterprise.noInvoices') }}</p>
        <button v-for="item in items" :key="item.id" type="button" class="card flex w-full flex-wrap items-center justify-between gap-3 p-4 text-left hover:bg-gray-50 dark:hover:bg-dark-700"
          @click="open(item)">
          <span class="min-w-0 space-y-1">
            <b class="enterprise-name break-all">{{ item.company }}</b>
            <span class="ent-sub block">{{ t('enterprise.applicationId') }} #{{ item.id }} · {{ t('enterprise.invoiceSource.' + item.source) }} · {{ t('enterprise.invoiceCount', { count: item.ids.length }) }}</span>
            <span class="ent-sub block tabular-nums">{{ formatDateTimeToMinute(item.created_at) }}</span>
          </span>
          <span class="space-y-1 tabular-nums">
            <b class="block">{{ money(Number(item.amount)) }}</b>
            <span v-if="invoiceSummary(item).partial" class="block text-sm">
              {{ t('enterprise.invoiceStatus.' + invoiceSummary(item).status) }} ·
              {{ t('enterprise.issuedSummary', { count: invoiceSummary(item).issued, amount: money(invoiceSummary(item).issuedAmount) }) }}
              <template v-if="item.status === 'pending'"> · {{ t('enterprise.pendingSummary', { count: invoiceSummary(item).remaining.length, amount: money(invoiceSummary(item).left) }) }}</template>
            </span>
            <span class="ent-sub block">{{ t(item.source === 'bank' ? 'enterprise.feeFree' : item.status === 'rejected' ? 'enterprise.returnedFee' :
              invoiceSummary(item).status === 'partialRejected' ? 'enterprise.netFee' : 'enterprise.chargedFee',
              { amount: money(invoiceSummary(item).retained), refunded: money(invoiceSummary(item).refunded), rate: item.fee_percent }) }}</span>
          </span>
          <span class="ent-link">{{ t(status === 'pending' ? 'enterprise.handleInvoice' : 'enterprise.details') }} →</span>
        </button>
      </template>
      <Pagination v-if="total > 10" :page="page" :page-size="10" :total="total" :persist-page-size="false" :show-page-size-selector="false" @update:page="load" />
    </template>
    <ConfirmDialog :show="!!leave" :title="t('enterprise.discardChanges')" :message="t('enterprise.discardHint')"
      @cancel="leave = undefined" @confirm="leave?.(); leave = undefined" />
  </section>
</template>
