<script setup lang="ts">
import { computed, ref } from 'vue'
import UIcon from './UIcon.vue'
import { useFormField } from './formField'
import { normalizeText, type TextModelModifiers } from './textModel'
import type { Size } from './theme'

defineOptions({ inheritAttrs: false })
const props = withDefaults(defineProps<{
  modelValue?: string | number | null
  modelModifiers?: TextModelModifiers
  type?: string
  id?: string
  size?: Size
  icon?: string
  trailingIcon?: string
  loading?: boolean
  disabled?: boolean
  required?: boolean
  autocomplete?: string
  class?: unknown
  ui?: { root?: string; base?: string }
}>(), { type: 'text', autocomplete: 'off' })
const emit = defineEmits<{
  'update:modelValue': [value: string | number]
  change: [event: Event]
  blur: [event: FocusEvent]
}>()

const { id, size, invalid, aria } = useFormField(props)
const inputRef = ref<HTMLInputElement | null>(null)
const heights: Record<Size, string> = {
  xs: 'rounded-lg px-2.5 py-1 text-xs',
  sm: 'rounded-lg px-3 py-1.5 text-sm',
  md: 'rounded-xl px-3.5 py-2 text-sm',
  lg: 'rounded-xl px-4 py-2.5 text-sm',
  xl: 'rounded-xl px-4 py-3 text-base',
}
const base = computed(() => ['input', heights[size.value], invalid.value && 'input-error', props.ui?.base])

const leadingIcon = computed(() => (props.loading ? 'i-lucide-loader-circle' : props.icon))

function update(event: Event) {
  emit('update:modelValue', normalizeText((event.target as HTMLInputElement).value, props.modelModifiers, props.type))
}
function onInput(event: Event) {
  if (!props.modelModifiers?.lazy) update(event)
}
function onChange(event: Event) {
  if (props.modelModifiers?.lazy) update(event)
  const target = event.target as HTMLInputElement
  if (props.modelModifiers?.trim) target.value = target.value.trim()
  emit('change', event)
}
defineExpose({ inputRef })
</script>

<template>
  <div :class="['relative inline-flex items-center', ui?.root, props.class]">
    <span v-if="leadingIcon || $slots.leading" class="pointer-events-none absolute left-3 flex text-gray-500 dark:text-dark-400">
      <slot name="leading"><UIcon v-if="leadingIcon" :name="leadingIcon" :class="['size-4', loading && 'animate-spin motion-reduce:animate-none']" /></slot>
    </span>
    <input
      :id="id"
      ref="inputRef"
      :type="type"
      :value="modelValue ?? ''"
      :class="[base, (leadingIcon || $slots.leading) && 'pl-9', (trailingIcon || $slots.trailing) && 'pr-10']"
      :disabled="disabled"
      :required="required"
      :autocomplete="autocomplete"
      :aria-busy="loading || undefined"
      v-bind="{ ...$attrs, ...aria }"
      @input="onInput"
      @change="onChange"
      @blur="emit('blur', $event)"
    >
    <span v-if="trailingIcon || $slots.trailing" class="absolute right-2 flex items-center text-gray-500 dark:text-dark-400">
      <slot name="trailing"><UIcon v-if="trailingIcon" :name="trailingIcon" class="size-4" /></slot>
    </span>
  </div>
</template>
