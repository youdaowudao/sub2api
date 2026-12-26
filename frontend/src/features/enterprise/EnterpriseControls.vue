<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import { apiClient } from '@/api/client'
import { useAppStore } from '@/stores'
import { errorText, type EnterpriseStatus } from './api'
import UButton from './ui/UButton.vue'
import UInput from './ui/UInput.vue'
import UFormField from './ui/UFormField.vue'

const props = defineProps<{ userId: number }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const app = useAppStore()
const path = `/admin/users/${props.userId}/enterprise`
type Controls = EnterpriseStatus & { name: string; concurrency_limit: number; member_default: number; remaining: number }
const original = ref<Controls>()
const form = ref<Controls>()
const busy = ref(false)
const issue = ref('')
async function load() {
  issue.value = ''
  try {
    original.value = (await apiClient.get<Controls>(path)).data
    form.value = { ...original.value }
  } catch (error) {
    issue.value = errorText(error, t('common.tryAgain'))
  }
}
onMounted(load)
async function save() {
  if (busy.value || !form.value || !original.value) return
  const fields = {
    company_disabled: form.value.company_disabled,
    owner_api_disabled: form.value.owner_api_disabled,
    concurrency_limit: Number(form.value.concurrency_limit),
    member_default: Number(form.value.member_default),
  }
  const change = Object.fromEntries(Object.entries(fields).filter(([key, value]) => value !== original.value?.[key as keyof Controls]))
  if (!Object.keys(change).length) {
    emit('close')
    return
  }
  busy.value = true
  issue.value = ''
  try {
    await apiClient.put(path, change)
    app.showSuccess(t('enterprise.saved'))
    emit('close')
  } catch (error) {
    issue.value = errorText(error, t('common.tryAgain'))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <BaseDialog :show="true" :title="t('enterprise.controls')" @close="!busy && emit('close')">
    <p v-if="!form && !issue" role="status">{{ t('enterprise.load') }}</p>
    <UButton v-if="!form && issue" :label="t('enterprise.retry')" @click="load" />
    <form v-if="form" class="space-y-4" @submit.prevent="save">
      <h3 class="font-medium [overflow-wrap:anywhere]">{{ form.name }}</h3>
      <label class="flex items-start gap-3">
        <input v-model="form.company_disabled" :disabled="busy" type="checkbox" class="mt-1" />
        <span>{{ t('enterprise.disableCompany') }}<span class="block text-sm text-gray-500 dark:text-dark-400">{{ t('enterprise.companyControlHint') }}</span></span>
      </label>
      <label class="flex items-start gap-3">
        <input v-model="form.owner_api_disabled" :disabled="busy" type="checkbox" class="mt-1" />
        <span>{{ t('enterprise.disableOwner') }}<span class="block text-sm text-gray-500 dark:text-dark-400">{{ t('enterprise.ownerControlHint') }}</span></span>
      </label>
      <div class="grid gap-3 sm:grid-cols-2">
        <UFormField :label="t('enterprise.companyLimit')">
          <UInput v-model="form.concurrency_limit" type="number" required min="1" step="1" class="w-full" />
        </UFormField>
        <UFormField :label="t('enterprise.memberDefault')">
          <UInput v-model="form.member_default" type="number" required min="1" step="1" class="w-full" />
        </UFormField>
      </div>
      <p class="text-sm text-gray-500 dark:text-dark-400">{{ t('enterprise.remaining') }} {{ form.remaining }}</p>
      <div class="flex justify-end gap-2">
        <UButton color="neutral" :disabled="busy" :label="t('enterprise.cancel')" @click="emit('close')" />
        <UButton type="submit" :loading="busy" :label="t('enterprise.save')" />
      </div>
    </form>
    <p v-if="issue" role="alert" class="mt-3 text-sm text-red-600 dark:text-red-400">{{ issue }}</p>
  </BaseDialog>
</template>
