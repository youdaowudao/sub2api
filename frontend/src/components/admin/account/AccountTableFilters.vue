<template>
  <div class="account-filters relative flex min-w-0 flex-[1_1_44rem] flex-wrap items-center gap-2">
    <div class="flex min-w-0 max-w-full flex-none flex-wrap items-center gap-2">
      <AdminGroupPicker
        :disabled="disabled"
        :model-value="filters.group"
        :aria-label="t('admin.accounts.columns.groups')"
        class="account-group-picker w-[200px] min-w-0 max-w-full"
        :groups="groups ?? []"
        :special-options="specialGroupOptions"
        :options="gOpts"
        @update:model-value="updateGroup"
        @change="$emit('change')"
      />
      <slot name="group-status" />
      <div v-if="groupOptionsLoading || groupOptionsError" class="basis-full text-xs text-gray-500" role="status">
        <span v-if="groupOptionsLoading">{{ t('common.loading') }}</span>
        <button v-else type="button" class="text-amber-600" @click="$emit('retry-groups')">{{ t('admin.accounts.groupOptionsFailed') }} {{ t('admin.accounts.groupOptionsRetry') }}</button>
      </div>
    </div>
    <SearchInput
      :model-value="searchQuery"
      :placeholder="t('admin.accounts.searchAccounts')"
      class="min-w-32 max-w-72 !w-auto flex-[1_1_9rem]"
      @update:model-value="$emit('update:searchQuery', $event)"
    />
    <Select :disabled="disabled" :model-value="filters.platform" :aria-label="t('admin.accounts.allPlatforms')" class="min-w-28 max-w-36 flex-1 sm:flex-none" :options="pOpts" @update:model-value="updatePlatform" @change="$emit('change')" />
    <Select :disabled="disabled" :model-value="filters.status" :aria-label="t('admin.accounts.allStatus')" class="min-w-28 max-w-36 flex-1 sm:flex-none" :options="sOpts" @update:model-value="updateStatus" @change="$emit('change')" />
    <details ref="filtersPanel" class="shrink-0" @keydown.esc="closeFilters">
      <summary class="btn btn-secondary btn-sm min-h-9 cursor-pointer list-none [&::-webkit-details-marker]:hidden">
        {{ t('admin.accounts.filters') }}
        <span v-if="filters.type || filters.privacy_mode" class="h-1.5 w-1.5 rounded-full bg-primary-500" aria-hidden="true"></span>
        <Icon name="chevronDown" size="xs" aria-hidden="true" />
      </summary>
      <div class="absolute inset-x-0 top-full z-40 mt-1 grid gap-2 rounded-lg border border-gray-200 bg-white p-2 shadow-lg dark:border-dark-700 dark:bg-dark-800 sm:left-auto sm:w-64">
        <Select :disabled="disabled" :model-value="filters.type" :aria-label="t('admin.accounts.allTypes')" :options="tOpts" @update:model-value="updateType" @change="$emit('change')" />
        <Select :disabled="disabled" :model-value="filters.privacy_mode" :aria-label="t('admin.accounts.allPrivacyModes')" :options="privacyOpts" @update:model-value="updatePrivacyMode" @change="$emit('change')" />
        <button v-if="!located" type="button" class="btn btn-secondary btn-sm" data-testid="account-default-group" :disabled="disabled" @click="$emit('set-default-group', filters.group)">
          {{ filters.group === defaultGroup && defaultGroup !== '' ? t('admin.accounts.cancelDefaultGroup') : t('admin.accounts.setDefaultGroup') }}
        </button>
        <span v-if="defaultGroup" class="break-words px-1 text-xs text-gray-500">{{ t('admin.accounts.currentDefaultGroup', { name: defaultGroupLabel }) }}</span>
      </div>
    </details>
  </div>
</template>

<script setup lang="ts">
import { buildAdminGroupSelectOptions } from '@/utils/groupDisplay'

