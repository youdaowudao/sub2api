<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import UFormField from './ui/UFormField.vue'
import UInput from './ui/UInput.vue'

defineProps<{ disabled?: boolean; error?: string }>()
const name = defineModel<string>('name', { required: true })
const shortName = defineModel<string>('shortName', { required: true })
const { t } = useI18n()
</script>

<template>
  <UFormField :label="t('enterprise.fullName')" :help="t('enterprise.nameHint')" :error="error" required>
    <UInput v-model="name" class="w-full" :ui="{ base: 'enterprise-name' }" :disabled="disabled" required autocomplete="organization" />
  </UFormField>
  <UFormField :label="t('enterprise.shortNameOptional')" :help="t('enterprise.shortNameHint')">
    <UInput v-model="shortName" class="w-full" :ui="{ base: 'enterprise-name' }" :disabled="disabled" />
  </UFormField>
</template>
