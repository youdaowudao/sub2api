<template>
  <div class="flex items-center justify-between gap-4">
    <div class="min-w-0">
      <p class="text-sm font-medium text-gray-900 dark:text-gray-100">{{ label }}</p>
      <p v-if="help" class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ help }}</p>
    </div>
    <Toggle :model-value="modelValue" :disabled="disabled" :aria-label="label" :class="{'opacity-50 cursor-not-allowed':disabled}" @update:model-value="emit('update:modelValue', $event)" />
  </div>
</template>
<script setup lang="ts">
import Toggle from '@/components/common/Toggle.vue'
defineProps<{ modelValue: boolean; disabled?: boolean; label: string; help?: string }>()
const emit = defineEmits<{(e:'update:modelValue', value:boolean):void}>()
</script>
