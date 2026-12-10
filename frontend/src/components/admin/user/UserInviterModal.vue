<template>
  <BaseDialog
    :show="true"
    :title="t('admin.users.inviter.manage')"
    :show-close-button="!saving"
    :close-on-escape="!saving"
    @close="$emit('close')"
  >
    <div class="space-y-4">
      <p class="break-all text-sm font-medium">{{ user.email }}</p>
      <p v-if="loading" aria-live="polite">{{ t('common.loading') }}</p>
      <template v-if="loaded">
        <dl class="space-y-2 text-sm">
          <div>
            <dt class="font-medium">{{ t('admin.users.inviter.current') }}</dt>
            <dd class="break-all" data-test="current-inviter">{{ inviterLabel(current) }}</dd>
          </div>
          <div>
            <dt class="font-medium">{{ t('admin.users.inviter.afterSave') }}</dt>
            <dd class="break-all">{{ inviterLabel(proposed) }}</dd>
          </div>
        </dl>
        <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('admin.users.inviter.rebateHelp') }}</p>
        <InviterPicker
          :key="pickerVersion"
          :model-value="selected"
          :disabled="loading || saving || needsReload"
          @update:model-value="selectInviter"
          @unconfirmed="unconfirmed = $event"
        />
        <button
          v-if="current"
          type="button"
          data-test="remove-user-inviter"
          class="btn btn-secondary btn-sm"
          :disabled="loading || saving || needsReload || removeInviter"
          @click="markForRemoval"
        >
          {{ t('admin.users.inviter.unlink') }}
        </button>
      </template>
      <p v-if="message" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ message }}</p>
      <button v-if="needsReload" type="button" data-test="reload-user-inviter" class="btn btn-secondary" :disabled="loading" @click="load">
        {{ t('admin.users.inviter.reload') }}
      </button>
    </div>
    <template #footer>
      <div class="flex justify-end gap-3">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="$emit('close')">
          {{ t('common.cancel') }}
        </button>
        <button type="button" data-test="save-user-inviter" class="btn btn-primary" :disabled="!canSave" @click="save">
          {{ saving ? t('common.saving') : t('common.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { SimpleUser } from '@/api/admin/affiliates'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAppStore } from '@/stores/app'
import type { AdminUser } from '@/types'
import InviterPicker from './InviterPicker.vue'

const props = defineProps<{ user: Pick<AdminUser, 'id' | 'email'> }>()
defineEmits(['close'])
const { t } = useI18n()
const appStore = useAppStore()
const current = ref<SimpleUser | null>(null)
const selected = ref<SimpleUser | null>(null)
const removeInviter = ref(false)
const unconfirmed = ref(false)
const pickerVersion = ref(0)
const saving = ref(false)
const loading = ref(false)
const loaded = ref(false)
const needsReload = ref(false)
const message = ref('')
let active = true

const proposed = computed(() => removeInviter.value ? null : (selected.value ?? current.value))
const canSave = computed(() => loaded.value && !loading.value && !saving.value && !needsReload.value &&
  !unconfirmed.value && proposed.value?.id !== current.value?.id)

onMounted(load)
onBeforeUnmount(() => { active = false })

function inviterLabel(inviter: SimpleUser | null): string {
  if (!inviter) return t('admin.users.inviter.unbound')
  if (!inviter.email) return t('admin.users.inviter.currentUnavailable', { id: inviter.id })
  return t('admin.users.inviter.identity', { email: inviter.email, id: inviter.id })
}

function resetDraft() {
  selected.value = null
  removeInviter.value = false
  unconfirmed.value = false
  pickerVersion.value++
}

function selectInviter(inviter: SimpleUser | null) {
  selected.value = inviter
  removeInviter.value = false
}

function markForRemoval() {
  resetDraft()
  removeInviter.value = true
}

async function load() {
  if (loading.value || saving.value) return
  loading.value = true
  needsReload.value = false
  message.value = ''
  try {
    const inviter = await adminAPI.users.getInviter(props.user.id)
    if (!active) return
    current.value = inviter
    loaded.value = true
    resetDraft()
  } catch (error) {
    if (!active) return
    if ((error as { reason?: string })?.reason === 'USER_NOT_FOUND') {
      loaded.value = false
      message.value = t('admin.users.inviter.targetUnavailable')
    } else {
      message.value = t('admin.users.inviter.loadFailed')
      needsReload.value = true
    }
  } finally {
    loading.value = false
  }
}

async function save() {
  if (!canSave.value) return
  if (proposed.value?.id === props.user.id) {
    message.value = t('admin.users.inviter.self')
    return
  }
  saving.value = true
  message.value = ''
  try {
    const inviter = await adminAPI.users.setInviter(props.user.id, current.value?.id ?? 0, proposed.value?.id ?? 0)
    if (!active) return
    current.value = inviter
    resetDraft()
    appStore.showSuccess(t(inviter ? 'admin.users.inviter.saved' : 'admin.users.inviter.unlinked'))
  } catch (error) {
    if (!active) return
    switch ((error as { reason?: string })?.reason) {
      case 'USER_NOT_FOUND':
      case 'INVITER_REQUIRES_USER_ROLE':
        loaded.value = false
        message.value = t('admin.users.inviter.targetUnavailable')
        break
      case 'INVITER_UNAVAILABLE':
        message.value = t('admin.users.inviter.unavailable')
        break
      case 'INVITER_SELF':
        message.value = t('admin.users.inviter.self')
        break
      case 'INVITER_CHANGE_ROLLED_BACK':
        message.value = t('admin.users.inviter.saveRolledBack')
        break
      case 'INVITER_CHANGED':
        message.value = t('admin.users.inviter.conflict')
        needsReload.value = true
        break
      default:
        message.value = t('admin.users.inviter.saveUnknown')
        needsReload.value = true
    }
  } finally {
    saving.value = false
  }
}
</script>
