<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore, useAppStore } from '@/stores'
import { isEmailBound } from '@/utils/profileEmailBound'
import BaseDialog from '@/components/common/BaseDialog.vue'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'
import UAlert from './ui/UAlert.vue'
import { enterprise, errorText } from './api'

const { t } = useI18n()
const auth = useAuthStore()
const app = useAppStore()
const name = ref('')
const password = ref('')
const visible = ref(false)
const saving = ref(false)
const issue = ref('')
const bound = computed(() => isEmailBound(auth.user))
const reset = computed(() => app.cachedPublicSettings?.password_reset_enabled)
function close() {
  if (saving.value) return
  password.value = ''
  issue.value = ''
  visible.value = false
}

async function submit() {
  const id = auth.user?.id
  if (saving.value || !id || !password.value || !name.value.trim()) return
  saving.value = true
  issue.value = ''
  try {
    const identity = await enterprise.open(name.value.trim(), password.value)
    auth.applyEnterpriseIdentity(id, identity)
    app.showSuccess(t('enterprise.business') + ' · ' + t('enterprise.owner'))
    visible.value = false
  } catch (error) {
    const reason = (error as { reason?: string }).reason
    if (reason === 'ENTERPRISE_PASSWORD') {
      issue.value = t('enterprise.incorrect')
    } else if (reason === 'ENTERPRISE_NO_PASSWORD') {
      issue.value = t('enterprise.noPassword')
    } else if (reason?.startsWith('ENTERPRISE_')) {
      issue.value = errorText(error, t('enterprise.failedSave'))
    } else {
      try {
        const current = await auth.refreshUser(true)
        if (current.id === id && current.enterprise_role === 'owner') visible.value = false
        else issue.value = t('enterprise.unknown')
      } catch {
        issue.value = t('enterprise.unknown')
      }
    }
  } finally {
    saving.value = false
    password.value = ''
  }
}
</script>

<template>
  <div class="card space-y-4 p-6 text-sm leading-6">
    <p>{{ t('enterprise.intro') }}</p>
    <p class="text-gray-500 dark:text-dark-400">{{ t('enterprise.joinHint') }}</p>
    <form class="max-w-xl space-y-4" @submit.prevent="visible = true">
      <UFormField :label="t('enterprise.company')" required>
        <UInput v-model="name" class="w-full" required autocomplete="organization" />
      </UFormField>
      <UButton type="submit" :disabled="!name.trim()" :label="t('enterprise.open')" />
    </form>
    <BaseDialog :show="visible" :title="t('enterprise.open')" @close="close">
      <form class="space-y-4" @submit.prevent="submit">
        <h3 class="break-words text-base font-semibold">{{ name }}</h3>
        <UAlert color="warning" :description="t('enterprise.confirm')" />
        <UFormField :label="t('enterprise.password')" :error="issue" required>
          <UInput v-model="password" type="password" required class="w-full" autocomplete="current-password" />
        </UFormField>
        <router-link v-if="!bound" to="/profile?tab=account" class="block text-sm text-primary-600 dark:text-primary-400">{{ t('enterprise.bind') }}</router-link>
        <router-link v-else-if="reset" to="/forgot-password" class="block text-sm text-primary-600 dark:text-primary-400">
          {{ t('enterprise.recover') }}
        </router-link>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" :disabled="saving" :label="t('enterprise.cancel')" @click="close" />
          <UButton type="submit" :loading="saving" :disabled="!password" :label="t('enterprise.confirmOpen')" />
        </div>
      </form>
    </BaseDialog>
  </div>
</template>
