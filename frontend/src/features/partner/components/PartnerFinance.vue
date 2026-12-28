<template>
  <section class="space-y-5">
    <div class="flex flex-wrap items-center gap-3">
      <h3 class="mr-auto text-lg font-semibold">{{ tr('title') }}</h3>
      <button class="btn btn-secondary" :disabled="busy" @click="load(page)">{{ tr('refresh') }}</button>
    </div>
    <p v-if="failure" class="text-red-600" role="alert">{{ failure }}</p>
    <p v-if="success" class="text-green-600" role="status">{{ success }}</p>
    <template v-if="data && summary">
      <dl class="grid grid-cols-2 gap-3 md:grid-cols-4">
        <div v-for="metric in metrics" :key="metric" class="rounded-xl border border-gray-200 p-3 dark:border-dark-700">
          <dt class="text-sm text-gray-500">{{ tr(metric) }}</dt>
          <dd class="break-all text-lg font-semibold tabular-nums">¥{{ cash(summary[metric]) }}</dd>
        </div>
      </dl>
      <p class="text-sm text-gray-500">{{ tr('rule', { hours: summary.hours }) }}</p>
      <p v-if="Number(summary.debt) > 0" class="text-amber-600">{{ tr('debtNote', { debt: cash(summary.debt) }) }}</p>

      <fieldset class="space-y-3" :disabled="busy">
        <template v-if="!adminSiteId">
          <form class="flex flex-wrap items-end gap-2" @submit.prevent="move('transfer')">
            <label class="flex-1"><span class="input-label">{{ tr('amount') }}</span>
              <input v-model="amount" type="text" class="input" inputmode="decimal" required />
            </label>
            <button type="submit" class="btn btn-secondary">{{ tr('transfer') }}</button>
            <button type="button" class="btn btn-primary" :disabled="!summary.version || Number(summary.debt) > 0" @click="move('withdraw')">{{ tr('withdraw') }}</button>
          </form>
          <p class="text-sm">{{ tr('transferHint') }}</p>
          <div class="flex flex-wrap items-center gap-2">
            <button class="btn btn-secondary" @click="toggle">{{ tr(summary.auto ? 'disable' : 'enable') }}</button>
            <span class="text-sm text-gray-500">{{ tr('scope') }}</span>
          </div>
          <details class="card p-4">
            <summary class="cursor-pointer">{{ tr(summary.version ? 'replace' : 'setup') }}</summary>
            <form class="mt-3 grid gap-3" @submit.prevent="save">
              <p>{{ tr('snapshot') }}</p>
              <label>{{ tr('destination') }}<input v-model="payee" class="input" required autocomplete="off" /></label>
              <div v-if="data.email_verification" class="flex flex-wrap items-end gap-2">
                <label>{{ tr('verification') }}<input v-model="code" class="input" required autocomplete="one-time-code" /></label>
                <button class="btn btn-secondary" type="button" @click="email">{{ tr('send') }}</button>
              </div>
              <label v-else>{{ tr('password') }}<input v-model="password" class="input" type="password" required autocomplete="current-password" /></label>
              <button class="btn btn-primary justify-self-start" type="submit">{{ t('partner.save') }}</button>
            </form>
          </details>
        </template>
        <template v-else>
          <form class="grid gap-2 md:grid-cols-2" @submit.prevent="adjust">
            <label>{{ tr('account') }}
              <select v-model="account" class="input">
                <option value="wallet">{{ tr('balance') }}</option>
                <option value="income">{{ tr('income') }}</option>
              </select>
            </label>
            <label>{{ tr('mode') }}
              <select v-model="mode" class="input"><option v-for="option in ['add','subtract','set']" :key="option" :value="option">{{ tr(option) }}</option></select>
            </label>
            <label>{{ tr('amount') }}<input v-model="amount" class="input" inputmode="decimal" required /></label>
            <label>{{ tr('reason') }}<input v-model="reason" class="input" required /></label>
            <button class="btn btn-secondary justify-self-start" type="submit">{{ tr('adjust') }}</button>
          </form>
          <details v-if="data.check" class="card p-4" :open="discrepancy">
            <summary class="cursor-pointer">{{ tr(discrepancy ? 'warning' : 'checked') }}</summary>
            <p class="py-2 text-sm">{{ tr('offline') }}</p>
            <dl class="grid gap-2 sm:grid-cols-2">
              <div v-for="(value, key) in data.check" :key="key" class="flex justify-between gap-2">
                <dt>{{ tr('gaps.' + key) }}</dt><dd>{{ value ?? '—' }}</dd>
              </div>
            </dl>
          </details>
        </template>
        <h4 class="font-semibold">{{ tr('payouts') }}</h4>
        <p v-if="!data.payouts.length">{{ tr('empty') }}</p>
        <article v-for="p in data.payouts" :key="p.id" class="card space-y-2 p-4">
          <p class="font-semibold">#{{ p.id }} · ¥{{ cash(p.amount) }} · {{ tr(p.state) }}</p>
          <p class="text-sm">{{ stamp(p.created_at) }}
            <span v-if="p.reviewed_by"> · {{ tr('reviewer') }} #{{ p.reviewed_by }} {{ stamp(p.reviewed_at) }}</span>
            <span v-if="p.finished_by"> · {{ tr('operator') }} #{{ p.finished_by }} {{ stamp(p.finished_at) }}</span>
          </p>
          <p v-if="p.note" class="break-all">{{ p.note }}</p>
          <template v-if="adminSiteId && ['requested', 'approved'].includes(p.state)">
            <p v-if="p.destination" class="break-all">{{ tr('destination') }} · {{ p.destination }}</p>
            <button v-if="p.state === 'requested'" class="btn btn-secondary" :disabled="Number(summary.debt) > 0" @click="review(p,'approve')">{{ tr('approve') }}</button>
            <label class="block">{{ tr('proof') }}<input v-model="notes[p.id]" class="input" /></label>
            <div class="flex flex-wrap gap-2">
              <button v-if="p.state === 'approved'" class="btn btn-primary" @click="review(p,'paid')">{{ tr('mark') }}</button>
              <button class="btn btn-secondary" @click="review(p,'reject')">{{ tr('reject') }}</button>
            </div>
          </template>
        </article>
      </fieldset>

      <h4 class="font-semibold">{{ tr('history') }}</h4>
      <div class="overflow-x-auto">
        <AdminColumnTable :layout-key="adminSiteId ? 'partner-finance-history' : undefined" class="w-full whitespace-nowrap text-left text-sm">
          <thead><tr><th v-for="label in headers" :key="label" :data-column-key="label" class="pr-4">{{ tr(label) }}</th></tr></thead>
          <tbody>
            <tr v-for="entry in data.history" :key="entry.id" class="border-t dark:border-dark-700">
              <td class="py-2 pr-4">{{ stamp(entry.created_at) }} · #{{ entry.id }}</td>
              <td class="pr-4">{{ tr('kind.' + entry.kind) }} <span v-if="entry.payout_id">#{{ entry.payout_id }}</span></td>
              <td>{{ cash(entry.settled) }}</td><td>{{ cash(entry.amount) }}</td><td>{{ cash(entry.income_after) }}</td>
              <td>{{ cash(entry.wallet_delta) }}</td><td>{{ cash(entry.wallet_after) }}</td>
              <td>#{{ entry.actor_id }}</td><td class="max-w-xs whitespace-normal break-all">{{ entry.reason }}</td>
            </tr>
          </tbody>
        </AdminColumnTable>
      </div>
      <details>
        <summary class="cursor-pointer font-semibold">{{ tr('orders') }} · {{ data.payment_count }}</summary>
        <p class="my-2 text-sm">{{ tr('feeHint') }}</p>
        <div class="overflow-x-auto">
          <AdminColumnTable :layout-key="adminSiteId ? 'partner-finance-orders' : undefined" class="w-full whitespace-nowrap text-left text-sm">
            <thead><tr><th v-for="key in orderColumns" :key="key" :data-column-key="key" class="pr-4">{{ tr(key) }}</th></tr></thead>
            <tbody><tr v-for="o in data.payments" :key="o.id" class="border-t dark:border-dark-700">
              <td class="py-2 pr-4">#{{ o.id }} · {{ stamp(o.paid_at) }}</td>
              <td class="pr-4">{{ tr(o.order_type) }}</td><td>{{ cash(o.pay_amount) }}</td><td>{{ cash(o.fee) }}</td>
              <td>{{ cash(o.amount) }}</td><td>{{ cash(o.reserved) }}</td><td>{{ cash(o.returned) }}</td><td>{{ o.status }}</td>
            </tr></tbody>
          </AdminColumnTable>
        </div>
      </details>
      <div class="flex items-center justify-end gap-3">
        <button class="btn btn-secondary" :disabled="busy || page === 1" @click="load(page - 1)">{{ tr('prev') }}</button>
        {{ page }} / {{ pages }}
        <button class="btn btn-secondary" :disabled="busy || page >= pages" @click="load(page + 1)">{{ tr('next') }}</button>
      </div>
    </template>
  </section>
