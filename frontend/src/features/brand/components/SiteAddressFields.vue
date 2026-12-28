<template>
  <div class="grid min-w-0 gap-3 md:grid-cols-2">
    <label v-for="field in fields" :key="field" class="block min-w-0">
      <span class="input-label">{{ t('partner.' + (field === 'web' ? 'webAddresses' : 'apiAddresses')) }}</span>
      <textarea class="input min-h-20 resize-y" rows="2" :value="modelValue?.[field]?.join('\n')"
        :placeholder="field === 'web' ? 'https://www.example.com' : 'https://api.example.com'"
        @input="update(field, ($event.target as HTMLTextAreaElement).value)" />
    </label>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { SiteOrigins } from '@/types'

const { t } = useI18n()
const fields = ['web', 'api'] as const
const props = defineProps<{ modelValue?: SiteOrigins }>()
const emit = defineEmits<{ 'update:modelValue': [value: SiteOrigins] }>()
function update(field: keyof SiteOrigins, text: string) {
  // Keep the pending newline while editing. The API normalizes on save.
  const lines = text ? text.split(/\r?\n/) : []
  emit('update:modelValue', { web: [], api: [], ...props.modelValue, [field]: lines })
}
</script>
