<template>
  <section class="card ci-log">
    <div class="card-h"><h3>{{ t('profile.redesign.checkinRecords') }}</h3><span v-if="details && !checkin.loading && details.seconds_until_reset !== 0" class="chip">{{ t('profile.redesign.checkinCount', { count: details.stats.total_days }) }}</span></div>
    <div v-if="checkin.loading || (details && details.seconds_until_reset === 0) || (busy && !failed)" class="flex items-center justify-center py-12"><LoadingSpinner /></div>
    <template v-else-if="checkin.loadError"></template>
    <div v-else-if="checkin.state?.enabled === false" class="ci-empty">{{ t('profile.redesign.noCheckin') }}</div>
    <div v-else-if="!details" class="ci-empty">{{ t('checkin.unavailableShort') }}</div>
    <div v-else-if="failed" role="alert" class="ci-empty">{{ t('checkin.loadFailed') }} <button type="button" class="btn btn-sec btn-sm" @click="retry">{{ t('checkin.retry') }}</button></div>
    <div v-else-if="plan.next" class="flex items-center justify-center py-12"><LoadingSpinner /></div>
    <div v-else-if="!plan.records.length" class="ci-empty">{{ t('profile.redesign.noCheckin') }}</div>
    <template v-else>
      <div class="rc-th"><span>{{ t('profile.redesign.checkinDate') }}</span><span class="r">{{ t('profile.redesign.reward') }}</span><span>{{ t('profile.redesign.note') }}</span></div>
      <template v-for="group in groups" :key="group.month">
        <div class="rc-mon">{{ t('profile.redesign.month', { year: group.month.slice(0,4), month: Number(group.month.slice(5)) }) }}</div>
        <div v-for="record in group.records" :key="record.date" class="rc-row">
          <span class="rc-time num">{{ dateLabel(record.date) }}</span><span class="rc-amt num">+¥{{ record.amount.toFixed(2) }}</span><span class="rc-note" :class="{ none: record.streak <= 1 }">{{ record.streak > 1 ? t('profile.redesign.checkinRun', { count: record.streak }) : '—' }}</span>
        </div>
      </template>
      <div class="pager"><span>{{ t('profile.redesign.count', { count: details.stats.total_days }) }}</span><div class="pg">
        <button type="button" :disabled="page === 1" :aria-label="t('profile.redesign.previous')" @click="page--">‹</button>
        <button v-for="p in pageButtons" :key="p" type="button" :class="{ on: p === page }" @click="page=p">{{ p }}</button>
        <button type="button" :disabled="page >= pages" :aria-label="t('profile.redesign.next')" @click="page++">›</button>
      </div></div>
    </template>
  </section>
</template>
<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DashboardCheckin } from '@/composables/useDashboardCheckin'
import { planCheckinPage } from '@/utils/checkinRuns'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
const { t, locale } = useI18n()
const props = defineProps<{ checkin: DashboardCheckin; visible: boolean }>()
const details = computed(() => props.checkin.details)
const page = ref(1)
const pages = computed(() => Math.max(1, Math.ceil((details.value?.stats.total_days || 0) / 8)))
const pageButtons = computed(() => Array.from({ length: Math.min(5, pages.value) }, (_, i) => Math.max(1, Math.min(page.value-2, pages.value-4)) + i))
const busy = ref(false)
const failedMonth = ref<string | null>(null)
let run = 0
const plan = computed(() => {
  const data = details.value
  return data && data.seconds_until_reset !== 0 ? planCheckinPage(props.checkin.months, data.today.slice(0,7), data.registered_month, data.stats.total_days, page.value) : { records: [], next: null }
})
const failed = computed(() => failedMonth.value !== null && failedMonth.value === plan.value.next)
const groups = computed(() => {
  const map = new Map<string, typeof plan.value.records>()
  for (const record of plan.value.records) {
    const month = record.date.slice(0,7)
    const group = map.get(month) || []
    group.push(record); map.set(month,group)
  }
  return [...map].map(([month, records]) => ({ month, records }))
})
const dateLabel = (date: string) => date.slice(5) + ' ' + new Intl.DateTimeFormat(locale.value, { weekday: 'short', timeZone: 'UTC' }).format(new Date(date+'T00:00:00Z'))
function canLoad() { return props.visible && !props.checkin.loading && !props.checkin.loadError && !!details.value && details.value.seconds_until_reset !== 0 && !failed.value }
async function fill() {
  const token = ++run
  busy.value = false
  if (!canLoad() || !plan.value.next) return
  busy.value = true
  let month: string | null = null
  try {
    while (token === run && canLoad() && plan.value.next) {
      month = plan.value.next
      const result = await props.checkin.ensureMonth(month)
      if (!result) break
    }
  } catch {
    if (token === run && month === plan.value.next) failedMonth.value = month
  } finally {
    if (token === run) busy.value = false
  }
}
function retry() { failedMonth.value = null; void fill() }
// A calendar retry (or a successful check-in) may make the failed month
// irrelevant to this page. Reuse the shared data instead of hiding a complete page.
watch(() => plan.value.next, next => {
  if (failedMonth.value !== null && next !== failedMonth.value) {
    failedMonth.value = null
    void fill()
  }
})
watch(() => props.checkin.loading, loading => {
  if (loading) { failedMonth.value = null; ++run; busy.value = false }
})
watch([() => props.visible, () => props.checkin.loading, () => props.checkin.state, page], () => {
  if (page.value > pages.value) { page.value = pages.value; return }
  void fill()
}, { immediate: true })
onBeforeUnmount(() => { ++run })
</script>
