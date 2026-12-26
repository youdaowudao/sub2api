<template>
  <fieldset class="space-y-4">
    <legend class="input-label">{{ t('partner.verification.mail') }}</legend>
    <p class="text-sm text-gray-500">{{ t('partner.verification.mailHint') }}</p>
    <div class="grid gap-4 sm:grid-cols-2">
      <label v-for="key in smtp" :key="key" class="min-w-0">
        <span class="input-label">{{ t('partner.verification.' + key) }}</span>
        <input v-if="key === 'smtp_password'" v-model="draft[key]" type="password" autocomplete="new-password"
          :placeholder="placeholder(key)" class="input" />
        <input v-else v-model.trim="delivery.fields[key]" class="input" :type="key === 'smtp_from' ? 'email' : 'text'"
          :inputmode="key === 'smtp_port' ? 'numeric' : undefined"
          :placeholder="key === 'smtp_port' ? '587' : ''" autocomplete="off" />
      </label>
    </div>
    <label class="flex items-center gap-2">
      <input type="checkbox" :checked="delivery.fields.smtp_use_tls === 'true'" @change="toggleTLS" />
      {{ t('partner.verification.smtp_use_tls') }}
    </label>
  </fieldset>
  <fieldset class="space-y-4">
    <legend class="input-label">{{ t('partner.verification.human') }}</legend>
    <p class="text-sm text-gray-500">{{ t('partner.verification.humanHint') }}</p>
    <label class="block">
      <span class="input-label">{{ t('partner.verification.provider') }}</span>
      <select class="input" :value="provider" @change="selectProvider">
        <option value="">{{ t('partner.verification.none') }}</option>
        <option v-for="name in providers" :key="name" :value="name">{{ t('partner.verification.' + name) }}</option>
      </select>
    </label>
    <div v-if="provider" class="grid gap-4 sm:grid-cols-2">
      <label v-for="key in visibleKeys" :key="key" class="min-w-0">
        <span class="input-label">{{ t('partner.verification.' + key) }}</span>
        <input v-if="isPrivate(key)" v-model="draft[key]" type="password" autocomplete="new-password" :placeholder="placeholder(key)" class="input" />
        <input v-else v-model.trim="delivery.fields[key]" class="input" autocomplete="off" />
      </label>
    </div>
    <div v-if="policy" class="flex flex-wrap gap-5">
      <label v-for="scene in scenes" :key="scene" class="flex items-center gap-2">
        <input v-model="policy[scene]" type="checkbox" />
        {{ t('partner.verification.' + scene) }}
      </label>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { PartnerVerification } from '@/api/partner'
import type { CaptchaProvider, CaptchaScenePolicy } from '@/utils/captchaScenes'

const { t } = useI18n()
const delivery = defineModel<PartnerVerification>('delivery', { required: true })
const policy = defineModel<CaptchaScenePolicy | null>('policy', { required: true })
const draft = ref<Record<string, string>>({})
const smtp = ['smtp_host', 'smtp_port', 'smtp_username', 'smtp_password', 'smtp_from', 'smtp_from_name']
const providers = ['turnstile', 'tencent', 'aliyun'] as const
const scenes = ['register', 'login'] as const
const enabledKeys = { turnstile: 'turnstile_enabled', tencent: 'tencent_captcha_enabled', aliyun: 'aliyun_captcha_enabled' }
const configKeys = {
  turnstile: ['turnstile_site_key', 'turnstile_secret_key'],
  tencent: ['tencent_captcha_app_id', 'tencent_captcha_region', 'tencent_captcha_app_secret_key', 'tencent_captcha_cloud_secret_id', 'tencent_captcha_cloud_secret_key'],
  aliyun: ['aliyun_captcha_scene_id', 'aliyun_captcha_prefix', 'aliyun_captcha_region', 'aliyun_captcha_access_key_id', 'aliyun_captcha_access_key_secret']
}
const provider = computed(() => policy.value?.provider || providers.find(id => delivery.value.fields[enabledKeys[id]] === 'true') || '')
const visibleKeys = computed(() => provider.value ? configKeys[provider.value] : [])

function toggleTLS(event: Event) {
  delivery.value.fields.smtp_use_tls = String((event.target as HTMLInputElement).checked)
}
function isPrivate(key: string) {
  return key.includes('secret') || key.endsWith('access_key_id')
}
function placeholder(key: string) {
  return delivery.value.configured.includes(key) ? t('partner.verification.configured') : ''
}

function selectProvider(event: Event) {
  const selected = (event.target as HTMLSelectElement).value as CaptchaProvider | ''
  for (const id of providers) delivery.value.fields[enabledKeys[id]] = String(selected === id)
  policy.value = selected ? {
    provider: selected,
    register: policy.value?.register ?? true,
    login: policy.value?.login ?? false,
    forgot_password: policy.value?.forgot_password ?? false
  } : null
}

watch(delivery, () => { draft.value = {} })
watch(draft, fields => {
  delivery.value.secrets = Object.fromEntries(Object.entries(fields).filter(([, value]) => !!value))
}, { deep: true, flush: 'sync' })
</script>
