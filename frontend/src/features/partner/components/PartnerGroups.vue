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
      <fieldset v-if="rows.some(r => r.platform)" :disabled="busy" class="rounded-xl border border-gray-200 p-4 dark:border-dark-700">
        <legend class="px-1 font-semibold">{{ label('assistant') }}</legend>
        <p class="mb-3 text-sm text-gray-500 dark:text-dark-300">{{ label('autoHint') }}</p>
        <div class="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
          <label v-for="purpose in apps" :key="purpose" class="min-w-0">
            <span class="input-label">{{ names[purpose] || label('image') }}</span>
            <select v-model.number="targets[purpose]" class="input" :data-testid="'assign-' + purpose">
              <option :value="0">{{ label('auto') }}</option>
              <option :value="-1">{{ label('off') }}</option>
              <option v-if="(targets[purpose] ?? 0) > 0 && !choices(purpose).some(r => r.group_id === targets[purpose])"
                :value="targets[purpose]" disabled>{{ label('replacement') }}</option>
              <option v-for="row in choices(purpose)" :key="row.group_id" :value="row.group_id">
                {{ row.display_name || row.group_name }} · ×{{ show(effectiveSale(row, purpose)) }}
              </option>
            </select>
            <span class="mt-1 block break-words text-xs text-gray-500 dark:text-dark-300" :data-testid="'effective-' + purpose">{{ selection(purpose) }}</span>
          </label>
        </div>
        <p v-if="sharedPurpose" class="mt-3 text-sm text-primary-700 dark:text-primary-300">{{ label('sharedPurpose') }}</p>
        <button v-if="selectionChanged || impacts.length" type="submit" class="btn btn-secondary btn-sm mt-3" :disabled="busy || !canSave">{{ label('preview') }}</button>
      </fieldset>
      <fieldset :disabled="busy" class="divide-y divide-gray-200 dark:divide-dark-600">
        <article v-for="line in quotes" :key="line.row.group_id" class="space-y-4 py-5">
          <div class="flex flex-wrap items-start justify-between gap-3">
            <div class="min-w-0 flex-1">
              <h3 class="break-all font-semibold">{{ line.row.group_name }}</h3>
              <p class="mt-1 flex flex-wrap gap-x-5 gap-y-2 text-sm tabular-nums text-gray-600 dark:text-dark-300">
                <span>{{ label('purchase') }} ×{{ show(line.row.purchase) }}</span>
                <span class="font-semibold text-primary-700 dark:text-primary-300">{{ label('sale') }} ×{{ show(line.sale) }}</span>
                <span>{{ label('margin') }} {{ show(line.profit) }}</span>
              </p>
            </div>
            <label class="flex shrink-0 items-center gap-2 text-sm">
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
      <p v-if="changes.length" class="mb-3">{{ t('partner.groupPricing.bulk', { count: changes.length }) }}</p>
      <ul v-if="impacts.length" class="mb-3 space-y-2 rounded-lg bg-gray-50 p-3 text-sm dark:bg-dark-800">
        <li v-for="change in impacts" :key="change.app" class="min-w-0 break-words">
          <strong>{{ names[change.app] || label('image') }}</strong>
          <div class="text-gray-600 dark:text-dark-300">{{ change.before }} → {{ change.after }}</div>
        </li>
      </ul>
      <ul v-if="changes.length" class="divide-y divide-gray-200 dark:divide-dark-700">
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
import { getPartnerGroups, savePartnerGroups, type AssistantTargets, type PartnerGroupRow, type PartnerPricingMode } from '@/api/partner'

