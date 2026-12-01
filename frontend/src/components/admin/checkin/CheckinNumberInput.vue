<template>
  <input v-model.number="draft" type="number" />
</template>

<script setup lang="ts">
import { computed } from 'vue'

const props = defineProps<{ modelValue: number }>()
const emit = defineEmits<{(e:'update:modelValue', value:number):void}>()

// Keep the native input's in-progress decimal text (e.g. "0.0") while
// exposing numeric values to the existing configuration and preview.
const draft = computed<number|string>({
  get: () => Number.isFinite(props.modelValue) ? props.modelValue : '',
  set: value => emit('update:modelValue', value === '' ? NaN : Number(value)),
})
</script>
