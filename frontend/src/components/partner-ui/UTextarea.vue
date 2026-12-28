<script setup lang="ts">
import { computed } from 'vue'
import { useFormField } from './formField'
import { normalizeText, type TextModelModifiers } from './textModel'
import type { Size } from './theme'

defineOptions({ inheritAttrs: false })
const props = withDefaults(defineProps<{
  modelValue?: string | null
  modelModifiers?: TextModelModifiers
  id?: string
  rows?: number
  size?: Size
  disabled?: boolean
  required?: boolean
  class?: unknown
}>(), { rows: 3 })
const emit = defineEmits<{
  'update:modelValue': [value: string]
  change: [event: Event]
  blur: [event: FocusEvent]
}>()

const { id, size, invalid, aria } = useFormField(props)
const small = computed(() => size.value === 'xs' || size.value === 'sm')

function update(event: Event) {
  emit('update:modelValue', String(normalizeText((event.target as HTMLTextAreaElement).value, props.modelModifiers)))
}
function onInput(event: Event) {
  if (!props.modelModifiers?.lazy) update(event)
}
function onChange(event: Event) {
  if (props.modelModifiers?.lazy) update(event)
  const target = event.target as HTMLTextAreaElement
  if (props.modelModifiers?.trim) target.value = target.value.trim()
  emit('change', event)
}
</script>

<template>
  <div :class="['inline-flex', props.class]">
    <textarea
      :id="id"
      :value="modelValue ?? ''"
      :rows="rows"
      :class="['input', small ? 'rounded-lg px-3 py-1.5' : 'px-3.5 py-2', invalid && 'input-error']"
      :disabled="disabled"
      :required="required"
      v-bind="{ ...$attrs, ...aria }"
      @input="onInput"
      @change="onChange"
      @blur="emit('blur', $event)"
    />
  </div>
</template>