</template>

<script setup lang="ts">
import AdminColumnTable from '@/components/common/AdminColumnTable.vue'
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { readPartnerFinance, changePartnerFinance, type PartnerFinance, type PartnerPayout } from '@/api/partner'
import { sendVerifyCode } from '@/api/totp'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ adminSiteId?: number }>()
const emit = defineEmits<{ balance: [value: number] }>()
const { t } = useI18n()
const tr = (key: string, args: Record<string, string | number> = {}) => t('partner.money.' + key, args)
const data = ref<PartnerFinance>()
const summary = computed(() => data.value?.summary)
const busy = ref(false)
const page = ref(1)
const failure = ref('')
const success = ref('')
const reason = ref('')
const notes = ref<Record<number, string>>({})
const account = ref('wallet')
const mode = ref('add')
const amount = ref('')
const password = ref('')
const code = ref('')
const payee = ref('')
const metrics = ['income', 'waiting', 'pending', 'paid', 'balance', 'earned', 'transferred', 'fees',
  'due', 'received', 'wholesale', 'gross', 'returned', 'reserved', 'unposted', 'debt'] as const
const headers = ['time','operation','settled','change','after','delta','balance','operator','reason']
const orderColumns = ['time','operation','gross','fees','net','reserved','returned','status']
const pages = computed(() => data.value ? Math.max(1, Math.ceil(Math.max(data.value.total, data.value.payout_count, data.value.payment_count) / 20)) : 1)
const discrepancy = computed(() => Object.values(data.value?.check ?? {}).some(x => Number(x) !== 0))
function stamp(v?: string) { return v ? new Date(v).toLocaleString() : '' }
function cash(v: string | null) { return v == null ? '—' : v.replace(/\.?0+$/, match => v.includes('.') ? '' : match) || '0' }

