<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import CapacityBadge from '@/components/account/CapacityBadge.vue'
const props = defineProps<{ count: number | null | undefined; max?: number; disabled?: boolean }>()
const emit = defineEmits<{ open: [] }>()
const { t } = useI18n()
const color = computed(() => props.count != null && props.count > 0 ? 'bg-yellow-100 text-yellow-700 dark:bg-yellow-900/30 dark:text-yellow-400' : 'bg-gray-100 text-gray-600 dark:bg-gray-800 dark:text-gray-400')
</script>
<template>
  <button type="button" class="self-start hover:underline disabled:cursor-default" :disabled="disabled || count == null" :title="t(max == null ? 'admin.running.current' : 'admin.running.capacityHint')" :aria-label="`${t('admin.running.current')} ${count ?? '—'}`" @click="emit('open')">
    <CapacityBadge v-if="max != null" :color-class="color" :current="count ?? '—'" :max="max" />
    <span v-else :class="['inline-flex rounded-md px-1.5 py-0.5 text-xs font-medium', color]">{{ t('admin.running.current') }} {{ count ?? '—' }}</span>
  </button>
</template>
