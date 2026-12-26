<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'
import { enterprise, errorText, type Member, type Group } from './api'
import { formatQuotaAmount } from './quota'

const props = defineProps<{ member: Member; groups?: Group[]; remaining: number; memberDefault: number }>()
const emit = defineEmits<{ close: []; saved: [member: Member]; suspend: [member: Member] }>()
const { t } = useI18n()
const total = ref<string | number>(props.member.total_limit ?? '')
const daily = ref<string | number>(props.member.daily_limit ?? '')
const concurrency = ref<string | number>(props.member.concurrency || '')
const monthly = ref(props.member.monthly_reset)
const follow = ref(props.member.group_ids === null)
function toggleFollow() {
  if (!follow.value && props.member.group_ids === null && !selected.value.length) {
    selected.value = props.groups?.map(g => g.id) ?? []
  }
}
const selected = ref([...(props.member.group_ids ?? [])])
const busy = ref(false)
const issue = ref('')
const effective = computed(() => Number(concurrency.value) || props.memberDefault)
const capacity = computed(() => props.remaining + props.member.effective)
const tooMany = computed(() => effective.value > capacity.value)
function limited(value: string | number) {
  return value === '' ? null : Number(value)
}
async function save() {
  if (busy.value || tooMany.value) return
  const groupIds = follow.value ? null : selected.value
  const previous = props.member.group_ids
  const includeGroups = JSON.stringify(groupIds) !== JSON.stringify(previous)
  const fields: Partial<Member> = {
    daily_limit: limited(daily.value), total_limit: limited(total.value),
    monthly_reset: total.value === '' ? props.member.monthly_reset : monthly.value, concurrency: Number(concurrency.value),
  }
  if (includeGroups) fields.group_ids = groupIds
  busy.value = true
  issue.value = ''
  try {
    const spending = await enterprise.saveMember(props.member.id, fields)
    emit('saved', { ...props.member, ...fields, ...spending, held: spending.held ?? 0, effective: effective.value })
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failedSave'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseDialog :show="true" :title="t('enterprise.configure')" @close="!busy && emit('close')">
    <form class="space-y-4" @submit.prevent="save">
      <div class="break-all font-medium">{{ member.email }}</div>
      <p v-if="member.held" class="ent-sub">{{ t('enterprise.held') }} {{ formatQuotaAmount(member.held) }}</p>
      <div class="grid gap-3 sm:grid-cols-2">
        <UFormField :label="t('enterprise.total') + ' (¥)'">
          <UInput v-model="total" type="number" min="0" step="any" class="w-full" :placeholder="t('enterprise.unlimited')" />
        </UFormField>
        <UFormField :label="t('enterprise.daily') + ' (¥)'">
          <UInput v-model="daily" type="number" min="0" step="any" class="w-full" :placeholder="t('enterprise.unlimited')" />
        </UFormField>
      </div>
      <label v-if="total !== ''" class="block text-sm">
        {{ t('enterprise.reset') }}
        <select v-model="monthly" class="input mt-1">
          <option :value="true">{{ t('enterprise.monthly') }}</option>
          <option :value="false">{{ t('enterprise.manual') }}</option>
        </select>
        <span v-if="!monthly" class="mt-1 block text-xs text-gray-500 dark:text-dark-400">
          {{ t('enterprise.used') }} {{ formatQuotaAmount(member.total_used) }} · {{ t('enterprise.manualLimitHint') }}
        </span>
      </label>
      <UFormField :label="t('enterprise.concurrency')" :error="tooMany ? t('enterprise.shortage', { count: effective - capacity }) : ''">
        <UInput v-model="concurrency" type="number" min="0" step="1" class="w-full" :placeholder="t('enterprise.default')" />
        <p class="ent-sub mt-1">{{ t('enterprise.default') }} {{ memberDefault }} · {{ t('enterprise.remaining') }} {{ remaining }}</p>
      </UFormField>
      <fieldset class="space-y-2 text-sm">
        <legend class="font-medium">{{ t('enterprise.groups') }}</legend>
        <label class="flex items-center gap-2"><input v-model="follow" type="checkbox" :disabled="!groups" @change="toggleFollow" />{{ t('enterprise.defaultGroups') }}</label>
        <div v-if="!follow" class="max-h-48 space-y-2 overflow-auto rounded-lg bg-gray-50 p-3 dark:bg-dark-700">
          <label v-for="group in groups" :key="group.id" class="flex items-center gap-2 [overflow-wrap:anywhere]">
            <input v-model="selected" type="checkbox" :value="group.id" />{{ group.name }}
          </label>
          <p v-if="!groups" class="ent-sub">{{ t('enterprise.load') }}</p>
          <p v-else-if="!groups.length" class="ent-sub">{{ t('enterprise.noGroups') }}</p>
        </div>
      </fieldset>
      <p class="ent-sub">{{ t('enterprise.allocationNote') }}</p>
      <div class="flex flex-wrap items-center gap-2 text-xs text-gray-500 dark:text-dark-400">
        <span>{{ t('enterprise.manageOther') }}</span>
        <UButton size="xs" color="neutral" variant="outline"
          :disabled="busy" :label="t(member.suspended_by_company ? 'enterprise.resume' : 'enterprise.suspend')" @click="emit('suspend', member)" />
        <span v-if="member.site_disabled || (member.status === 'disabled' && !member.suspended_by_company)">{{ t('enterprise.siteSuspended') }}</span>
      </div>
      <div v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ issue }}</div>
      <div class="flex justify-end gap-2">
        <UButton color="neutral" :label="t('enterprise.cancel')" :disabled="busy" @click="emit('close')" />
        <UButton type="submit" :loading="busy" :disabled="tooMany || (!follow && !groups)" :label="t('enterprise.save')" />
      </div>
    </form>
  </BaseDialog>
</template>
