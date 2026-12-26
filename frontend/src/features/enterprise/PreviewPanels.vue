<script setup lang="ts">
import { computed } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import UBadge from './ui/UBadge.vue'
import UButton from './ui/UButton.vue'

defineProps<{ section: string; period: string }>()
const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const finance = [
  { title: 'transactions', fields: ['topup', 'redeem', 'ledger'] },
  { title: 'invoice', fields: ['source', 'title', 'tax', 'fee', 'review', 'invoiceHistory'] },
  { title: 'transfer', fields: ['payment', 'credit', 'reference'] },
]
const usageColumns = ['time', 'person', 'model', 'usageAmount', 'cost']
const role = computed(() => ['owner', 'admin', 'member'].find(key => key === route.query.role))
</script>

<template>
  <section v-if="section === 'usage'" class="ent-card space-y-5">
    <div class="ent-heading">
      <h3>{{ t('enterprise.usage') }}</h3>
      <UBadge color="neutral" :label="t('enterprise.usagePending')" />
    </div>
    <div class="ent-filters">
      <select class="input" :value="period" :aria-label="t('enterprise.period')" @change="router.replace({ query: { ...route.query, period: ($event.target as HTMLSelectElement).value } })">
        <option v-for="item in ['today','week','month']" :key="item" :value="item">{{ t('enterprise.' + item) }}</option>
      </select>
      <select class="input" disabled :aria-label="t('enterprise.person')"><option>{{ t('enterprise.person') }} · {{ t(role ? 'enterprise.' + role : 'enterprise.all') }}</option></select>
      <input class="input" disabled :placeholder="t('enterprise.model')" :aria-label="t('enterprise.model')" />
    </div>
    <div class="overflow-auto">
      <table class="min-w-full text-left text-sm">
        <thead class="bg-gray-50 dark:bg-dark-700">
          <tr><th v-for="item in usageColumns" :key="item" class="whitespace-nowrap p-3 font-medium">{{ t('enterprise.' + item) }}</th></tr>
        </thead>
        <tbody><tr><td :colspan="usageColumns.length" class="ent-empty">{{ t('enterprise.usagePending') }}</td></tr></tbody>
      </table>
    </div>
    <div class="flex justify-end gap-2">
      <UButton color="neutral" variant="outline" disabled :label="t('pagination.previous')" />
      <UButton color="neutral" variant="outline" disabled :label="t('pagination.next')" />
    </div>
  </section>
  <template v-else>
    <section v-for="sectionData in finance" :key="sectionData.title" class="ent-card space-y-4">
      <div class="ent-heading">
        <h3>{{ t('enterprise.' + sectionData.title) }}</h3>
        <UButton color="neutral" disabled :label="t('enterprise.pending')" />
      </div>
      <p v-if="sectionData.title === 'invoice'" class="ent-sub">{{ t('enterprise.invoiceNote') }}</p>
      <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        <div v-for="field in sectionData.fields" :key="field" class="space-y-1 text-sm">
          <div class="ent-sub">{{ t('enterprise.' + field) }}</div>
          <div class="rounded-lg bg-gray-50 px-3 py-2 text-gray-400 dark:bg-dark-700">—</div>
        </div>
      </div>
    </section>
  </template>
</template>
