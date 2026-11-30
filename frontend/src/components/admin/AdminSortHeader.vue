<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AdminSortOrder } from '@/composables/useAdminLocalSort'
const props = defineProps<{ label: string; sortKey: string; activeKey: string; order: AdminSortOrder; options?: { key: string; label: string }[]; pageOnly?: boolean }>()
const emit = defineEmits<{ sort: [key: string] }>()
const { t } = useI18n()
const active = computed(() => props.options ? props.options.some(option => option.key === props.activeKey) : props.activeKey === props.sortKey)
const arrow = computed(() => active.value ? props.order === 'asc' ? '↑' : '↓' : '↕')
</script>
<template>
  <div class="inline-flex max-w-full flex-col items-start gap-0.5 normal-case tracking-normal" @click.stop>
    <template v-if="options?.length">
      <span>{{ label }}</span>
      <div class="flex max-w-full items-center gap-1">
        <select class="input min-w-0 max-w-32 py-0.5 text-xs" :aria-label="label" :value="active ? activeKey : ''" @change="emit('sort', ($event.target as HTMLSelectElement).value)">
          <option value="">{{ t(active ? 'admin.sort.reset' : 'admin.sort.pickMetric') }}</option>
          <option v-for="option in options" :key="option.key" :value="option.key">{{ option.label }}</option>
        </select>
        <button v-if="active" type="button" :aria-label="t('admin.sort.reverse')" class="shrink-0 font-medium text-primary-600" @click="emit('sort', activeKey)">{{ arrow }}</button>
      </div>
    </template>
    <button v-else type="button" class="whitespace-nowrap hover:text-primary-600" :class="active && 'text-primary-600 dark:text-primary-400'" :aria-label="pageOnly ? `${label} (${t('admin.sort.currentPage')})` : label" @click="emit('sort', sortKey)">{{ label }} <span aria-hidden="true">{{ arrow }}</span></button>
    <span v-if="pageOnly" class="text-[10px] font-normal text-gray-500 dark:text-gray-400">{{ t('admin.sort.currentPage') }}</span>
  </div>
</template>
