<template>
  <div class="min-h-5 text-xs text-gray-500" role="status">
    <span v-if="loading">{{ t('common.loading') }}</span>
    <button v-else-if="failed" type="button" class="text-amber-600" @click="emit('retry')">{{ t('admin.accounts.groupOptionsUnavailable') }} {{ t('admin.accounts.groupOptionsRetry') }}</button>
  </div>
</template>
<script setup lang="ts">
import { useI18n } from 'vue-i18n'
defineProps<{loading: boolean; failed: boolean}>()
const emit = defineEmits<{retry: []}>()
const { t } = useI18n()
</script>
