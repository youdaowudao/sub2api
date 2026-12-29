<template>
  <AppLayout>
    <div class="mx-auto max-w-screen-xl space-y-4">
      <header class="flex flex-wrap items-start justify-between gap-3">
        <div class="min-w-0">
          <p class="text-sm text-gray-500">{{ tr('title') }} · {{ t('partner.admin.customer') }} #{{ route.params.customerId }}</p>
          <h1 class="break-all text-xl font-semibold">{{ page?.customer.email || tr('title') }}</h1>
          <p v-if="page" class="mt-1 flex flex-wrap gap-x-4 gap-y-1 text-sm">
            <span>{{ t('tickets.siteNumber') }} #{{ page.customer.site_id }}</span>
            <span>{{ t('partner.admin.amount') }} ¥{{ page.customer.balance }}</span>
            <span>{{ t('common.status') }} · {{ state(page.customer.status) }}</span>
          </p>
        </div>
        <div class="flex flex-wrap gap-2">
          <button type="button" class="btn btn-secondary" :disabled="!page" @click="copyLink">
            {{ tr('copy') }}
          </button>
          <button type="button" class="btn btn-secondary" :disabled="!page?.items.length" @click="download">
            {{ tr('download') }}
          </button>
        </div>
      </header>

      <section class="card min-w-0 space-y-4 p-4">
        <nav class="flex flex-wrap gap-2" :aria-label="tr('title')">
          <RouterLink v-for="tab in sections" :key="tab" :to="destination(tab)"
            class="btn btn-sm" :aria-current="book === tab ? 'page' : undefined"
            :class="book === tab ? 'btn-primary' : 'btn-secondary'">{{ tr(tab) }}</RouterLink>
        </nav>
        <div v-if="pinned" class="flex flex-wrap items-center gap-3 text-sm">
          <span class="badge badge-primary">{{ tr(byOrder ? 'order_id' : book) }} #{{ pinned }}</span>
          <RouterLink class="text-primary-600 hover:underline" :to="destination(book)">{{ tr('clear') }}</RouterLink>
        </div>
        <p v-if="error" class="text-sm text-red-600" role="alert">
          {{ error }}
          <button class="btn btn-secondary" type="button" @click="load">{{ t('partner.refresh') }}</button>
        </p>
        <p v-else-if="!page" class="py-8 text-center text-sm" role="status">{{ t('common.loading') }}</p>
        <p v-else-if="!page.items.length" class="py-8 text-center text-sm text-gray-500">
          {{ pinned ? tr('missing') : t('partner.admin.noRows') }}
        </p>
        <template v-else>
          <p v-if="book === 'orders' || book === 'balance'" class="text-xs text-gray-500">{{ tr(book + 'Hint') }}</p>
          <div class="overflow-x-auto">
            <AdminColumnTable :layout-key="auth.isAdmin ? 'partner-customer-' + book : undefined" class="w-full text-left text-sm tabular-nums">
              <thead>
                <tr>
                  <th v-for="label in columns" :key="label" :data-column-key="label" scope="col" class="whitespace-nowrap py-2 pr-5 font-medium text-gray-500">
                    {{ tr(label === 'balance' ? 'after' : label) }}
                  </th>
                </tr>
              </thead>
              <tbody>
                <tr v-for="item in page.items" :key="item.kind + ':' + item.id" class="border-t dark:border-dark-700">
                  <td v-for="name in columns" :key="name" class="min-w-16 py-3 pr-5 align-top" :class="name === 'model' || name === 'request_id' ? 'min-w-44 break-all' : 'whitespace-nowrap'">
                    <RouterLink v-if="name === 'order_id' && item.order_id" class="text-primary-600 hover:underline"
                      :to="destination('orders', { record: item.order_id })">#{{ item.order_id }}</RouterLink>
                    <RouterLink v-else-if="name === 'key_id' && item.key_id" class="text-primary-600 hover:underline"
                      :to="destination('keys', { record: item.key_id })">#{{ item.key_id }}</RouterLink>
                    <template v-else>{{ cell(item, name) }}</template>
                    <RouterLink v-if="name === 'id' && book === 'orders'" class="mt-1 block text-xs text-primary-600 hover:underline"
                      :to="destination('balance', { order: item.id })">{{ tr('movements') }}</RouterLink>
                  </td>
                </tr>
              </tbody>
            </AdminColumnTable>
          </div>
        </template>
        <footer v-if="pageNumber > 1 || page?.more" class="flex justify-end gap-3 text-sm">
          <RouterLink v-if="pageNumber > 1" class="btn btn-secondary" :to="turn(-1)">{{ t('partner.admin.first') }}</RouterLink>
          <span class="self-center">{{ pageNumber }}</span>
          <RouterLink v-if="page?.more" class="btn btn-secondary" :to="turn(1)">{{ t('partner.admin.last') }}</RouterLink>
        </footer>
      </section>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRoute } from 'vue-router'
