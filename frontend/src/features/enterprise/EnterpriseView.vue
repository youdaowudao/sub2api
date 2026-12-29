<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores'
import { formatBalance } from '@/utils/dashboardMetrics'
import { formatDateTimeToMinute } from '@/utils/format'
import UButton from './ui/UButton.vue'
import CompanyNameFields from './CompanyNameFields.vue'
import UBadge from './ui/UBadge.vue'
import UTabs from './ui/UTabs.vue'
import MembersPanel from './MembersPanel.vue'
import LoginPolicy from './LoginPolicy.vue'
import EnterpriseNotices from './EnterpriseNotices.vue'
import FinancePanel from './FinancePanel.vue'
import InvoiceProfiles from './InvoiceProfiles.vue'
import { enterprisePermissions } from './permissions'
import UsagePanel from './UsagePanel.vue'
import { enterprise, errorText, type Summary, type EnterpriseStatus } from './api'
import './enterprise.css'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const app = useAppStore()
const manager = computed(() => enterprisePermissions(auth.user?.enterprise_role).manageCompany)
const sections = ['overview', 'members', 'usage', 'finance', 'settings']
const tabs = computed(() => sections.map(value => ({ value, label: t('enterprise.' + value) })))
const active = computed(() => sections.find(x => x === route.query.tab) || 'overview')
const period = computed(() => ['today', 'week', 'month'].find(x => x === route.query.period) || 'week')
const info = ref<Summary>()
const status = ref<EnterpriseStatus>()
const loginSettings = ref(false)
const company = ref('')
const failed = ref(false)
const rename = ref(false)
const name = ref('')
const shortName = ref('')
const busy = ref(false)
const issue = ref('')
const roles = ['owner', 'admin', 'member'] as const
let generation = 0
onBeforeUnmount(() => { generation++ })

function select(value: string | number) {
  void router.push({ query: { tab: String(value), period: period.value } })
}
async function load() {
  const current = ++generation
  const account = auth.user?.id
  failed.value = false
  try {
    const result = await enterprise.summary(active.value === 'overview' ? period.value : undefined)
    if (current === generation && account === auth.user?.id) {
      info.value = result
      status.value = result
      company.value = result.name
      if (auth.user) {
        auth.user.enterprise_name = result.name
        auth.user.enterprise_short_name = result.short_name
      }
    }
  } catch {
    if (current === generation) failed.value = true
  }
}
watch([() => auth.user?.id, () => auth.user?.enterprise_id, () => auth.user?.enterprise_role], () => {
  generation++
  company.value = ''
  info.value = undefined
  status.value = undefined
  loginSettings.value = false
  rename.value = false
  if (!manager.value) void router.replace('/dashboard')
}, { immediate: true })
watch([active, period, () => auth.user?.id, () => auth.user?.enterprise_id, () => auth.user?.enterprise_role], () => {
  if (manager.value && (active.value === 'overview' || active.value === 'settings')) void load()
  else generation++
}, { immediate: true })

