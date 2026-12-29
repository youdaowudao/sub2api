<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { useAuthStore, useAppStore } from '@/stores'
import { isEmailBound } from '@/utils/profileEmailBound'
import BaseDialog from '@/components/common/BaseDialog.vue'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'
import UAlert from './ui/UAlert.vue'
import CompanyNameFields from './CompanyNameFields.vue'
import { enterprise, errorText } from './api'

const { t } = useI18n()
const props = defineProps<{ company?: string }>()
const auth = useAuthStore()
const router = useRouter()
const app = useAppStore()
const name = ref('')
const shortName = ref('')
const password = ref('')
const token = ref('')
const code = ref('')
const email = ref('')
const viaEmail = ref(false)
const personal = computed(() => auth.user?.enterprise_role === 'owner')
const companyName = computed(() => personal.value ? props.company || auth.user?.enterprise_name : name.value.trim())
const action = computed(() => t(personal.value ? 'enterprise.restorePersonal' : 'enterprise.open'))
const visible = ref(false)
const saving = ref(false)
const issue = ref('')
const bound = computed(() => isEmailBound(auth.user))
const reset = computed(() => app.cachedPublicSettings?.password_reset_enabled)
function close() {
  if (saving.value) return
  password.value = token.value = code.value = ''
  issue.value = ''
  visible.value = false
}

async function submit() {
  const id = auth.user?.id
  if (saving.value || !id || !password.value || (!personal.value && !name.value.trim()) || (token.value && code.value.length !== 6)) return
  const restoring = personal.value
  saving.value = true
  issue.value = ''
  try {
    const result = await enterprise.switchIdentity(restoring, name.value.trim(), shortName.value.trim(), password.value, token.value, code.value)
    if (auth.user?.id !== id) return
    if ('requires_2fa' in result) {
      token.value = result.temp_token
      viaEmail.value = result.email_code
      email.value = result.user_email_masked
      return
    }
    const { login_required, ...identity } = result
    if (login_required) {
      auth.clearAuth()
      app.showSuccess(t('enterprise.signInAgain'))
      await router.replace('/login')
      return
    }
    auth.applyEnterpriseIdentity(id, restoring ? { ...identity, enterprise_id: undefined, enterprise_role: undefined } : identity)
    app.showSuccess(restoring ? t('enterprise.personal') : t('enterprise.business') + ' · ' + t('enterprise.owner'))
    visible.value = false
    name.value = ''
    shortName.value = ''
  } catch (error) {
    const reason = (error as { reason?: string }).reason
    if (reason !== 'ENTERPRISE_VERIFICATION_FAILED') token.value = ''
    if (reason === 'ENTERPRISE_PASSWORD') {
      issue.value = t('enterprise.incorrect')
    } else if (reason === 'ENTERPRISE_NO_PASSWORD') {
      issue.value = t('enterprise.noPassword')
    } else if (reason?.startsWith('ENTERPRISE_')) {
      issue.value = errorText(error, t('enterprise.failedSave'))
    } else {
      try {
        const current = await auth.refreshUser(true)
        if (current.id === id && !!current.enterprise_id !== restoring) visible.value = false
        else issue.value = t('enterprise.unknown')
      } catch {
        issue.value = t('enterprise.unknown')
      }
    }
  } finally {
    saving.value = false
    code.value = ''
    if (!visible.value || (issue.value && !token.value)) password.value = ''
    if (!visible.value) token.value = ''
  }
}
</script>

<template>
  <div class="card space-y-4 p-6 text-sm leading-6">
    <div v-if="personal" class="flex flex-wrap items-center gap-3">
      <UButton :label="t('enterprise.manage')" to="/enterprise" />
      <UButton color="neutral" variant="outline" :label="action" @click="visible = true" />
    </div>
    <template v-else>
      <p>{{ t('enterprise.intro') }}</p>
      <p class="text-gray-500 dark:text-dark-400">{{ t('enterprise.joinHint') }}</p>
      <form class="max-w-xl space-y-4" @submit.prevent="visible = true">
        <CompanyNameFields v-model:name="name" v-model:short-name="shortName" />
        <UButton type="submit" :disabled="!name.trim()" :label="t('enterprise.open')" />
      </form>
    </template>
    <BaseDialog :show="visible" :title="action" @close="close">
      <form class="space-y-4" @submit.prevent="submit">
        <h3 v-if="companyName" class="enterprise-name text-base font-semibold">{{ companyName }}</h3>
        <p v-if="!personal && shortName.trim()" class="text-sm">{{ t('enterprise.shortName') }} <b class="enterprise-name">{{ shortName.trim() }}</b></p>
        <i18n-t v-if="personal" keypath="enterprise.restoreHint" scope="global" tag="p" class="whitespace-pre-line">
          <template #name>
            <span v-if="companyName" class="enterprise-name">{{ companyName }}</span>
            <span v-else>{{ t('enterprise.enterprise') }}</span>
          </template>
        </i18n-t>
        <UAlert v-else color="warning" :description="t('enterprise.confirm')" />
        <UFormField v-if="token" :label="viaEmail ? t('enterprise.emailCode', { email }) : t('enterprise.authenticatorCode')" required>
          <UInput v-model.trim="code" class="w-full" inputmode="numeric" maxlength="6" autocomplete="one-time-code" required />
        </UFormField>
        <UFormField v-else :label="t('enterprise.password')" required>
          <UInput v-model="password" type="password" required class="w-full" autocomplete="current-password" />
        </UFormField>
        <p v-if="issue" class="text-sm text-red-600 dark:text-red-300" role="alert">{{ issue }}</p>
        <router-link v-if="!token && !bound" to="/profile?tab=account" class="block text-sm text-primary-600 dark:text-primary-400">{{ t('enterprise.bind') }}</router-link>
        <router-link v-else-if="!token && reset" to="/forgot-password" class="block text-sm text-primary-600 dark:text-primary-400">
          {{ t('enterprise.recover') }}
        </router-link>
        <div class="flex justify-end gap-2">
          <UButton color="neutral" :disabled="saving" :label="t('enterprise.cancel')" @click="close" />
          <UButton type="submit" :loading="saving" :disabled="!password || (!!token && code.length !== 6)" :label="personal ? action : t('enterprise.confirmOpen')" />
        </div>
      </form>
    </BaseDialog>
  </div>
</template>
