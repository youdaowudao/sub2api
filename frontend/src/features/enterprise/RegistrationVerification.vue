<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import TotpLoginModal from '@/components/auth/TotpLoginModal.vue'
import { useAppStore, useAuthStore } from '@/stores'
import type { TotpLoginResponse } from '@/types'
import { errorText } from './api'

const props = defineProps<{ challenge: TotpLoginResponse; redirect: string }>()
const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const app = useAppStore()
const modal = ref<InstanceType<typeof TotpLoginModal>>()
function login() {
  app.showInfo(t('enterprise.registeredLogin'))
  void router.replace('/login')
}
if (!props.challenge.temp_token) login()
async function verify(code: string) {
  if (!props.challenge.temp_token) return
  modal.value?.setVerifying(true)
  try {
    await auth.login2FA(props.challenge.temp_token, code)
    app.showSuccess(t('auth.loginSuccess'))
    await router.replace(props.redirect)
  } catch (error) {
    modal.value?.setError(errorText(error, t('common.tryAgain')))
    modal.value?.setVerifying(false)
  }
}
</script>

<template>
  <TotpLoginModal v-if="challenge.temp_token" ref="modal" :temp-token="challenge.temp_token"
    :user-email-masked="challenge.user_email_masked" :email-code="challenge.email_code" @verify="verify" @cancel="login" />
</template>
