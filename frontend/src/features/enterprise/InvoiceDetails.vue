<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { useClipboard } from '@/composables/useClipboard'
import { formatDateTimeToMinute } from '@/utils/format'
import type { Invoice } from './invoice'
import { formatQuotaAmount as money } from './quota'
import UButton from './ui/UButton.vue'
import UBadge from './ui/UBadge.vue'
import UAlert from './ui/UAlert.vue'

defineProps<{ item: Invoice; admin?: boolean }>()
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const statusColor = { pending: 'warning', issued: 'success', rejected: 'error' } as const
</script>

<template>
      <section class="space-y-3 rounded-xl border border-gray-200 p-3.5 text-sm sm:p-4 dark:border-dark-600">
        <div class="flex flex-wrap items-start justify-between gap-2">
          <div class="min-w-0 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <UBadge :color="statusColor[item.status]" :label="t('enterprise.invoiceStatus.' + item.status)" />
              <span class="ent-sub">{{ t('enterprise.applicationId') }} #{{ item.id }}</span>
              <span v-if="admin" class="enterprise-name font-medium">{{ item.company }}</span>
            </div>
            <p class="ent-sub tabular-nums">{{ formatDateTimeToMinute(item.created_at) }}</p>
            <p v-if="admin && item.applicant" class="ent-sub break-all">{{ t('enterprise.applicant') }} {{ item.applicant }}</p>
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
      </section>
</template>
