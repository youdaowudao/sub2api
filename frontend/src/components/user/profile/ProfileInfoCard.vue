<template>
  <section data-testid="profile-overview-hero" class="card idc" :style="!showBalance ? { gridTemplateColumns: 'minmax(0,1fr)' } : undefined">
    <div class="id-l">
      <button :title="t('profile.redesign.changeAvatar')" type="button" class="av-lg av-btn" @click="avatarOpen = true"><img :src="avatarUrl" :alt="displayName" /></button>
      <div class="min-w-0">
        <div class="id-name"><h2>{{ displayName }}</h2><span class="chip">{{ t(user?.enterprise_id ? 'enterprise.business' : 'enterprise.personal') }}</span><span v-if="user?.role === 'admin'" class="chip" :class="{ 'role-admin': user?.role === 'admin' }">{{ user?.role === 'admin' ? t('profile.administrator') : t('profile.user') }}</span><span class="chip" :class="user?.status === 'active' ? 'chip-ok' : 'chip-bad text-red-600'">{{ user?.status === 'active' ? t('common.active') : t('common.disabled') }}</span></div>
        <div class="id-mail">{{ primaryEmailDisplay }}</div>
        <div v-if="sourceHints.length" class="id-hints"><span v-for="hint in sourceHints" :key="hint.key" class="chip"><Icon name="link" size="xs" />{{ hint.text }}</span></div>
      </div>
    </div>
    <div v-if="showBalance" class="bal" data-testid="profile-overview-metric-balance">
      <div class="bal-l"><span class="bal-ic"><Icon name="creditCard" size="sm" /></span>{{ t(user?.enterprise_role === 'owner' ? 'enterprise.balance' : 'profile.accountBalance') }}</div>
      <div class="bal-amt big num"><small>¥</small>{{ formatBalance(user?.balance || 0) }}</div>
      <div class="hero-acts"><router-link v-if="canRecharge" class="btn btn-primary btn-sm" to="/purchase">{{ t('dashboard.quickStart.step2') }}</router-link><slot name="balance-actions" /></div>
    </div>
    <div v-else-if="showOrders" class="hero-acts flex-wrap">
      <router-link v-if="canRecharge" class="btn btn-primary btn-sm" to="/purchase">{{ t('dashboard.quickStart.step2') }}</router-link>
      <router-link class="btn btn-secondary btn-sm" to="/orders">{{ t('nav.myOrders') }}</router-link>
    </div>
    <div class="id-facts" :class="{ 'enterprise-facts': user?.enterprise_id }">
      <div v-if="!user?.enterprise_id" class="fact" data-testid="profile-overview-metric-concurrency"><span>{{ t('profile.concurrencyLimit') }}</span><b>{{ user?.concurrency || 0 }}</b></div>
      <div class="fact" data-testid="profile-overview-metric-member-since"><span>{{ t('profile.memberSince') }}</span><b class="num">{{ memberSinceLabel }}<small v-if="memberDays !== null">{{ t('profile.redesign.joinedDays', { days: memberDays }) }}</small></b></div>
      <div v-if="contactInfo" class="fact"><span>{{ t('common.contactSupport') }}</span><b>{{ contactInfo }}<button class="copy" type="button" @click="copyToClipboard(contactInfo)">{{ t('common.copy') }}</button></b></div>
    </div>
  </section>
  <slot />
  <section v-show="accountVisible" class="card" data-testid="profile-main-column">
    <div class="card-h"><h3>{{ t('profile.basicsTitle') }}</h3><span class="sub">{{ t('profile.basicsDescription') }}</span></div>
    <div class="two" data-testid="profile-basics-panel">
      <div class="box"><ProfileAvatarCard :user="user" v-model:open="avatarOpen" embedded /></div>
      <div class="box"><ProfileEditForm :initial-username="user?.username || ''" embedded /></div>
    </div>
    <div data-testid="profile-auth-bindings-panel" class="profile-bindings">
      <ProfileIdentityBindingsSection :user="user" :linuxdo-enabled="linuxdoEnabled" :dingtalk-enabled="dingtalkEnabled" :oidc-enabled="oidcEnabled" :oidc-provider-name="oidcProviderName" :wechat-enabled="wechatEnabled" :wechat-open-enabled="wechatOpenEnabled" :wechat-mp-enabled="wechatMpEnabled" embedded compact />
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import { useClipboard } from '@/composables/useClipboard'
import { canRechargeBalance } from '@/utils/balanceRecharge'
import { isEmailBound } from '@/utils/profileEmailBound'
import { resolveAvatar } from '@/utils/defaultAvatar'
import { localDay, formatBalance } from '@/utils/dashboardMetrics'
import Icon from '@/components/icons/Icon.vue'
import ProfileAvatarCard from '@/components/user/profile/ProfileAvatarCard.vue'
import ProfileEditForm from '@/components/user/profile/ProfileEditForm.vue'
import ProfileIdentityBindingsSection from '@/components/user/profile/ProfileIdentityBindingsSection.vue'
import type { User, UserAuthProvider, UserProfileSourceContext } from '@/types'