import AppLayout from '@/components/layout/AppLayout.vue'
import { useAuthStore } from '@/stores/auth'
import { useClipboard } from '@/composables/useClipboard'
import { getAuthToken } from '@/api/auth'
import { normalizePaymentCurrency } from '@/components/payment/currency'
import { captureCanvasIdentity } from '@/features/canvas/session'
import { readCustomerRecords, type CustomerBook, type CustomerPage, type CustomerRecord } from '@/api/partner'
import { csvForRecords, recordColumns } from '@/features/partner/customerRecords'
import { formatDateTime } from '@/utils/format'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t, te } = useI18n()
const tr = (key: string) => t('partner.books.' + key)
const { copyToClipboard } = useClipboard()
const route = useRoute()
const auth = useAuthStore()
const sections = Object.keys(recordColumns) as CustomerBook[]
const book = computed(() => sections.find(key => key === route.query.book) || 'usage')
const columns = computed(() => ['at', 'id', ...recordColumns[book.value]] as const)
const byOrder = computed(() => route.query.order !== undefined)
const pinned = computed(() => route.query.record ?? route.query.order)
const pageNumber = computed(() => Number(route.query.page ?? 1))
const fullURL = computed(() => {
  const url = new URL(window.location.origin)
  url.pathname = route.path
  url.searchParams.set('book', book.value)
  if (pinned.value) url.searchParams.set(byOrder.value ? 'order' : 'record', String(pinned.value))
  if (pageNumber.value > 1) url.searchParams.set('page', String(pageNumber.value))
  return url.href
})
const page = ref<CustomerPage>()
const error = ref('')

function destination(tab: CustomerBook, filter = {}) {
  return { path: route.path, query: { book: tab, ...filter } }
}
function turn(step: number) {
  return { path: route.path, query: { ...route.query, page: pageNumber.value + step } }
}

function state(label: string) {
  if (te('partner.books.' + label)) return tr(label)
  const prefix = 'payment.status.' + label.toLowerCase()
  if (te(prefix)) return t(prefix)
  return label || '—'
}

type Column = typeof columns.value[number]
function cell(row: CustomerRecord, field: Column): string {
  switch (field) {
    case 'at': return formatDateTime(row.at)
    case 'category': return row.category ? t('usage.errors.categories.' + row.category) : '—'
    case 'status': return state(row.status || '')
    case 'kind':
      if (!row.kind) return '—'
      if (te('partner.books.' + row.kind)) return tr(row.kind)
      return te('partner.topUp.' + row.kind) ? t('partner.topUp.' + row.kind) : row.kind
    case 'balance': return row.balance ?? '—'
    case 'pay': return row.original ? normalizePaymentCurrency(row.currency) + ' ' + row.original : '—'
    case 'originalCost': return row.original ?? '—'
    case 'credit': case 'change': case 'cost': return row.amount ?? '—'
    case 'images': case 'input': case 'output': case 'cache_write': case 'cache_read': return String(row[field] ?? 0)
    default: return String(row[field] ?? '—')
  }
}

const profile = captureCanvasIdentity(auth)

function checkSession() {
  if (profile.isCurrent(getAuthToken())) return true
  serial++
  page.value = undefined
  error.value = t('auth.reloginRequired')
  return false
}

function copyLink() {
  if (checkSession() && page.value) void copyToClipboard(fullURL.value)
}

function download() {
  if (!checkSession() || !page.value) return
  const { customer, items } = page.value
  const data = [columns.value.map(col => tr(col === 'balance' ? 'after' : col)), ...items.map(row => columns.value.map(col => cell(row, col)))]
  const csv = new Blob([csvForRecords(data)], { type: 'text/csv;charset=utf-8' })
  const anchor = document.createElement('a')
  anchor.download = [customer.site_id, customer.id, book.value, pageNumber.value].join('-') + '.csv'
  anchor.href = URL.createObjectURL(csv)
  anchor.click()
  URL.revokeObjectURL(anchor.href)
}

let serial = 0
const positiveID = (v: unknown) => typeof v === 'string' && /^[1-9]\d*$/.test(v) && Number.isSafeInteger(Number(v))
async function load() {
  if (!checkSession()) return
  const attempt = ++serial
  error.value = ''
  page.value = undefined
  const { customerId, siteId } = route.params
  const mainAdmin = route.name === 'AdminPartnersCustomer'
  if (!positiveID(customerId) || (mainAdmin && !positiveID(siteId)) ||
    (route.query.book !== undefined && book.value !== route.query.book) ||
    (pinned.value !== undefined && !positiveID(pinned.value)) ||
    (route.query.record !== undefined && byOrder.value) ||
    (route.query.page !== undefined && !positiveID(route.query.page))) {
    error.value = tr('missing')
    return
  }
  const guard = () => attempt === serial && checkSession()
  const site = mainAdmin ? Number(siteId) : undefined
  try {
    const result = await readCustomerRecords(Number(customerId), book.value, {
      page: pageNumber.value,
      ...(pinned.value ? { [byOrder.value ? 'order' : 'record']: Number(pinned.value) } : {})
    }, site, { sessionGuard: profile.isCurrent })
    if (!guard()) return
    if (result.customer.id !== Number(customerId) || (site && result.customer.site_id !== site)) {
      error.value = tr('missing')
      return
    }
    page.value = result
  } catch (e) {
    if (guard()) error.value = extractApiErrorMessage(e, tr('missing'))
  }
}
watch([() => route.path, () => route.query], () => { void load() }, { immediate: true })
watch([() => auth.user?.id, () => auth.logoutVersion], checkSession, { flush: 'sync' })
onMounted(() => window.addEventListener('storage', checkSession))
onBeforeUnmount(() => {
  window.removeEventListener('storage', checkSession)
  serial++
})
</script>
