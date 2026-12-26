<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import UButton from './ui/UButton.vue'

const { t } = useI18n()
const finance = [
  { title: 'transactions', fields: ['topup', 'redeem', 'ledger'] },
  { title: 'invoice', fields: ['source', 'title', 'tax', 'fee', 'review', 'invoiceHistory'] },
  { title: 'transfer', fields: ['payment', 'credit', 'reference'] },
]
</script>

<template>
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
