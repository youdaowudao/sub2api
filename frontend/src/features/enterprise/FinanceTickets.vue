<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore, useAuthStore } from '@/stores'
import { list as listUsers } from '@/api/admin/users'
import type { AdminUser } from '@/types'
import Pagination from '@/components/common/Pagination.vue'
import { formatDateTimeToMinute } from '@/utils/format'
import { errorText } from './api'
import { invoiceItem, invoices, type Invoice } from './invoice'
import { formatQuotaAmount as money } from './quota'
import InvoiceDetails from './InvoiceDetails.vue'
import FinancePayments from './FinancePayments.vue'
import UAlert from './ui/UAlert.vue'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'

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
const company = ref<AdminUser>()
const selected = ref<Invoice>()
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
onMounted(() => load())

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

function close() {
  selected.value = undefined
  company.value = undefined
  number.value = note.value = error.value = ''
  reject.value = paymentsReady.value = false
  if (!finding.value && page.value > 1 && !items.value.length) void load(page.value - 1)
}

async function save() {
  const item = selected.value
  if (!item || busy.value || !paymentsReady.value || item.status !== 'pending') return
  if (reject.value ? !note.value.trim() : !number.value.trim()) return
  busy.value = true
  error.value = ''
  try {
    if (reject.value) await invoices.reject(item.id, note.value)
    else await invoices.issue(item.id, number.value)
    item.status = reject.value ? 'rejected' : 'issued'
    item.note = reject.value ? note.value : ''
    item.number = reject.value ? '' : number.value
    items.value = items.value.filter(row => row.id !== item.id)
    total.value = Math.max(0, total.value - 1)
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
  if (!issued) auth.updateFinance((auth.tickets?.finance ?? 0) + 1)
  app.showSuccess(t(issued ? 'enterprise.invoiceStatus.issued' : 'enterprise.invoiceStatus.pending'))
}
</script>

<template>
  <section class="space-y-4">
    <template v-if="selected || company">
      <div class="flex flex-wrap items-center justify-between gap-2">
        <UButton variant="outline" color="neutral" :label="t('enterprise.backToList')" :disabled="busy" @click="close" />
        <span class="ent-sub">{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</span>
      </div>
      <InvoiceDetails v-if="selected" :item="selected" admin />
      <FinancePayments :invoice="selected" :company-id="company?.id" :reload="reload" :saving="busy"
        @ready="paymentsReady = $event" @submitted="submitted" />
      <form v-if="selected?.status === 'pending'" class="card space-y-3 p-4" @submit.prevent="save">
        <fieldset :disabled="busy" class="space-y-3">
          <template v-if="reject">
            <p>{{ t(selected.source === 'bank' ? 'enterprise.releaseBank' : 'enterprise.rejectHint', { amount: money(Number(selected.fee)) }) }}</p>
            <UFormField :label="t('enterprise.rejectReason')" required><UInput v-model.trim="note" required class="w-full" /></UFormField>
          </template>
          <template v-else>
            <p>{{ t('enterprise.issueHint') }}</p>
            <UFormField :label="t('enterprise.invoiceNumber')" required><UInput v-model.trim="number" required class="w-full" /></UFormField>
          </template>
        </fieldset>
        <UAlert v-if="error" role="alert" color="error" :description="error" />
        <div class="flex flex-wrap justify-end gap-2">
          <UButton :disabled="busy" color="neutral" variant="outline" :label="t(reject ? 'common.cancel' : 'enterprise.rejectInvoice')" @click="reject = !reject; error = ''" />
          <UButton :loading="busy" type="submit" :disabled="!paymentsReady || !(reject ? note.trim() : number.trim())"
            :color="reject ? 'error' : 'primary'" :label="t(reject ? 'enterprise.rejectInvoice' : 'enterprise.completeInvoice')" />
        </div>
      </form>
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
        <button v-for="user in companies" :key="user.id" type="button" class="card flex w-full flex-wrap items-center gap-3 p-4 text-left hover:bg-gray-50 dark:hover:bg-dark-700" @click="company = user">
          <b class="enterprise-name break-all">{{ user.enterprise_name }}</b>
          <span class="break-all text-sm">{{ user.email }}</span>
          <span class="ent-link ml-auto">{{ t('enterprise.findPayment') }} →</span>
        </button>
      </template>
      <template v-else>
        <p v-if="!items.length" class="ent-empty">{{ t('enterprise.noInvoices') }}</p>
        <button v-for="item in items" :key="item.id" type="button" class="card flex w-full flex-wrap items-center justify-between gap-3 p-4 text-left hover:bg-gray-50 dark:hover:bg-dark-700"
          @click="selected = item">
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
