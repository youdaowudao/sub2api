<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { useAuthStore, useAppStore } from '@/stores'
import { enterprise, errorText } from './api'
import UButton from './ui/UButton.vue'
import UInput from './ui/UInput.vue'
import UFormField from './ui/UFormField.vue'

const props = defineProps<{ enabled: boolean }>()
const emit = defineEmits<{ close: []; saved: [] }>()
const { t } = useI18n()
const auth = useAuthStore()
const router = useRouter()
const app = useAppStore()
const password = ref('')
const code = ref('')
const token = ref('')
const email = ref('')
const busy = ref(false)
const issue = ref('')
const purpose = props.enabled ? 'disable' : 'enable'
async function submit() {
  if (busy.value) return
  busy.value = true
  issue.value = ''
  try {
    if (!token.value) {
      const result = await enterprise.verify(purpose, password.value)
      password.value = ''
      token.value = result.temp_token
      email.value = result.user_email_masked
      return
    }
    await enterprise.changeLogin(purpose, token.value, code.value)
    if (props.enabled) {
      app.showSuccess(t('enterprise.saved'))
      emit('saved')
      emit('close')
      return
    }
    await auth.logout()
    app.showSuccess(t('enterprise.signInAgain'))
    await router.replace('/login')
  } catch (error) {
    issue.value = errorText(error, t('common.tryAgain'))
    if ((error as { reason?: string }).reason === 'ENTERPRISE_VERIFICATION_EXPIRED') {
      token.value = ''
      code.value = ''
    }
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseDialog :show="true" :title="t('enterprise.verify')" @close="!busy && emit('close')">
    <form class="space-y-4" @submit.prevent="submit">
      <p class="ent-sub">{{ t(enabled ? 'enterprise.disableLoginHint' : 'enterprise.enableLoginHint') }}</p>
      <UFormField v-if="!token" :label="t('enterprise.password')">
        <UInput v-model="password" class="w-full" type="password" autocomplete="current-password" required />
      </UFormField>
      <UFormField v-else :label="t('enterprise.emailCode', { email })">
        <UInput v-model="code" class="w-full" inputmode="numeric" autocomplete="one-time-code" maxlength="6" required />
      </UFormField>
      <p v-if="issue" role="alert" class="text-sm text-red-600 dark:text-red-400">{{ issue }}</p>
      <div class="flex justify-end gap-2">
        <UButton color="neutral" :disabled="busy" :label="t('enterprise.cancel')" @click="emit('close')" />
        <UButton :loading="busy" type="submit" :label="t(!token ? 'enterprise.sendCode' : enabled ? 'enterprise.disableLogin' : 'enterprise.enableLogin')" />
      </div>
    </form>
  </BaseDialog>
</template>
