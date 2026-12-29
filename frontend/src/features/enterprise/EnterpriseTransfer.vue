<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import CaptchaChallenge from '@/components/CaptchaChallenge.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { isStepUpCancelled, useStepUp } from '@/composables/useStepUp'
import { captchaConfiguredFlags, captchaSceneFlags } from '@/utils/captchaScenes'
import { registrationModeFromError, registrationModeNeedsCaptcha, registrationModeNeedsEmail } from '@/utils/authError'
import { enterprise, errorText, type TransferPreview } from './api'
import UButton from './ui/UButton.vue'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'

const props = defineProps<{ email: string; invitation?: string; userId?: number }>()
const emit = defineEmits<{ saved: [] }>()
const { t } = useI18n()
const app = useAppStore()
const stepUp = useStepUp()
const password = ref('')
const totpCode = ref('')
const requireEmail = ref(false)
const forceCaptcha = ref(false)
const widget = ref<InstanceType<typeof CaptchaChallenge>>()
const captchaToken = ref('')
const settings = computed(() => app.cachedPublicSettings)
const captcha = computed(() => captchaConfiguredFlags(settings.value, captchaSceneFlags(settings.value, 'register', forceCaptcha.value)))
const invitation = ref(props.invitation || '')
const siteInvitation = ref('')
const preview = ref<TransferPreview>()
const accepted = ref(false)
const challenge = ref<{ temp_token: string; email_code: boolean; require_totp?: boolean }>()
const code = ref('')
const busy = ref(false)
const issue = ref('')
const seconds = ref(0)
let timer: ReturnType<typeof setInterval> | undefined

const blocked = computed(() => {
  const quote = preview.value
  if (!quote) return ''
  if (Number(quote.frozen) > 0) return t('enterprise.transferFrozen')
  if (Number(quote.balance) > Number(quote.personal_limit)) {
    return t('enterprise.transferExcess', { limit: quote.personal_limit })
  }
  if (seconds.value > 0) return t('enterprise.transferWaiting', { seconds: seconds.value })
  return ''
})

async function load() {
  if (busy.value || !invitation.value) return
  busy.value = true
  issue.value = ''
  accepted.value = false
  challenge.value = undefined
  password.value = ''
  code.value = ''
  totpCode.value = ''
  captchaToken.value = ''
  preview.value = undefined
  clearInterval(timer)
  try {
    const quote = await enterprise.previewTransfer(invitation.value, props.userId)
    if (quote.email !== props.email) {
      issue.value = t('enterprise.transferChanged')
      return
    }
    preview.value = quote
    seconds.value = quote.wait_seconds
    if (seconds.value > 0) {
      const until = Date.now() + seconds.value * 1000
      timer = setInterval(() => {
        seconds.value = Math.max(0, Math.ceil((until - Date.now()) / 1000))
        if (!seconds.value) clearInterval(timer)
      }, 1000)
    }
  } catch (error) {
    preview.value = undefined
    issue.value = errorText(error, t('enterprise.failed'))
  } finally {
    busy.value = false
  }
}

async function submit() {
  if (busy.value || !preview.value || !accepted.value || blocked.value) return
  busy.value = true
  issue.value = ''
  try {
    const confirmed = preview.value
    if (props.userId) {
      await stepUp.run(() => enterprise.transfer(invitation.value, confirmed, siteInvitation.value, '', '', {}, props.userId))
    } else if (!challenge.value) {
      challenge.value = await enterprise.verifyTransfer(invitation.value, confirmed, requireEmail.value)
      return
    } else {
      if (password.value.length < 6 || code.value.length !== 6 || (challenge.value.require_totp && totpCode.value.length !== 6)) return
      const proof: Parameters<typeof enterprise.transfer>[5] = { new_password: password.value, totp_code: totpCode.value }
      if (captcha.value.turnstile) {
        if (!captchaToken.value) return
        proof.turnstile_token = captchaToken.value
      } else if (captcha.value.tencent || captcha.value.aliyun) {
        const result = await widget.value?.verifyAction()
        if (!result) return
        if (captcha.value.tencent) {
          proof.tencent_captcha_ticket = result.token
          proof.tencent_captcha_randstr = result.randstr
        } else {
          proof.turnstile_token = result.token
        }
      }
      await enterprise.transfer(invitation.value, confirmed, siteInvitation.value, challenge.value.temp_token, code.value, proof)
    }
    emit('saved')
  } catch (error) {
    issue.value = errorText(error, t('enterprise.failed'))
    if (isStepUpCancelled(error)) return
    const reason = (error as { reason?: string }).reason
    const mode = registrationModeFromError(error)
    if (registrationModeNeedsCaptcha(mode)) forceCaptcha.value = true
    if (registrationModeNeedsEmail(mode)) requireEmail.value = true
    if (reason === 'ENTERPRISE_TRANSFER_CHANGED') {
      accepted.value = false
      preview.value = undefined
    }
    captchaToken.value = ''
    if (reason !== 'ENTERPRISE_VERIFICATION_FAILED' && reason !== 'TOTP_INVALID_CODE') {
      challenge.value = undefined
      code.value = ''
      totpCode.value = ''
    } else {
      widget.value?.reset()
    }
  } finally {
    busy.value = false
  }
}

function readInvitation() {
  const hash = invitation.value.split('#').pop() || ''
  invitation.value = new URLSearchParams(hash).get('enterprise') || invitation.value.trim()
  void load()
}

onMounted(() => {
  if (props.invitation) void load()
})
onUnmounted(() => clearInterval(timer))
</script>

