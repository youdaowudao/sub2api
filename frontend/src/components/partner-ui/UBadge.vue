<script setup lang="ts">
import UIcon from './UIcon.vue'
import { softBackground, softBorder, textColor, type Color, type Size } from './theme'

withDefaults(defineProps<{
  label?: string | number
  icon?: string
  color?: Color
  variant?: 'solid' | 'outline' | 'soft' | 'subtle'
  size?: Size
}>(), {
  color: 'primary',
  variant: 'subtle',
  size: 'sm',
})

const solid: Record<Color, string> = {
  primary: 'bg-primary-600 text-white',
  neutral: 'bg-gray-700 text-white dark:bg-gray-200 dark:text-gray-900',
  error: 'bg-red-600 text-white',
  warning: 'bg-amber-600 text-white',
  success: 'bg-emerald-600 text-white',
  info: 'bg-sky-600 text-white',
}
const sizes: Record<Size, string> = {
  xs: 'gap-1 px-1.5 py-0.5 text-[11px]/4',
  sm: 'gap-1 px-2 py-0.5 text-xs',
  md: 'gap-1 px-2.5 py-1 text-xs',
  lg: 'gap-1.5 px-3 py-1 text-sm',
  xl: 'gap-1.5 px-3 py-1.5 text-base',
}
</script>

<template>
  <span
    :class="[
      'inline-flex items-center rounded-full border font-medium',
      sizes[size],
      variant === 'solid' ? `border-transparent ${solid[color]}` : textColor[color],
      variant === 'outline' && softBorder[color],
      variant === 'soft' && `border-transparent ${softBackground[color]}`,
      variant === 'subtle' && `${softBorder[color]} ${softBackground[color]}`,
    ]"
  >
    <slot name="leading"><UIcon v-if="icon" :name="icon" class="size-3 shrink-0" /></slot>
    <slot>{{ label }}</slot>
    <slot name="trailing" />
  </span>
</template>
