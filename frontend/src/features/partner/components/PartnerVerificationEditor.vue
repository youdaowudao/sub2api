<template>
  <fieldset class="space-y-4">
    <legend class="input-label">{{ t('partner.verification.mail') }}</legend>
    <div class="flex flex-wrap items-center gap-x-6 gap-y-2">
      <label class="inline-flex items-center gap-2">
        <input v-model="route" type="radio" value="platform" />
        {{ t('partner.verification.platform') }}
      </label>
      <label class="inline-flex items-center gap-2">
        <input v-model="route" type="radio" value="owner" />
        {{ t('partner.verification.owner') }}
      </label>
    </div>
    <p v-if="route === 'platform'" class="text-sm text-gray-500">{{ t('partner.verification.platformHint') }}</p>
    <template v-else>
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
      <div class="flex flex-wrap items-end gap-3">
        <button type="button" class="btn btn-secondary" :disabled="testing" @click="checkSender('')">
          {{ t('admin.settings.smtp.testConnection') }}
        </button>
        <label class="min-w-0 flex-1">
          <span class="input-label">{{ t('partner.verification.recipient') }}</span>
          <input v-model.trim="recipient" type="email" autocomplete="off" class="input" />
        </label>
        <button type="button" class="btn btn-secondary" :disabled="testing || !recipient" @click="checkSender(recipient)">
          {{ t('partner.verification.sendTest') }}
        </button>
      </div>
      <p v-if="mailResult" role="status" class="text-sm" :class="mailError ? 'text-red-600' : 'text-green-600'">{{ mailResult }}</p>
    </template>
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
import { checkPartnerSender } from '@/api/partner'
import type { PartnerVerification } from '@/api/partner'
import type { CaptchaProvider, CaptchaScenePolicy } from '@/utils/captchaScenes'

const { t } = useI18n()
const delivery = defineModel<PartnerVerification>('delivery', { required: true })
const policy = defineModel<CaptchaScenePolicy | null>('policy', { required: true })
const draft = ref<Record<string, string>>({})
const route = computed({
  get: () => delivery.value.fields.partner_smtp_mode || (delivery.value.fields.smtp_host ? 'owner' : 'platform'),
  set: (choice: string) => { delivery.value.fields.partner_smtp_mode = choice }
})
const testing = ref(false)
const recipient = ref('')
const mailError = ref(false)
const mailResult = ref('')
async function checkSender(to: string) {
  if (testing.value) return
  testing.value = true
  mailResult.value = ''
  try {
    const mailFields = [...smtp, 'smtp_use_tls', 'partner_smtp_mode'].filter(key => key !== 'smtp_password')
    const fields = Object.fromEntries(mailFields.map(key => [key, delivery.value.fields[key] ?? '']))
    fields.partner_smtp_mode = route.value
    await checkPartnerSender({
      fields, configured: [],
      secrets: { smtp_password: draft.value.smtp_password || '' }
    }, to)
    mailError.value = false
    mailResult.value = t(to ? 'partner.verification.testSent' : 'partner.verification.connected')
  } catch {
    mailError.value = true
    mailResult.value = t('partner.verification.checkMail')
  } finally {
    testing.value = false
  }
}
watch([route, () => delivery.value], () => { mailResult.value = '' }, { deep: true })
const smtp = ['smtp_host', 'smtp_port', 'smtp_username', 'smtp_password', 'smtp_from', 'smtp_from_name']
const providers = ['turnstile', 'tencent', 'aliyun'] as const
const scenes = ['register', 'login', 'forgot_password'] as const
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
