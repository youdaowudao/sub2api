<template>
  <section class="card space-y-5 p-5" data-testid="site-wallet">
          <div class="flex flex-wrap items-baseline justify-between gap-3">
            <h2 class="break-all text-lg font-semibold">
              {{ t('partner.topUp.target', { site: site.name || site.host }) }}
            </h2>
            <span class="text-sm">{{ t('partner.topUp.balance') }} · ¥{{ site.wallet_balance ?? 0 }}</span>
          </div>
    <RouterLink v-if="appStore.cachedPublicSettings?.payment_enabled" class="btn btn-primary" to="/purchase?target=partner_stock">
      {{ t('partner.online.stock') }}
    </RouterLink>
    <form class="max-w-xl space-y-3" @submit.prevent="redeem">
      <p class="text-sm text-gray-500">{{ t('partner.topUp.hint') }}</p>
      <label class="block">
        <span class="input-label">{{ t('partner.topUp.code') }}</span>
        <input v-model.trim="code" class="input" :disabled="busy" type="text" required :placeholder="t('partner.topUp.paste')" autocomplete="off" />
      </label>
      <button type="submit" class="btn btn-primary" :disabled="busy || !code">
        {{ busy ? t('common.loading') : t('partner.topUp.submit') }}
      </button>
      <p v-if="failure" role="alert" class="text-sm text-red-600">{{ failure }}</p>
      <p v-if="receipt" role="status" class="text-emerald-600">{{ t('partner.topUp.received', receipt) }}</p>
    </form>
    <PartnerOwnerTransfer :key="site.id" :site-id="site.id" :site="site.name || site.host" @transferred="settled" />
    <div class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
      <h3 class="font-medium">{{ t('partner.topUp.history') }}</h3>
      <p v-if="loading">{{ t('common.loading') }}</p>
      <p v-else-if="historyError" role="alert">{{ historyError }}
        <button type="button" class="btn btn-secondary" @click="load(page)">{{ t('partner.refresh') }}</button>
      </p>
      <p v-else-if="!rows.length" class="text-sm text-gray-500">{{ t('partner.topUp.empty') }}</p>
      <div v-else class="overflow-x-auto">
        <table class="w-full text-left text-sm tabular-nums">
          <thead><tr><th v-for="key in ['when', 'kind', 'reference', 'amount', 'after']" :key="key" class="py-2">{{ t('partner.topUp.' + key) }}</th></tr></thead>
          <tbody>
            <tr v-for="row in rows" :key="row.id" class="border-t dark:border-dark-600">
              <td class="py-3">{{ new Date(row.created_at).toLocaleString() }}</td>
              <td>{{ t('partner.topUp.' + row.kind) }}
                <p v-if="row.payment_order_id">#{{ row.payment_order_id }}</p></td>
              <td class="space-y-1">
                <p>#{{ row.id }} <span v-if="row.customer_id"> · {{ t('partner.transfer.customer') }} #{{ row.customer_id }}</span></p>
                <p v-if="row.code_id">{{ t('partner.topUp.reference') }} #{{ row.code_id }}</p>
                <p v-if="row.source_id">{{ t('partner.transfer.original') }} #{{ row.source_id }}</p>
                <p v-if="row.reason" class="break-words text-xs text-gray-500">{{ row.reason }}</p>
              </td>
              <td>{{ row.amount > 0 ? '+' : '' }}{{ row.amount }}</td>
              <td>{{ row.balance_after }}</td>
            </tr>
          </tbody>
        </table>
        <div v-if="pages > 1" class="flex items-center gap-3">
          <button class="btn btn-secondary" :disabled="page <= 1" @click="load(page - 1)">{{ t('partner.admin.first') }}</button>
          <span>{{ page }} / {{ pages }}</span>
          <button class="btn btn-secondary" :disabled="page >= pages" @click="load(page + 1)">{{ t('partner.admin.last') }}</button>
        </div>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useAppStore } from '@/stores/app'
import { onMounted, ref } from 'vue'
import PartnerOwnerTransfer from './PartnerOwnerTransfer.vue'
import { useI18n } from 'vue-i18n'
import { redeemPartnerStock, listWalletEntries, type PartnerSite, type PartnerWalletEntry } from '@/api/partner'
import { extractApiErrorMessage } from '@/utils/apiError'

defineProps<{ site: PartnerSite }>()
const emit = defineEmits<{ balance: [value: number] }>()
const { t } = useI18n()
const appStore = useAppStore()
const busy = ref(false)
const code = ref('')
const receipt = ref<{ amount: number; balance: number }>()
const failure = ref('')
const rows = ref<PartnerWalletEntry[]>([])
const page = ref(1)
const pages = ref(1)
const loading = ref(false)
const historyError = ref('')
let request = 0

async function load(target: number) {
  const current = ++request
  loading.value = true
  historyError.value = ''
  try {
    const result = await listWalletEntries(target)
    if (current !== request) return
    rows.value = result.items || []
    page.value = target
    pages.value = Math.max(1, result.pages)
    if (target === 1 && rows.value.length) emit('balance', rows.value[0].balance_after)
  } catch (err) {
    if (current === request) historyError.value = extractApiErrorMessage(err, t('partner.loadFailed'))
  } finally {
    if (current === request) loading.value = false
  }
}

function settled(value: number) {
  receipt.value = undefined
  emit('balance', value)
  void load(1)
}

async function redeem() {
  if (busy.value || !code.value) return
  failure.value = ''
  receipt.value = undefined
  busy.value = true
  try {
    receipt.value = await redeemPartnerStock(code.value)
    emit('balance', receipt.value.balance)
    code.value = ''
    await load(1)
  } catch (err) {
    failure.value = extractApiErrorMessage(err, t('partner.loadFailed'))
  } finally {
    busy.value = false
  }
}

onMounted(() => load(1))
</script>
