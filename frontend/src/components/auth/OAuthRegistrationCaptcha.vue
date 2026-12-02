<template>
  <div v-if="required" class="space-y-2">
    <p class="text-sm text-gray-600 dark:text-gray-300">
      {{ t(mode ? 'auth.errors.' + registrationModeError(mode) : 'auth.registrationCaptchaRequired') }}
    </p>
    <CaptchaChallenge
      v-if="!accountChanged && humanRequired && providerReady && (globalRequired || freshHumanRequired || !riskEmail || !codeSent || countdown === 0)"
      ref="widget"
      :turnstile-enabled="flags.turnstile"
      :turnstile-site-key="settings?.turnstile_site_key || ''"
      :tencent-enabled="flags.tencent"
      :tencent-app-id="settings?.tencent_captcha_app_id || ''"
      :tencent-region="settings?.tencent_captcha_region"
      :aliyun-enabled="flags.aliyun"
      :aliyun-scene-id="settings?.aliyun_captcha_scene_id"
      :aliyun-prefix="settings?.aliyun_captcha_prefix"
      :aliyun-region="settings?.aliyun_captcha_region"
      @verify="token = $event; failed = false"
      @expire="token = ''"
      @error="token = ''; failed = true"
    />
    <template v-if="riskEmail && verifiedEmail">
      <div class="flex gap-3">
        <input
          :value="verifyCode"
          data-testid="oauth-registration-verify-code"
          type="text"
          inputmode="numeric"
          maxlength="6"
          autocomplete="one-time-code"
          class="input min-w-0 flex-1"
          :placeholder="t('auth.verificationCode')"
          :disabled="disabled || isSendingCode || accountChanged"
          @input="emit('update:verifyCode', ($event.target as HTMLInputElement).value)"
        />
        <button
          data-testid="oauth-registration-send-code"
          type="button"
          class="btn btn-secondary shrink-0"
          :disabled="disabled || isSendingCode || accountChanged || countdown > 0 || (globalRequired && flags.turnstile && !token)"
          @click="sendCode"
        >
          {{ isSendingCode ? t('auth.sendingCode') : countdown > 0 ? t('auth.resendCountdown', { countdown }) : t('auth.sendCode') }}
        </button>
      </div>
      <p v-if="codeSent" class="text-sm text-green-600 dark:text-green-400">{{ t('auth.codeSentSuccess') }}</p>
    </template>
    <p v-if="humanRequired && !providerReady && !accountChanged && !codeSent" class="text-sm text-amber-600 dark:text-amber-400">
      {{ t('auth.errors.REGISTRATION_VERIFICATION_UNAVAILABLE') }}
    </p>
    <a v-if="mode || accountChanged" href="/login" class="text-sm text-primary-600 dark:text-primary-400">{{ t('auth.backToLogin') }}</a>
    <p v-if="failed || sendError" role="alert" class="text-sm text-red-600">{{ sendError || t('auth.turnstileFailed') }}</p>
  </div>
