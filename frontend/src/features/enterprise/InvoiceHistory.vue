<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import { useClipboard } from '@/composables/useClipboard'
import { formatDateTimeToMinute } from '@/utils/format'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import { errorText } from './api'
import { invoiceItem, invoices, type Invoice } from './invoice'
import { formatQuotaAmount as money } from './quota'
import UButton from './ui/UButton.vue'
import UBadge from './ui/UBadge.vue'
import UAlert from './ui/UAlert.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'

const props = defineProps<{ admin?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const app = useAppStore()
const { copyToClipboard } = useClipboard()
const statusColor = { pending: 'warning', issued: 'success', rejected: 'error' } as const
const items = ref<Invoice[]>([])
const page = ref(1)
const total = ref(0)
const issue = ref('')
const loading = ref(false)
const busy = ref(false)
const selected = ref<Invoice>()
const number = ref('')
const note = ref('')
const reject = ref(false)

async function load(next = 1) {
  if (loading.value) return
  issue.value = ''
  loading.value = true
  try {
    const data = await invoices.list(!!props.admin, next)
    items.value = data.items
    total.value = data.total
    page.value = next
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failed'))
  } finally {
    loading.value = false
  }
}
onMounted(() => load())

function review(item: Invoice, isReject: boolean) {
  selected.value = item
  reject.value = isReject
  number.value = note.value = issue.value = ''
}

async function save() {
  if (busy.value || !selected.value) return
  busy.value = true
  issue.value = ''
  try {
    if (reject.value) await invoices.reject(selected.value.id, note.value)
    else await invoices.issue(selected.value.id, number.value)
    app.showSuccess(t('enterprise.saved'))
    selected.value = undefined
    await load()
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failed'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseDialog :show="true" :title="t(admin ? 'enterprise.pendingInvoices' : 'enterprise.invoiceHistory')" width="wide" @close="!busy && emit('close')">
    <p v-if="loading" class="ent-empty" role="status">{{ t('enterprise.load') }}</p>
    <div v-else class="space-y-3">
      <p v-if="!items.length && !issue" class="ent-empty">{{ t('enterprise.noInvoices') }}</p>
      <UAlert v-if="issue && !selected" color="error" role="alert" :description="issue">
        <template #actions><UButton size="sm" color="neutral" :label="t('enterprise.retry')" @click="load()" /></template>
      </UAlert>
      <div v-if="items.length" class="ent-sub space-y-1">
        <p>{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</p>
        <p v-if="!admin">{{ t('enterprise.invoiceDelivery') }}</p>
      </div>
      <section v-for="item in items" :key="item.id" class="space-y-3 rounded-xl border border-gray-200 p-3.5 text-sm sm:p-4 dark:border-dark-600">
        <div class="flex flex-wrap items-start justify-between gap-2">
          <div class="min-w-0 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <UBadge :color="statusColor[item.status]" :label="t('enterprise.invoiceStatus.' + item.status)" />
              <span class="ent-sub">#{{ item.id }}</span>
              <span v-if="admin" class="enterprise-name font-medium">{{ item.company }}</span>
            </div>
            <p class="ent-sub tabular-nums">{{ formatDateTimeToMinute(item.created_at) }}</p>
          </div>
          <div class="text-right tabular-nums">
            <p class="text-lg font-semibold">{{ money(Number(item.amount)) }}</p>
            <p class="ent-sub">{{ t('enterprise.fee') }} {{ money(Number(item.fee)) }}<span v-if="item.source !== 'bank'"> ({{ item.fee_percent }}%)</span></p>
          </div>
        </div>
        <div class="grid gap-3 border-t border-gray-100 pt-3 sm:grid-cols-2 dark:border-dark-700">
          <div class="min-w-0 space-y-1">
            <p class="font-medium [overflow-wrap:anywhere]">{{ item.title }}</p>
            <div class="flex items-center gap-1.5">
              <span class="ent-sub shrink-0">{{ t('enterprise.tax') }}</span>
              <span class="break-all font-mono text-xs">{{ item.tax_id }}</span>
              <UButton v-if="admin" size="xs" variant="ghost" color="neutral" icon="copy" :aria-label="t('common.copy') + ' ' + t('enterprise.tax')" @click="copyToClipboard(item.tax_id)" />
            </div>
          </div>
          <div class="min-w-0 space-y-1">
            <div class="flex items-center gap-1.5">
              <span class="break-all">{{ item.email }}</span>
              <UButton v-if="admin" size="xs" variant="ghost" color="neutral" icon="copy" :aria-label="t('common.copy') + ' ' + t('enterprise.invoiceEmail')" @click="copyToClipboard(item.email)" />
            </div>
            <details v-if="item.ids.length > 3" class="ent-sub">
              <summary class="cursor-pointer">{{ t('enterprise.invoiceSource.' + item.source) }} · {{ t('enterprise.invoiceCount', { count: item.ids.length }) }}</summary>
              <p class="mt-1 break-words font-mono">#{{ item.ids.join(', #') }}</p>
            </details>
            <p v-else class="ent-sub">{{ t('enterprise.invoiceSource.' + item.source) }} <span class="font-mono">#{{ item.ids.join(', #') }}</span></p>
            <p v-if="item.purchase_ref" class="ent-sub break-words">{{ t('enterprise.purchaseRef') }} {{ item.purchase_ref }}</p>
          </div>
        </div>
        <UAlert v-if="item.note" color="error" :title="t('enterprise.rejectReason')" :description="item.note" />
        <UAlert v-if="admin && item.has_deductions" color="warning" :description="t('enterprise.checkDeductions')" />
        <div v-if="item.number" class="flex items-center gap-2 rounded-lg bg-gray-50 px-3 py-2 dark:bg-dark-700">
          <span class="ent-sub shrink-0">{{ t('enterprise.invoiceNumber') }}</span>
          <span class="break-all font-mono font-medium">{{ item.number }}</span>
          <UButton size="xs" variant="ghost" color="neutral" icon="copy" :aria-label="t('common.copy') + ' ' + t('enterprise.invoiceNumber')" @click="copyToClipboard(item.number)" />
        </div>
        <div v-if="admin && !selected" class="flex flex-wrap gap-2">
          <UButton :label="t('enterprise.issueInvoice')" @click="review(item, false)" />
          <UButton v-if="item.source !== 'bank'" color="neutral" variant="outline" :label="t('enterprise.rejectInvoice')" @click="review(item, true)" />
        </div>
        <form v-if="selected?.id === item.id" class="space-y-3 rounded-xl bg-gray-50 p-3.5 dark:bg-dark-700" @submit.prevent="save">
          <fieldset :disabled="busy" class="space-y-3">
            <template v-if="reject">
              <p>{{ t('enterprise.rejectHint', { amount: money(Number(item.fee)) }) }}</p>
              <UFormField :label="t('enterprise.rejectReason')" required><UInput v-model.trim="note" required class="w-full" /></UFormField>
            </template>
            <template v-else>
              <p>{{ t('enterprise.issueHint') }}</p>
              <UFormField :label="t('enterprise.invoiceNumber')" required><UInput v-model.trim="number" required class="w-full" /></UFormField>
            </template>
          </fieldset>
          <p v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ issue }}</p>
          <div class="flex justify-end gap-2">
            <UButton :disabled="busy" :label="t('common.cancel')" color="neutral" @click="selected = undefined; issue = ''" />
            <UButton :loading="busy" type="submit" :color="reject ? 'error' : 'primary'" :label="t(reject ? 'enterprise.rejectInvoice' : 'enterprise.issueInvoice')" />
          </div>
        </form>
      </section>
      <Pagination v-if="total > 10 && !selected" :page="page" :page-size="10" :total="total" :persist-page-size="false" :show-page-size-selector="false" @update:page="load" />
    </div>
  </BaseDialog>
</template>
