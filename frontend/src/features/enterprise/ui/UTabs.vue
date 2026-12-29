<script setup lang="ts">
import { ref, watchPostEffect } from 'vue'
import UBadge from './UBadge.vue'
import UIcon from './UIcon.vue'

export interface TabItem {
  value: string | number
  label?: string
  icon?: string
  badge?: string | number
  disabled?: boolean
}

/** 只做标签条，内容由页面自己切换；搬来的页面全部是 :content="false"。 */
const props = defineProps<{
  modelValue?: string | number
  items: TabItem[]
  content?: false
  variant?: 'link'
  ui?: { list?: string; trigger?: string; indicator?: string }
}>()
const emit = defineEmits<{ 'update:modelValue': [value: string | number] }>()
const buttons = ref<HTMLButtonElement[]>([])
watchPostEffect(() => {
  const selected = buttons.value[props.items.findIndex(item => item.value === props.modelValue)]
  selected?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
})

function select(item: TabItem) {
  if (!item.disabled && item.value !== props.modelValue) emit('update:modelValue', item.value)
}
function move(event: KeyboardEvent, from: number) {
  const step = { ArrowRight: 1, ArrowLeft: -1 }[event.key]
  const enabled = props.items.map((item, index) => (item.disabled ? -1 : index)).filter(index => index >= 0)
  let next: number | undefined
  if (event.key === 'Home') next = enabled[0]
  else if (event.key === 'End') next = enabled[enabled.length - 1]
  else if (step) next = enabled[(enabled.indexOf(from) + step + enabled.length) % enabled.length]
  if (next === undefined) return
  event.preventDefault()
  buttons.value[next]?.focus()
  select(props.items[next])
}
</script>

<template>
  <div>
    <div role="tablist" :class="['flex border-b border-gray-200 dark:border-dark-700', ui?.list]">
      <button
        v-for="(item, index) in items"
        :key="item.value"
        ref="buttons"
        type="button"
        role="tab"
        :aria-selected="item.value === modelValue"
        :tabindex="item.value === modelValue ? 0 : -1"
        :disabled="item.disabled"
        :class="[
          'relative inline-flex items-center gap-1.5 px-3 py-2 text-sm font-medium transition-colors focus:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-primary-500 disabled:cursor-not-allowed disabled:opacity-50',
          item.value === modelValue ? 'text-primary-600 dark:text-primary-400' : 'text-gray-500 dark:text-dark-400 hover:text-gray-900 dark:hover:text-white',
          ui?.trigger,
        ]"
        @click="select(item)"
        @keydown="move($event, index)"
      >
        <slot name="leading" :item="item"><UIcon v-if="item.icon" :name="item.icon" class="size-4 shrink-0" /></slot>
        <span><slot :item="item">{{ item.label }}</slot></span>
        <slot name="trailing" :item="item">
          <UBadge v-if="item.badge !== undefined && item.badge !== ''" :label="item.badge" color="neutral" size="xs" />
        </slot>
        <span v-if="item.value === modelValue" :class="['absolute inset-x-0 -bottom-px h-0.5 rounded-full bg-primary-500', ui?.indicator]" />
      </button>
    </div>
  </div>
</template>
