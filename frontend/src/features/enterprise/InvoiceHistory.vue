<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Pagination from '@/components/common/Pagination.vue'
import { errorText } from './api'
import { invoiceItem, invoices, type Invoice } from './invoice'
import InvoiceDetails from './InvoiceDetails.vue'
import UButton from './ui/UButton.vue'
import UAlert from './ui/UAlert.vue'

const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const items = ref<Invoice[]>([])
const page = ref(1)
const search = ref('')
const total = ref(0)
const issue = ref('')
const loading = ref(false)
async function load(next = 1) {
  if (loading.value) return
  issue.value = ''
  loading.value = true
  try {
    const data = await invoices.list(false, next, '', search.value)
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
</script>

<template>
  <BaseDialog :show="true" :title="t('enterprise.invoiceHistory')" width="wide" @close="emit('close')">
    <form class="mb-3 flex gap-2" @submit.prevent="load()">
      <input v-model.trim="search" type="search" class="input" :placeholder="t('enterprise.invoiceLookup')" :aria-label="t('enterprise.invoiceLookup')" />
      <UButton type="submit" :disabled="loading" :label="t('common.search')" />
    </form>
    <p v-if="loading" class="ent-empty" role="status">{{ t('enterprise.load') }}</p>
    <div v-else class="space-y-3">
      <p v-if="!items.length && !issue" class="ent-empty">{{ t('enterprise.noInvoices') }}</p>
      <UAlert v-if="issue" color="error" role="alert" :description="issue">
        <template #actions><UButton size="sm" color="neutral" :label="t('enterprise.retry')" @click="load()" /></template>
      </UAlert>
      <div v-if="items.length" class="ent-sub space-y-1">
        <p>{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</p>
        <p>{{ t('enterprise.invoiceDelivery') }}</p>
      </div>
      <InvoiceDetails v-for="item in items" :key="item.id" :item="item" />
      <Pagination v-if="total > 10" :page="page" :page-size="10" :total="total" :persist-page-size="false" :show-page-size-selector="false" @update:page="load" />
    </div>
  </BaseDialog>
</template>
