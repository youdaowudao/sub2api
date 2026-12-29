<script setup lang="ts">
import { computed, onMounted, ref, useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { formatDateTimeToMinute } from '@/utils/format'
import { canRechargeBalance } from '@/utils/balanceRecharge'
import { errorText } from './api'
import { invoices, invoiceFee, invoiceItem, type InvoicePreview, type InvoiceSource } from './invoice'
import { formatQuotaAmount as money } from './quota'
import UButton from './ui/UButton.vue'
import UBadge from './ui/UBadge.vue'
import UAlert from './ui/UAlert.vue'

const emit = defineEmits<{ close: []; submitted: [] }>()
const { t } = useI18n()
const app = useAppStore()
const formId = useId()
const preview = ref<InvoicePreview>()
const source = ref<InvoiceSource['source']>('order')
const filter = ref<InvoiceSource['source'] | ''>('')
const start = ref('')
const end = ref('')
const search = ref('')
const selectedProfile = ref(0)
const profile = computed(() => preview.value?.profiles.find(item => item.id === selectedProfile.value))
const ids = ref<number[]>([])
const selected = computed(() => new Set(ids.value))
const items = computed(() => preview.value?.items.filter(item => {
  const date = new Date(item.time)
  if (start.value && date < new Date(start.value + 'T00:00:00')) return false
  if (end.value && date > new Date(end.value + 'T23:59:59.999')) return false
  const keyword = search.value.trim().toLowerCase()
  const match = keyword.startsWith('#') ? item.source !== 'redeem' && '#' + item.id === keyword :
    !keyword || String(item.id).includes(keyword) || item.reference.toLowerCase().includes(keyword)
  return (!filter.value || item.source === filter.value) && match
}) ?? [])
const orders = computed(() => items.value.filter(item => item.source === 'order'))
const bankOrders = computed(() => items.value.filter(item => item.source === 'bank'))
function clearSelection() {
  ids.value = []
  paid.value = undefined
  reference.value = ''
  issue.value = ''
}
function select(item: InvoiceSource, checked: boolean) {
  if (checked) {
    if (ids.value.length && (source.value !== item.source || selected.value.has(item.id))) return
    source.value = item.source
    ids.value = [...ids.value, item.id]
  } else {
    ids.value = ids.value.filter(id => id !== item.id)
    if (!ids.value.length) clearSelection()
  }
}
function selectAll(kind: 'bank' | 'order' = 'order') {
  if (ids.value.length && source.value !== kind) return
  source.value = kind
  ids.value = items.value.filter(item => item.source === kind).map(item => item.id)
}
const reference = ref('')
const paid = ref<number>()
const busy = ref(false)
const issue = ref('')
const amount = computed(() => {
  if (source.value === 'redeem') return Number(paid.value) || 0
  return (preview.value?.items ?? []).reduce((sum, item) => item.source === source.value && selected.value.has(item.id) ? sum + Math.round(Number(item.amount) * 100) : sum, 0) / 100
})
const fee = computed(() => preview.value && source.value !== 'bank' ? invoiceFee(amount.value, preview.value) : 0)
const shortage = computed(() => source.value === 'bank' ? 0 : Math.max(0, Number((fee.value - Number(preview.value?.balance ?? 0)).toFixed(8))))
const canSubmit = computed(() => ids.value.length && amount.value > 0 && (source.value === 'bank' || fee.value > 0) && !shortage.value &&
  profile.value && (source.value !== 'redeem' || reference.value.trim()))

async function load() {
  issue.value = ''
  try {
    preview.value = await invoices.preview()
    if (!profile.value) selectedProfile.value = preview.value.profiles[0]?.id ?? 0
    const allowed = new Set(preview.value.items.filter(item => item.source === source.value).map(item => item.id))
    ids.value = ids.value.filter(id => allowed.has(id))
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failed'))
  }
}
onMounted(load)

async function submit() {
  if (busy.value || !preview.value || !canSubmit.value || !profile.value) return
  busy.value = true
  issue.value = ''
  try {
    await invoices.submit({
      source: source.value, ids: ids.value, purchase_ref: source.value === 'redeem' ? reference.value : '',
      profile_id: profile.value.id, revision: profile.value.revision, amount: amount.value,
      fee_percent: source.value === 'bank' ? '0' : preview.value.fee_percent, fee: fee.value,
    })
    app.showSuccess(t(source.value === 'bank' ? 'enterprise.bankSubmitted' : 'enterprise.invoiceSubmitted'))
    emit('submitted')
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failed'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseDialog :show="true" :title="t('enterprise.applyInvoice')" width="wide" @close="!busy && emit('close')">
    <p v-if="!preview && !issue" role="status">{{ t('enterprise.load') }}</p>
    <form v-if="preview" :id="formId" class="space-y-4" @submit.prevent="submit">
      <UAlert color="neutral" variant="soft">
        <template #description>
          <p>{{ t('enterprise.invoiceNote', { rate: preview.fee_percent }) }}</p>
          <p>{{ t('enterprise.bankInvoiceNote') }}</p>
          <p>{{ t('enterprise.invoiceItem') }} {{ invoiceItem }}</p>
          <p>{{ t('enterprise.invoiceDelivery') }}</p>
        </template>
      </UAlert>
      <fieldset class="space-y-3" :disabled="busy">
        <div class="flex items-center justify-between gap-2">
          <h3 class="font-semibold">{{ t('enterprise.title') }}</h3>
          <router-link class="ent-link" to="/enterprise?tab=settings&section=invoices">{{ t('enterprise.invoiceProfiles') }} →</router-link>
        </div>
        <div v-if="profile" class="space-y-2">
          <select v-model="selectedProfile" class="input min-h-10 py-0" :aria-label="t('enterprise.title')">
            <option v-for="entry in preview.profiles" :key="entry.id" :value="entry.id">{{ entry.title }}</option>
          </select>
          <div class="grid gap-2 text-sm sm:grid-cols-2">
            <p class="break-all"><span class="ent-sub">{{ t('enterprise.tax') }}</span> <span class="font-mono">{{ profile.tax_id }}</span></p>
            <p class="break-all"><span class="ent-sub">{{ t('enterprise.invoiceEmail') }}</span> {{ profile.email }}</p>
          </div>
        </div>
        <UAlert v-else color="warning" :description="t('enterprise.noProfiles')" />
        <div class="flex items-center justify-between gap-2">
          <h3 class="font-semibold">{{ t('enterprise.invoicePayments') }}</h3>
          <select v-model="filter" class="input min-h-10 w-auto max-w-[55%] py-0" :aria-label="t('enterprise.source')" @change="clearSelection">
            <option value="">{{ t('enterprise.all') }}</option>
            <option value="order">{{ t('enterprise.invoiceOrders') }}</option>
            <option value="bank">{{ t('enterprise.transfer') }}</option>
            <option value="redeem">{{ t('enterprise.invoiceCodes') }}</option>
          </select>
        </div>
        <input v-model.trim="search" class="input" :aria-label="t('enterprise.invoiceSearch')" :placeholder="t('enterprise.invoiceSearch')" @input="clearSelection" />
        <div class="grid grid-cols-2 gap-2">
          <label class="min-w-0 text-sm">{{ t('enterprise.startDate') }}<input v-model="start" type="date" class="input mt-1 min-w-0 px-2" @change="clearSelection" /></label>
          <label class="min-w-0 text-sm">{{ t('enterprise.endDate') }}<input v-model="end" type="date" class="input mt-1 min-w-0 px-2" @change="clearSelection" /></label>
        </div>
        <div class="flex flex-wrap items-center justify-between gap-2">
          <UBadge :color="ids.length ? 'primary' : 'neutral'" :label="t('enterprise.invoiceSelected', { count: ids.length })" />
          <div class="flex flex-wrap gap-1">
            <UButton v-if="orders.length" size="sm" variant="soft" :label="t('enterprise.selectOrders')" :disabled="!!ids.length && source !== 'order'" @click="selectAll()" />
            <UButton v-if="bankOrders.length" size="sm" variant="soft" :label="t('enterprise.selectBank')" :disabled="!!ids.length && source !== 'bank'" @click="selectAll('bank')" />
            <UButton size="sm" variant="ghost" color="neutral" :label="t('enterprise.clearSelection')" :disabled="!ids.length" @click="clearSelection" />
          </div>
        </div>
        <p v-if="ids.length && items.some(item => item.source !== source)" class="ent-sub">{{ t('enterprise.invoiceSeparate') }}</p>
        <div class="max-h-60 divide-y divide-gray-100 overflow-auto rounded-xl border border-gray-200 dark:divide-dark-700 dark:border-dark-600">
          <p v-if="!items.length" class="p-3 text-sm">{{ t('enterprise.noInvoiceSource') }}</p>
          <label v-for="item in items" :key="item.source + item.id" class="flex items-center gap-2 p-3 text-sm sm:gap-3"
            :class="{
              'cursor-not-allowed opacity-50': ids.length && item.source !== source,
              'cursor-pointer hover:bg-gray-50 dark:hover:bg-dark-700': !ids.length || item.source === source,
              'bg-primary-50 dark:bg-primary-900/20': item.source === source && selected.has(item.id),
            }">
            <input type="checkbox" :checked="item.source === source && selected.has(item.id)" :disabled="!!ids.length && item.source !== source"
              @change="select(item, ($event.target as HTMLInputElement).checked)" />
            <span class="min-w-0 flex-1 space-y-1">
              <span class="flex flex-wrap items-center gap-x-2">
                <span class="font-medium">{{ t('enterprise.invoiceSource.' + item.source) }} #{{ item.id }}</span>
                <span class="ent-sub tabular-nums">{{ formatDateTimeToMinute(item.time) }}</span>
              </span>
              <span class="block break-all font-mono text-xs text-gray-500 dark:text-gray-400">{{ item.source === 'bank' ? t('enterprise.bankInvoiceNote') : item.method ? item.reference : '…' + item.reference }}</span>
            </span>
            <span class="shrink-0 text-right font-semibold tabular-nums">
              {{ money(Number(item.amount)) }}
              <span v-if="item.source === 'redeem'" class="ent-sub block font-normal">{{ t('enterprise.faceValue') }}</span>
            </span>
          </label>
        </div>
        <template v-if="ids.length && source === 'redeem'">
          <p class="ent-sub">{{ t('enterprise.purchaseHint') }}</p>
          <label class="block">{{ t('enterprise.purchaseRef') }}<input v-model.trim="reference" class="input mt-1" required /></label>
          <label class="block">{{ t('enterprise.paid') }}<input v-model.number="paid" class="input mt-1" type="number" min="0.01" step="0.01" required /></label>
        </template>
      </fieldset>
    </form>
    <button v-else-if="issue" class="ent-link" role="alert" @click="load">{{ issue }}</button>
    <template v-if="preview" #footer>
      <div class="w-full space-y-3">
        <div v-if="ids.length" class="grid gap-1 text-sm tabular-nums sm:grid-cols-3">
          <div class="flex justify-between sm:flex-col"><span class="ent-sub">{{ t('enterprise.invoiceAmount') }}</span><b>{{ money(amount) }}</b></div>
          <div class="flex justify-between sm:flex-col"><span class="ent-sub">{{ t(source === 'bank' ? 'enterprise.feeFree' : 'enterprise.feeOnSubmit') }}<template v-if="source !== 'bank'"> · {{ preview.fee_percent }}%</template></span><b v-if="source !== 'bank'">{{ money(fee) }}</b></div>
          <div class="flex justify-between sm:flex-col"><span class="ent-sub">{{ t('enterprise.balance') }}</span><b>{{ money(Number(preview.balance)) }}</b></div>
        </div>
        <p v-if="source === 'redeem'" class="text-sm text-amber-700 dark:text-amber-300">{{ t('enterprise.redeemProof') }}</p>
        <p v-if="source !== 'bank' && Number(preview.multiplier) !== 1" class="ent-sub">{{ t('enterprise.invoiceConversion', { multiplier: preview.multiplier }) }}</p>
        <p v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ issue }}</p>
        <div v-if="shortage" class="flex flex-wrap items-center justify-between gap-2 text-sm text-amber-700 dark:text-amber-300">
          <span>{{ t('enterprise.invoiceShort', { amount: money(shortage) }) }}</span>
          <UButton v-if="canRechargeBalance(app.cachedPublicSettings)" :to="{ path: '/purchase' }" size="sm" :label="t('enterprise.topup')" />
        </div>
        <div class="flex flex-wrap justify-end gap-2">
          <UButton v-if="issue || shortage" :disabled="busy" :label="t('enterprise.refresh')" color="neutral" @click="load" />
          <UButton color="neutral" variant="outline" :disabled="busy" :label="t('common.cancel')" @click="emit('close')" />
          <UButton type="submit" :form="formId" :disabled="!canSubmit" :loading="busy" :label="t('enterprise.applyInvoice')" />
        </div>
      </div>
    </template>
  </BaseDialog>
</template>
