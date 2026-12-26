<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatQuotaAmount, remainingQuota } from './quota'
import { useRoute } from 'vue-router'
import { useAuthStore, useAppStore } from '@/stores'
import DataTable from '@/components/common/DataTable.vue'
import Pagination from '@/components/common/Pagination.vue'
import BaseDialog from '@/components/common/BaseDialog.vue'
import ConfirmDialog from '@/components/common/ConfirmDialog.vue'
import UBadge from './ui/UBadge.vue'
import UButton from './ui/UButton.vue'
import UInput from './ui/UInput.vue'
import MemberSettings from './MemberSettings.vue'
import InvitationsPanel from './InvitationsPanel.vue'
import { enterprise, errorText, type Group, type Member, type Members } from './api'

const { t } = useI18n()
const auth = useAuthStore()
const app = useAppStore()
const route = useRoute()
const emit = defineEmits<{ company: [name: string]; status: [members: Members] }>()
const owner = computed(() => auth.user?.enterprise_role === 'owner')
const filters = reactive({ email: '', role: '', status: '', group_id: 0 })
const paging = reactive({ page: 1, page_size: 20 })
const rows = ref<Members>()
const groups = ref<Group[]>()
const loading = ref(false)
const failed = ref(false)
const groupBusy = ref(false)
const groupFailed = ref(false)
const edit = ref<Member>()
const change = ref<Member>()
const saving = ref(false)
const invitations = ref(route.query.invite === '1')
let generation = 0
const columns = computed(() => ['email', 'status', 'limits', 'concurrency', 'groups', 'actions'].map(key => ({
  key,
  label: key === 'limits' ? t('enterprise.daily') + ' / ' + t('enterprise.total') : t('enterprise.' + (key === 'actions' ? 'operation' : key)),
  wrapText: true,
})))
const money = (amount: number | null) => amount == null ? t('enterprise.unlimited') : formatQuotaAmount(amount)
const editable = (m: Member) => m.role === 'member' || (owner.value && m.role === 'admin')
const suspension = ref<Member>()
const changingStatus = ref(false)
async function saveStatus() {
  const member = suspension.value
  if (!member || changingStatus.value) return
  const suspended = !member.suspended_by_company
  changingStatus.value = true
  try {
    await enterprise.suspend(member.id, suspended)
    edit.value = undefined
    suspension.value = undefined
    app.showSuccess(t('enterprise.saved'))
    await load()
  } catch (error) {
    app.showError(errorText(error, t('common.tryAgain')))
    suspension.value = undefined
  } finally {
    changingStatus.value = false
  }
}
async function load() {
  const current = ++generation
  loading.value = true
  failed.value = false
  try {
    const result = await enterprise.members({ ...filters, ...paging })
    if (current === generation) {
      rows.value = result
      emit('company', result.name)
      emit('status', result)
    }
  } catch {
    if (current === generation) failed.value = true
  } finally {
    if (current === generation) loading.value = false
  }
}
async function loadGroups() {
  if (groups.value || groupBusy.value) return
  groupBusy.value = true
  groupFailed.value = false
  try {
    groups.value = await enterprise.groups()
  } catch {
    groupFailed.value = true
  } finally {
    groupBusy.value = false
  }
}
function filter() {
  paging.page = 1
  void load()
}
function reset() {
  Object.assign(filters, { email: '', role: '', status: '', group_id: 0 })
  filter()
}
async function changeRole() {
  if (saving.value || !change.value) return
  const member = change.value
  const next = member.role === 'admin' ? 'member' : 'admin'
  saving.value = true
  try {
    await enterprise.role(member.id, next)
    member.role = next
    change.value = undefined
    if (filters.role) {
      if (rows.value?.items.includes(member)) {
        rows.value.items.splice(rows.value.items.indexOf(member), 1)
        rows.value.total--
      }
    }
    app.showSuccess(t('enterprise.saved'))
  } catch (error) {
    app.showError(errorText(error, t('enterprise.failedSave')))
  } finally {
    saving.value = false
  }
}
function groupSummary(member: Member) {
  if (member.group_ids === null) return t('enterprise.defaultGroups')
  if (member.group_ids.length === 0) return t('enterprise.noGroups')
  if (member.group_names?.length && !groups.value) return member.group_names.join('、')
  return member.group_ids.map(id => groups.value?.find(g => g.id === id)?.name || '#' + id).join('、')
}
function saved(member: Member) {
  edit.value = undefined
  if (!rows.value) return
  const previous = rows.value.items.find(item => item.id === member.id)
  if (!previous) return
  const difference = previous.effective - member.effective
  rows.value.remaining += difference
  Object.assign(previous, member)
  const account = rows.value.items.find(item => item.role === 'owner')
  if (account) account.effective = rows.value.remaining
  if (filters.group_id && member.group_ids && !member.group_ids.includes(filters.group_id)) {
    rows.value.items.splice(rows.value.items.indexOf(previous), 1)
    rows.value.total--
  }
  app.showSuccess(t('enterprise.saved'))
}
watch(() => auth.user?.id, () => {
  rows.value = undefined
  groups.value = undefined
  edit.value = undefined
  change.value = undefined
  suspension.value = undefined
  void load()
}, { immediate: true })
</script>

