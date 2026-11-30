<template>
  <div v-if="required" class="space-y-2">
    <p class="text-sm text-gray-600 dark:text-gray-300">{{ t('auth.registrationCaptchaRequired') }}</p>
    <CaptchaChallenge ref="widget" :turnstile-enabled="flags.turnstile" :turnstile-site-key="settings?.turnstile_site_key || ''" :tencent-enabled="flags.tencent" :tencent-app-id="settings?.tencent_captcha_app_id || ''" :tencent-region="settings?.tencent_captcha_region" :aliyun-enabled="flags.aliyun" :aliyun-scene-id="settings?.aliyun_captcha_scene_id" :aliyun-prefix="settings?.aliyun_captcha_prefix" :aliyun-region="settings?.aliyun_captcha_region" @verify="token=$event;failed=false" @expire="token=''" @error="token='';failed=true" />
    <p v-if="failed" role="alert" class="text-sm text-red-600">{{ t('auth.turnstileFailed') }}</p>
  </div>
</template>
<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores'
import CaptchaChallenge from '@/components/CaptchaChallenge.vue'
import { captchaSceneFlags } from '@/utils/captchaScenes'
const props = defineProps<{ force?: boolean }>()
const { t } = useI18n()
const app = useAppStore()
const settings = computed(() => app.cachedPublicSettings)
const required = computed(() => settings.value?.captcha_scene_policy ? settings.value.captcha_scene_policy.register : Boolean(props.force || settings.value?.captcha_scene_policy_invalid))
const flags = computed(() => captchaSceneFlags(settings.value, 'register'))
const widget = ref<InstanceType<typeof CaptchaChallenge> | null>(null)
const token = ref(''), failed = ref(false)
async function acquireProof(): Promise<Record<string,string> | null> {
  if (!required.value) return {}
  failed.value = false
  if (flags.value.turnstile && token.value) return {turnstile_token:token.value}
  if (flags.value.tencent || flags.value.aliyun) {
    const proof = await widget.value?.verifyAction()
    if (proof) return flags.value.tencent ? {tencent_captcha_ticket:proof.token,tencent_captcha_randstr:proof.randstr} : {turnstile_token:proof.token}
  }
  failed.value=true;return null
}
function reset() { token.value='';widget.value?.reset() }
defineExpose({acquireProof,reset})
</script>
