<template>
  <section class="card">
    <div v-if="loading" class="flex items-center justify-center py-12"><LoadingSpinner /></div>
    <div v-else-if="failed" role="alert" class="ci-empty">{{ t('redeem.historyLoadFailed') }} <button type="button" class="btn btn-sec btn-sm" @click="load">{{ t('profile.redesign.retry') }}</button></div>
    <div v-else-if="!records.length" class="ci-empty">{{ t('profile.redesign.noRecharge') }}</div>
    <template v-else>
      <div class="rc-th"><span>{{ t('profile.redesign.postedAt') }}</span><span class="r">{{ t('profile.redesign.amount') }}</span><span>{{ t('profile.redesign.note') }}</span></div>
      <template v-for="group in groups" :key="group.month">
        <div class="rc-mon">{{ monthLabel(group.month) }}</div>
        <div v-for="record in group.records" :key="record.id" class="rc-row">
          <span class="rc-time num">{{ recordTime(record.used_at) }}</span>
          <span class="rc-amt num" :class="{ negative: record.value < 0 }">{{ rechargeAmount(record.value) }}</span>
          <span class="rc-note" :class="{ none: !record.notes }">{{ record.notes || '—' }}</span>
        </div>
      </template>
      <div class="pager"><span>{{ t('profile.redesign.count', { count: records.length }) }}</span><div class="pg">
        <button type="button" :disabled="page === 1" :aria-label="t('profile.redesign.previous')" @click="page--">‹</button>
        <button v-for="p in pages" :key="p" type="button" :class="{ on: page === p }" @click="page = p">{{ p }}</button>
        <button type="button" :disabled="page === pages" :aria-label="t('profile.redesign.next')" @click="page++">›</button>
      </div></div>
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { redeemAPI, type RedeemHistoryItem } from '@/api/redeem'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import { filterRechargeRecords, groupRechargeRecords, rechargeAmount } from '@/utils/rechargeRecords'
const emit = defineEmits<{ count: [value: number | null] }>()
const { t, locale } = useI18n()
const records = ref<RedeemHistoryItem[]>([])
const loading = ref(false)
const failed = ref(false)
const page = ref(1)
const pages = computed(() => Math.ceil(records.value.length / 10))
const groups = computed(() => groupRechargeRecords(records.value, page.value))
const monthLabel = (month: string) => month === '—' ? month : t('profile.redesign.month', { year: month.slice(0,4), month: Number(month.slice(5)) })
function recordTime(value: string) {
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return '—'
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(date.getMonth()+1)}-${pad(date.getDate())} ${new Intl.DateTimeFormat(locale?.value || undefined,{weekday:'short'}).format(date)} ${pad(date.getHours())}:${pad(date.getMinutes())}`
}
async function load() {
  if (loading.value) return
  loading.value = true
  failed.value = false
  emit('count', null)
  try {
    const result = await redeemAPI.getHistory(1, 100)
    records.value = filterRechargeRecords(result.items)
    page.value = 1
    emit('count', records.value.length)
  } catch {
    failed.value = true
  } finally {
    loading.value = false
  }
}
onMounted(load)
</script>
