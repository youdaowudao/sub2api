<script setup lang="ts">
import { computed, useId } from 'vue'
import { useFormField } from './formField'
import type { Size } from './theme'

defineOptions({ inheritAttrs: false })
const props = defineProps<{
  modelValue?: boolean | 'indeterminate' | null
  label?: string
  description?: string
  id?: string
  size?: Size
  disabled?: boolean
  required?: boolean
  class?: unknown
  ui?: { label?: string }
}>()
const emit = defineEmits<{ 'update:modelValue': [value: boolean]; change: [event: Event] }>()

const { id: fieldId, aria } = useFormField(props)
const ownId = useId()
const inputId = computed(() => fieldId.value ?? ownId)

function onChange(event: Event) {
  emit('update:modelValue', (event.target as HTMLInputElement).checked)
  emit('change', event)
}
</script>

<template>
  <div :class="['inline-flex items-start gap-2', props.class]">
    <input
      :id="inputId"
      type="checkbox"
      :checked="modelValue === true"
      :indeterminate="modelValue === 'indeterminate'"
      :disabled="disabled"
      :required="required"
      class="mt-0.5 size-4 shrink-0 cursor-pointer rounded border-gray-300 text-primary-600 accent-primary-600 focus:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-50 dark:border-dark-600 dark:bg-dark-800"
      v-bind="{ ...$attrs, ...aria }"
      @change="onChange"
    >
    <span v-if="label || $slots.label || description || $slots.description" class="text-sm">
      <label v-if="label || $slots.label" :for="inputId" :class="ui?.label ?? 'font-medium text-default'"><slot name="label">{{ label }}</slot></label>
      <span v-if="description || $slots.description" class="block text-xs text-muted"><slot name="description">{{ description }}</slot></span>
    </span>
  </div>
</template>
