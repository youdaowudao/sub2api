<script setup lang="ts">
import { computed } from 'vue'
import Select from '@/components/common/Select.vue'
import { useFormField } from './formField'
import type { Size } from './theme'

type Value = string | number | boolean | null
const props = withDefaults(defineProps<{
  modelValue?: Value
  items: Array<Record<string, unknown>>
  valueKey?: string
  labelKey?: string
  id?: string
  size?: Size
  placeholder?: string
  disabled?: boolean
}>(), { valueKey: 'value', labelKey: 'label' })
const emit = defineEmits<{ 'update:modelValue': [value: Value] }>()
const { label, invalid, aria } = useFormField(props)
// 搬来的页面里，它和输入框放在同一个表单项中：编号留给输入框，这里把名称和当前选中的一起读出来。
// 单独使用时，从 UFormField 的插槽取编号传进来，点标题就能打开。
const ariaLabel = computed(() => {
  const picked = props.items.find(item => item[props.valueKey] === props.modelValue)?.[props.labelKey]
  return [label.value, picked ?? props.placeholder].filter(Boolean).join(' ') || undefined
})
</script>

<template>
  <Select
    :id="id"
    :model-value="modelValue"
    :options="items"
    :value-key="valueKey"
    :label-key="labelKey"
    :placeholder="placeholder"
    :disabled="disabled"
    :error="invalid"
    :aria-label="ariaLabel"
    :aria-describedby="aria['aria-describedby']"
    @update:model-value="emit('update:modelValue', $event as Value)"
  />
</template>
