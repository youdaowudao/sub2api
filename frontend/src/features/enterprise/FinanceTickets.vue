<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import { list as listUsers } from '@/api/admin/users'
import type { AdminUser } from '@/types'
import Pagination from '@/components/common/Pagination.vue'
import { formatDateTimeToMinute } from '@/utils/format'
import { errorText } from './api'
import { invoiceItem, invoices, type FinancePayment, type Invoice } from './invoice'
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
const page = ref(1)
const total = ref(0)
const items = ref<Invoice[]>([])
const companies = ref<AdminUser[]>([])
const finding = ref(false)
const companyId = ref(props.companyId)
let needsRefresh = false
const selected = ref<Invoice>()
const loadingRequest = ref(false)
const reviewForm = ref<HTMLFormElement>()
const number = ref('')
const note = ref('')
const reject = ref(false)
const busy = ref(false)
const error = ref('')
const paymentsReady = ref(false)
const reload = ref(0)

async function load(next = 1) {
  if (busy.value) return
  busy.value = true
  error.value = ''
  try {
    const result = finding.value
      ? await listUsers(next, 10, { search: search.value, company_list: true, search_company: true, include_subscriptions: false })
      : await invoices.list(true, next, status.value, search.value)
    if (finding.value) companies.value = result.items as AdminUser[]
    else {
      items.value = result.items as Invoice[]
      if (status.value === 'pending' && !search.value && (next === 1 || result.total)) auth.updateFinance(result.total)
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
  reject.value = paymentsReady.value = false
}

async function openPayment(row: FinancePayment) {
  const company = selected.value?.company_id ?? companyId.value
  if (busy.value || loadingRequest.value) return
  if (selected.value?.id === row.invoice_id) {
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
    open(item)
  } catch (err) {
    error.value = errorText(err, t('enterprise.failed'))
  } finally {
    loadingRequest.value = false
  }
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
  open()
  companyId.value = undefined
  if (!finding.value && page.value > 1 && !items.value.length) void load(page.value - 1)
  else if (needsRefresh) void load(page.value)
  needsRefresh = false
}

async function save() {
  const item = selected.value
  if (!item || busy.value || loadingRequest.value || !paymentsReady.value || item.status !== 'pending') return
  if (reject.value && !note.value.trim()) return
  busy.value = true
  error.value = ''
  try {
    if (reject.value) await invoices.reject(item.id, note.value)
    else await invoices.issue(item.id, number.value)
    item.status = reject.value ? 'rejected' : 'issued'
    item.note = reject.value ? note.value : ''
    item.number = reject.value ? '' : number.value
    if (items.value.some(row => row.id === item.id)) {
      items.value = items.value.filter(row => row.id !== item.id)
      total.value = Math.max(0, total.value - 1)
    } else if (!finding.value && !companyId.value && (status.value === 'pending' || status.value === item.status)) {
      needsRefresh = true
    }
    auth.updateFinance(Math.max(0, (auth.tickets?.finance ?? 1) - 1))
    app.showSuccess(t('enterprise.saved'))
    reload.value++
  } catch (err) {
    error.value = errorText(err, t('enterprise.failed'))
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
          :disabled="busy || loadingRequest" @click="close" />
        <span class="ent-sub">{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</span>
      </div>
      <InvoiceDetails v-if="selected" :item="selected" admin />
      <UAlert v-if="error && selected?.status !== 'pending'" role="alert" color="error" :description="error">
        <template #actions>
          <UButton size="sm" color="neutral" :label="t('enterprise.refresh')" @click="error = ''; reload++" />
        </template>
      </UAlert>
      <FinancePayments :key="selected?.id ?? 'company'" :invoice="selected" :company-id="companyId" :reload="reload" :saving="busy || loadingRequest"
        @ready="paymentsReady = $event" @submitted="submitted" @open-payment="openPayment">
        <template #review>
          <form v-if="selected?.status === 'pending'" ref="reviewForm" tabindex="-1" class="space-y-3 rounded-xl border border-gray-200 bg-gray-50 p-4 dark:border-dark-600 dark:bg-dark-700" @submit.prevent="save">
            <fieldset :disabled="busy || loadingRequest" class="space-y-3">
              <template v-if="reject">
                <p>{{ t(selected.source === 'bank' ? 'enterprise.releaseBank' : 'enterprise.rejectHint', { amount: money(Number(selected.fee)) }) }}</p>
                <UFormField :label="t('enterprise.rejectReason')" required><UInput v-model.trim="note" required class="w-full" /></UFormField>
              </template>
              <template v-else>
                <p>{{ t('enterprise.issueHint') }}</p>
                <UFormField class="max-w-sm" :label="t('enterprise.invoiceNumberOptional')"><UInput v-model.trim="number" class="w-full" /></UFormField>
              </template>
            </fieldset>
            <UAlert v-if="error" role="alert" color="error" :description="error" />
            <div class="flex flex-wrap justify-end gap-2">
              <UButton :disabled="busy || loadingRequest" color="neutral" variant="outline" :label="t(reject ? 'common.cancel' : 'enterprise.rejectInvoice')" @click="reject = !reject; error = ''" />
              <UButton :loading="busy" type="submit" :disabled="loadingRequest || !paymentsReady || (reject && !note.trim())"
                :color="reject ? 'error' : 'primary'" :label="t(reject ? 'enterprise.rejectInvoice' : 'enterprise.completeInvoice')" />
            </div>
          </form>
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
          <b class="tabular-nums">{{ money(Number(item.amount)) }}</b>
          <span class="ent-link">{{ t(status === 'pending' ? 'enterprise.handleInvoice' : 'enterprise.details') }} →</span>
        </button>
      </template>
      <Pagination v-if="total > 10" :page="page" :page-size="10" :total="total" :persist-page-size="false" :show-page-size-selector="false" @update:page="load" />
    </template>
  </section>
</template>
