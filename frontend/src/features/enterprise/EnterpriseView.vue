<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAuthStore } from '@/stores/auth'
import { formatBalance } from '@/utils/dashboardMetrics'
import { formatDateTimeToMinute } from '@/utils/format'
import UButton from './ui/UButton.vue'
import UInput from './ui/UInput.vue'
import UFormField from './ui/UFormField.vue'
import UBadge from './ui/UBadge.vue'
import UTabs from './ui/UTabs.vue'
import MembersPanel from './MembersPanel.vue'
import PreviewPanels from './PreviewPanels.vue'
import { enterprise, errorText, type Summary } from './api'
import './enterprise.css'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const manager = computed(() => auth.user?.enterprise_role === 'owner' || auth.user?.enterprise_role === 'admin')
const sections = ['overview', 'members', 'usage', 'finance', 'settings']
const tabs = computed(() => sections.map(value => ({ value, label: t('enterprise.' + value) })))
const active = computed(() => sections.find(x => x === route.query.tab) || 'overview')
const period = computed(() => ['today', 'week', 'month'].find(x => x === route.query.period) || 'week')
const info = ref<Summary>()
const company = ref('')
const failed = ref(false)
const rename = ref(false)
const name = ref('')
const busy = ref(false)
const issue = ref('')
const roles = ['owner', 'admin', 'member'] as const
let generation = 0

function select(value: string | number, role?: string) {
  void router.push({ query: { tab: String(value), period: period.value, role } })
}
async function load() {
  const current = ++generation
  failed.value = false
  try {
    const result = await enterprise.summary()
    if (current === generation) {
      info.value = result
      company.value = result.name
    }
  } catch {
    if (current === generation) failed.value = true
  }
}
watch([() => auth.user?.id, () => auth.user?.enterprise_id, () => auth.user?.enterprise_role], () => {
  generation++
  company.value = ''
  info.value = undefined
  rename.value = false
  if (!manager.value) void router.replace('/dashboard')
}, { immediate: true })
watch([active, () => auth.user?.id, () => auth.user?.enterprise_id, () => auth.user?.enterprise_role], () => {
  if (manager.value && (active.value === 'overview' || active.value === 'settings')) void load()
  else generation++
}, { immediate: true })

