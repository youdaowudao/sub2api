<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import type { AdminUser } from '@/types'
import { enterprise, errorText } from './api'
import { bankCredit, invoiceItem, invoices, type InvoiceProfile } from './invoice'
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
const profiles = ref<InvoiceProfile[]>([])
const selected = ref(0)
const profile = computed(() => profiles.value.find(item => item.id === selected.value))
const mode = ref<'unissued' | 'pending' | 'issued'>('unissued')
const number = ref('')
const ready = computed(() => mode.value === 'unissued' || !!profile.value)
const issue = ref('')
const percent = ref<number>()
const companyName = ref(props.user.enterprise_name)
const registered = ref(false)

onMounted(async () => {
  try {
    const details = await enterprise.adminControls(props.user.id)
    companyName.value = details.name
    percent.value = details.bank_credit_percent
    profiles.value = details.profiles ?? []
    selected.value = profiles.value[0]?.id ?? 0
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failed'))
  }
})
watch([paid, percent], ([amount, rate], [previous]) => {
  if (!amount || amount <= 0) credit.value = undefined
  else if (rate && (!credit.value || previous !== amount)) credit.value = bankCredit(amount, rate)
})

async function register() {
  if (busy.value || registered.value || !paid.value || !credit.value || !ready.value) return
  busy.value = true
  issue.value = ''
  try {
    const order = await invoices.register({
      company_id: props.user.id,
      paid: paid.value, credit: credit.value,
      ...(mode.value !== 'unissued' && profile.value ? {
        invoice_status: mode.value, profile_id: profile.value.id, revision: profile.value.revision,
        ...(mode.value === 'issued' ? { number: number.value.trim() } : {}),
      } : {}),
    }, requestId)
    const message = t('enterprise.bankRegistered', { id: order.id }) + ' ' + t('enterprise.invoiceStatus.' + order.invoice_status) +
      (order.number ? ' · ' + t('enterprise.invoiceNumber') + ' ' + order.number : '')
    if (order.warning || order.invoice_status !== mode.value || (mode.value === 'issued' && number.value.trim() && order.number !== number.value.trim())) {
      registered.value = true
      issue.value = message + '。' + (order.warning || t('enterprise.bankReview'))
      emit('registered')
      return
    }
    app.showSuccess(message)
    emit('saved')
  } catch (error) {
    registered.value = (error as { reason?: string })?.reason === 'ENTERPRISE_BANK_RETRY'
    emit('registered')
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
      <div class="sm:col-span-2 space-y-2 border-t pt-3 dark:border-dark-600">
        <p v-if="paid && paid > 0 && credit && credit > 0" class="text-sm font-medium">
          {{ t('enterprise.bankAmounts', { paid: Number(paid).toFixed(2), credit: Number(credit).toFixed(2) }) }} · {{ t('enterprise.feeFree') }}
        </p>
        <div class="flex flex-wrap gap-3 text-sm">
          <label class="flex items-center gap-1.5"><input v-model="mode" type="radio" value="unissued" />{{ t('enterprise.deferInvoice') }}</label>
          <label class="flex items-center gap-1.5"><input v-model="mode" type="radio" value="pending" />{{ t('enterprise.queueInvoice') }}</label>
          <label class="flex items-center gap-1.5"><input v-model="mode" type="radio" value="issued" />{{ t('enterprise.directInvoice') }}</label>
        </div>
        <template v-if="mode !== 'unissued'">
          <p v-if="!profile" class="text-sm text-amber-700 dark:text-amber-300">{{ t('enterprise.bankNoProfile') }}</p>
          <template v-else>
            <label class="block">{{ t('enterprise.title') }}
              <select v-model="selected" class="input mt-1">
                <option v-for="item in profiles" :key="item.id" :value="item.id">{{ item.title }}</option>
              </select>
            </label>
            <p class="break-all text-sm">{{ t('enterprise.tax') }} {{ profile.tax_id }}</p>
            <p class="break-all text-sm">{{ t('enterprise.invoiceEmail') }} {{ profile.email }}</p>
            <label v-if="mode === 'issued'" class="block">{{ t('enterprise.invoiceNumberOptional') }}<input v-model.trim="number" class="input mt-1" @keydown.enter.prevent /></label>
            <p class="ent-sub">{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</p>
            <p v-if="paid && paid > 0" class="text-sm font-medium">{{ t('enterprise.invoiceAmount') }} ¥{{ Number(paid).toFixed(2) }}</p>
          </template>
        </template>
      </div>
    </fieldset>
    <p v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ issue }}</p>
    <UButton type="submit" :loading="busy" :disabled="registered || !ready" :label="t('enterprise.registerBank')" block />
  </form>
</template>
