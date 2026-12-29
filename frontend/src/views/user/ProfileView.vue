<template>
  <AppLayout>
    <template #header-actions>
      <button v-if="!hasQuota && checkin.enabled" type="button" class="daily-top-sign" data-testid="profile-checkin-header" :class="{ 'is-done': checkin.details?.status === 'done', 'is-waiting': checkin.details?.status === 'too_new' }" :disabled="checkinDisabled" :title="checkin.details?.status === 'too_new' ? t('checkin.accountAgeWait',{hours:(checkin.details.min_account_age_days ?? 1)*24}) : undefined" @click="activateCheckin"><Icon name="calendar" size="sm" /><span>{{ checkin.details?.status === 'done' ? t('checkin.signed') : checkin.details?.status === 'too_new' ? (checkin.waitingChecking ? t('checkin.waitingConfirm') : checkin.waitingTime ? t('checkin.waitingRemaining', {time:checkin.waitingTime}) : t('checkin.accountAgeWait', {hours:(checkin.details.min_account_age_days ?? 1)*24})) : t('checkin.headerSign') }}</span></button>
    </template>
    <div class="redesign" data-testid="profile-shell">
      <div class="page narrow">
        <ProfileInfoCard :user="user" :contact-info="contactInfo" :account-visible="activeTab === 'account'" :linuxdo-enabled="linuxdoOAuthEnabled" :dingtalk-enabled="dingtalkOAuthEnabled" :oidc-enabled="oidcOAuthEnabled" :oidc-provider-name="oidcOAuthProviderName" :wechat-enabled="wechatOAuthEnabled" :wechat-open-enabled="wechatOAuthOpenEnabled" :wechat-mp-enabled="wechatOAuthMPEnabled">
          <template #balance-actions>
            <button v-if="!hasQuota && checkin.enabled" type="button" class="btn btn-sec btn-sm bal-ci" :class="{ 'is-done': checkin.details?.status === 'done', 'is-waiting': checkin.details?.status === 'too_new' }" :disabled="checkinDisabled" :title="checkin.details?.status === 'too_new' ? t('checkin.accountAgeWait',{hours:(checkin.details.min_account_age_days ?? 1)*24}) : undefined" @click="activateCheckin"><Icon :name="checkin.details?.status === 'done' ? 'check' : 'calendar'" size="sm" />{{ checkin.details?.status === 'done' ? t('profile.redesign.todaySigned') : checkin.details?.status === 'too_new' ? (checkin.waitingChecking ? t('checkin.waitingConfirm') : checkin.waitingTime ? t('checkin.waitingRemaining', {time:checkin.waitingTime}) : t('checkin.accountAgeWait', {hours:(checkin.details.min_account_age_days ?? 1)*24})) : t('checkin.headerSign') }}</button>
          </template>
          <AccountDetails v-if="user?.enterprise_id" @company="companyName = $event" />
          <div ref="tabBar" class="tabs" role="tablist">
            <button v-for="tab in tabList" :key="tab" type="button" role="tab" :class="{ on: activeTab === tab }" :aria-selected="activeTab === tab" @click="selectTab(tab)">{{ tab === 'enterprise' ? t('enterprise.account') : t('profile.redesign.'+tab) }}<span v-if="tab === 'recharge' && rechargeCount !== null" class="cnt">{{ rechargeCount }}</span></button>
          </div>
          <div v-if="!activeTab" class="flex justify-center py-12"><LoadingSpinner /></div>
          <div v-if="!hasQuota" v-show="activeTab === 'checkin'" class="ci-pane">
            <UserDashboardCheckin ref="checkinCard" class="ci-card" :checkin="checkin" />
            <ProfileCheckinRecords v-if="!isPartner" :checkin="checkin" :visible="activeTab === 'checkin'" />
          </div>
          <ProfileRechargeRecords v-if="!hasQuota && !isPartner" v-show="activeTab === 'recharge'" @count="rechargeCount = $event" />
          <section v-show="activeTab === 'security'" class="card profile-security">
            <ProfilePasswordForm embedded />
            <ProfileTotpCard />
            <ProfilePasskeyCard :enabled="passkeyEnabled" />
          </section>
          <OpenEnterprise v-if="activeTab === 'enterprise' && showEnterpriseTab" :key="user?.id" :company="companyName" />
          <ProfileBalanceNotifyCard v-if="user && balanceLowNotifyEnabled" v-show="activeTab === 'notify'" :enabled="user.balance_notify_enabled ?? false" :threshold="user.balance_notify_threshold" :extra-emails="user.balance_notify_extra_emails ?? []" :system-default-threshold="hasQuota ? 0 : user.enterprise_id && !systemDefaultThreshold ? 10 : systemDefaultThreshold" :user-email="user.email" />
        </ProfileInfoCard>
      </div>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { computed, nextTick, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import UserDashboardCheckin from '@/components/user/dashboard/UserDashboardCheckin.vue'
import ProfileCheckinRecords from '@/components/user/profile/ProfileCheckinRecords.vue'
import { useDashboardCheckin } from '@/composables/useDashboardCheckin'
import { isEmailBound } from '@/utils/profileEmailBound'
import { useRoute, useRouter } from 'vue-router'
import '@/styles/user-redesign.css'
import ProfileRechargeRecords from '@/components/user/profile/ProfileRechargeRecords.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import OpenEnterprise from '@/features/enterprise/OpenEnterprise.vue'
import AccountDetails from '@/features/enterprise/AccountDetails.vue'
import { profileTabs, initialProfileTab, validProfileTab, type ProfileTab } from '@/utils/profileTabs'
import AppLayout from '@/components/layout/AppLayout.vue'
import ProfileBalanceNotifyCard from '@/components/user/profile/ProfileBalanceNotifyCard.vue'
import ProfileInfoCard from '@/components/user/profile/ProfileInfoCard.vue'
import ProfilePasswordForm from '@/components/user/profile/ProfilePasswordForm.vue'
import ProfileTotpCard from '@/components/user/profile/ProfileTotpCard.vue'
import ProfilePasskeyCard from '@/components/user/profile/ProfilePasskeyCard.vue'
import { isWeChatWebOAuthEnabled } from '@/api/auth'
import { useAppStore } from '@/stores/app'
import { FeatureFlags, resolveFeatureFlag } from '@/utils/featureFlags'
import { useAuthStore } from '@/stores/auth'

const { t } = useI18n()
const route = useRoute()
const router = useRouter()
const activeTab = ref<ProfileTab | null>(null)
const tabBar = ref<HTMLElement>()
watch(activeTab, () => {
  const selected = tabBar.value?.querySelector<HTMLElement>('[aria-selected="true"]')
  selected?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' })
}, { flush: 'post' })
const settingsReady = ref(false)
const appStore = useAppStore()
const isPartner = computed(() => appStore.cachedPublicSettings?.partner_customer === true)
const checkin = reactive(useDashboardCheckin(!isPartner.value))
const checkinCard = ref<InstanceType<typeof UserDashboardCheckin> | null>(null)
const checkinDisabled = computed(() => checkin.loading || checkin.submitting || !!checkinCard.value?.actionBusy || checkin.details?.status === 'too_new')
async function activateCheckin() {
  if (checkinDisabled.value) return
  await selectTab('checkin')
  await nextTick()
  if (['available', 'bind_email'].includes(checkin.details?.status || '')) checkinCard.value?.fromHeader()
}
const rechargeCount = ref<number | null>(null)
const authStore = useAuthStore()
const user = computed(() => authStore.user)
const companyName = ref('')

const contactInfo = ref('')
const balanceLowNotifyEnabled = ref(false)
const systemDefaultThreshold = ref(0)
const linuxdoOAuthEnabled = ref(false)
const dingtalkOAuthEnabled = ref(false)
const wechatOAuthEnabled = ref(false)
const wechatOAuthOpenEnabled = ref<boolean | undefined>(undefined)
const wechatOAuthMPEnabled = ref<boolean | undefined>(undefined)
const oidcOAuthEnabled = ref(false)
const oidcOAuthProviderName = ref('OIDC')
const passkeyEnabled = ref(false)

const hasQuota = computed(() => user.value?.enterprise_role === 'admin' || user.value?.enterprise_role === 'member')
const showEnterpriseTab = computed(() => user.value?.enterprise_role === 'owner' ||
  (!hasQuota.value && resolveFeatureFlag(appStore.cachedPublicSettings, FeatureFlags.enterpriseOpening)))
const tabList = computed(() => profileTabs.filter(tab => {
  if (isPartner.value) return tab === 'account' || tab === 'security'
  if (tab === 'enterprise') return showEnterpriseTab.value
  if (hasQuota.value && ['checkin', 'recharge'].includes(tab)) return false
  return tab !== 'notify' || balanceLowNotifyEnabled.value
}))
async function selectTab(tab: ProfileTab) {
  activeTab.value = tab
  if (route.query.tab !== tab) await router.replace({ query: { ...route.query, tab } })
}
watch([() => route.query.tab, tabList], ([value, tabs]) => {
  if (validProfileTab(value, balanceLowNotifyEnabled.value) && tabs.includes(value)) activeTab.value = value
  else if (hasQuota.value || (activeTab.value && !tabs.includes(activeTab.value))) activeTab.value = 'account'
})
const statusReady = computed(() => hasQuota.value || !checkin.loading && (checkin.state !== null || checkin.loadError))
watch([settingsReady, statusReady], ([settings, status]) => {
  if (settings && status && !activeTab.value) {
    const initial = initialProfileTab(route.query.tab, balanceLowNotifyEnabled.value, checkin.state?.enabled)
    activeTab.value = tabList.value.includes(initial) ? initial : 'account'
  }
}, { immediate: true })
let pendingEmailRefresh = false
watch(() => isEmailBound(user.value), (bound, previous) => {
  if (bound && !previous) pendingEmailRefresh = true
  refreshAfterBinding()
})
watch([() => checkin.loading, () => checkin.state], refreshAfterBinding)
function refreshAfterBinding() {
  if (!pendingEmailRefresh || checkin.loading || !statusReady.value) return
  pendingEmailRefresh = false
  if (!hasQuota.value && checkin.details?.status === 'bind_email') void checkin.load()
}

onMounted(async () => {
  if (isPartner.value) {
    activeTab.value = route.query.tab === 'security' ? 'security' : 'account'
    return
  }
  const profileRefresh = authStore.refreshUser().catch((error) => {
    console.error('Failed to refresh profile:', error)
  })

  const settingsLoad = appStore.fetchPublicSettings()
    .then((settings) => {
      if (!settings) {
        return
      }
      contactInfo.value = settings.contact_info || ''
      balanceLowNotifyEnabled.value = settings.balance_low_notify_enabled ?? false
      systemDefaultThreshold.value = settings.balance_low_notify_threshold ?? 0
      linuxdoOAuthEnabled.value = settings.linuxdo_oauth_enabled ?? false
      dingtalkOAuthEnabled.value = settings.dingtalk_oauth_enabled ?? false
      wechatOAuthEnabled.value = isWeChatWebOAuthEnabled(settings)
      wechatOAuthOpenEnabled.value = typeof settings.wechat_oauth_open_enabled === 'boolean'
        ? settings.wechat_oauth_open_enabled
        : undefined
      wechatOAuthMPEnabled.value = typeof settings.wechat_oauth_mp_enabled === 'boolean'
        ? settings.wechat_oauth_mp_enabled
        : undefined
      oidcOAuthEnabled.value = settings.oidc_oauth_enabled ?? false
      oidcOAuthProviderName.value = settings.oidc_oauth_provider_name || 'OIDC'
      passkeyEnabled.value = settings.passkey_enabled === true
    })
    .catch((error) => {
      console.error('Failed to load settings:', error)
    })

  await settingsLoad
  settingsReady.value = true
  await profileRefresh
})
</script>
