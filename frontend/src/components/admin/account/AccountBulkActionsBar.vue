<template>
  <div v-if="selectedIds.length" class="flex flex-wrap items-center justify-between gap-2 bg-primary-50 px-3 py-2 dark:bg-primary-900/20">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1">
      <span class="text-sm font-medium text-primary-900 dark:text-primary-100">
        {{ t(allResultsSelected ? 'admin.accounts.bulkActions.selectedAll' : 'admin.accounts.bulkActions.selected', { count: selectedIds.length }) }}
      </span>
      <button
        v-if="!allResultsSelected && totalResults > selectedIds.length"
        type="button"
        :disabled="selectingAll"
        class="bulk-action-link"
        @click="$emit('select-all-results')"
      >
        {{ selectingAll
          ? t('admin.accounts.bulkActions.selectingAll')
          : t('admin.accounts.bulkActions.selectAllResults', { count: totalResults }) }}
      </button>
      <button type="button" class="bulk-action-link" @click="$emit('select-page')">{{ t('admin.accounts.bulkActions.selectCurrentPage') }}</button>
      <button type="button" class="bulk-action-link" @click="$emit('clear')">{{ t('admin.accounts.bulkActions.clear') }}</button>
    </div>
    <div class="flex items-center gap-2">
      <button type="button" data-testid="account-bulk-edit-selected" class="btn btn-primary btn-sm" @click="$emit('edit-selected')">{{ t('admin.accounts.bulkActions.edit') }}</button>
      <Select
        class="bulk-action-menu"
        :model-value="null"
        :options="actions"
        :aria-label="t('admin.accounts.moreActions')"
        :searchable="false"
        keep-dropdown-width
        @change="runAction"
      >
        <template #selected>{{ t('common.more') }}</template>
      </Select>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Select, { type SelectOption } from '@/components/common/Select.vue'

const props = defineProps<{
  selectedIds: number[]
  scheduleBusy?: boolean
  totalResults: number
  selectingAll: boolean
  allResultsSelected: boolean
}>()

const emit = defineEmits<{
  delete: []
  'edit-selected': []
  clear: []
  'select-page': []
  'select-all-results': []
  'toggle-schedulable': [enabled: boolean]
  'reset-status': []
  'refresh-token': []
  'probe-upstream-billing': []
}>()
const { t } = useI18n()

const actions = computed(() => [
  { value: 'delete', label: t('admin.accounts.bulkActions.delete'), run: () => emit('delete') },
  { value: 'reset', label: t('admin.accounts.bulkActions.resetStatus'), run: () => emit('reset-status') },
  { value: 'refresh', label: t('admin.accounts.bulkActions.refreshToken'), run: () => emit('refresh-token') },
  { value: 'probe', label: t('admin.accounts.bulkActions.probeUpstreamBilling'), run: () => emit('probe-upstream-billing') },
  { value: 'enable', label: t('admin.accounts.bulkActions.enableScheduling'), disabled: props.scheduleBusy, run: () => emit('toggle-schedulable', true) },
  { value: 'disable', label: t('admin.accounts.bulkActions.disableScheduling'), disabled: props.scheduleBusy, run: () => emit('toggle-schedulable', false) },
])
const runAction = (value: SelectOption['value']) => {
  const action = actions.value.find(item => item.value === value)
  if (!action?.disabled) action?.run()
}
</script>

<style scoped>
.bulk-action-link {
  @apply text-xs font-medium text-primary-700 hover:underline disabled:cursor-not-allowed disabled:opacity-60 dark:text-primary-300;
}
.bulk-action-menu :deep(.select-trigger) {
  @apply rounded-lg px-2.5 py-1.5 text-xs;
}
</style>