type Row = PartnerGroupRow & { input: string }
const { t } = useI18n()
const app = useAppStore()
const modes: PartnerPricingMode[] = ['percent', 'fixed', 'manual']
const label = (key: string) => t('partner.groupPricing.' + key)
const apps = ['codex', 'image', 'claude', 'antigravity'] as const
const names = { codex: 'Codex', image: '', claude: 'Claude', antigravity: 'Antigravity' }
const targets = ref<AssistantTargets>({})
const savedTargets = ref<AssistantTargets>({})
const selectionChanged = computed(() => apps.some(app => (targets.value[app] ?? 0) !== (savedTargets.value[app] ?? 0)))
function compatible(app: typeof apps[number], row: Row) {
  if (app === 'image') return row.allow_image_generation && ['openai', 'composite'].includes(row.platform ?? '')
  return row.platform === ({ codex: 'openai', claude: 'anthropic', antigravity: 'gemini' })[app]
}
function choices(app: typeof apps[number]) {
  return rows.value.filter(row => row.enabled && compatible(app, row))
}
function effectiveSale(row: Row, app: typeof apps[number]) {
  const quote = preview(row)
  if (app !== 'image' || !row.image_rate_independent) return quote.sale
  const rate = Number(row.image_rate_multiplier)
  const originalRow = original.get(row.group_id)!
  const reference = quote.priceEdited ? Number(row.purchase) : Number(originalRow.reference_rate)
  let sale = quote.sale
  if (row.mode === 'fixed') sale = rate + quote.value
  else if (row.mode === 'percent') sale = rate * (1 + quote.value)
  else if (reference > 0) sale = Number((rate * quote.value / reference).toFixed(8))
  else if (rate === 0) sale = quote.value
  return Math.max(rate, sale)
}
type Purpose = typeof apps[number]
function effective(app: Purpose, before = false) {
  const id = (before ? savedTargets : targets).value[app] ?? 0
  const result = { id: 0, value: label('off') }
  if (id < 0) return result
  const candidates = before ? originalRows.value : rows.value
  const eligible = candidates.filter(row => row.enabled && compatible(app, row))
  const selected = eligible.find(row => row.group_id === id)
  const best = eligible.reduce<Row | undefined>((old, row) => {
    if (!old) return row
    const diff = effectiveSale(row, app) - effectiveSale(old, app)
    return diff > 0 || (diff === 0 && (row.position < old.position ||
      (row.position === old.position && row.group_id < old.group_id))) ? row : old
  }, undefined)
  const chosen = selected ?? best
  if (!chosen) return { id: 0, value: label('noEligible') }
  const prefix = selected ? '' : (id > 0 ? label('replacement') : label('auto')) + ' · '
  return { id: chosen.group_id, value: prefix + (chosen.display_name || chosen.group_name) + ' ×' + show(effectiveSale(chosen, app)) }
}
const sharedPurpose = computed(() => {
  const coding = effective('codex').id
  return coding > 0 && coding === effective('image').id
})
function selection(app: Purpose) { return effective(app).value }
const impacts = computed(() => apps.flatMap(app => {
  const before = effective(app, true)
  const after = effective(app)
  return before.id === after.id && before.value === after.value && (savedTargets.value[app] ?? 0) === (targets.value[app] ?? 0)
    ? [] : [{ app, before: before.value, after: after.value }]
}))
const rows = ref<Row[]>([])
const original = new Map<number, PartnerGroupRow>()
const originalRows = ref<Row[]>([])
const busy = ref(false)
const confirming = ref(false)
const error = ref('')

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
  const profit = sale > 0 ? (100 * (1 - purchase / sale)).toFixed(2) : '0'
  const large = Math.abs(sale - Number(old.sale)) >= Number(old.sale) / 2 && sale !== Number(old.sale)
  return { row, changed, value, priceEdited, sale, profit, valid, large }
}

const quotes = computed(() => rows.value.map(preview))
const changes = computed(() => quotes.value.filter(q => q.changed))
const canSave = computed(() => (selectionChanged.value || changes.value.length > 0) && changes.value.every(q => q.valid))

function display(data: PartnerGroupRow[]) {
  data.forEach(row => original.set(row.group_id, row))
  rows.value = Array.from(original.values()).map(editable)
    .sort((a, b) => a.position - b.position || a.group_id - b.group_id)
  // A preference-only save returns no rows. Keep the full catalog for the next confirmation.
  originalRows.value = rows.value.map(row => ({ ...row }))
}

async function load() {
  busy.value = true
  error.value = ''
  try {
    const catalog = await getPartnerGroups()
    original.clear()
    savedTargets.value = { ...catalog.assistant_groups }
    targets.value = Object.fromEntries(apps.map(a => [a, catalog.assistant_groups?.[a] ?? 0]))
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
    if (selectionChanged.value) {
      const change = { previous: savedTargets.value, next: { ...targets.value } }
      display(await savePartnerGroups(payload, change))
      savedTargets.value = change.next
    } else {
      display(await savePartnerGroups(payload))
    }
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
