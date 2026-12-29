<script setup lang="ts">
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { AppLayout } from '@/components/layout'
import { useAuthStore, useAppStore } from '@/stores'
import { usePaymentStore } from '@/stores/payment'
import { clearAllAffiliateReferralCodes } from '@/utils/oauthAffiliate'
import { pendingTransfer } from './api'
import EnterpriseTransfer from './EnterpriseTransfer.vue'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const app = useAppStore()
const { t } = useI18n()
const invitation = new URLSearchParams(route.hash.slice(1)).get('enterprise') || pendingTransfer()
const account = auth.user

function completed() {
  auth.finishAccountTransfer()
  usePaymentStore().clearCurrentOrder()
  clearAllAffiliateReferralCodes()
  app.showSuccess(t('enterprise.transferDone'))
  void router.replace('/login')
}
</script>

<template>
  <AppLayout>
    <div class="card mx-auto max-w-xl space-y-4 p-6">
      <h1 class="text-lg font-semibold">{{ t('enterprise.transferTitle') }}</h1>
      <p v-if="!invitation">{{ t('enterprise.transferMissing') }}</p>
      <EnterpriseTransfer v-else-if="account && !account.enterprise_id && !auth.isAdmin"
        :invitation="invitation" :email="account.email" @saved="completed" />
      <p v-else>{{ t('enterprise.transferPersonalOnly') }}</p>
      <router-link to="/dashboard" class="inline-block text-sm text-primary-600 dark:text-primary-400">
        {{ t('enterprise.cancel') }}
      </router-link>
    </div>
  </AppLayout>
</template>