async function load(n: number) {
  busy.value = true
  failure.value = ''
  try {
    data.value = await readPartnerFinance(props.adminSiteId, n)
    page.value = n
    emit('balance', Number(data.value.summary.balance))
  } catch (e) {
    failure.value = extractApiErrorMessage(e, t('partner.loadFailed'))
  } finally {
    busy.value = false
  }
}

async function email() {
  busy.value = true
  failure.value = success.value = ''
  try {
    await sendVerifyCode()
    success.value = tr('sent')
  } catch (e) {
    failure.value = extractApiErrorMessage(e, t('partner.loadFailed'))
  } finally { busy.value = false }
}

// Retain the receipt ID across tab remounts and reloads after an ambiguous
// response. No recipient, password, verification code or notes in storage.
// The server compares the actual command as well as the ID.
const pending = new Map<string, string>()
function receiptId(key: string) {
  const memory = pending.get(key)
  if (memory) return memory
  const fresh = globalThis.crypto?.randomUUID?.() ?? String(Date.now()) + '-' + Math.random().toString(36).slice(2)
  if (!key) return fresh
  try {
    const id = sessionStorage.getItem(key) || fresh
    sessionStorage.setItem(key, id)
    return id
  } catch {
    pending.set(key, fresh)
    return fresh
  }
}

function forgetReceipt(key: string) {
  if (!key) return
  pending.delete(key)
  try { sessionStorage.removeItem(key) } catch { /* storage unavailable */ }
}

async function submit(action: string, input: Record<string, unknown>, prompt: string) {
  if (busy.value || !window.confirm(prompt)) return
  busy.value = true
  success.value = failure.value = ''
  // The existing manual withdrawal dialog also identifies amounts at
  // 8 decimal places. Only use this for the receipt, never the submitted value.
  const normalizedAmount = Math.round(Number(input.amount) * 1e8) / 1e8
  const key = input.amount === undefined ? '' : 'partner-finance:' + JSON.stringify([
    data.value?.site_id, props.adminSiteId, action, input.mode, normalizedAmount,
    action === 'withdraw' ? input.version : undefined
  ])
  const id = receiptId(key)
  try {
    await changePartnerFinance(props.adminSiteId, { ...input, action, request_id: id })
    forgetReceipt(key)
    success.value = tr('success')
    reason.value = amount.value = payee.value = ''
    await load(1)
  } catch (e) {
    // A conflict is an explicit answer. A later confirmed adjustment is
    // a new request. Timeouts keep the old ID until that answer arrives.
    if (extractApiErrorCode(e) === 'PARTNER_REQUEST_MISMATCH') forgetReceipt(key)
    if (action === 'payee') await load(1)
    failure.value = extractApiErrorMessage(e, t('partner.loadFailed'))
  } finally {
    code.value = password.value = ''
    busy.value = false
  }
}

function move(action: 'transfer' | 'withdraw') {
  void submit(action, { amount: amount.value, version: summary.value?.version }, tr(action + 'Confirm', { amount: amount.value }))
}
function toggle() {
  const auto = !summary.value?.auto
  void submit('auto', { automatic: auto }, auto ? tr('scope') : tr('disable'))
}
function review(p: PartnerPayout, action: 'approve' | 'paid' | 'reject') {
  void submit(action, { payout_id: p.id, expected_state: p.state, reason: notes.value[p.id] || '' }, tr(action + 'Confirm', { id: p.id, amount: p.amount }))
}
function adjust() {
  void submit(account.value, { amount: amount.value, mode: mode.value, reason: reason.value },
    [tr(account.value === 'wallet' ? 'balance' : 'income'), tr(mode.value), amount.value, reason.value].join(' · '))
}
function save() {
  void submit('payee', { payee: payee.value, version: summary.value?.version, email_code: code.value, password: password.value }, tr('snapshot'))
}
onMounted(() => load(1))
</script>
