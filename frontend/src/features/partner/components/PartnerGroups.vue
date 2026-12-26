<template>
  <section class="card space-y-5 p-5">
    <header class="flex flex-wrap items-center justify-between gap-3">
      <div>
        <h2 class="text-lg font-semibold">{{ t('partner.admin.groups') }}</h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-dark-300">{{ label('intro') }}</p>
      </div>
      <button class="btn btn-secondary" type="button" :disabled="busy" @click="load">{{ t('partner.refresh') }}</button>
    </header>
    <p v-if="error" role="alert" class="text-sm text-red-600 dark:text-red-300">{{ error }}</p>
    <p v-if="!rows.length && busy">{{ t('common.loading') }}</p>
    <p v-else-if="!rows.length && !error" class="py-8 text-center text-gray-500">{{ label('empty') }}</p>
    <form v-else-if="rows.length" class="space-y-5" @submit.prevent="confirming = true">
      <fieldset :disabled="busy" class="divide-y divide-gray-200 dark:divide-dark-600">
        <article v-for="line in quotes" :key="line.row.group_id" class="space-y-4 py-5">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h3 class="break-all font-semibold">{{ line.row.group_name }}</h3>
              <p class="mt-1 flex flex-wrap gap-x-5 gap-y-2 text-sm tabular-nums text-gray-600 dark:text-dark-300">
                <span>{{ label('purchase') }} ×{{ show(line.row.purchase) }}</span>
                <span class="font-semibold text-primary-700 dark:text-primary-300">{{ label('sale') }} ×{{ show(line.sale) }}</span>
                <span>{{ label('margin') }} {{ show(line.profit) }}</span>
              </p>
            </div>
            <label class="flex items-center gap-2 text-sm">
              {{ label('visible') }}
              <Toggle v-model="line.row.enabled" />
            </label>
          </div>
          <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-[2fr_1fr_2fr_2fr]">
            <label>
              <span class="input-label">{{ label('label') }}</span>
              <input v-model="line.row.display_name" class="input" :placeholder="line.row.group_name" />
            </label>
            <label>
              <span class="input-label">{{ label('position') }}</span>
              <input v-model.number="line.row.position" type="number" step="1" class="input" required />
            </label>
            <label>
              <span class="input-label">{{ label('rule') }}</span>
              <select v-model="line.row.mode" class="input" @change="setModeValue(line.row)">
                <option v-for="mode in modes" :key="mode" :value="mode">{{ label(mode) }}</option>
              </select>
            </label>
            <label>
              <span class="input-label">{{ label(line.row.mode) }}</span>
              <input v-model="line.row.input" inputmode="decimal" class="input" required :aria-invalid="!line.valid" />
            </label>
          </div>
          <label class="block">
            <span class="input-label">{{ label('note') }}</span>
            <textarea v-model="line.row.description" rows="2" class="input" />
          </label>
          <p class="text-sm text-gray-500 dark:text-dark-300">
            {{ t('partner.groupPricing.minimum', { min: show(line.row.minimum) }) }}
            <span v-if="!line.valid" class="ml-2 text-red-600 dark:text-red-300">{{ label('below') }}</span>
            <span v-else-if="line.row.floor_applied && !line.priceEdited" class="ml-2 text-amber-700 dark:text-amber-300">{{ label('floor') }}</span>
          </p>
        </article>
      </fieldset>
      <button type="submit" class="btn btn-primary" :disabled="busy || !canSave">{{ label('preview') }}</button>
    </form>
    <BaseDialog :show="confirming" :title="label('preview')" width="wide" :show-close-button="!busy" @close="cancel">
      <p class="mb-3">{{ t('partner.groupPricing.bulk', { count: changes.length }) }}</p>
      <ul class="divide-y divide-gray-200 dark:divide-dark-700">
        <li v-for="item in changes" :key="item.row.group_id" class="space-y-1 py-3 text-sm tabular-nums">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <strong class="break-all">{{ item.row.display_name || item.row.group_name }}</strong>
            <span>{{ label(item.row.enabled ? 'active' : 'unavailable') }}</span>
          </div>
          <p>{{ label('purchase') }} ×{{ show(item.row.purchase) }} · {{ label('margin') }} {{ show(item.profit) }}</p>
          <p :class="item.large ? 'font-semibold text-orange-700 dark:text-orange-300' : ''">
            {{ label('previous') }} ×{{ show(item.row.sale) }} → {{ label('next') }} ×{{ show(item.sale) }}
            <span v-if="item.large">{{ label('big') }}</span>
          </p>
        </li>
      </ul>
      <template #footer>
        <button class="btn btn-secondary" type="button" :disabled="busy" @click="cancel">{{ t('common.cancel') }}</button>
        <button class="btn btn-primary" type="button" :disabled="busy || !canSave" @click="commit">{{ label('confirm') }}</button>
      </template>
    </BaseDialog>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import Toggle from '@/components/common/Toggle.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { getPartnerGroups, savePartnerGroups, type PartnerGroupRow, type PartnerPricingMode } from '@/api/partner'

