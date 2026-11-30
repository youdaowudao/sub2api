<template>
  <BaseDialog :show="show" :title="t('admin.running.title')" width="full" @close="emit('close')">
    <RunningRequestsPanel v-if="show" :filters="filters" show-open-usage @navigate="emit('close')" />
  </BaseDialog>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { RunningFilter } from '@/api/admin/runningRequests'
import BaseDialog from '@/components/common/BaseDialog.vue'
import RunningRequestsPanel from './RunningRequestsPanel.vue'
defineProps<{ show: boolean; filters: RunningFilter }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
</script>
