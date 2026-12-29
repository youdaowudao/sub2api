<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { useClipboard } from '@/composables/useClipboard'
import { formatDateTimeToMinute } from '@/utils/format'
import { batchFees, invoiceFee, invoiceSummary, type Invoice } from './invoice'
import { formatQuotaAmount as money } from './quota'
import UButton from './ui/UButton.vue'
import UBadge from './ui/UBadge.vue'
import UAlert from './ui/UAlert.vue'

const props = defineProps<{ item: Invoice; admin?: boolean }>()
const summary = computed(() => invoiceSummary(props.item))
const byBatch = computed(() => batchFees(props.item))
const baseFee = computed(() => invoiceFee(Number(props.item.amount), { fee_percent: props.item.fee_percent, multiplier: '1' }))
const { t } = useI18n()
const { copyToClipboard } = useClipboard()
const statusColor = { pending: 'warning', issued: 'success', rejected: 'error', partial: 'warning', partialRejected: 'warning', cancelled: 'neutral' } as const
</script>

<template>
      <section class="space-y-3 rounded-xl border border-gray-200 p-3.5 text-sm sm:p-4 dark:border-dark-600">
        <div class="flex flex-wrap items-start justify-between gap-2">
          <div class="min-w-0 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <UBadge :color="statusColor[summary.status]" :label="t('enterprise.invoiceStatus.' + summary.status)" />
              <span class="ent-sub">{{ t('enterprise.applicationId') }} #{{ item.id }}</span>
              <span v-if="admin" class="enterprise-name font-medium">{{ item.company }}</span>
              <slot v-if="admin && !summary.partial" name="undo" />
            </div>
            <p class="ent-sub tabular-nums">{{ formatDateTimeToMinute(item.created_at) }}</p>
            <p v-if="admin && item.applicant" class="ent-sub break-all">{{ t('enterprise.applicant') }} {{ item.applicant }}</p>
          </div>
        </div>
        <div class="grid gap-2 rounded-xl bg-gray-50 p-3 tabular-nums sm:grid-cols-2 dark:bg-dark-700">
          <div>
            <p class="font-semibold">{{ t('enterprise.invoiceAmount') }} {{ money(Number(item.amount)) }}</p>
            <p v-if="summary.partial && summary.remaining.length" class="ent-sub">{{ t('enterprise.issuedSummary', { count: summary.issued, amount: money(summary.issuedAmount) }) }}
              <template v-if="summary.remaining.length"> · {{ t(item.status === 'pending' ? 'enterprise.pendingSummary' : 'enterprise.rejectedSummary',
                { count: summary.remaining.length, amount: money(summary.left) }) }}</template>
            </p>
          </div>
          <div>
            <p class="font-semibold" :class="item.source === 'bank' ? 'text-gray-600 dark:text-gray-300' : item.status === 'rejected' ? 'text-blue-700 dark:text-blue-300' : 'text-emerald-700 dark:text-emerald-300'">
              {{ t(item.source === 'bank' ? 'enterprise.feeFree' : item.status === 'rejected' ? 'enterprise.returnedFee' :
                summary.status === 'partialRejected' ? 'enterprise.netFee' : 'enterprise.chargedFee',
                { amount: money(summary.retained), refunded: money(summary.refunded), rate: item.fee_percent }) }}
            </p>
            <p v-if="item.source === 'order' && summary.partial && item.status === 'pending'" class="text-sm">
              {{ t('enterprise.feeProgress', { amount: money(summary.issuedFee), left: money(summary.refundable) }) }}
            </p>
            <p v-if="item.source !== 'bank' && item.status === 'pending'" class="ent-sub">{{ t('enterprise.noMoreFee') }}</p>
            <p v-if="item.source !== 'bank' && Number(item.fee) !== baseFee" class="ent-sub">{{ t('enterprise.baseFee', { amount: money(baseFee) }) }}</p>
            <p v-if="item.source === 'redeem'" class="text-amber-700 dark:text-amber-300">{{ t('enterprise.redeemProof') }}</p>
            <p v-if="item.source === 'bank'" class="ent-sub">{{ t('enterprise.bankInvoiceNote') }}</p>
            <p v-if="item.source !== 'bank' && (summary.status === 'partialRejected' || item.status === 'rejected')" class="ent-sub">
              {{ t('enterprise.originalFee', { amount: money(Number(item.fee)), rate: item.fee_percent }) }}
              <span v-if="item.progress?.reviewed_at"> · {{ formatDateTimeToMinute(item.progress.reviewed_at) }}</span>
            </p>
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
        <div v-if="summary.partial" class="space-y-2">
          <div v-for="(batch, index) in item.progress?.batches" :key="batch.id ?? index" class="flex flex-wrap items-center gap-2 rounded-lg bg-gray-50 p-3 dark:bg-dark-700">
            <b>{{ t('enterprise.batchLabel', { index: index + 1 }) }} · {{ money(Number(batch.amount)) }}</b>
            <span v-if="item.source === 'order'" class="font-medium">{{ t('enterprise.batchFee', { amount: money(byBatch[index]) }) }}</span>
            <span class="ent-sub">{{ formatDateTimeToMinute(batch.time) }}</span>
            <span class="break-words font-mono">#{{ batch.ids.join(', #') }}</span>
            <span v-if="batch.number" class="break-all font-mono">{{ batch.number }}</span>
            <span v-else class="ent-sub">{{ t('enterprise.emptyNumber') }}</span>
            <UButton v-if="batch.number" size="xs" variant="ghost" color="neutral" icon="copy" :aria-label="t('common.copy') + ' ' + t('enterprise.invoiceNumber')" @click="copyToClipboard(batch.number)" />
            <slot v-if="admin && index === item.progress!.batches.length - 1" name="undo" />
          </div>
          <p v-if="summary.remaining.length" class="break-words">{{ t(item.status === 'pending' ? 'enterprise.invoiceStatus.pending' : 'enterprise.releasedOrders') }} · #{{ summary.remaining.join(', #') }}</p>
        </div>
        <UAlert v-if="item.note && !item.progress?.cancelled" color="error" :title="t('enterprise.rejectReason')" :description="item.note" />
        <p v-if="item.progress?.cancelled" class="ent-sub">{{ t('enterprise.undoReleased') }}</p>
        <UAlert v-if="admin && item.has_deductions" color="warning" :description="t('enterprise.checkDeductions')" />
        <div v-if="item.number" class="flex items-center gap-2 rounded-lg bg-gray-50 px-3 py-2 dark:bg-dark-700">
          <span class="ent-sub shrink-0">{{ t('enterprise.invoiceNumber') }}</span>
          <span class="break-all font-mono font-medium">{{ item.number }}</span>
          <UButton size="xs" variant="ghost" color="neutral" icon="copy" :aria-label="t('common.copy') + ' ' + t('enterprise.invoiceNumber')" @click="copyToClipboard(item.number)" />
        </div>
      </section>
</template>
