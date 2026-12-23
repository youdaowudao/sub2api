<script setup lang="ts">
import { computed, useId } from 'vue'
import { useFormField } from './formField'
import type { Size } from './theme'

defineOptions({ inheritAttrs: false })
const props = defineProps<{
  modelValue?: boolean
  label?: string
  description?: string
  id?: string
  size?: Size
  disabled?: boolean
  loading?: boolean
  class?: unknown
}>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; change: [value: boolean] }>()

const { id: fieldId, size, aria } = useFormField(props)
const ownId = useId()
const inputId = computed(() => fieldId.value ?? ownId)
const small = computed(() => size.value === 'xs' || size.value === 'sm')

function toggle() {
  emit('update:modelValue', !props.modelValue)
  emit('change', !props.modelValue)
}
</script>

<template>
  <div :class="['inline-flex items-start gap-2', props.class]">
    <button
      :id="inputId"
      type="button"
      role="switch"
      :aria-checked="Boolean(modelValue)"
      :disabled="disabled || loading"
      :class="[
        'relative inline-flex shrink-0 rounded-full border-2 border-transparent transition-colors duration-200 focus:outline-none focus-visible:ring-2 focus-visible:ring-primary-500 focus-visible:ring-offset-2 disabled:cursor-not-allowed disabled:opacity-50 dark:focus-visible:ring-offset-dark-800',
        small ? 'h-5 w-9' : 'h-6 w-11',
        modelValue ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600',
      ]"
      v-bind="{ ...$attrs, ...aria }"
      @click="toggle"
    >
      <span
        :class="[
          'pointer-events-none inline-block rounded-full bg-white shadow transition-transform duration-200',
          small ? 'size-4' : 'size-5',
          modelValue ? (small ? 'translate-x-4' : 'translate-x-5') : 'translate-x-0',
        ]"
      />
    </button>
    <span v-if="label || $slots.label || description" class="text-sm">
      <label v-if="label || $slots.label" :for="inputId" class="font-medium text-default"><slot name="label">{{ label }}</slot></label>
      <span v-if="description" class="block text-xs text-muted">{{ description }}</span>
    </span>
  </div>
</template>
