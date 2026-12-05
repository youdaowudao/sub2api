<template>
  <div class="mt-1 space-y-1 text-xs whitespace-normal break-words" data-testid="video-billing-check">
    <span class="badge" :class="check.state === 'alert' ? 'badge-warning' : 'badge-info'">{{ label(check.state) }}</span>
    <p v-for="flag in check.flags" :key="flag" :class="redFlags.includes(flag) ? 'text-red-600 font-medium' : flag === 'free_group_cost' ? 'text-gray-500' : 'text-amber-700 dark:text-amber-400'">{{ flagLabel(flag) }}</p>
    <details v-if="check.settlement || check.review" class="space-y-2">
      <summary class="cursor-pointer text-primary-600">{{ t('admin.videoTasks.net.details') }}</summary>
      <div v-for="section in sections" :key="section.key" class="mt-2 space-y-1 border-t border-gray-200 pt-1 dark:border-dark-700">
        <p class="font-medium">{{ t('admin.videoTasks.net.' + section.key) }}</p>
        <p v-if="section.entry.checked_at">{{ formatDateTime(section.entry.checked_at) }}</p>
        <p v-if="section.entry.basis">{{ t('admin.videoTasks.net.basis') }}: {{ translated('admin.videoTasks.net.bases.', section.entry.basis) }}</p>
        <p v-if="section.entry.reference_seconds != null">{{ t('admin.videoTasks.net.referenceSeconds') }}: {{ section.entry.reference_seconds }} s</p>
        <p v-if="section.entry.fixed_estimate != null">{{ t('admin.videoTasks.net.sources.fixed_estimate') }}: ${{ section.entry.fixed_estimate }}</p>
        <p v-for="key in amountFields" :key="key" class="break-all">{{ t('admin.videoTasks.net.amounts.' + key) }}: {{ amount(section.entry, key) }}</p>
        <p>{{ t('admin.videoTasks.net.costSource') }}: {{ translated('admin.videoTasks.net.sources.', section.entry.cost_source) }}</p>
        <p v-if="section.key === 'settlement'">{{ t('admin.videoTasks.net.statsSource') }}: {{ translated('admin.videoTasks.net.sources.', section.entry.stats_cost_source) }}</p>
        <p v-if="section.entry.reason">{{ t('admin.videoTasks.net.reason') }}: {{ translated('admin.videoTasks.chargeReasons.', section.entry.reason) }}</p>
        <p v-if="section.entry.upstream_version" class="break-all">{{ t('admin.videoTasks.net.version') }}: {{ section.entry.upstream_version }}</p>
        <p v-if="section.entry.quota != null">{{ t('admin.videoTasks.net.quota') }}: {{ section.entry.quota }}</p>
        <p v-if="section.entry.expected_qpu">{{ t('admin.videoTasks.net.qpu') }}: {{ section.entry.expected_qpu }} / {{ section.entry.observed_qpu || '—' }}</p>
        <p v-if="section.entry.unit_factor">{{ t('admin.videoTasks.net.unitFactor') }}: {{ section.entry.unit_factor }}</p>
        <p v-if="section.entry.coverage != null">{{ t('admin.videoTasks.net.coverage') }}: {{ section.entry.coverage }} · {{ section.entry.shape || '—' }} · {{ section.entry.adjustment_count ?? '—' }}</p>
        <p v-if="section.entry.candidate_total">{{ t('admin.videoTasks.net.candidate') }}: {{ section.entry.candidate_total }}</p>
      </div>
      <p v-if="check.review?.last_verified_reference">{{ t('admin.videoTasks.net.lastVerifiedReference') }}: {{ check.review.last_verified_reference.reference_seconds }}s · {{ formatDateTime(check.review.last_verified_reference.checked_at) }}</p>
    </details>
    <button v-if="check.can_review" type="button" class="btn btn-secondary max-w-full whitespace-normal break-words px-2 py-1 text-xs" data-testid="video-net-check" :disabled="checking" @click="$emit('check')">{{ t(checking ? 'admin.videoTasks.chargeChecking' : 'admin.videoTasks.net.check') }}</button>
    <p v-if="message" role="status">{{ message }}</p>
  </div>
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { VideoBillingCheck, VideoBillingCheckEntry } from '@/api/admin/videoTasks'
import { formatDateTime } from '@/utils/format'
const props = defineProps<{ check: VideoBillingCheck; checking: boolean; message?: string }>()
defineEmits<{ check: [] }>()
const { t, te } = useI18n()
const translated = (prefix: string, value: string) => te(prefix + value) ? t(prefix + value) : t('admin.videoTasks.net.unknown')
const label = (value: string) => translated('admin.videoTasks.net.states.', value)
const flagLabel = (value: string) => translated('admin.videoTasks.net.flags.', value)
const redFlags = ['loss','failed_provider_charge','over_budget','invalid_snapshot','configuration_invalid_critical','changed_after_settlement','changed_since_check']
const amountFields = ['estimated_at_quantity','maximum_estimate','net_cost','cost_difference','actual_profit','estimated_profit','stats_cost'] as const
const amount = (entry: VideoBillingCheckEntry, key: typeof amountFields[number]) => entry[key] == null ? '—' : entry.micro?.[key] ? (entry.micro[key] === '-' ? '−' : '+') + '<0.00000001' : '$' + entry[key]
const sections = computed(() => {
  const result: Array<{key: string; entry: VideoBillingCheckEntry}> = []
  if (props.check.settlement) result.push({ key: 'settlement', entry: props.check.settlement })
  if (props.check.review?.last_attempt) result.push({ key: 'lastAttempt', entry: props.check.review.last_attempt })
  if (props.check.review?.last_success) result.push({ key: 'lastSuccess', entry: props.check.review.last_success })
  return result
})
</script>
