<template>
  <Select
    class="account-sort-menu min-w-0 max-w-full normal-case tracking-normal"
    :aria-label="ariaLabel"
    :model-value="activeKey"
    :options="options"
    :searchable="false"
    keep-dropdown-width
    @change="select"
  >
    <template #selected>
      <span class="flex min-w-0 items-center gap-1" :title="ariaLabel">
        <span class="truncate">{{ label }}</span>
        <span v-if="activeKey" class="shrink-0 text-primary-600 dark:text-primary-400" aria-hidden="true">{{ order === 'asc' ? '↑' : '↓' }}</span>
        <span v-if="detail" class="truncate text-[10px] font-normal tabular-nums text-gray-500 dark:text-gray-400">{{ detail }}</span>
        <span v-if="warning" class="shrink-0 font-semibold text-amber-600" aria-hidden="true">!</span>
      </span>
    </template>
    <template #group="{ label: note }">
      <span class="min-w-0 whitespace-normal break-words text-xs font-normal normal-case tracking-normal">{{ note }}</span>
    </template>
  </Select>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import Select, { type SelectOption } from '@/components/common/Select.vue'

const props = defineProps<{
  label: string
  activeKey?: string
  order?: 'asc' | 'desc'
  options: SelectOption[]
  detail?: string
  warning?: string
}>()

const emit = defineEmits<{ sort: [key: string] }>()

const ariaLabel = computed(() => {
  const metric = props.activeKey && props.options.find(option => option.value === props.activeKey)?.label
  const direction = props.activeKey && (props.order === 'asc' ? '↑' : '↓')
  return [props.label, metric !== props.label ? metric : '', direction, props.detail, props.warning].filter(Boolean).join(' · ')
})

const select = (key: SelectOption['value']) => {
  if (typeof key === 'string') emit('sort', key)
}
</script>

<style scoped>
.account-sort-menu :deep(.select-trigger) {
  @apply min-w-0 gap-1 rounded-md border-0 bg-transparent px-0 py-0.5 text-inherit dark:bg-transparent;
}
.account-sort-menu :deep(.select-icon svg) {
  @apply h-3 w-3;
}
</style>