<template>
  <section class="ent-card space-y-5">
    <div class="ent-heading">
      <div>
        <h3>{{ t('enterprise.members') }}</h3>
        <p class="ent-sub">{{ t('enterprise.allocationNote') }}</p>
      </div>
      <UButton icon="user-plus" :label="t('enterprise.invite')" @click="invitations = true" />
    </div>
    <form class="ent-filters" @submit.prevent="filter">
      <UInput v-model="filters.email" class="w-full" :placeholder="t('enterprise.search')" :aria-label="t('enterprise.search')" />
      <select v-model="filters.role" class="input" :aria-label="t('enterprise.role')" @change="filter">
        <option value="">{{ t('enterprise.role') }} · {{ t('enterprise.all') }}</option>
        <option v-for="role in ['owner','admin','member']" :key="role" :value="role">{{ t('enterprise.' + role) }}</option>
      </select>
      <select v-model="filters.status" class="input" :aria-label="t('enterprise.status')" @change="filter">
        <option value="">{{ t('enterprise.status') }} · {{ t('enterprise.all') }}</option>
        <option value="active">{{ t('common.active') }}</option>
        <option value="disabled">{{ t('common.disabled') }}</option>
      </select>
      <select v-model.number="filters.group_id" class="input" :aria-label="t('enterprise.groups')" @focus="loadGroups" @change="filter">
        <option :value="0">{{ t('enterprise.groups') }} · {{ t('enterprise.all') }}</option>
        <option v-for="g in groups" :key="g.id" :value="g.id">{{ g.name }}</option>
      </select>
      <UButton type="submit" color="neutral" :label="t('common.search')" />
      <UButton variant="ghost" color="neutral" :label="t('enterprise.clear')" @click="reset" />
    </form>
    <div v-if="groupFailed || failed" class="ent-empty" role="alert">
      {{ t('enterprise.failed') }} <UButton :label="t('enterprise.retry')" @click="failed ? load() : loadGroups()" />
    </div>
    <DataTable v-if="!failed" row-key="id" :columns="columns" :data="rows?.items ?? []" :loading="loading">
      <template #empty>{{ t('enterprise.empty') }}</template>
      <template #cell-email="{ row }">
        <div class="whitespace-normal break-all font-medium md:max-w-64">{{ row.email }}</div>
        <UBadge class="mt-1" size="xs" :color="row.role === 'member' ? 'neutral' : 'primary'" :label="t('enterprise.' + row.role)" />
      </template>
      <template #cell-status="{ row }">
        <UBadge :color="row.status === 'active' ? 'success' : 'neutral'" :label="t(row.status === 'active' ? 'common.active' : row.suspended_by_company && row.site_disabled ? 'enterprise.bothSuspended' : row.suspended_by_company ? 'enterprise.suspended' : 'enterprise.siteSuspended')" />
      </template>
      <template #cell-limits="{ row }">
        <span v-if="row.role === 'owner'">—</span>
        <div v-else class="whitespace-normal tabular-nums">
          <div>{{ money(row.daily_limit) }} / {{ money(row.total_limit) }}</div>
          <div v-if="row.daily_limit !== null || row.total_limit !== null" class="text-xs text-gray-500 dark:text-dark-400">
            {{ t('enterprise.used') }}
            <span :class="{ 'text-red-600 dark:text-red-400': row.daily_limit !== null && remainingQuota(row.daily_limit, row.daily_used, row.held) === 0 }">
              {{ row.daily_limit === null || !Number.isFinite(row.daily_used) ? '—' : money(row.daily_used) }}
            </span> /
            <span :class="{ 'text-red-600 dark:text-red-400': row.total_limit !== null && remainingQuota(row.total_limit, row.total_used, row.held) === 0 }">
              {{ row.total_limit === null || !Number.isFinite(row.total_used) ? '—' : money(row.total_used) }}
            </span>
          </div>
          <div v-if="row.held" class="text-xs text-gray-500 dark:text-dark-400">
            {{ t('enterprise.held') }} {{ money(row.held) }}
          </div>
        </div>
      </template>
      <template #cell-concurrency="{ row }">
        {{ row.effective }}
        <span v-if="row.role !== 'owner' && !row.concurrency" class="ent-sub">{{ t('enterprise.default') }}</span>
        <span v-else-if="row.role === 'owner' && row.effective === 0" class="ent-sub">{{ t('enterprise.allUsed') }}</span>
      </template>
      <template #cell-groups="{ row }"><div class="whitespace-normal [overflow-wrap:anywhere] md:max-w-44">{{ groupSummary(row) }}</div></template>
      <template #cell-actions="{ row }">
        <div class="flex flex-wrap gap-1">
          <template v-if="editable(row)">
            <UButton variant="soft" size="sm" :label="t('enterprise.configure')" @click="edit = row; loadGroups()" />
            <UButton v-if="owner" variant="ghost" size="sm" color="neutral" :label="t(row.role === 'member' ? 'enterprise.appoint' : 'enterprise.remove')" @click="change = row" />
          </template>
          <UButton variant="ghost" size="sm" :to="{ path: '/enterprise', query: { tab: 'usage', person: row.id, period: route.query.period } }" :label="t('enterprise.keyUsage')" />
        </div>
      </template>
    </DataTable>
    <Pagination class="ent-pagination" v-if="rows?.total && !failed" :total="rows.total" :page="paging.page" :page-size="paging.page_size" :persist-page-size="false" @update:page="paging.page = $event; load()" @update:page-size="paging.page_size = $event; filter()" />
  </section>
  <MemberSettings v-if="edit && rows" @suspend="suspension = $event" :member="edit" :groups="groups" :remaining="rows.remaining" :member-default="rows.member_default" @close="edit = undefined" @saved="saved" />
  <ConfirmDialog :show="!!suspension" :danger="!suspension?.suspended_by_company"
    :title="t(suspension?.suspended_by_company ? 'enterprise.resume' : 'enterprise.suspend')"
    :message="(suspension?.email || '') + ' · ' + t(suspension?.site_disabled ? 'enterprise.siteRemains' : suspension?.suspended_by_company ? 'enterprise.resumeHint' : 'enterprise.suspendHint')"
    @confirm="saveStatus" @cancel="suspension = undefined" />
  <ConfirmDialog :show="!!change" :title="t(change?.role === 'admin' ? 'enterprise.remove' : 'enterprise.appoint')" :message="(change?.email || '') + ' · ' + t(change?.role === 'admin' ? 'enterprise.removeHint' : 'enterprise.appointHint')" @cancel="change = undefined" @confirm="changeRole" />
  <BaseDialog :show="invitations" :title="t('enterprise.invite')" width="wide" @close="invitations = false">
    <InvitationsPanel v-if="invitations" />
  </BaseDialog>
</template>
