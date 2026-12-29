<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatPaymentAmount } from '@/components/payment/currency'
import { useClipboard } from '@/composables/useClipboard'
import type { EnterpriseBillingRates } from '@/types/payment'
import UButton from './ui/UButton.vue'

const props = defineProps<{
  rates: EnterpriseBillingRates
  multiplier: number
  canApply: boolean
  contact?: string
}>()
const { t, locale } = useI18n()
const { copyToClipboard } = useClipboard()
const format = (amount: number) => formatPaymentAmount(amount, 'CNY', locale.value)
const example = computed(() => {
  const credit = 10000
  const paidCents = Math.round(credit * 10000 / props.rates.bank_credit_percent)
  return {
    credit: format(credit),
    paid: format(paidCents / 100),
    extra: format((paidCents - credit * 100) / 100),
  }
})
</script>

<template>
  <section class="card space-y-4 p-5 sm:p-6">
    <h2 class="text-lg font-semibold text-gray-900 dark:text-white">{{ t('enterprise.transfer') }}</h2>
    <p class="text-sm leading-6 text-gray-600 dark:text-dark-200">
      {{ t('enterprise.bankTransferNote', { rate: rates.bank_credit_percent }) }}
    </p>
    <div class="space-y-2 rounded-xl bg-gray-50 p-4 text-sm leading-6 dark:bg-dark-700/60">
      <p class="font-medium text-gray-900 dark:text-white">
        {{ t('enterprise.bankTransferExample', example) }}
      </p>
      <p v-if="rates.bank_credit_percent < 100" class="text-gray-600 dark:text-dark-200">
        {{ t('enterprise.bankTransferExtra', example) }}
      </p>
    </div>
    <p class="text-sm leading-6">{{ t('enterprise.bankTransferContact') }}</p>
    <div v-if="contact" class="flex flex-wrap items-center gap-3">
      <span class="min-w-0 whitespace-pre-line break-words">{{ contact }}</span>
      <UButton size="sm" color="neutral" :label="t('common.copy')" @click="copyToClipboard(contact)" />
    </div>
    <p v-else class="text-sm">{{ t('enterprise.contactSiteAdmin') }}</p>
  </section>
  <section class="card space-y-3 p-5 sm:p-6">
    <h2 class="font-semibold text-gray-900 dark:text-white">{{ t('enterprise.personalInvoice') }}</h2>
    <p class="text-sm leading-6 text-gray-600 dark:text-dark-200">
      {{ t('enterprise.personalInvoiceNote', { rate: rates.invoice_fee_percent }) }}
    </p>
    <p v-if="multiplier !== 1" class="text-sm">{{ t('enterprise.invoiceConversion', { multiplier }) }}</p>
    <UButton v-if="canApply" :to="{ path: '/enterprise', query: { tab: 'finance', invoice: 'apply' } }"
      :label="t('enterprise.applyInvoice')" />
  </section>
</template>
