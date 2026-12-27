<template>
  <div class="max-w-xl space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600" data-testid="owner-transfer">
    <h3 class="font-medium">{{ t('partner.ownerTransfer.title') }}</h3>
    <p v-if="reading">{{ t('common.loading') }}</p>
    <p v-else-if="info?.entry_id" role="status" class="text-emerald-600">
      {{ t('partner.ownerTransfer.done', { amount: info.amount, id: info.entry_id }) }}
    </p>
    <template v-else-if="info">
      <p v-if="!info.enabled">{{ t('partner.ownerTransfer.paused') }}</p>
      <form v-else class="space-y-3" @submit.prevent="submit">
        <p class="text-sm tabular-nums">{{ t('partner.ownerTransfer.limit', { balance: info.personal, max: info.available }) }}</p>
        <p v-if="info.pending > 0" class="text-sm">{{ t('partner.ownerTransfer.pending', { amount: info.pending }) }}</p>
        <p class="text-sm text-amber-700 dark:text-amber-300">{{ t('partner.ownerTransfer.once') }}</p>
        <label v-if="info.available > 0" class="block">
          <span class="input-label">{{ t('partner.ownerTransfer.amount') }}</span>
          <input v-model.number="amount" type="number" step="0.00000001" min="0.00000001"
            class="input" :max="info.available" :disabled="busy" required />
        </label>
        <button v-if="info.available > 0" type="submit" class="btn btn-secondary" :disabled="busy || !valid">
          {{ busy ? t('common.loading') : t('partner.ownerTransfer.submit') }}
        </button>
      </form>
    </template>
    <p v-if="error" role="alert" class="text-red-600">{{ error }}</p>
    <button v-if="!reading && !info?.entry_id" class="text-sm text-primary-600" type="button" :disabled="busy" @click="load(true)">
      {{ t('partner.refresh') }}
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getOwnerTransfer, postOwnerTransfer, type OwnerTransfer } from '@/api/partner'
import { useAuthStore } from '@/stores/auth'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{ site: string; siteId: number }>()
const emit = defineEmits<{ transferred: [value: number] }>()
const { t } = useI18n()
const info = ref<OwnerTransfer>()
const amount = ref<number | ''>('')
const busy = ref(false)
const reading = ref(false)
const error = ref('')
const valid = computed(() => typeof amount.value === 'number' && amount.value > 0 && amount.value <= (info.value?.available ?? 0))

function updateBalances(value: OwnerTransfer) {
  useAuthStore().applyBalance(value.personal)
  emit('transferred', value.wallet)
}

async function load(recover = false) {
  if (busy.value || reading.value) return
  reading.value = true
  error.value = ''
  try {
    info.value = await getOwnerTransfer()
    amount.value = info.value.available || ''
    if (info.value.site_id !== props.siteId) {
      info.value = undefined
      error.value = t('partner.ownerTransfer.changed')
      return
    }
    if (recover && info.value.entry_id) updateBalances(info.value)
  } catch (err) {
    info.value = undefined
    error.value = extractApiErrorMessage(err, t('partner.loadFailed'))
  } finally {
    reading.value = false
  }
}

async function submit() {
  if (busy.value || reading.value || !valid.value || typeof amount.value !== 'number') return
  const value = amount.value
  if (!window.confirm(t('partner.ownerTransfer.confirm', { amount: value, site: props.site }))) return
  busy.value = true
  error.value = ''
  try {
    const receipt = await postOwnerTransfer(props.siteId, value)
    if (receipt.site_id !== props.siteId) {
      info.value = undefined
      error.value = t('partner.ownerTransfer.changed')
      return
    }
    info.value = receipt
    updateBalances(receipt)
  } catch (err) {
    error.value = extractApiErrorMessage(err, t('partner.loadFailed'))
    // An interrupted response can mean the only transfer already committed.
    // Refresh the receipt before offering another confirmation.
    info.value = undefined
  } finally {
    busy.value = false
  }
}

onMounted(() => load())
</script>