</template>
<script setup lang="ts">
import { computed, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import CaptchaChallenge from '@/components/CaptchaChallenge.vue'
import { captchaConfiguredFlags, captchaSceneFlags } from '@/utils/captchaScenes'
import { sendPendingOAuthVerifyCode } from '@/api/auth'
import { registrationVerificationError, registrationModeFromError, registrationModeNeedsCaptcha, registrationModeNeedsEmail, registrationModeError, mergeRegistrationModes, type RegistrationVerificationMode } from '@/utils/authError'
import { extractApiErrorCode, extractApiErrorMessage } from '@/utils/apiError'

const props = defineProps<{
  force?: boolean
  riskRequired?: boolean
  verificationMode?: RegistrationVerificationMode
  verifiedEmail?: string
  verifyCode?: string
  disabled?: boolean
}>()
const emit = defineEmits<{ 'update:verifyCode': [value: string]; 'update:verificationMode': [value: RegistrationVerificationMode] }>()
const { t } = useI18n()
const app = useAppStore()
const settings = computed(() => app.cachedPublicSettings)
// Dedicated OAuth completion historically requires a fresh ticket only for
// the explicit registration scene (or an existing forced captcha continuation).
const mode = computed<RegistrationVerificationMode>(() => props.verificationMode || (props.riskRequired ? 'both' : ''))
const riskHuman = computed(() => registrationModeNeedsCaptcha(mode.value))
const riskEmail = computed(() => registrationModeNeedsEmail(mode.value))
const globalRequired = computed(() => settings.value?.captcha_scene_policy
  ? settings.value.captcha_scene_policy.register
  : Boolean((props.force && !mode.value) || settings.value?.captcha_scene_policy_invalid))
const required = computed(() => Boolean(mode.value) || globalRequired.value)
const humanRequired = computed(() => riskHuman.value || globalRequired.value)
const flags = computed(() => captchaConfiguredFlags(settings.value, captchaSceneFlags(settings.value, 'register', riskHuman.value)))
const providerReady = computed(() => Object.values(flags.value).some(Boolean))
const widget = ref<InstanceType<typeof CaptchaChallenge> | null>(null)
const token = ref(''), failed = ref(false)
const codeSent = ref(false)
const freshHumanRequired = ref(false)
const countdown = ref(0)
const isSendingCode = ref(false)
const sendError = ref('')
const accountChanged = ref(false)
let timer: ReturnType<typeof setInterval> | undefined

async function acquireHumanProof(): Promise<Record<string, string> | null> {
  failed.value = false
  if (!providerReady.value) return {}
  if (flags.value.turnstile && token.value) return { turnstile_token: token.value }
  if (flags.value.tencent || flags.value.aliyun) {
    const proof = await widget.value?.verifyAction()
    if (proof) return flags.value.tencent
      ? { tencent_captcha_ticket: proof.token, tencent_captcha_randstr: proof.randstr }
      : { turnstile_token: proof.token }
  }
  failed.value = true
  return null
}

async function acquireProof(): Promise<Record<string, string> | null> {
  if (accountChanged.value) return null
  if (!required.value) return {}
  // Risk display is not server state. Allow the existing finish request if
  // risk was disabled in flight, while preserving the original global challenge.
  const code = props.verifyCode?.trim() || ''
  if (riskEmail.value && code && !/^\d{6}$/.test(code)) {
    sendError.value = t('auth.invalidCode')
    return null
  }
  if (globalRequired.value || (riskHuman.value && (!riskEmail.value || freshHumanRequired.value))) return acquireHumanProof()
  return {}
}

async function sendCode() {
  if (!props.verifiedEmail || props.disabled || accountChanged.value || isSendingCode.value || countdown.value > 0) return
  sendError.value = ''
  codeSent.value = false
  isSendingCode.value = true
  try {
    const proof = (!globalRequired.value && flags.value.turnstile && !token.value)
      ? {}
      : await acquireHumanProof()
    if (!proof) return
    const data = await sendPendingOAuthVerifyCode({ email: props.verifiedEmail, ...proof })
    if (data.auth_result === 'pending_session') {
      codeSent.value = false
      accountChanged.value = true
      sendError.value = t('auth.errors.OAUTH_REGISTRATION_CHANGED')
      emit('update:verifyCode', '')
      return
    }
    codeSent.value = true
    freshHumanRequired.value = false
    emit('update:verifyCode', '')
    countdown.value = Math.max(0, data.countdown || 0)
    if (timer) clearInterval(timer)
    if (countdown.value > 0) {
      timer = setInterval(() => {
        if (--countdown.value <= 0 && timer) {
          clearInterval(timer)
          timer = undefined
        }
      }, 1000)
    }
  } catch (error: unknown) {
    const reason = registrationVerificationError(error)
    const next = registrationModeFromError(error)
    if (next) emit('update:verificationMode', mergeRegistrationModes(mode.value, next))
    if (extractApiErrorCode(error) === 'OAUTH_REGISTRATION_CHANGED') {
      accountChanged.value = true
      codeSent.value = false
      emit('update:verifyCode', '')
      sendError.value = t('auth.errors.OAUTH_REGISTRATION_CHANGED')
    } else sendError.value = reason ? t('auth.errors.' + reason) : extractApiErrorMessage(error, t('auth.sendCodeFailed'))
  } finally {
    reset()
    isSendingCode.value = false
  }
}

function reset() { token.value = ''; widget.value?.reset() }
function requireHumanProof() {
  freshHumanRequired.value = true
  reset()
}
onUnmounted(() => { if (timer) clearInterval(timer) })
defineExpose({ acquireProof, reset, requireHumanProof })
</script>
