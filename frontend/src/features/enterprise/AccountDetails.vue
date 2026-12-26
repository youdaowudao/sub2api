<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatQuotaAmount, remainingQuota } from './quota'
import { useAuthStore } from '@/stores/auth'
import { enterprise, type Summary } from './api'
import UBadge from './ui/UBadge.vue'
import EnterpriseNotices from './EnterpriseNotices.vue'
import UButton from './ui/UButton.vue'

defineProps<{ compact?: boolean }>()

const { t } = useI18n()
const auth = useAuthStore()
const info = ref<Summary>()
const failed = ref(false)
const money = (amount: number | null) => amount == null ? t('enterprise.unlimited') : formatQuotaAmount(amount)
function quotaDetails(limit: number | null, used: number, held = 0) {
  if (limit === null) return [t('enterprise.remaining') + ' ' + t('enterprise.unlimited')]
  if (!Number.isFinite(used)) return [t('enterprise.used') + ' —', t('enterprise.remaining') + ' —']
  return [t('enterprise.used') + ' ' + money(used), t('enterprise.remaining') + ' ' + money(remainingQuota(limit, used, held))]
}
const quotas = computed(() => {
  const self = info.value?.self
  if (!self) return []
  return [
    { label: t('enterprise.totalLimit'), amount: money(self.total_limit), details: quotaDetails(self.total_limit, self.total_used, self.held) },
    { label: t('enterprise.dailyLimit'), amount: money(self.daily_limit), details: quotaDetails(self.daily_limit, self.daily_used, self.held) },
  ]
})
let generation = 0
async function load() {
  const current = ++generation
  info.value = undefined
  failed.value = false
  if (!auth.user?.enterprise_id) return
  try {
    const data = await enterprise.summary()
    if (current !== generation) return
    info.value = data
  } catch {
    if (current === generation) failed.value = true
  }
}
watch([() => auth.user?.id, () => auth.user?.enterprise_id, () => auth.user?.enterprise_role], load, { immediate: true })
</script>

<template>
  <section class="enterprise-account min-w-0" :class="compact ? 'hero' : 'rounded-2xl border border-gray-200 bg-white p-5 dark:border-dark-700 dark:bg-dark-800/50'">
    <template v-if="compact && info && info.self.role !== 'owner'">
      <div class="hero-l flex-wrap">
        <span class="font-medium">{{ t('enterprise.quota') }}</span>
        <span class="[overflow-wrap:anywhere]">{{ info.name }}</span>
      </div>
      <p v-if="info.self.held" class="text-xs">{{ t('enterprise.held') }} {{ money(info.self.held) }}</p>
      <div class="grid grid-cols-2 gap-3 text-sm">
        <div v-for="quota in quotas" :key="quota.label" class="min-w-0">
          <span class="text-xs opacity-80">{{ quota.label }}</span>
          <div class="hero-amt num !text-xl font-semibold [overflow-wrap:anywhere]">{{ quota.amount }}</div>
          <div class="flex flex-wrap gap-x-2 text-xs opacity-80">
            <span v-for="text in quota.details" :key="text" class="max-w-full [overflow-wrap:anywhere]">{{ text }}</span>
          </div>
        </div>
      </div>
      <div class="hero-acts items-center justify-between text-sm">
        <span>{{ t('enterprise.effectiveConcurrency') }} {{ info.self.effective }}</span>
        <router-link v-if="info.self.role === 'admin'" to="/enterprise" class="btn btn-o btn-sm">{{ t('enterprise.manage') }}</router-link>
        <router-link v-else to="/usage" class="btn btn-o btn-sm">{{ t('enterprise.selfUsage') }}</router-link>
      </div>
    </template>
    <div v-else-if="info" class="space-y-4">
      <div class="flex flex-wrap items-center gap-3">
        <h2 class="[overflow-wrap:anywhere] text-lg font-semibold text-gray-900 dark:text-white">{{ info.name }}</h2>
        <UBadge :label="t('enterprise.' + info.self.role)" />
        <span v-if="info.self.role === 'owner'" class="text-sm">{{ t('enterprise.effectiveConcurrency') }} {{ info.self.effective }}</span>
        <UButton v-if="info.self.role !== 'member'" class="ml-auto" to="/enterprise" :label="t('enterprise.manage')" />
      </div>
      <!-- 公司停用、本人受限和登录验证待补设的提示位 -->
      <EnterpriseNotices :status="info" />
      <template v-if="info.self.role !== 'owner'">
        <h3 class="font-semibold">{{ t('enterprise.quota') }}</h3>
        <p v-if="info.self.held" class="ent-sub">{{ t('enterprise.held') }} {{ money(info.self.held) }}</p>
        <div class="grid grid-cols-2 gap-4 text-sm sm:grid-cols-3">
          <div v-for="quota in quotas" :key="quota.label" class="min-w-0">
            <div class="text-gray-500 dark:text-dark-400">{{ quota.label }}</div>
            <div class="mt-1 text-lg font-semibold tabular-nums [overflow-wrap:anywhere]">{{ quota.amount }}</div>
            <div class="flex flex-wrap gap-x-2 text-xs text-gray-500 dark:text-dark-400">
              <span v-for="text in quota.details" :key="text" class="max-w-full [overflow-wrap:anywhere]">{{ text }}</span>
            </div>
          </div>
          <div>
            <div class="text-gray-500 dark:text-dark-400">{{ t('enterprise.effectiveConcurrency') }}</div>
            <div class="mt-1 text-lg font-semibold tabular-nums">{{ info.self.effective }}</div>
          </div>
        </div>
        <div class="flex flex-wrap items-center gap-2 text-sm">
          <template v-if="info.self.role === 'member'">
            {{ t('enterprise.groupScope') }}
            <UBadge v-for="group in info.groups" :key="group.id" color="neutral" :label="group.name" />
            <span v-if="!info.groups?.length">{{ t('enterprise.noGroups') }}</span>
          </template>
          <template v-else>
            {{ t('enterprise.groupScope') }}
            <span v-if="info.self.group_ids === null">{{ t('enterprise.defaultGroups') }}</span>
            <span v-else-if="!info.self.group_ids.length">{{ t('enterprise.noGroups') }}</span>
            <UBadge v-for="name in info.self.group_names?.length ? info.self.group_names : info.self.group_ids?.map(id => '#' + id)" :key="name" color="neutral" :label="name" />
          </template>
        </div>
        <div class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-100 pt-3 text-sm dark:border-dark-700">
          <div class="flex gap-4 text-primary-600 dark:text-primary-400">
            <router-link to="/keys">{{ t('nav.apiKeys') }}</router-link>
            <router-link to="/usage">{{ t('enterprise.selfUsage') }}</router-link>
          </div>
        </div>
      </template>
    </div>
    <div v-if="failed" class="flex items-center gap-3 text-sm" role="alert">
      {{ t('enterprise.failed') }}
      <button v-if="compact" type="button" class="btn btn-w btn-sm" @click="load">{{ t('enterprise.retry') }}</button>
      <UButton v-else size="sm" :label="t('enterprise.retry')" @click="load" />
    </div>
    <div v-else-if="!info" class="text-sm dark:text-dark-400" :class="compact ? 'text-white/80' : 'text-gray-500'">{{ t('enterprise.load') }}</div>
  </section>
</template>
