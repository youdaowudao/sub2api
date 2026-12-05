<template>
  <BaseDialog
    :show="true"
    :title="t('admin.groups.deleteGroup')"
    width="normal"
    :show-close-button="!submitting"
    :close-on-escape="!submitting"
    @close="close"
  >
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-300">
      <p class="whitespace-normal [overflow-wrap:anywhere] font-medium text-gray-900 dark:text-white">{{ t('admin.groups.deletion.source', { name: group.name }) }}</p>
      <div v-if="loading" role="status" data-testid="deletion-loading">{{ t('admin.groups.deletion.loading') }}</div>
      <div v-else-if="previewFailed" role="alert" class="space-y-2" data-testid="deletion-preview-error">
        <p class="text-red-600 dark:text-red-400">{{ t('admin.groups.deletion.previewFailed') }}</p>
        <button type="button" class="btn btn-secondary btn-sm" data-testid="deletion-retry" @click="loadPreview">{{ t('admin.groups.deletion.retry') }}</button>
      </div>
      <template v-else-if="preview">
        <p data-testid="deletion-bound-count">{{ preview.bound_key_count === 0 ? t('admin.groups.deletion.empty') : t('admin.groups.deletion.bound', { count: preview.bound_key_count }) }}</p>
        <p v-if="!simpleMode && !preview.migration_supported" class="text-amber-700 dark:text-amber-300" data-testid="deletion-subscription-warning">
          {{ t('admin.groups.deleteConfirmSubscription', { name: group.name }) }}
        </p>
        <fieldset v-if="preview.bound_key_count > 0" :disabled="submitting || uncertain" class="min-w-0 max-w-full space-y-3">
          <label v-if="preview.migration_supported" class="flex cursor-pointer items-center gap-2">
            <input v-model="mode" name="group-deletion-mode" type="radio" value="migrate" data-testid="deletion-migrate" />
            {{ t('admin.groups.deletion.migrate') }}
          </label>
          <div v-if="preview.migration_supported && mode === 'migrate'" class="space-y-2 pl-5">
            <label for="group-deletion-target" class="input-label">{{ t('admin.groups.deletion.target') }}</label>
            <Select
              id="group-deletion-target"
              v-model="targetId"
              :aria-label="t('admin.groups.deletion.target')"
              expand-groups
              :options="targetOptions"
              :placeholder="t('admin.groups.deletion.target')"
              :disabled="submitting || uncertain || targetOptions.length === 0"
              searchable
              data-testid="deletion-target"
            >
              <template #option="{ option, selected }">
                <GroupOptionItem
                  :name="option.group.name"
                  :platform="option.group.platform"
                  :rate-multiplier="simpleMode ? undefined : option.group.rate_multiplier"
                  :selected="selected"
                  :wrap-name="true"
                />
              </template>
            </Select>
            <p v-if="targetOptions.length === 0" class="text-amber-700 dark:text-amber-300">{{ t('admin.groups.deletion.noTargets') }}</p>
            <p class="text-gray-500 dark:text-gray-400">{{ t('admin.groups.deletion.migrationHint') }}</p>
          </div>
          <label class="flex cursor-pointer items-center gap-2">
            <input v-model="mode" name="group-deletion-mode" type="radio" value="without_migration" data-testid="deletion-without-migration" />
            {{ t('admin.groups.deletion.withoutMigration') }}
          </label>
          <p v-if="mode === 'without_migration'" class="pl-5 text-amber-700 dark:text-amber-300" data-testid="deletion-no-migration-warning">{{ t('admin.groups.deletion.withoutMigrationWarning') }}</p>
        </fieldset>
        <p v-if="preview.bound_key_count === 0 || mode === 'without_migration'" class="text-gray-500 dark:text-gray-400">{{ t('admin.groups.deletion.cleanupWarning') }}</p>
      </template>
      <p v-if="failure" role="alert" class="text-red-600 dark:text-red-400" data-testid="deletion-submit-error">{{ failure }}</p>
    </div>
    <template #footer>
      <div class="flex flex-wrap justify-end gap-3">
        <button type="button" class="btn btn-secondary" :disabled="submitting" data-testid="deletion-cancel" @click="close">{{ t('common.cancel') }}</button>
        <button v-if="uncertain" type="button" class="btn btn-primary" data-testid="deletion-refresh" @click="emit('refresh')">{{ t('admin.groups.deletion.refresh') }}</button>
        <button v-else type="button" class="btn btn-danger" :disabled="!canSubmit" data-testid="deletion-confirm" @click="submit">
          {{ submitting ? t('admin.groups.deletion.submitting') : confirmLabel }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { GroupDeleteOptions, GroupDeletionPreview } from '@/api/admin/groups'
import type { AdminGroup } from '@/types'
import { useAppStore } from '@/stores/app'
import { sortGroupsForDisplay } from '@/utils/groupDisplayOrder'
import { platformLabel } from '@/utils/platformColors'
import { extractApiErrorMessage } from '@/utils/apiError'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import GroupOptionItem from '@/components/common/GroupOptionItem.vue'

const props = defineProps<{ group: AdminGroup; simpleMode: boolean }>()
const emit = defineEmits<{ close: []; deleted: []; refresh: [] }>()
const { t } = useI18n()
const appStore = useAppStore()
const preview = ref<GroupDeletionPreview | null>(null)
const loading = ref(true)
const previewFailed = ref(false)
const mode = ref<'migrate' | 'without_migration'>('migrate')
const targetId = ref<number | null>(null)
const submitting = ref(false)
const uncertain = ref(false)
const failure = ref('')
let previewController: AbortController | undefined
let sequence = 0
let disposed = false

const targetOptions = computed(() => sortGroupsForDisplay(preview.value?.targets ?? []).map(group => ({
  value: group.id,
  label: `${group.name} · ${platformLabel(group.platform)}${!props.simpleMode && group.rate_multiplier !== undefined ? ` · ${group.rate_multiplier}×` : ''}`,
  group
})))
const targetValid = computed(() => targetId.value !== null && targetOptions.value.some(option => option.value === targetId.value))
const canSubmit = computed(() => !loading.value && !previewFailed.value && !!preview.value && !submitting.value && !uncertain.value &&
  (preview.value.bound_key_count === 0 || mode.value === 'without_migration' || (preview.value.migration_supported && targetValid.value)))
const confirmLabel = computed(() => {
  if (!preview.value || preview.value.bound_key_count === 0) return t('common.delete')
  return t(mode.value === 'migrate' ? 'admin.groups.deletion.migrateAndDelete' : 'admin.groups.deletion.directDelete')
})

async function loadPreview() {
  previewController?.abort()
  const controller = new AbortController()
  previewController = controller
  const request = ++sequence
  loading.value = true
  previewFailed.value = false
  try {
    const result = await adminAPI.groups.getDeletionPreview(props.group.id, controller.signal)
    if (controller.signal.aborted || request !== sequence) return
    preview.value = result
    if (!result.migration_supported) mode.value = 'without_migration'
    if (!result.targets.some(group => group.id === targetId.value)) targetId.value = null
  } catch (err: unknown) {
    if (controller.signal.aborted || request !== sequence) return
    const error = err as { reason?: string } | null
    if (error?.reason === 'GROUP_NOT_FOUND') {
      appStore.showError(t('admin.groups.deletion.errors.GROUP_NOT_FOUND'))
      emit('refresh')
      return
    }
    previewFailed.value = true
  } finally {
    if (request === sequence) loading.value = false
  }
}

const refreshReasons = new Set([
  'GROUP_HAS_BOUND_KEYS', 'GROUP_MIGRATION_TARGET_NOT_FOUND', 'GROUP_NOT_ACTIVE', 'SAME_GROUP',
  'GROUP_MIGRATION_TARGET_UNSUPPORTED', 'GROUP_MIGRATION_SOURCE_UNSUPPORTED', 'SIMPLE_MODE_GROUP_NOT_BINDABLE'
])
const knownReasons = new Set([...refreshReasons, 'GROUP_NOT_FOUND', 'GROUP_NOT_EMPTY', 'GROUP_BINDING_BUSY', 'INVALID_GROUP_DELETE_OPTIONS'])

async function submit() {
  if (!canSubmit.value || !preview.value) return
  const options: GroupDeleteOptions = preview.value.bound_key_count === 0
    ? { mode: 'empty' }
    : mode.value === 'migrate' && targetId.value !== null
      ? { mode: 'migrate', target_group_id: targetId.value }
      : { mode: 'without_migration' }
  submitting.value = true
  failure.value = ''
  try {
    const result = await adminAPI.groups.delete(props.group.id, options)
    if (disposed) return
    if (options.mode === 'migrate') {
      appStore.showSuccess(t('admin.groups.deletion.migrated', { count: result.migrated_keys ?? 0 }))
    } else {
      appStore.showSuccess(t('admin.groups.groupDeleted'))
    }
    emit('deleted')
  } catch (err: unknown) {
    if (disposed) return
    const error = err as { status?: number; reason?: string } | null
    const reason = error?.reason ?? ''
    const status = error?.status
    if (!status || status >= 500) {
      uncertain.value = true
      failure.value = t('admin.groups.deletion.uncertain')
    } else if (knownReasons.has(reason)) {
      failure.value = t(`admin.groups.deletion.errors.${reason}`)
      if (reason === 'GROUP_NOT_FOUND') {
        appStore.showError(failure.value)
        emit('refresh')
      } else if (refreshReasons.has(reason)) {
        if (reason === 'GROUP_HAS_BOUND_KEYS') mode.value = 'migrate'
        await loadPreview()
      }
    } else {
      failure.value = extractApiErrorMessage(err, t('admin.groups.failedToDelete'))
    }
  } finally {
    submitting.value = false
  }
}

function close() {
  if (submitting.value) return
  if (uncertain.value) emit('refresh')
  else emit('close')
}

onMounted(loadPreview)
onUnmounted(() => {
  disposed = true
  sequence++
  previewController?.abort()
})
</script>
