<template>
  <section class="card space-y-4 p-5">
    <form v-if="mode === 'customers'" class="flex gap-3" @submit.prevent="refresh">
      <input v-model="search" type="search" class="input" :placeholder="t('partner.admin.account')" />
      <button type="submit" class="btn btn-primary">{{ t('common.search') }}</button>
    </form>
    <p v-if="error" role="alert" class="text-sm text-red-600">{{ error }}</p>
    <div v-else-if="loading">{{ t('common.loading') }}</div>
    <div v-else-if="!rows.length" class="py-6 text-center text-gray-500">{{ t('partner.admin.noRows') }}</div>
    <ul v-else class="divide-y divide-gray-200 dark:divide-dark-600">
      <li v-for="row in rows" :key="row.id" class="space-y-2 py-4">
        <template v-if="'email' in row">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <p class="break-words font-medium">#{{ row.id }} · {{ row.email }}</p>
            <RouterLink class="btn btn-sm btn-secondary mr-auto" :to="customerPath(row.id, adminSiteId)">
              {{ t('partner.books.title') }}
            </RouterLink>
            <button v-if="!adminSiteId" type="button" class="btn btn-sm btn-primary" :disabled="busy" @click="editing = row">
              {{ t('partner.transfer.manage') }}
            </button>
            <button type="button" class="btn btn-sm btn-secondary" :disabled="busy" @click="update(row)">
              {{ t(row.status === 'active' ? 'partner.admin.disabled' : 'partner.admin.activated') }}
            </button>
          </div>
          <p class="text-sm">{{ row.username }} · {{ t('partner.admin.amount') }} {{ row.balance }} · {{ row.status }}</p>
          <p v-if="row.reason" class="break-all text-sm">{{ t('partner.admin.reason') }} · {{ row.reason }}</p>
        </template>
        <template v-else>
          <div class="flex flex-wrap items-center justify-between gap-2">
            <strong>{{ te('partner.actions.' + row.action) ? t('partner.actions.' + row.action) : row.action }}</strong>
            <time class="text-sm text-gray-500">{{ new Date(row.created_at).toLocaleString() }}</time>
          </div>
          <p class="text-sm text-gray-500">{{ t('partner.admin.actor') }} #{{ row.actor_id }} · {{ row.ip }}</p>
          <p v-if="row.reason" class="break-words">{{ row.reason }}</p>
          <details v-if="row.before || row.after" class="text-sm">
            <summary class="cursor-pointer">{{ t('partner.admin.action') }}</summary>
            <div class="grid gap-2 pt-2 sm:grid-cols-2">
              <div v-for="key in sides" :key="key" class="min-w-0">
                <strong>{{ t('partner.admin.' + key) }}</strong>
                <pre class="mt-1 whitespace-pre-wrap break-all">{{ JSON.stringify(row[key], null, 2) }}</pre>
              </div>
            </div>
          </details>
        </template>
      </li>
    </ul>
    <div class="flex flex-wrap items-center justify-end gap-3">
      <span>{{ page }} / {{ pages }}</span>
      <button class="btn btn-sm btn-secondary" :disabled="loading || page <= 1" @click="load(page - 1)">{{ t('partner.admin.first') }}</button>
      <button class="btn btn-sm btn-secondary" :disabled="loading || page >= pages" @click="load(page + 1)">{{ t('partner.admin.last') }}</button>
    </div>
    <PartnerCustomerFunds :paused="paused" v-if="editing && !adminSiteId" :customer="editing" @close="editing = null" @settled="complete" />
  </section>
</template>

<script setup lang="ts">
import { customerPath } from '@/features/partner/customerRecords'
import PartnerCustomerFunds from './PartnerCustomerFunds.vue'
import { ref, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { partnerList, setPartnerCustomerState, type PartnerEvent, type PartnerCustomer } from '@/api/partner'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ mode: 'customers' | 'events'; adminSiteId?: number; paused?: boolean }>()
const { t, te } = useI18n()
const app = useAppStore()
const editing = ref<PartnerCustomer | null>(null)
const emit = defineEmits<{ balance: [value: number] }>()
async function complete(balance: number) {
  editing.value = null
  emit('balance', balance)
  await load(page.value)
}
const sides = ['before', 'after'] as const
const rows = ref<(PartnerCustomer | PartnerEvent)[]>([])
const page = ref(1)
const pages = ref(1)
const error = ref('')
const busy = ref(false)
const loading = ref(false)
const search = ref('')
const term = ref('')
let requestID = 0

function refresh() {
  term.value = search.value.trim()
  void load(1)
}

async function load(target: number) {
  const id = ++requestID
  loading.value = true
  error.value = ''
  try {
    const data = await partnerList(props.mode, target, term.value, props.adminSiteId)
    if (id !== requestID) return
    rows.value = data.items
    page.value = target
    pages.value = data.pages
  } catch (err) {
    if (id === requestID) error.value = extractApiErrorMessage(err, t('partner.loadFailed'))
  } finally {
    if (id === requestID) loading.value = false
  }
}

async function update(customer: PartnerCustomer) {
  const active = customer.status !== 'active'
  const reason = window.prompt(t('partner.admin.reason') + ' · ' + customer.email)
  if (reason === null) return
  busy.value = true
  try {
    await setPartnerCustomerState(customer, active, reason, props.adminSiteId)
    customer.status = active ? 'active' : 'disabled'
    customer.reason = active ? '' : reason.trim()
  } catch (err) {
    app.showError(extractApiErrorMessage(err, t('common.saveFailed')))
  } finally {
    busy.value = false
  }
}
onMounted(() => load(1))
</script>
