<template>
  <details v-if="historyRows.length" class="my-2 min-w-0 rounded border border-gray-200 p-2 text-xs dark:border-dark-600" data-testid="quick-test-history">
    <summary class="cursor-pointer">{{ t('admin.accounts.batchTest.quickHistory') }}</summary>
    <details v-for="row in historyRows" :key="row.key" class="mt-2 break-all">
      <summary>{{ row.mappingKey }} → {{ row.target }} · {{ t('admin.accounts.batchTest.' + (row.result?.status || 'unknown')) }} · {{ (row.elapsed / 1000).toFixed(1) }}s</summary>
      <p class="text-gray-500">{{ t('admin.accounts.batchTest.lastResult') }} · {{ t('admin.accounts.batchTest.savedConnectionResult') }}</p>
      <p v-if="row.result?.actualModel" class="break-all">{{ row.result.actualModel }}</p>
      <pre v-if="row.result?.error" class="max-h-32 overflow-auto whitespace-pre-wrap text-red-600">{{ row.result.error }}</pre>
      <pre v-if="row.result?.text" class="max-h-32 overflow-auto whitespace-pre-wrap">{{ row.result.text }}</pre>
      <button v-if="row.mode !== 'text'" type="button" class="underline" @click="session.openDetailed(row)">{{ t('admin.accounts.batchTest.details') }}</button>
    </details>
  </details>
  <AccountTestModal v-if="session.detail.value" :show="session.detailShow.value && visible" :account="session.detail.value.account" :quick-selection="session.detail.value" :quick-history="session.records[session.detail.value.key]?.detailed" :quick-can-start="!connectionDirty && !quickTestUnavailable(session.account.value, session.detail.value.mappingKey, session.detail.value.target)" @close="session.closeDetailed" @quick-result="session.detailedResult" @quick-busy="session.detailedBusy" @quick-snapshot="session.recordDetailedSnapshot" />
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AccountQuickTestSession } from '@/composables/useAccountQuickTestSession'
import { quickTestUnavailable } from '@/utils/accountQuickModelTest'
import AccountTestModal from '@/components/admin/account/AccountTestModal.vue'
const props = defineProps<{ session: AccountQuickTestSession; visible: boolean; connectionDirty?: boolean }>()
const { t } = useI18n()
const historyRows = computed(() => Object.values(props.session.records)
  .filter(row => row.previewProtocol === undefined && (row.result || row.detailed)))
</script>
