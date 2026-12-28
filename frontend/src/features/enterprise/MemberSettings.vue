<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'
import { enterprise, errorText, type Member, type Group, type Members, type MemberDefaults } from './api'
import { formatQuotaAmount } from './quota'

const props = defineProps<{
  member?: Member
  defaults?: Members
  groups?: Group[]
  remaining: number
  memberDefault: number
}>()
const emit = defineEmits<{
  close: []
  saved: [member: Member]
  defaultsSaved: [settings: MemberDefaults]
  suspend: [member: Member]
}>()
const { t } = useI18n()
const initial = props.member ?? props.defaults!.member_defaults
const total = ref<string | number>(initial.total_limit ?? '')
const daily = ref<string | number>(initial.daily_limit ?? '')
const concurrency = ref<string | number>(initial.concurrency || '')
const monthly = ref(initial.monthly_reset)
const follow = ref(initial.group_ids === null)
const selected = ref([...(initial.group_ids ?? [])])
const unavailableGroups = computed(() => {
  if (!props.defaults || !props.groups || follow.value) return []
  const available = new Set(props.groups.map(group => group.id))
  return selected.value.filter(id => !available.has(id))
})
function toggleFollow() {
  if (!follow.value && initial.group_ids === null && !selected.value.length) {
    selected.value = props.groups?.map(g => g.id) ?? []
  }
}
const busy = ref(false)
const issue = ref('')
const effective = computed(() => Number(concurrency.value) || props.memberDefault)
const capacity = computed(() => props.member ? props.remaining + props.member.effective : props.defaults!.concurrency_limit)
const tooMany = computed(() => effective.value > capacity.value)
function placeholder(siteAmount?: number) {
  return siteAmount == null ? t('enterprise.unlimited') : t('enterprise.followSite', { amount: formatQuotaAmount(siteAmount) })
}
function limited(value: string | number) {
  return value === '' ? null : Number(value)
}
async function save() {
  if (busy.value || tooMany.value) return
  const fields: MemberDefaults = {
    daily_limit: limited(daily.value), total_limit: limited(total.value),
    monthly_reset: props.member && total.value === '' ? initial.monthly_reset : monthly.value,
    concurrency: Number(concurrency.value),
    group_ids: follow.value ? null : selected.value,
  }
  busy.value = true
  issue.value = ''
  try {
    if (!props.member) {
      await enterprise.saveMemberDefaults(fields)
      emit('defaultsSaved', fields)
      return
    }
    const changes: Partial<Member> = { ...fields }
    if (JSON.stringify(fields.group_ids) === JSON.stringify(initial.group_ids)) delete changes.group_ids
    const spending = await enterprise.saveMember(props.member.id, changes)
    emit('saved', { ...props.member, ...changes, ...spending, held: spending.held ?? 0, effective: effective.value })
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failedSave'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseDialog :show="true" :title="t(member ? 'enterprise.configure' : 'enterprise.memberDefaults')" @close="!busy && emit('close')">
    <form class="space-y-4" @submit.prevent="save">
      <div v-if="member" class="break-all font-medium">{{ member.email }}</div>
      <p v-else class="ent-sub">{{ t('enterprise.memberDefaultsHint') }}</p>
      <p v-if="member?.held" class="ent-sub">{{ t('enterprise.held') }} {{ formatQuotaAmount(member.held) }}</p>
      <div class="grid gap-3 sm:grid-cols-2">
        <UFormField :label="t(monthly ? 'enterprise.monthlyQuotaLimit' : 'enterprise.totalLimit') + ' (¥)'">
          <UInput v-model="total" type="number" min="0" step="any" class="w-full" :placeholder="placeholder(defaults?.site_total_limit)" />
        </UFormField>
        <UFormField :label="t('enterprise.daily') + ' (¥)'">
          <UInput v-model="daily" type="number" min="0" step="any" class="w-full" :placeholder="placeholder(defaults?.site_daily_limit)" />
        </UFormField>
      </div>
      <label v-if="defaults || total !== ''" class="block text-sm">
        {{ t('enterprise.reset') }}
        <select v-model="monthly" class="input mt-1">
          <option :value="true">{{ t('enterprise.monthly') }}</option>
          <option :value="false">{{ t('enterprise.manual') }}</option>
        </select>
        <span v-if="!monthly" class="mt-1 block text-xs text-gray-500 dark:text-dark-400">
          <template v-if="member">{{ t('enterprise.used') }} {{ formatQuotaAmount(member.total_used) }} · </template>{{ t('enterprise.manualLimitHint') }}
        </span>
      </label>
      <UFormField :label="t('enterprise.concurrency')" :error="tooMany ? t('enterprise.shortage', { count: effective - capacity }) : ''">
        <UInput v-model="concurrency" type="number" min="0" step="1" class="w-full" :placeholder="t('enterprise.default')" />
        <p class="ent-sub mt-1">{{ t('enterprise.default') }} {{ memberDefault }} · {{ t('enterprise.remaining') }} {{ remaining }}</p>
        <p v-if="defaults && effective > remaining && !tooMany" class="mt-1 text-xs text-amber-700 dark:text-amber-300">{{ t('enterprise.newMemberCapacity') }}</p>
      </UFormField>
      <fieldset class="space-y-2 text-sm">
        <legend class="font-medium">{{ t('enterprise.groups') }}</legend>
        <label class="flex items-center gap-2"><input v-model="follow" type="checkbox" :disabled="!groups" @change="toggleFollow" />{{ t('enterprise.defaultGroups') }}</label>
        <div v-if="!follow" class="max-h-48 space-y-2 overflow-auto rounded-lg bg-gray-50 p-3 dark:bg-dark-700">
          <label v-for="id in unavailableGroups" :key="id" class="flex items-center gap-2 text-amber-700 dark:text-amber-300">
            <input v-model="selected" type="checkbox" :value="id" />#{{ id }} {{ t('enterprise.unavailableGroup') }}
          </label>
          <label v-for="group in groups" :key="group.id" class="flex items-center gap-2 [overflow-wrap:anywhere]">
            <input v-model="selected" type="checkbox" :value="group.id" />{{ group.name }}
          </label>
          <p v-if="!groups" class="ent-sub">{{ t('enterprise.load') }}</p>
          <p v-else-if="!groups.length" class="ent-sub">{{ t('enterprise.noGroups') }}</p>
        </div>
      </fieldset>
      <p class="ent-sub">{{ t('enterprise.allocationNote') }}</p>
      <div v-if="member" class="flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-400">
        <span>{{ t('enterprise.manageOther') }}</span>
        <UButton size="xs" color="neutral" variant="outline"
          :disabled="busy" :label="t(member.suspended_by_company ? 'enterprise.resume' : 'enterprise.suspend')" @click="emit('suspend', member)" />
        <span v-if="member.site_disabled || (member.status === 'disabled' && !member.suspended_by_company)">{{ t('enterprise.siteSuspended') }}</span>
      </div>
      <div v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ issue }}</div>
      <div class="flex justify-end gap-2">
        <UButton color="neutral" :label="t('enterprise.cancel')" :disabled="busy" @click="emit('close')" />
        <UButton type="submit" :loading="busy" :disabled="tooMany || (!follow && !groups) || unavailableGroups.length > 0" :label="t('enterprise.save')" />
      </div>
    </form>
  </BaseDialog>
</template>
