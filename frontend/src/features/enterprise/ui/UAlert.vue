<script setup lang="ts">
import UIcon from './UIcon.vue'
import { paleBackground, softBorder, textColor, type Color } from './theme'

withDefaults(defineProps<{
  title?: string
  description?: string
  icon?: string
  color?: Color
  variant?: 'outline' | 'soft' | 'subtle'
  orientation?: 'vertical' | 'horizontal'
}>(), { color: 'primary', variant: 'subtle', orientation: 'vertical' })
</script>

<template>
  <div
    :class="[
      'flex gap-2.5 rounded-xl border p-3.5 text-sm',
      textColor[color],
      orientation === 'horizontal' ? 'items-center' : 'items-start',
      variant === 'soft' ? 'border-transparent' : softBorder[color],
      variant !== 'outline' && paleBackground[color],
    ]"
  >
    <slot name="leading"><UIcon v-if="icon" :name="icon" class="mt-0.5 size-4 shrink-0" /></slot>
    <div class="min-w-0 flex-1">
      <div v-if="title || $slots.title" class="font-medium"><slot name="title">{{ title }}</slot></div>
      <div v-if="description || $slots.description" :class="['[overflow-wrap:anywhere]', (title || $slots.title) && 'mt-1 opacity-90']">
        <slot name="description">{{ description }}</slot>
      </div>
      <div v-if="orientation === 'vertical' && $slots.actions" class="mt-2.5 flex flex-wrap items-center gap-2"><slot name="actions" /></div>
    </div>
    <div v-if="orientation === 'horizontal' && $slots.actions" class="flex shrink-0 items-center gap-2"><slot name="actions" /></div>
  </div>
</template>
