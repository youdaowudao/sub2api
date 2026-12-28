<script setup lang="ts">
import { onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import type { AdminUser } from '@/types'
import { enterprise, errorText } from './api'
import { bankCredit, invoiceItem, invoices } from './invoice'
import UButton from './ui/UButton.vue'

const props = defineProps<{ user: AdminUser }>()
const emit = defineEmits<{ saved: []; registered: [] }>()
const busy = defineModel<boolean>('busy', { default: false })
const { t } = useI18n()
const app = useAppStore()
// Keep the same ID when the response is lost and the operator retries this form.
const requestId = globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`
const paid = ref<number>()
const credit = ref<number>()
const title = ref('')
const tax = ref('')
const email = ref('')
const issue = ref('')
const percent = ref<number>()
const companyName = ref(props.user.enterprise_name)
const hasInvoice = ref(false)
const registered = ref(false)

onMounted(async () => {
  try {
    const details = await enterprise.adminControls(props.user.id)
    companyName.value = details.name
    percent.value = details.bank_credit_percent
    hasInvoice.value = !!details.invoice
    tax.value ||= details.invoice?.tax_id ?? ''
    title.value ||= details.invoice?.title ?? ''
    email.value ||= details.invoice?.email ?? props.user.email
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failed'))
    email.value ||= props.user.email
  }
})
watch([paid, percent], ([amount, rate], [previous]) => {
  if (!amount || amount <= 0) credit.value = undefined
  else if (rate && (!credit.value || previous !== amount)) credit.value = bankCredit(amount, rate)
})

async function register() {
  if (busy.value || registered.value || !paid.value || !credit.value) return
  busy.value = true
  issue.value = ''
  try {
    const order = await invoices.register({
      company_id: props.user.id,
      paid: paid.value, credit: credit.value, title: title.value, tax_id: tax.value, email: email.value,
    }, requestId)
    app.showSuccess(t('enterprise.bankRegistered', { id: order.id }))
    emit('saved')
  } catch (error) {
    registered.value = (error as { reason?: string })?.reason === 'ENTERPRISE_BANK_RETRY'
    if (registered.value) emit('registered')
    issue.value = errorText(error, t('enterprise.failed'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <form class="space-y-4" @submit.prevent="register">
    <div class="break-words rounded-xl bg-gray-50 p-3 dark:bg-dark-700">
      <p class="enterprise-name font-medium">{{ companyName }}</p>
      <p class="text-sm">{{ user.email }} · #{{ user.id }}</p>
    </div>
    <p class="text-sm text-gray-600 dark:text-dark-300">{{ t('enterprise.bankReceiptHint') }}</p>
    <p v-if="percent" class="text-sm">{{ t('enterprise.bankCreditPercent') }} {{ percent }}%</p>
    <fieldset :disabled="busy || registered" class="grid gap-3 sm:grid-cols-2">
      <label>{{ t('enterprise.payment') }}<input v-model.number="paid" class="input mt-1" required type="number" min="0.01" step="0.01" /></label>
      <label>{{ t('enterprise.credit') }}<input v-model.number="credit" class="input mt-1" required type="number" min="0.01" step="0.01" :max="paid" /></label>
      <p class="sm:col-span-2 text-sm text-gray-600 dark:text-dark-300">{{ t(hasInvoice ? 'enterprise.previousInvoiceHint' : 'enterprise.firstInvoiceHint') }}</p>
      <label class="sm:col-span-2">{{ t('enterprise.title') }}<input v-model.trim="title" class="input mt-1" required /></label>
      <label>{{ t('enterprise.tax') }}<input v-model.trim="tax" class="input mt-1" required /></label>
      <label>{{ t('enterprise.invoiceEmail') }}<input v-model.trim="email" class="input mt-1" required type="email" /></label>
    </fieldset>
    <p class="ent-sub">{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</p>
    <p v-if="paid && paid > 0" class="text-sm font-medium">{{ t('enterprise.invoiceAmount') }} ¥{{ Number(paid).toFixed(2) }} · {{ t('enterprise.fee') }} ¥0.00</p>
    <p v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ issue }}</p>
    <UButton type="submit" :loading="busy" :disabled="registered" :label="t('enterprise.registerBank')" block />
  </form>
</template>
