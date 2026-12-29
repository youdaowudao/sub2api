<template>
  <section class="card space-y-4 p-5">
    <p v-if="balanceCodes" class="text-sm text-gray-500">{{ t('partner.codes.hint') }}</p>
    <p v-if="paused" class="text-sm">{{ t('partner.transfer.paused') }}</p>
    <form class="flex flex-wrap items-end gap-3" @submit.prevent="issue">
      <label v-if="balanceCodes">{{ t('partner.codes.value') }}
        <input v-model.number="value" class="input mt-1" type="number" inputmode="decimal" required step="0.00000001" min="0.00000001" />
      </label>
      <label>{{ t('partner.invitations.quantity') }}
        <input v-model.number="count" class="input mt-1" type="number" required min="1" max="1000" />
      </label>
      <button class="btn btn-primary" :disabled="busy || paused">{{ t('partner.invitations.issue') }}</button>
      <button class="btn btn-secondary" type="button" :disabled="busy" @click="download()">{{ t('partner.invitations.export') }}</button>
      <button class="btn btn-secondary" type="button" :disabled="busy || !selected.length" @click="cancel">{{ t('partner.invitations.cancel') }}</button>
    </form>
    <p v-if="error" class="text-red-600" role="alert">{{ error }}</p>
    <div v-if="batch" class="space-y-2">
      <textarea class="input font-mono" rows="4" :value="batch" readonly :aria-label="t(balanceCodes ? 'partner.admin.codes' : 'partner.admin.invitations')" />
      <button type="button" class="btn btn-secondary" @click="copy">{{ t('partner.invitations.copy') }}</button>
    </div>
    <p v-if="busy">{{ t('common.loading') }}</p>
    <ul v-else class="divide-y dark:divide-dark-600">
      <li v-for="row in rows" :key="row.id" class="flex flex-wrap justify-between gap-2 py-3">
        <label class="flex min-w-0 items-center gap-2">
          <input v-if="row.status === 'unused'" v-model="selected" type="checkbox" :value="row.id" />
          <code class="select-all break-all">{{ row.code }}</code>
        </label>
        <div v-if="'batch_id' in row" class="flex flex-wrap items-center gap-2 text-sm tabular-nums">
          <span>#{{ row.id }} · {{ t('partner.codes.batch', { id: row.batch_id }) }} · ¥{{ row.value }}</span>
          <button type="button" class="text-primary-600" :disabled="busy" @click="download(row.batch_id)">
            {{ t('partner.codes.exportBatch') }}
          </button>
        </div>
        <time v-if="balanceCodes && row.used_at" :datetime="row.used_at" class="text-sm">{{ new Date(row.used_at).toLocaleString() }}</time>
        <span>{{ row.used_by ? t('partner.invitations.used', { id: row.used_by })
          : t(row.status === 'unused' ? 'partner.invitations.unused' : 'partner.invitations.void') }}</span>
      </li>
    </ul>
    <div class="flex items-center gap-3">
      <button class="btn btn-secondary" :disabled="busy || page <= 1" @click="load(page - 1)">{{ t('partner.admin.first') }}</button>
      <span>{{ page }} / {{ pages }}</span>
      <button class="btn btn-secondary" :disabled="busy || page >= pages" @click="load(page + 1)">{{ t('partner.admin.last') }}</button>
      <button class="btn btn-secondary" :disabled="busy" @click="load(page)">{{ t('partner.refresh') }}</button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { exportInvitations, issueInvitations, listInvitations, voidInvitations, type PartnerInvitation,
  exportBalanceCodes, issueBalanceCodes, listBalanceCodes, voidBalanceCodes, type PartnerBalanceCode } from '@/api/partner'
import { extractApiErrorMessage } from '@/utils/apiError'
import { useAppStore } from '@/stores/app'

const { t } = useI18n()
const app = useAppStore()
const props = defineProps<{ balanceCodes?: boolean; paused?: boolean }>()
const value = ref(10)
const rows = ref<(PartnerInvitation | PartnerBalanceCode)[]>([])
const selected = ref<number[]>([])
const count = ref(1)
const batch = ref('')
const page = ref(1)
const pages = ref(1)
const busy = ref(false)
const error = ref('')

async function run(action: () => Promise<void>) {
  if (busy.value) return
  error.value = ''
  busy.value = true
  try {
    await action()
  } catch (cause) {
    error.value = extractApiErrorMessage(cause, t('partner.loadFailed'))
  } finally {
    busy.value = false
  }
}

async function fetchPage(target: number) {
  const data = props.balanceCodes ? await listBalanceCodes(target) : await listInvitations(target)
  rows.value = data.items || []
  selected.value = []
  page.value = target
  pages.value = Math.max(1, data.pages)
}

function load(target: number) {
  return run(() => fetchPage(target))
}

function issue() {
  if (props.paused) return
  return run(async () => {
    const created = props.balanceCodes ? await issueBalanceCodes(count.value, value.value) : await issueInvitations(count.value)
    batch.value = created.map(row => row.code).join('\n')
    app.showSuccess(t(props.balanceCodes ? 'partner.codes.issued' : 'partner.invitations.issued', { count: created.length }))
    await fetchPage(1)
  })
}

function cancel() {
  if (!window.confirm(t(props.balanceCodes ? 'partner.codes.confirm' : 'partner.invitations.confirm', { count: selected.value.length }))) return
  return run(async () => {
    const result = props.balanceCodes ? await voidBalanceCodes(selected.value) : await voidInvitations(selected.value)
    batch.value = ''
    app.showSuccess(t(props.balanceCodes ? 'partner.codes.canceled' : 'partner.invitations.canceled', result))
    rows.value = []
    await fetchPage(page.value)
  })
}

async function copy() {
  try {
    await navigator.clipboard.writeText(batch.value)
    app.showSuccess(t('partner.invitations.copied'))
  } catch {
    app.showError(t('partner.invitations.copyFailed'))
  }
}

function download(batchId?: number) {
  return run(async () => {
    const rows = props.balanceCodes
      ? (await exportBalanceCodes(batchId) || []).map(row => batchId
        ? row.code
        : [row.code, row.value, row.status, row.batch_id, row.used_by, row.used_at].join('\t'))
      : (await exportInvitations() || []).map(row => [row.code, row.status].join('\t'))
    if (batchId && !rows.length) {
      app.showWarning(t('partner.codes.batchEmpty'))
      return
    }
    const file = new Blob([rows.join('\n')], { type: 'text/plain' })
    const link = document.createElement('a')
    link.href = URL.createObjectURL(file)
    link.download = batchId ? 'batch-' + batchId + '.txt' : props.balanceCodes ? 'balance-codes.tsv' : 'invitations.tsv'
    link.click()
    URL.revokeObjectURL(link.href)
  })
}

onMounted(() => load(1))
</script>