async function saveName() {
  const submitted = name.value.trim()
  if (busy.value || !submitted || !info.value) return
  const account = auth.user?.id
  busy.value = true
  issue.value = ''
  try {
    await enterprise.rename(submitted)
    if (account !== auth.user?.id) return
    generation++
    failed.value = false
    company.value = submitted
    if (info.value) info.value.name = company.value
    rename.value = false
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failedSave'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <AppLayout>
    <div v-if="manager" class="enterprise-page">
      <div class="flex min-w-0 flex-wrap items-center gap-3">
        <h2 class="[overflow-wrap:anywhere]">{{ company || t('enterprise.enterprise') }}</h2>
        <UBadge class="shrink-0" :label="t('enterprise.' + auth.user?.enterprise_role)" />
      </div>
      <!-- 公司停用、本人受限和登录验证待补设的提示位 -->
      <div role="status" class="empty:hidden" data-enterprise-notices></div>
      <div class="enterprise-nav">
        <UTabs :items="tabs" :model-value="active" :ui="{ list: 'overflow-x-auto whitespace-nowrap scrollbar-hide', trigger: 'shrink-0' }" @update:model-value="select" />
      </div>
      <MembersPanel v-if="active === 'members'" :key="auth.user?.id" @company="company = $event" />
      <PreviewPanels v-else-if="active === 'finance' || active === 'usage'" :section="active" :period="period" />
      <div v-else-if="failed" class="ent-card ent-empty" role="alert">
        {{ t('enterprise.failed') }} <UButton :label="t('enterprise.retry')" @click="load" />
      </div>
      <div v-else-if="!info" class="ent-card ent-empty" role="status">{{ t('enterprise.load') }}</div>
      <template v-else-if="active === 'overview'">
        <div class="ent-heading">
          <h3>{{ t('enterprise.overview') }}</h3>
          <UButton :label="t('enterprise.invite')" icon="user-plus" to="/enterprise?tab=members&invite=1" />
        </div>
        <div class="ent-overview">
          <section class="ent-wallet">
            <div class="ent-sub">{{ t('enterprise.balance') }}</div>
            <div class="ent-amount"><small>¥</small>{{ info.balance == null ? '—' : formatBalance(info.balance) }}</div>
            <div class="ent-sub">{{ t('enterprise.frozen') }} <b>{{ info.frozen == null ? '—' : '¥' + formatBalance(info.frozen) }}</b></div>
            <div class="ent-sub mt-3 mb-4">{{ t('enterprise.pendingAmounts') }}</div>
            <div class="ent-split">
              <div>{{ t('enterprise.allocated') }}<strong>—</strong></div>
              <div>{{ t('enterprise.unallocated') }}<strong>—</strong></div>
            </div>
          </section>
          <section class="ent-card">
            <div class="ent-heading">
              <h3>{{ t('enterprise.concurrency') }}</h3>
              <router-link to="/enterprise?tab=members" class="ent-link">{{ t('enterprise.members') }} →</router-link>
            </div>
            <div class="flex items-baseline gap-2">
              <strong class="text-3xl tabular-nums">{{ info.remaining }}</strong>
              <span class="ent-sub">/ {{ info.concurrency_limit }} · {{ t('enterprise.remaining') }}</span>
            </div>
            <div class="ent-meter"><div :style="{ width: (info.concurrency_limit ? (info.remaining ?? 0) / info.concurrency_limit * 100 : 0) + '%' }" /></div>
            <div class="ent-sub">{{ info.remaining === 0 ? t('enterprise.allUsed') : t('enterprise.assigned') + ' ' + ((info.concurrency_limit ?? 0) - (info.remaining ?? 0)) }}</div>
            <div class="ent-split">
              <div v-for="role in roles" :key="role">{{ t('enterprise.' + role) }}<strong>{{ info.counts?.[role] ?? 0 }}</strong></div>
            </div>
          </section>
        </div>
        <section class="ent-card space-y-4">
          <div class="ent-heading">
            <h3>{{ t('enterprise.totalUsage') }} <span class="ml-2 font-normal text-gray-400">—</span></h3>
            <select class="input ent-select" :value="period" :aria-label="t('enterprise.period')" @change="router.replace({ query: { ...route.query, period: ($event.target as HTMLSelectElement).value } })">
              <option v-for="item in ['today','week','month']" :key="item" :value="item">{{ t('enterprise.' + item) }}</option>
            </select>
          </div>
          <div class="ent-sub">{{ t('enterprise.usagePending') }}</div>
          <button v-for="role in roles" :key="role" class="ent-row ent-usage-row" @click="select('usage',role)">
            <span>{{ t('enterprise.' + role) }}</span>
            <span>—</span>
            <span class="ent-link">{{ t('enterprise.details') }} →</span>
          </button>
        </section>
      </template>
      <template v-else>
        <section class="ent-card space-y-5">
          <div class="ent-heading">
            <h3>{{ t('enterprise.companyDetails') }}</h3>
            <UButton v-if="info.self.role === 'owner'" color="neutral" variant="outline" :label="t('enterprise.nameChange')" @click="name = info.name; issue = ''; rename = true" />
          </div>
          <div class="ent-row"><span>{{ t('enterprise.company') }}</span><b class="[overflow-wrap:anywhere]">{{ info.name }}</b></div>
          <!-- 公司停用和总账户本人受限的提示位 -->
          <div role="status" class="empty:hidden" data-enterprise-notices></div>
          <div class="ent-row"><span>{{ t('enterprise.owner') }}</span><b class="break-all">{{ info.owner_email }}</b></div>
          <div class="ent-row"><span>{{ t('enterprise.created') }}</span><b>{{ formatDateTimeToMinute(info.created_at) }}</b></div>
        </section>
        <section class="ent-card">
          <h3>{{ t('enterprise.security') }}</h3>
          <div class="ent-row">
            <div>
              <b>{{ t('enterprise.verify') }}</b>
              <p class="ent-sub">{{ t('enterprise.verifyMethod') }}</p>
              <p v-if="info.self.role === 'admin'" class="ent-sub">{{ t('enterprise.ownerOnly') }}</p>
            </div>
            <UButton color="neutral" disabled :label="t('enterprise.pending')" />
          </div>
          <div class="ent-row">
            <span>{{ t('enterprise.reminder') }}</span>
            <UButton color="neutral" disabled :label="t('enterprise.pending')" />
          </div>
        </section>
        <BaseDialog :show="rename" :title="t('enterprise.nameChange')" @close="rename = false">
          <form class="space-y-4" @submit.prevent="saveName">
            <UFormField :label="t('enterprise.company')" :error="issue" required>
              <UInput v-model="name" class="w-full" required :disabled="busy" />
            </UFormField>
            <div class="flex justify-end gap-2">
              <UButton color="neutral" :label="t('enterprise.cancel')" @click="rename = false" />
              <UButton type="submit" :loading="busy" :disabled="!name.trim()" :label="t('enterprise.save')" />
            </div>
          </form>
        </BaseDialog>
      </template>
    </div>
  </AppLayout>
</template>
