<template>
  <BaseDialog :show="true" :title="t('partner.transfer.manage')" :show-close-button="!busy"
    :close-on-escape="!busy" :close-on-click-outside="!busy" @close="close">
    <form class="space-y-4" @submit.prevent="submit">
      <p class="break-words font-medium">#{{ customer.id }} · {{ customer.email }}</p>
      <p class="text-sm text-gray-500">{{ t('partner.transfer.current', { value: customer.balance }) }}</p>
      <p v-if="paused" class="text-sm">{{ t('partner.transfer.paused') }}</p>
      <div class="flex gap-2">
        <button v-for="mode in ['customer_fund', 'customer_return'] as const" :key="mode" type="button"
          class="btn" :class="mode === action ? 'btn-primary' : 'btn-secondary'" :disabled="busy || (paused && mode === 'customer_fund')"
          :aria-pressed="mode === action" @click="switchMode(mode)">{{ t('partner.topUp.' + mode) }}</button>
      </div>
      <fieldset v-if="returning" class="space-y-2" :disabled="busy">
        <legend class="input-label">{{ t('partner.transfer.original') }}</legend>
        <p v-if="waiting">{{ t('common.loading') }}</p>
        <button v-else-if="listError" class="btn btn-secondary" type="button" @click="load(page)">{{ t('partner.refresh') }}</button>
        <p v-else-if="!rows.length" class="text-sm text-gray-500">{{ t('partner.transfer.empty') }}</p>
        <label v-for="row in rows" :key="row.id" class="flex cursor-pointer items-start gap-3 rounded-lg border p-3 dark:border-dark-600">
          <input v-model="sourceId" type="radio" name="origin" :value="row.id" :disabled="row.available <= 0" required />
          <span class="min-w-0 text-sm leading-6">
            <strong>#{{ row.id }} · {{ row.code_id ? t('partner.transfer.byCode', { id: row.code_id }) : t('partner.topUp.customer_fund') }}</strong>
            <time class="block text-gray-500">{{ new Date(row.created_at).toLocaleString() }}</time>
            {{ t('partner.transfer.summary', { original: row.original, recovered: row.recovered, available: row.available }) }}
          </span>
        </label>
        <div v-if="pages > 1" class="flex items-center gap-2">
          <button class="btn btn-secondary" type="button" :disabled="waiting || page === 1" @click="load(page - 1)">{{ t('partner.admin.first') }}</button>
          <span>{{ page }} / {{ pages }}</span>
          <button class="btn btn-secondary" type="button" :disabled="waiting || page >= pages" @click="load(page + 1)">{{ t('partner.admin.last') }}</button>
        </div>
      </fieldset>
      <label class="block">
        <span class="input-label">{{ t('partner.transfer.amount') }}</span>
        <input v-model.number="amount" type="number" required class="input" :disabled="busy" :max="returning ? selected?.available : undefined"
          step="0.00000001" min="0.00000001" inputmode="decimal" />
      </label>
      <label class="block">
        <span class="input-label">{{ t('partner.transfer.reasonOptional') }}</span>
        <input v-model.trim="reason" class="input" :disabled="busy" />
      </label>
      <p class="rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-800">
        {{ t(returning ? 'partner.transfer.returnHint' : 'partner.transfer.fundHint', { value: amount || 0 }) }}
      </p>
      <p v-if="failure" class="text-sm text-red-600" role="alert">{{ failure }}</p>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="busy" @click="close">{{ t('common.cancel') }}</button>
        <button type="submit" class="btn btn-primary" :disabled="busy || !valid">
          {{ busy ? t('common.loading') : t('common.confirm') }}
        </button>
      </div>
    </form>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { extractApiErrorMessage } from '@/utils/apiError'
import {
  partnerCustomerReceipts, transferPartnerBalance,
  type PartnerCustomer, type PartnerCustomerReceipt, type PartnerTransferInput
} from '@/api/partner'

const props = defineProps<{ customer: PartnerCustomer; paused?: boolean }>()
const emit = defineEmits<{ close: []; settled: [balance: number] }>()
const app = useAppStore()
const { t } = useI18n()
const amount = ref<number | ''>('')
const action = ref<PartnerTransferInput['action']>(props.paused ? 'customer_return' : 'customer_fund')
const reason = ref('')
const sourceId = ref(0)
const rows = ref<PartnerCustomerReceipt[]>([])
const page = ref(1)
const pages = ref(1)
const waiting = ref(false)
const busy = ref(false)
const failure = ref('')
const listError = ref(false)
const returning = computed(() => action.value === 'customer_return')
const selected = computed(() => rows.value.find(row => row.id === sourceId.value))
const valid = computed(() => (!props.paused || returning.value) && typeof amount.value === 'number' && amount.value > 0 &&
  (!returning.value || (!waiting.value && !!selected.value && amount.value <= selected.value.available)))
let serial = 0
let last: PartnerTransferInput | undefined

function close() {
  if (!busy.value) emit('close')
}

function switchMode(mode: PartnerTransferInput['action']) {
  if (busy.value || action.value === mode || (props.paused && mode === 'customer_fund')) return
  serial++
  action.value = mode
  sourceId.value = 0
  amount.value = ''
  failure.value = ''
  if (returning.value) void load(1)
}

async function load(target: number) {
  const token = ++serial
  waiting.value = true
  listError.value = false
  failure.value = ''
  rows.value = []
  sourceId.value = 0
  page.value = target
  try {
    const data = await partnerCustomerReceipts(props.customer.id, target)
    if (token !== serial) return
    rows.value = data.items || []
    pages.value = data.pages
  } catch (err) {
    if (token !== serial) return
    listError.value = true
    failure.value = extractApiErrorMessage(err, t('partner.loadFailed'))
  } finally {
    if (token === serial) waiting.value = false
  }
}

async function submit() {
  if (busy.value || !valid.value || typeof amount.value !== 'number') return
  if (!last || last.action !== action.value || last.amount !== amount.value ||
      last.reason !== reason.value || last.source_id !== sourceId.value) {
    last = {
      request_id: globalThis.crypto?.randomUUID?.() ?? String(Date.now()) + '-' + Math.random().toString(36).slice(2),
      action: action.value, amount: amount.value, reason: reason.value, source_id: sourceId.value
    }
  }
  busy.value = true
  failure.value = ''
  try {
    const receipt = await transferPartnerBalance(props.customer.id, last)
    app.showSuccess(t(receipt.replayed ? 'partner.transfer.replayed' : 'partner.transfer.posted', { id: receipt.id }))
    emit('settled', receipt.balance)
  } catch (err) {
    failure.value = extractApiErrorMessage(err, t('partner.loadFailed'))
  } finally {
    busy.value = false
  }
}
if (returning.value) void load(1)
</script>
