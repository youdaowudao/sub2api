<script setup lang="ts">
import { computed, useSlots } from 'vue'
import { RouterLink, type RouteLocationRaw } from 'vue-router'
import UIcon from './UIcon.vue'
import { softBackground, softBorder, textColor, type Color, type Size, type Variant } from './theme'

const props = withDefaults(defineProps<{
  label?: string | number
  icon?: string
  trailingIcon?: string
  /** 把 icon 放到文字后面 */
  trailing?: boolean
  color?: Color
  variant?: Variant
  size?: Size
  type?: 'button' | 'submit' | 'reset'
  to?: RouteLocationRaw
  loading?: boolean
  disabled?: boolean
  square?: boolean
  block?: boolean
  ui?: { base?: string; leadingIcon?: string; label?: string }
}>(), {
  color: 'primary',
  variant: 'solid',
  size: 'md',
  type: 'button',
})
const slots = useSlots()

const inactive = computed(() => props.disabled || props.loading)
const iconOnly = computed(() => props.square || (!slots.default && props.label === undefined))

const sizes: Record<Size, [normal: string, square: string, icon: string]> = {
  xs: ['gap-1 rounded-lg px-2.5 py-1 text-xs', 'rounded-lg p-1.5 text-xs', 'size-3.5'],
  sm: ['gap-1.5 rounded-lg px-3 py-1.5 text-xs', 'rounded-lg p-2 text-xs', 'size-4'],
  md: ['gap-2 rounded-xl px-4 py-2 text-sm', 'rounded-xl p-2.5 text-sm', 'size-4'],
  lg: ['gap-2 rounded-xl px-5 py-2.5 text-sm', 'rounded-xl p-3 text-sm', 'size-5'],
  xl: ['gap-2 rounded-2xl px-6 py-3 text-base', 'rounded-2xl p-3.5 text-base', 'size-5'],
}

const solid: Record<Color, string> = {
  primary: 'btn-primary',
  neutral: 'btn-secondary',
  error: 'btn-danger',
  warning: 'btn-warning',
  success: 'btn-success',
  info: 'bg-sky-600 text-white hover:bg-sky-700',
}
const softHover: Record<Color, string> = {
  primary: 'hover:bg-primary-200 dark:hover:bg-primary-900/50',
  neutral: 'hover:bg-gray-200 dark:hover:bg-dark-600',
  error: 'hover:bg-red-200 dark:hover:bg-red-900/50',
  warning: 'hover:bg-amber-200 dark:hover:bg-amber-900/50',
  success: 'hover:bg-emerald-200 dark:hover:bg-emerald-900/50',
  info: 'hover:bg-sky-200 dark:hover:bg-sky-900/50',
}

const look = computed(() => {
  const c = props.color
  switch (props.variant) {
    case 'solid':
      return solid[c]
    case 'outline':
      return `border bg-white hover:bg-gray-50 dark:bg-dark-800 dark:hover:bg-dark-700 ${softBorder[c]} ${textColor[c]}`
    case 'soft':
      return `${softBackground[c]} ${softHover[c]} ${textColor[c]}`
    case 'subtle':
      return `border ${softBorder[c]} ${softBackground[c]} ${softHover[c]} ${textColor[c]}`
    case 'ghost':
      return `hover:bg-gray-100 dark:hover:bg-dark-700 ${textColor[c]}`
    default:
      return `hover:underline ${textColor[c]}`
  }
})

const spinner = computed(() => (props.loading ? 'i-lucide-loader-circle' : undefined))
const leftIcon = computed(() => (props.trailing ? undefined : spinner.value ?? props.icon))
const rightIcon = computed(() => (props.trailing ? spinner.value ?? props.icon ?? props.trailingIcon : props.trailingIcon))
const spin = (icon: string) => icon === spinner.value && 'animate-spin motion-reduce:animate-none'
const classes = computed(() => [
  'btn',
  sizes[props.size][iconOnly.value ? 1 : 0],
  look.value,
  props.block && 'w-full',
  inactive.value && 'cursor-not-allowed opacity-50',
  props.ui?.base,
])

function guard(event: Event) {
  if (!inactive.value) return
  event.preventDefault()
  event.stopImmediatePropagation()
}
</script>

<template>
  <component
    :is="to ? RouterLink : 'button'"
    :class="classes"
    v-bind="to ? { to, 'aria-disabled': inactive || undefined, tabindex: inactive ? -1 : undefined } : { type, disabled: inactive }"
    :aria-busy="loading || undefined"
    @click.capture="guard"
  >
    <slot name="leading">
      <UIcon
        v-if="leftIcon"
        :name="leftIcon"
        :class="[sizes[size][2], 'shrink-0', spin(leftIcon), ui?.leadingIcon]"
      />
    </slot>
    <slot>
      <span v-if="label !== undefined" :class="['truncate', ui?.label]">{{ label }}</span>
    </slot>
    <slot name="trailing">
      <UIcon v-if="rightIcon" :name="rightIcon" :class="[sizes[size][2], 'shrink-0', spin(rightIcon)]" />
    </slot>
  </component>
</template>
