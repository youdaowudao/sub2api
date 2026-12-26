<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { EnterpriseStatus } from './api'

defineProps<{ status?: EnterpriseStatus }>()
const { t } = useI18n()
</script>

<template>
  <div v-if="status?.company_disabled || status?.owner_api_disabled" role="status"
    class="space-y-1 rounded-xl border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900 dark:border-amber-700 dark:bg-amber-900/20 dark:text-amber-200">
    <p v-if="status.company_disabled">{{ t('enterprise.companyDisabled') }}</p>
    <p v-if="status.owner_api_disabled">{{ t('enterprise.ownerRestricted') }}</p>
  </div>
</template>