import { onClickOutside } from '@vueuse/core'
import Icon from '@/components/icons/Icon.vue'
import { computed, ref } from 'vue'; import { useI18n } from 'vue-i18n'; import Select from '@/components/common/Select.vue'; import SearchInput from '@/components/common/SearchInput.vue'
import type { AdminGroupOption } from '@/types'
import AdminGroupPicker from '@/components/admin/AdminGroupPicker.vue'
import { CONCRETE_PLATFORM_OPTIONS } from '@/constants/platforms'
const props = defineProps<{ searchQuery: string; filters: Record<string, any>; groups?: AdminGroupOption[]; defaultGroup?: string; located?: boolean; disabled?: boolean; groupOptionsLoading?: boolean; groupOptionsError?: boolean }>()
const emit = defineEmits(['update:searchQuery', 'update:filters', 'change', 'set-default-group', 'retry-groups']); const { t } = useI18n()
const filtersPanel = ref<HTMLDetailsElement | null>(null)
const closeFilters = (event?: KeyboardEvent) => {
  if (!filtersPanel.value?.open) return
  filtersPanel.value.open = false
  if (event) filtersPanel.value.querySelector('summary')?.focus()
}
onClickOutside(filtersPanel, () => closeFilters(), { ignore: ['.select-dropdown-portal'] })
const updatePlatform = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, platform: value }) }
const updateType = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, type: value }) }
const updateStatus = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, status: value }) }
const updatePrivacyMode = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, privacy_mode: value }) }
const updateGroup = (value: string | number | boolean | null) => { emit('update:filters', { ...props.filters, group: value }) }
const pOpts = computed(() => [{ value: '', label: t('admin.accounts.allPlatforms') }, ...CONCRETE_PLATFORM_OPTIONS])
const tOpts = computed(() => [{ value: '', label: t('admin.accounts.allTypes') }, { value: 'oauth', label: t('admin.accounts.oauthType') }, { value: 'setup-token', label: t('admin.accounts.setupToken') }, { value: 'apikey', label: t('admin.accounts.apiKey') }, { value: 'bedrock', label: 'AWS Bedrock' }])
const sOpts = computed(() => [{ value: '', label: t('admin.accounts.allStatus') }, { value: 'active', label: t('admin.accounts.status.active') }, { value: 'inactive', label: t('admin.accounts.status.inactive') }, { value: 'error', label: t('admin.accounts.status.error') }, { value: 'rate_limited', label: t('admin.accounts.status.rateLimited') }, { value: 'temp_unschedulable', label: t('admin.accounts.status.tempUnschedulable') }, { value: 'unschedulable', label: t('admin.accounts.status.unschedulable') }])
const privacyOpts = computed(() => [
  { value: '', label: t('admin.accounts.allPrivacyModes') },
  { value: '__unset__', label: t('admin.accounts.privacyUnset') },
  { value: 'training_off', label: 'Privacy' },
  { value: 'training_set_cf_blocked', label: 'CF' },
  { value: 'training_set_failed', label: 'Fail' }
])
const specialGroupOptions = computed(() => [
  { value: '', label: t('admin.accounts.allGroups') },
  { value: 'ungrouped', label: t('admin.accounts.ungroupedGroup') },
])
const gOpts = computed(() => [
  ...specialGroupOptions.value,
  ...buildAdminGroupSelectOptions(props.groups || [], g => ({ value: String(g.id), label: g.name }), t)
])
const defaultGroupLabel = computed(() => props.defaultGroup === 'ungrouped' ? t('admin.accounts.ungroupedGroup') : props.groups?.find(g => String(g.id) === props.defaultGroup)?.name || '#' + props.defaultGroup)
</script>

<style scoped>
.account-group-picker :deep(button.input) {
  @apply h-9 px-2.5 py-0;
}

.account-filters :deep(.select-trigger) {
  @apply min-h-9 px-2.5 py-1.5;
}
.account-filters :deep(input.input) {
  @apply min-h-9 py-1.5;
}
</style>
