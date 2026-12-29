<script setup lang="ts">
import { computed, provide, useId, useSlots } from 'vue'
import { formFieldKey } from './formField'
import type { Size } from './theme'

const props = withDefaults(defineProps<{
  label?: string
  description?: string
  help?: string
  hint?: string
  error?: string | boolean
  required?: boolean
  size?: Size
  ui?: { container?: string; label?: string }
}>(), { error: undefined })
const slots = useSlots()
const id = useId()

const message = computed(() => (typeof props.error === 'string' ? props.error : ''))
const hasDescription = computed(() => Boolean(props.description || slots.description))
const hasHelp = computed(() => !message.value && Boolean(props.help || slots.help))

provide(formFieldKey, computed(() => ({
  id,
  label: props.label,
  size: props.size,
  invalid: Boolean(props.error),
  describedBy: [
    hasDescription.value && `${id}-description`,
    message.value && `${id}-error`,
    hasHelp.value && `${id}-help`,
  ].filter(Boolean).join(' ') || undefined,
})))
</script>

<template>
  <div>
    <div v-if="label || $slots.label || hint || $slots.hint" class="mb-1.5 flex items-center justify-between gap-2">
      <label :for="id" :class="['text-sm font-medium text-gray-700 dark:text-gray-300', size === 'xs' && 'text-xs', ui?.label]">
        <slot name="label">{{ label }}</slot>
        <span v-if="required" class="ml-0.5 text-red-500" aria-hidden="true">*</span>
      </label>
      <span v-if="hint || $slots.hint" class="text-xs text-gray-500 dark:text-dark-400"><slot name="hint">{{ hint }}</slot></span>
    </div>
    <p v-if="hasDescription" :id="`${id}-description`" class="mb-1.5 text-xs text-gray-500 dark:text-dark-400">
      <slot name="description">{{ description }}</slot>
    </p>
    <div :class="ui?.container">
      <slot :id="id" :error="error" />
    </div>
    <p v-if="message" :id="`${id}-error`" class="input-error-text" role="alert">{{ message }}</p>
    <p v-else-if="hasHelp" :id="`${id}-help`" class="input-hint"><slot name="help">{{ help }}</slot></p>
  </div>
</template>
