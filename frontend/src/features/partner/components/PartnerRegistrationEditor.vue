<template>
  <section class="card space-y-5 p-5">
    <p v-if="failure" role="alert" class="text-sm text-red-600">{{ failure }}</p>
    <button v-if="!form && !busy" class="btn btn-secondary" @click="load">{{ t('partner.refresh') }}</button>
    <form v-if="form" class="space-y-6" @submit.prevent="save">
      <fieldset :disabled="busy" class="grid gap-4 sm:grid-cols-2">
        <legend class="mb-4 text-base font-semibold">{{ t('partner.admin.scopes') }}</legend>
        <label v-for="key in switches" :key="key" class="flex items-center justify-between gap-4 rounded-xl border border-gray-200 p-3 dark:border-dark-600">
          {{ t('partner.registration.' + key) }}
          <Toggle v-model="form[key]" />
        </label>
        <label v-for="key in lists" :key="key" class="space-y-2">
          <span class="input-label">{{ t('partner.registration.' + key) }}</span>
          <textarea class="input font-mono" rows="4" :value="(form[key] || []).join('\n')" @change="updateList(key, $event)" />
        </label>
      </fieldset>
      <fieldset :disabled="busy" class="grid gap-4 sm:grid-cols-2">
        <legend class="mb-4 font-medium">{{ t('partner.admin.defaults') }}</legend>
        <label>
          <span class="input-label">{{ t('partner.registration.default_concurrency') }}</span>
          <input v-model.number="form.default_concurrency" type="number" min="1" step="1" required class="input" />
        </label>
        <label>
          <span class="input-label">{{ t('partner.registration.default_user_rpm_limit') }}</span>
          <input v-model.number="form.default_user_rpm_limit" type="number" min="0" step="1" required class="input" />
        </label>
      </fieldset>
      <PartnerVerificationEditor v-if="form.verification" v-model:delivery="form.verification"
        v-model:policy="form.captcha_scene_policy" />
      <button type="submit" :disabled="busy" class="btn btn-primary">{{ t('partner.save') }}</button>
    </form>
  </section>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { getRegistration, saveRegistration, type PartnerRegistration } from '@/api/partner'
import Toggle from '@/components/common/Toggle.vue'
import PartnerVerificationEditor from './PartnerVerificationEditor.vue'
import { useAppStore } from '@/stores/app'
import { extractApiErrorMessage } from '@/utils/apiError'

const switches = [
  'registration_enabled', 'email_verify_enabled', 'password_reset_enabled', 'registration_email_domain_quota_enabled',
  'registration_overseas_verify_enabled', 'registration_overseas_email_verify_enabled',
  'registration_repeat_ip_verify_enabled', 'invitation_code_enabled'
] as const
const lists = ['registration_email_suffix_whitelist', 'registration_email_blacklist', 'registration_ip_blacklist'] as const
const { t } = useI18n()
const app = useAppStore()
const busy = ref(false)
const form = ref<PartnerRegistration>()
const failure = ref('')

function updateList(key: typeof lists[number], e: Event) {
  if (form.value) form.value[key] = (e.target as HTMLTextAreaElement).value.split(/[\n,，]+/).map(s => s.trim()).filter(Boolean)
}

async function load() {
  busy.value = true
  failure.value = ''
  try {
    form.value = await getRegistration()
  } catch (err) {
    failure.value = extractApiErrorMessage(err, t('partner.loadFailed'))
  } finally {
    busy.value = false
  }
}

async function save() {
  if (busy.value || !form.value) return
  busy.value = true
  failure.value = ''
  try {
    form.value = await saveRegistration(form.value)
    app.showSuccess(t('partner.saved'))
  } catch (err) {
    failure.value = extractApiErrorMessage(err, t('common.saveFailed'))
  } finally {
    busy.value = false
  }
}
onMounted(load)
</script>