const props = withDefaults(defineProps<{
  user: User | null
  contactInfo?: string
  accountVisible?: boolean
  linuxdoEnabled?: boolean
  dingtalkEnabled?: boolean
  oidcEnabled?: boolean
  oidcProviderName?: string
  wechatEnabled?: boolean
  wechatOpenEnabled?: boolean
  wechatMpEnabled?: boolean
}>(), {
  contactInfo: '',
  accountVisible: true,
  linuxdoEnabled: false,
  dingtalkEnabled: false,
  oidcEnabled: false,
  oidcProviderName: 'OIDC',
  wechatEnabled: false,
  wechatOpenEnabled: undefined,
  wechatMpEnabled: undefined,
})

const { t } = useI18n()

const avatarUrl = computed(() => resolveAvatar(props.user))
const avatarOpen = ref(false)
const appStore = useAppStore()
const auth = useAuthStore()
const showOrders = computed(() => !auth.isSimpleMode && appStore.cachedPublicSettings?.payment_enabled === true)
const canRecharge = computed(() => (!props.user?.enterprise_id || !auth.isSimpleMode) && canRechargeBalance(appStore.cachedPublicSettings))
const { copyToClipboard } = useClipboard()
const showBalance = computed(() => !props.user?.enterprise_role || props.user.enterprise_role === 'owner')
const displayName = computed(() => props.user?.username?.trim() || props.user?.email?.trim() || t('profile.user'))
const primaryEmailDisplay = computed(() => {
  const email = props.user?.email?.trim() || ''
  if (!email) {
    return ''
  }
  if (email.endsWith('.invalid') && !isEmailBound(props.user)) {
    return ''
  }
  return email
})
const memberSinceLabel = computed(() => {
  const date = new Date(props.user?.created_at || '')
  return Number.isFinite(date.getTime()) ? localDay(date) : '—'
})
const memberDays = computed(() => {
  const date = Date.parse(props.user?.created_at || '')
  return Number.isFinite(date) ? Math.max(0, Math.floor((Date.now() - date) / 86400000)) : null
})

const providerLabels = computed<Record<UserAuthProvider, string>>(() => ({
  email: t('profile.authBindings.providers.email'),
  linuxdo: t('profile.authBindings.providers.linuxdo'),
  dingtalk: t('profile.authBindings.providers.dingtalk'),
  oidc: t('profile.authBindings.providers.oidc', { providerName: props.oidcProviderName }),
  wechat: t('profile.authBindings.providers.wechat'),
  github: 'GitHub',
  google: 'Google'
}))

function normalizeProvider(value: string): UserAuthProvider | null {
  const normalized = value.trim().toLowerCase()
  if (
    normalized === 'email' ||
    normalized === 'linuxdo' ||
    normalized === 'dingtalk' ||
    normalized === 'wechat' ||
    normalized === 'github' ||
    normalized === 'google'
  ) {
    return normalized
  }
  if (normalized === 'oidc' || normalized.startsWith('oidc:') || normalized.startsWith('oidc/')) {
    return 'oidc'
  }
  return null
}

function readObjectString(source: Record<string, unknown>, ...keys: string[]): string {
  for (const key of keys) {
    const value = source[key]
    if (typeof value === 'string' && value.trim()) {
      return value.trim()
    }
  }
  return ''
}

function resolveThirdPartySource(
  rawSource: string | UserProfileSourceContext | null | undefined
): { provider: UserAuthProvider; label: string } | null {
  if (!rawSource) {
    return null
  }

  if (typeof rawSource === 'string') {
    const provider = normalizeProvider(rawSource)
    if (!provider || provider === 'email') {
      return null
    }
    return {
      provider,
      label: providerLabels.value[provider]
    }
  }

  const sourceRecord = rawSource as Record<string, unknown>
  const provider = normalizeProvider(
    readObjectString(sourceRecord, 'provider', 'source', 'provider_type', 'auth_provider')
  )
  if (!provider || provider === 'email') {
    return null
  }

  const explicitLabel = readObjectString(
    sourceRecord,
    'provider_label',
    'label',
    'provider_name',
    'providerName'
  )

  return {
    provider,
    label: explicitLabel || providerLabels.value[provider]
  }
}

const sourceHints = computed(() => {
  const currentUser = props.user
  if (!currentUser) {
    return []
  }

  const hints: Array<{ key: string; text: string }> = []
  const avatarSource = resolveThirdPartySource(
    currentUser.profile_sources?.avatar ?? currentUser.avatar_source
  )
  const usernameSource = resolveThirdPartySource(
    currentUser.profile_sources?.username ??
      currentUser.profile_sources?.display_name ??
      currentUser.profile_sources?.nickname ??
      currentUser.display_name_source ??
      currentUser.username_source ??
      currentUser.nickname_source
  )

  if (avatarSource) {
    hints.push({
      key: 'avatar',
      text: t('profile.authBindings.source.avatar', { providerName: avatarSource.label })
    })
  }

  if (usernameSource) {
    hints.push({
      key: 'username',
      text: t('profile.authBindings.source.username', { providerName: usernameSource.label })
    })
  }

  return hints
})
</script>