type Row = PartnerGroupRow & { input: string }
const { t } = useI18n()
const app = useAppStore()
const modes: PartnerPricingMode[] = ['percent', 'fixed', 'manual']
const label = (key: string) => t('partner.groupPricing.' + key)
const rows = ref<Row[]>([])
const original = new Map<number, PartnerGroupRow>()
const busy = ref(false)
const confirming = ref(false)
const error = ref('')
const fee = ref('0')

function show(value: number | string) {
  return value === '' || !Number.isFinite(Number(value)) ? '—' : String(Number(Number(value).toFixed(8)))
}

function editable(row: PartnerGroupRow): Row {
  return { ...row, input: row.mode === 'manual' ? row.sale : row.mode === 'percent' ? show(Number(row.amount) * 100) : row.amount }
}

function setModeValue(row: Row) {
  const buy = Number(row.purchase)
  const sale = Number(row.sale)
  if (row.mode === 'fixed') row.input = show(sale - buy)
  if (row.mode === 'percent') row.input = buy ? show(100 * (sale / buy - 1)) : '20'
  if (row.mode === 'manual') row.input = row.sale
}

function preview(row: Row) {
  const old = original.get(row.group_id)!
  const input = Number(row.input)
  const purchase = Number(row.purchase)
  const value = row.mode === 'percent' ? input / 100 : input
  const priceEdited = row.mode !== old.mode || value !== Number(old.mode === 'manual' ? old.sale : old.amount)
  let sale = Number(old.sale)
  if (priceEdited) {
    if (row.mode === 'manual') sale = value
    if (row.mode === 'percent') sale = purchase * (1 + value)
    if (row.mode === 'fixed') sale = purchase + value
  }
  const changed = priceEdited || row.enabled !== old.enabled || row.position !== old.position ||
    row.display_name !== old.display_name || row.description !== old.description
  const valid = String(row.input).trim() !== '' && Number.isFinite(sale) &&
    Number.isInteger(row.position) && Number(show(sale)) >= Number(row.minimum)
  const profit = sale > 0 ? (100 * (1 - Number(fee.value) - purchase / sale)).toFixed(2) : '0'
  const large = Math.abs(sale - Number(old.sale)) >= Number(old.sale) / 2 && sale !== Number(old.sale)
  return { row, changed, value, priceEdited, sale, profit, valid, large }
}

const quotes = computed(() => rows.value.map(preview))
const changes = computed(() => quotes.value.filter(q => q.changed))
const canSave = computed(() => changes.value.length > 0 && changes.value.every(q => q.valid))

function display(data: PartnerGroupRow[]) {
  data.forEach(row => original.set(row.group_id, row))
  rows.value = Array.from(original.values()).map(editable)
    .sort((a, b) => a.position - b.position || a.group_id - b.group_id)
}

async function load() {
  busy.value = true
  error.value = ''
  try {
    const catalog = await getPartnerGroups()
    fee.value = catalog.owner_fee
    original.clear()
    display(catalog.groups)
  } catch {
    error.value = label('failed')
  } finally {
    busy.value = false
  }
}

function cancel() {
  if (!busy.value) confirming.value = false
}

async function commit() {
  if (busy.value || !canSave.value) return
  busy.value = true
  error.value = ''
  try {
    const payload = changes.value.map(({ row, value, priceEdited }) => ({
      group_id: row.group_id, display_name: row.display_name, description: row.description,
      enabled: row.enabled, position: row.position, purchase: row.purchase, revision: row.revision,
      mode: row.mode, amount: priceEdited ? String(value) : row.mode === 'manual' ? row.sale : row.amount
    }))
    display(await savePartnerGroups(fee.value, payload))
    app.showSuccess(t('partner.saved'))
  } catch {
    error.value = label('conflict')
  } finally {
    busy.value = false
    confirming.value = false
  }
}

onMounted(load)
</script>
