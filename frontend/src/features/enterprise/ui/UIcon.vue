<script setup lang="ts">
import { computed, h, type FunctionalComponent } from 'vue'
import { lucideIcons } from './lucideIcons'

const props = defineProps<{ name: string }>()

const nodes = computed(() => lucideIcons[props.name.replace(/^i-lucide-/, '')] ?? [])
const Shapes: FunctionalComponent = () => nodes.value.map(([tag, attrs]) => h(tag, attrs))
</script>

<template>
  <svg
    viewBox="0 0 24 24"
    width="1em"
    height="1em"
    fill="none"
    stroke="currentColor"
    stroke-width="1.75"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
    :data-icon="name"
  >
    <Shapes />
  </svg>
</template>