async function saveName() {
  const submitted = name.value.trim()
  const abbreviation = shortName.value.trim()
  if (busy.value || !submitted || !info.value) return
  const account = auth.user?.id
  busy.value = true
  issue.value = ''
  try {
    await enterprise.rename(submitted, abbreviation)
    if (account !== auth.user?.id) return
    generation++
    failed.value = false
    company.value = submitted
    if (auth.user) {
      auth.user.enterprise_name = submitted
      auth.user.enterprise_short_name = abbreviation
    }
    if (info.value) {
      info.value.name = submitted
      info.value.short_name = abbreviation
    }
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
        <h2 :class="{ 'enterprise-name': company }">{{ company || t('enterprise.management') }}</h2>
        <UBadge class="shrink-0" :label="t('enterprise.' + auth.user?.enterprise_role)" />
      </div>
      <EnterpriseNotices :status="status || auth.user || undefined" />
      <div class="enterprise-nav">
        <UTabs :items="tabs" :model-value="active" :ui="{ list: 'overflow-x-auto whitespace-nowrap scrollbar-hide', trigger: 'shrink-0' }" @update:model-value="select" />
      </div>
      <MembersPanel v-if="active === 'members'" :key="auth.user?.id" @company="company = $event" @status="status = $event" />
      <FinancePanel v-else-if="active === 'finance'" :key="auth.user?.id" :period="period" @company="company = $event" @status="status = $event" />
      <UsagePanel v-else-if="active === 'usage'" :key="auth.user?.id" :period="period" @company="company = $event" @status="status = $event" />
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
            <div class="ent-sub mt-3 mb-4">
              {{ t('enterprise.withoutLimit', { count: info.without_limit ?? 0 }) }}
              <p v-if="(info.allocated ?? 0) > (info.balance ?? 0)" class="text-amber-700 dark:text-amber-300">
                {{ t('enterprise.overAllocated', { amount: formatBalance((info.allocated ?? 0) - (info.balance ?? 0)) }) }}
              </p>
            </div>
            <div class="ent-split">
              <div>{{ t('enterprise.allocated') }}<strong>¥{{ formatBalance(info.allocated ?? 0) }}</strong></div>
              <div>{{ t('enterprise.unallocated') }}<strong>¥{{ formatBalance(Math.max(0, (info.balance ?? 0) - (info.allocated ?? 0))) }}</strong></div>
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
        <UsagePanel overview :period="period" :report="info.usage" />
      </template>
      <template v-else>
        <div class="flex flex-wrap gap-2">
          <UButton :label="t('enterprise.companyDetails')" :color="route.query.section === 'invoices' ? 'neutral' : 'primary'" to="/enterprise?tab=settings" />
          <UButton :label="t('enterprise.invoiceProfiles')" :color="route.query.section === 'invoices' ? 'primary' : 'neutral'" to="/enterprise?tab=settings&section=invoices" />
        </div>
        <InvoiceProfiles v-if="route.query.section === 'invoices'" :key="auth.user?.enterprise_id" />
        <section v-else class="ent-card space-y-5">
          <div class="ent-heading">
            <h3>{{ t('enterprise.companyDetails') }}</h3>
            <UButton color="neutral" variant="outline" :label="t('enterprise.nameChange')" @click="name = info.name; shortName = info.short_name || ''; issue = ''; rename = true" />
          </div>
          <div class="ent-row"><span>{{ t('enterprise.fullName') }}</span><b class="enterprise-name">{{ info.name }}</b></div>
          <div class="ent-row"><span>{{ t('enterprise.shortName') }}</span><b :class="{ 'enterprise-name': info.short_name }">{{ info.short_name || '—' }}</b></div>
          <div class="ent-row"><span>{{ t('enterprise.owner') }}</span><b class="break-all">{{ info.owner_email }}</b></div>
          <div class="ent-row"><span>{{ t('enterprise.created') }}</span><b>{{ formatDateTimeToMinute(info.created_at) }}</b></div>
        </section>
        <section v-if="route.query.section !== 'invoices'" class="ent-card">
          <h3>{{ t('enterprise.security') }}</h3>
          <div class="ent-row">
            <div>
              <b>{{ t('enterprise.verify') }}</b>
              <p class="ent-sub">{{ t('enterprise.verifyMethod') }}</p>
              <p v-if="info.self.role === 'admin'" class="ent-sub">{{ t('enterprise.ownerOnly') }}</p>
            </div>
            <div class="flex flex-wrap items-center gap-2">
              <UBadge :color="info.login_required ? 'success' : 'neutral'" :label="t(info.login_required ? 'enterprise.loginOn' : 'enterprise.loginOff')" />
              <UButton v-if="info.self.role === 'owner'" color="neutral" variant="outline" :label="t(info.login_required ? 'enterprise.disableLogin' : 'enterprise.enableLogin')" @click="loginSettings = true" />
            </div>
          </div>
          <div v-if="app.cachedPublicSettings?.balance_low_notify_enabled" class="ent-row">
            <span>{{ t('enterprise.reminder') }}</span>
            <UButton color="neutral" to="/profile?tab=notify" :label="t('enterprise.configure')" />
          </div>
          <div v-if="info.self.role === 'owner'" class="ent-row">
            <span>{{ t('enterprise.account') }}</span>
            <UButton color="neutral" variant="outline" :label="t('enterprise.accountSettings')" to="/profile?tab=enterprise" />
          </div>
        </section>
        <LoginPolicy v-if="loginSettings" :enabled="!!info.login_required" @close="loginSettings = false" @saved="info.login_required = false" />
        <BaseDialog :show="rename" :title="t('enterprise.nameChange')" @close="rename = false">
          <form class="space-y-4" @submit.prevent="saveName">
            <CompanyNameFields v-model:name="name" v-model:short-name="shortName" :disabled="busy" :error="issue" />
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