<template>
  <div class="space-y-4 text-sm">
    <p class="break-all">{{ email }}</p>
    <form v-if="!preview && userId" class="space-y-3" @submit.prevent="readInvitation">
      <UFormField :label="t('enterprise.transferLink')">
        <UInput v-model="invitation" :disabled="busy" required class="w-full" />
      </UFormField>
      <UButton type="submit" :loading="busy" :label="t('enterprise.transferReview')" />
    </form>
    <form v-else-if="preview" class="space-y-4" @submit.prevent="submit">
      <i18n-t keypath="enterprise.join" scope="global" tag="h2" class="text-base font-semibold">
        <template #company><span class="enterprise-name">{{ preview.company }}</span></template>
      </i18n-t>
      <dl class="grid grid-cols-[1fr_auto] gap-x-3 gap-y-2 tabular-nums">
        <dt>{{ t('enterprise.oldBalance') }}</dt><dd>¥{{ preview.balance }}</dd>
        <dt>{{ t('enterprise.transferPersonalLimit') }}</dt><dd>¥{{ preview.personal_limit }}</dd>
        <dt>{{ t('enterprise.transferRemaining') }}</dt><dd>¥{{ preview.company_remaining }}</dd>
        <template v-if="Number(preview.frozen) > 0">
          <dt>{{ t('enterprise.frozen') }}</dt><dd>¥{{ preview.frozen }}</dd>
        </template>
        <template v-if="!blocked">
          <dt>{{ t('enterprise.transferAmount') }}</dt><dd>¥{{ preview.amount }}</dd>
          <dt>{{ t('enterprise.transferForfeit') }}</dt><dd>¥{{ preview.forfeit }}</dd>
        </template>
        <template v-if="preview.subscription_until">
          <dt>{{ t('enterprise.transferSubscription') }}</dt><dd>{{ new Date(preview.subscription_until).toLocaleDateString() }}</dd>
        </template>
        <template v-if="Number(preview.rebate) || Number(preview.frozen_rebate)">
          <dt>{{ t('enterprise.transferRebate') }}</dt><dd>¥{{ preview.rebate }}</dd>
          <dt>{{ t('enterprise.transferFrozenRebate') }}</dt><dd>¥{{ preview.frozen_rebate }}</dd>
        </template>
      </dl>
      <p v-if="blocked" class="text-amber-700 dark:text-amber-400" role="status">{{ blocked }}</p>
      <template v-else>
        <p class="text-amber-800 dark:text-amber-300">{{ t('enterprise.transferWarning') }}</p>
        <p>{{ t('enterprise.transferOrderHint') }}</p>
        <UFormField v-if="app.cachedPublicSettings?.invitation_code_enabled" :label="t('auth.invitationCodeLabel')">
          <UInput v-model="siteInvitation" :disabled="busy" class="w-full" required />
        </UFormField>
        <label class="flex items-start gap-2">
          <input v-model="accepted" type="checkbox" class="mt-1 shrink-0" :disabled="busy" required />
          <span>{{ t(userId ? 'enterprise.transferAdminConfirm' : 'enterprise.transferConfirm') }}</span>
        </label>
        <UFormField v-if="challenge" :label="t('enterprise.transferPassword')">
          <UInput v-model="password" type="password" autocomplete="new-password" required minlength="6" :disabled="busy" class="w-full" />
        </UFormField>
        <UFormField v-if="challenge?.require_totp" :label="t('enterprise.transferTotp')">
          <UInput v-model="totpCode" required inputmode="numeric" maxlength="6" autocomplete="one-time-code" :disabled="busy" class="w-full" />
        </UFormField>
        <CaptchaChallenge v-if="challenge && (captcha.turnstile || captcha.tencent || captcha.aliyun)" ref="widget"
          :turnstile-enabled="captcha.turnstile" :turnstile-site-key="settings?.turnstile_site_key || ''"
          :tencent-enabled="captcha.tencent" :tencent-app-id="settings?.tencent_captcha_app_id || ''"
          :tencent-region="settings?.tencent_captcha_region || 'cn'"
          :aliyun-enabled="captcha.aliyun" :aliyun-scene-id="settings?.aliyun_captcha_scene_id || ''"
          :aliyun-prefix="settings?.aliyun_captcha_prefix || ''" :aliyun-region="settings?.aliyun_captcha_region || 'cn'"
          @verify="captchaToken = $event" @expire="captchaToken = ''" @error="captchaToken = ''" />
        <UFormField v-if="challenge" :label="t(challenge.email_code ? 'enterprise.transferEmailCode' : 'enterprise.transferTotp')">
          <UInput v-model="code" :disabled="busy" required inputmode="numeric" maxlength="6" autocomplete="one-time-code" class="w-full" />
        </UFormField>
      </template>
      <div class="flex flex-wrap gap-2">
        <UButton type="button" color="neutral" :label="t('enterprise.refresh')" :disabled="busy" @click="load" />
        <UButton v-if="!blocked" type="submit" :loading="busy" :disabled="!accepted || !!challenge && (code.length !== 6 || password.length < 6 || !!challenge.require_totp && totpCode.length !== 6 || captcha.turnstile && !captchaToken)"
          :label="t(userId || challenge ? 'enterprise.transferSubmit' : 'enterprise.transferVerify')" />
      </div>
    </form>
    <p v-if="issue" class="text-red-600 dark:text-red-400" role="alert">{{ issue }}</p>
    <UButton v-if="!preview && !userId" :label="t('enterprise.retry')" :loading="busy" @click="load" />
    <TotpStepUpDialog v-if="userId" :controller="stepUp" />
  </div>
</template>
