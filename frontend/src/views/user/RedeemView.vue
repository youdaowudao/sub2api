<template>
  <AppLayout>
    <div class="redeem-page" :class="{ 'with-shop': shopURL }">
      <section v-if="shopURL" class="card store-panel">
        <div class="step-heading">
          <span class="step">{{ t('redeem.buyStep') }}</span>
          <h2>{{ t('redeem.shopTitle') }}</h2>
          <a :href="shopURL" target="_blank" rel="noopener noreferrer" class="ml-auto flex shrink-0 items-center gap-1 text-xs text-primary-600 dark:text-primary-400">
            {{ t('redeem.external') }}
            <Icon name="externalLink" size="sm" />
          </a>
        </div>
        <iframe
          :src="shopURL"
          :title="t('redeem.shopTab')"
          referrerpolicy="no-referrer"
          allow="clipboard-write 'src'; clipboard-read 'none'; payment 'src'"
          class="w-full flex-1 border-0 bg-white"
        />
        <button type="button" class="btn btn-primary mt-2 lg:hidden" @click="codeInput?.focus()" :class="{ 'code-ready': pulse }">
          {{ notice === 'autoFilled' ? t('redeem.autoFilled') : t('redeem.skipToRedeem') }}
        </button>
      </section>

      <aside class="redeem-column" @pointerenter="changed">
        <section id="redeem-form" class="card scroll-mt-20">
          <div class="step-heading">
            <span v-if="shopURL" class="step">{{ t('redeem.useStep') }}</span>
            <h2>{{ shopURL ? t('redeem.applyTitle') : t('redeem.title') }}</h2>
          </div>
          <div class="space-y-4 p-5">
            <div class="flex items-center justify-between gap-2 text-sm text-gray-500 dark:text-dark-300">
              <span v-if="user?.enterprise_role === 'admin'">{{ t('enterprise.companyRedeem') }}</span>
              <span v-else>
                {{ t(user?.enterprise_role === 'owner' ? 'enterprise.balance' : 'redeem.currentBalance') }}
                <strong class="ml-1 text-lg tabular-nums text-gray-900 dark:text-white">¥{{ user?.balance?.toFixed(2) || '0.00' }}</strong>
              </span>
              <span v-if="!user?.enterprise_id">{{ t('redeem.concurrency') }} {{ user?.concurrency || 0 }}</span>
            </div>
            <form class="space-y-3" @submit.prevent="handleRedeem">
              <div class="flex flex-wrap items-center justify-between gap-2">
                <label for="code" class="input-label mb-0">{{ t('redeem.redeemCodeLabel') }}</label>
                <button
                  v-if="canWatch"
                  type="button"
                  class="inline-flex items-center gap-1.5 text-xs text-gray-500 dark:text-dark-300"
                  :aria-pressed="enabled"
                  :title="t('redeem.privacy')"
                  @click="toggle"
                >
                  <span class="h-2 w-2 rounded-full" :class="enabled ? 'bg-emerald-500' : 'bg-gray-300'" />
                  {{ enabled ? t('redeem.stopFill') : t('redeem.autoFill') }}
                </button>
              </div>
              <div class="relative" :class="{ 'code-ready': pulse }">
                <input
                  id="code"
                  ref="codeInput"
                  v-model="redeemCode"
                  type="text"
                  required
                  autocomplete="off"
                  spellcheck="false"
                  :placeholder="t('redeem.redeemCodePlaceholder')"
                  :disabled="submitting"
                  class="input py-3 text-sm"
                  :class="{ 'pr-20': !redeemCode && clipboardAvailable }"
                  @paste="pasted"
                  @input="notice = ''"
                />
                <button
                  v-if="!redeemCode && clipboardAvailable"
                  type="button"
                  class="absolute inset-y-0 right-0 inline-flex items-center gap-1 px-3 text-xs font-medium text-primary-600 dark:text-primary-400"
                  :disabled="submitting"
                  @click="paste"
                >
                  <Icon name="clipboard" size="sm" />
                  {{ t('redeem.paste') }}
                </button>
              </div>
              <p aria-live="polite" class="text-xs" :class="notice === 'autoFilled' ? 'text-emerald-600 dark:text-emerald-400' : 'text-gray-500 dark:text-dark-400'">
                {{ notice ? t('redeem.' + notice) : enabled ? t('redeem.autoOn') : t('redeem.redeemCodeHint') }}
              </p>
              <button type="submit" :disabled="!redeemCode.trim() || submitting" class="btn btn-primary w-full py-3">
                <Icon v-if="!submitting" name="gift" size="md" class="mr-2" />
                {{ submitting ? t('redeem.redeeming') : t('redeem.redeemNow') }}
              </button>
            </form>
            <!-- Success Message -->
            <transition name="fade">
              <div
                v-if="redeemResult"
                class="card border-emerald-200 bg-emerald-50 dark:border-emerald-800/50 dark:bg-emerald-900/20"
              >
                <div class="p-3">
                  <div class="flex items-start gap-2">
                    <div
                      class="flex h-7 w-7 flex-shrink-0 items-center justify-center rounded-xl bg-emerald-100 dark:bg-emerald-900/30"
                    >
                      <Icon name="checkCircle" size="md" class="text-emerald-600 dark:text-emerald-400" />
                    </div>
                    <div class="min-w-0 flex-1">
                      <h3 class="text-sm font-semibold text-emerald-800 dark:text-emerald-300">
                        {{ t('redeem.redeemSuccess') }}
                      </h3>
                      <div class="mt-1 text-sm text-emerald-700 dark:text-emerald-400">
                        <p>{{ redeemResult.message }}</p>
                        <div class="mt-3 space-y-1">
                          <p v-if="redeemResult.type === 'balance'" class="font-medium">
                            {{ t('redeem.added') }}: ¥{{ redeemResult.value.toFixed(2) }}
                          </p>
                          <p v-else-if="redeemResult.type === 'concurrency'" class="font-medium">
                            {{ t('redeem.added') }}: {{ redeemResult.value }}
                            {{ t('redeem.concurrentRequests') }}
                          </p>
                          <p v-else-if="redeemResult.type === 'subscription'" class="font-medium">
                            {{ t('redeem.subscriptionAssigned') }}
                            <span v-if="redeemResult.group_name" class="whitespace-normal [overflow-wrap:anywhere]"> - {{ redeemResult.group_name }}</span>
                            <span v-if="redeemResult.validity_days">
                              ({{
                                t('redeem.subscriptionDays', { days: redeemResult.validity_days })
                              }})</span
                            >
                          </p>
                          <p v-if="redeemResult.new_balance !== undefined">
                            {{ t('redeem.newBalance') }}:
                            <span class="font-semibold">¥{{ redeemResult.new_balance.toFixed(2) }}</span>
                          </p>
                          <p v-if="redeemResult.new_concurrency !== undefined">
                            {{ t('redeem.newConcurrency') }}:
                            <span class="font-semibold"
                              >{{ redeemResult.new_concurrency }} {{ t('redeem.requests') }}</span
                            >
                          </p>
                        </div>
                      </div>
                    </div>
                  </div>
                </div>
              </div>
            </transition>

            <!-- Error Message -->
            <transition name="fade">
              <div
                v-if="errorMessage"
                class="card border-red-200 bg-red-50 dark:border-red-800/50 dark:bg-red-900/20"
              >
                <div class="p-3">
                  <div class="flex items-start gap-2">
                    <div
                      class="flex h-7 w-7 flex-shrink-0 items-center justify-center rounded-xl bg-red-100 dark:bg-red-900/30"
                    >
                      <Icon
                        name="exclamationCircle"
                        size="md"
                        class="text-red-600 dark:text-red-400"
                      />
                    </div>
                    <div class="flex-1">
                      <h3 class="text-sm font-semibold text-red-800 dark:text-red-300">
                        {{ t('redeem.redeemFailed') }}
                      </h3>
                      <p class="mt-1 text-sm text-red-700 dark:text-red-400">
                        {{ errorMessage }}
                      </p>
                    </div>
                  </div>
                </div>
              </div>
            </transition>
            <details class="text-xs text-gray-500 dark:text-dark-400">
              <summary class="cursor-pointer">{{ t('redeem.help') }}</summary>
              <ul
                class="mt-2 list-inside list-disc space-y-1 text-sm text-primary-700 dark:text-primary-400"
              >
                <li>{{ t('redeem.codeRule1') }}</li>
                <li v-if="!user?.enterprise_id">{{ t('redeem.codeRule2') }}</li>
                <li>
                  {{ t('redeem.codeRule3') }}
                  <span
                    v-if="contactInfo"
                    class="ml-1.5 inline-flex items-center rounded-md bg-primary-200/50 px-2 py-0.5 text-xs font-medium text-primary-800 dark:bg-primary-800/40 dark:text-primary-200"
                  >
                    {{ contactInfo }}
                  </span>
                </li>
                <li>{{ t('redeem.codeRule4') }}</li>
              </ul>
            </details>
          </div>
        </section>
        <router-link v-if="user?.enterprise_role === 'admin'" to="/enterprise?tab=finance" class="text-primary-600 dark:text-primary-400">
          {{ t('enterprise.ledger') }} →
        </router-link>
        <section v-else class="card history">
          <h2 class="sticky top-0 z-10 flex items-center gap-2 border-b border-gray-100 bg-white px-4 py-3 text-sm font-semibold dark:border-dark-700 dark:bg-dark-900">
            <Icon name="clock" size="sm" class="text-gray-400" />
            {{ t('redeem.records') }}
          </h2>
          <div class="px-5 pb-4">
            <!-- Loading State -->
            <div v-if="loadingHistory" class="flex items-center justify-center py-8">
              <svg class="h-6 w-6 animate-spin text-primary-500" fill="none" viewBox="0 0 24 24">
                <circle
                  class="opacity-25"
                  cx="12"
                  cy="12"
                  r="10"
                  stroke="currentColor"
                  stroke-width="4"
                ></circle>
                <path
                  class="opacity-75"
                  fill="currentColor"
                  d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"
                ></path>
              </svg>
            </div>

            <!-- History List -->
            <div v-else-if="history.length > 0" class="divide-y divide-gray-100 dark:divide-dark-700">
              <div
                v-for="item in history"
                :key="item.id"
                class="flex items-center justify-between gap-2 py-3"
              >
                <div class="flex min-w-0 items-center gap-2">
                  <div
                    :class="[
                      'flex h-8 w-8 shrink-0 items-center justify-center rounded-lg',
                      isBalanceType(item.type)
                        ? item.value >= 0
                          ? 'bg-emerald-100 dark:bg-emerald-900/30'
                          : 'bg-red-100 dark:bg-red-900/30'
                        : isSubscriptionType(item.type)
                          ? 'bg-purple-100 dark:bg-purple-900/30'
                          : item.value >= 0
                            ? 'bg-blue-100 dark:bg-blue-900/30'
                            : 'bg-orange-100 dark:bg-orange-900/30'
                    ]"
                  >
                    <!-- 余额类型图标 -->
                    <Icon
                      v-if="isBalanceType(item.type)"
                      name="dollar"
                      size="md"
                      :class="
                        item.value >= 0
                          ? 'text-emerald-600 dark:text-emerald-400'
                          : 'text-red-600 dark:text-red-400'
                      "
                    />
                    <!-- 订阅类型图标 -->
                    <Icon
                      v-else-if="isSubscriptionType(item.type)"
                      name="badge"
                      size="md"
                      class="text-purple-600 dark:text-purple-400"
                    />
                    <!-- 并发类型图标 -->
                    <Icon
                      v-else
                      name="bolt"
                      size="md"
                      :class="
                        item.value >= 0
                          ? 'text-blue-600 dark:text-blue-400'
                          : 'text-orange-600 dark:text-orange-400'
                      "
                    />
                  </div>
                  <div class="min-w-0">
                    <p class="text-sm font-medium text-gray-900 dark:text-white">
                      {{ getHistoryItemTitle(item) }}
                    </p>
                    <p class="text-xs text-gray-500 dark:text-dark-400">
                      {{ formatDateTime(item.used_at) }}
                    </p>
                  </div>
                </div>
                <div class="min-w-0 text-right">
                  <p
                    :class="[
                      'text-sm font-semibold',
                      isBalanceType(item.type)
                        ? item.value >= 0
                          ? 'text-emerald-600 dark:text-emerald-400'
                          : 'text-red-600 dark:text-red-400'
                        : isSubscriptionType(item.type)
                          ? 'text-purple-600 dark:text-purple-400'
                          : item.value >= 0
                            ? 'text-blue-600 dark:text-blue-400'
                            : 'text-orange-600 dark:text-orange-400'
                    ]"
                  >
                    {{ formatHistoryValue(item) }}
                  </p>
                  <p
                    v-if="!isAdminAdjustment(item.type)"
                    class="font-mono text-xs text-gray-400 dark:text-dark-500"
                  >
                    {{ item.code.slice(0, 8) }}...
                  </p>
                  <p v-else class="text-xs text-gray-400 dark:text-dark-500">
                    {{ t('redeem.adminAdjustment') }}
                  </p>
                  <!-- Display notes for admin adjustments -->
                  <p
                    v-if="item.notes"
                    class="mt-1 text-xs text-gray-500 dark:text-dark-400 italic max-w-[200px] truncate"
                    :title="item.notes"
                  >
                    {{ item.notes }}
                  </p>
                </div>
              </div>
            </div>

            <!-- Empty State -->
            <div v-else class="empty-state py-5">
              <div
                class="mb-4 flex h-10 w-10 items-center justify-center rounded-2xl bg-gray-100 dark:bg-dark-800"
              >
                <Icon name="clock" size="md" class="text-gray-400 dark:text-dark-500" />
              </div>
              <p class="text-sm text-gray-500 dark:text-dark-400">
                {{ t('redeem.historyWillAppear') }}
              </p>
            </div>
            <div class="mt-3 flex flex-wrap items-center justify-between gap-2 text-xs">
              <span>{{ t('common.total') }}: {{ historyTotal }} {{ t('pagination.results') }}</span>
              <label>
                {{ t('pagination.perPage') }}
                <select
                  v-model.number="historyPageSize"
                  class="input !w-16 !px-2 !py-1 !text-xs"
                  :disabled="loadingHistory || submitting"
                  @change="fetchHistory(1)"
                >
                  <option v-for="size in [20, 50, 100]" :key="size" :value="size">{{ size }}</option>
                </select>
              </label>
              <button
                class="btn btn-secondary !px-2 !py-1 !text-xs"
                :disabled="loadingHistory || submitting || historyPage <= 1"
                @click="fetchHistory(historyPage - 1)"
              >{{ t('pagination.previous') }}</button>
              <button
                class="btn btn-secondary !px-2 !py-1 !text-xs"
                :disabled="loadingHistory || submitting || historyPage * historyPageSize >= historyTotal"
                @click="fetchHistory(historyPage + 1)"
              >{{ t('pagination.next') }}</button>
            </div>
          </div>
        </section>
      </aside>
    </div>
  </AppLayout>
</template>

<script setup lang="ts">
import { extractApiErrorMessage } from '@/utils/apiError'
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { useSubscriptionStore } from '@/stores/subscriptions'
import { redeemAPI, authAPI, type RedeemHistoryItem } from '@/api'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import { useRedeemClipboard } from './useRedeemClipboard'
import { formatDateTime } from '@/utils/format'

const { t } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()
const subscriptionStore = useSubscriptionStore()

const user = computed(() => authStore.user)

const codeInput = ref<HTMLInputElement | null>(null)
const redeemCode = ref('')
const submitting = ref(false)
const redeemResult = ref<{
  message: string
  type: string
  value: number
  new_balance?: number
  new_concurrency?: number
  group_name?: string
  validity_days?: number
} | null>(null)
const errorMessage = ref('')

// History data
const history = ref<RedeemHistoryItem[]>([])
const loadingHistory = ref(false)
const historyPage = ref(1)
const historyPageSize = ref(20)
const historyTotal = ref(0)
let historyRequest = 0
let loadedHistoryPageSize = 20
const contactInfo = ref('')
const shopURL = ref('')
const clipboardAvailable = typeof navigator.clipboard?.readText === 'function'
const { canWatch, enabled, notice, pulse, toggle, changed, pasted, paste } = useRedeemClipboard(
  redeemCode, submitting, code => history.value.some(item => item.code === code)
)

// Helper functions for history display
const isBalanceType = (type: string) => {
  return type === 'balance' || type === 'partner_credit' || type === 'admin_balance'
}

const isSubscriptionType = (type: string) => {
  return type === 'subscription'
}

const isAdminAdjustment = (type: string) => {
  return type === 'admin_balance' || type === 'admin_concurrency'
}

const getHistoryItemTitle = (item: RedeemHistoryItem) => {
  if (item.type === 'balance' || item.type === 'partner_credit') {
    return t('redeem.balanceAddedRedeem')
  } else if (item.type === 'admin_balance') {
    return item.value >= 0 ? t('redeem.balanceAddedAdmin') : t('redeem.balanceDeductedAdmin')
  } else if (item.type === 'concurrency') {
    return t('redeem.concurrencyAddedRedeem')
  } else if (item.type === 'admin_concurrency') {
    return item.value >= 0 ? t('redeem.concurrencyAddedAdmin') : t('redeem.concurrencyReducedAdmin')
  } else if (item.type === 'subscription') {
    return t('redeem.subscriptionAssigned')
  }
  return t('common.unknown')
}

const formatHistoryValue = (item: RedeemHistoryItem) => {
  if (isBalanceType(item.type)) {
    const sign = item.value >= 0 ? '+' : ''
    return `${sign}¥${item.value.toFixed(2)}`
  } else if (isSubscriptionType(item.type)) {
    // 订阅类型显示有效天数和分组名称
    const days = item.validity_days || Math.round(item.value)
    const groupName = item.group?.name || ''
    return groupName ? `${days}${t('redeem.days')} - ${groupName}` : `${days}${t('redeem.days')}`
  } else {
    const sign = item.value >= 0 ? '+' : ''
    return `${sign}${item.value} ${t('redeem.requests')}`
  }
}

const fetchHistory = async (page = 1) => {
  const request = ++historyRequest
  const pageSize = historyPageSize.value
  loadingHistory.value = true
  try {
    const result = await redeemAPI.getHistory(page, pageSize)
    if (request !== historyRequest) return
    history.value = result.items
    historyTotal.value = result.total
    historyPage.value = page
    historyPageSize.value = pageSize
    loadedHistoryPageSize = pageSize
  } catch (error) {
    if (request !== historyRequest) return
    historyPageSize.value = loadedHistoryPageSize
    appStore.showError(t('redeem.historyLoadFailed'))
    console.error('Failed to fetch history:', error)
  } finally {
    if (request === historyRequest) loadingHistory.value = false
  }
}

const handleRedeem = async () => {
  if (submitting.value) return
  notice.value = ''
  if (!redeemCode.value.trim()) {
    appStore.showError(t('redeem.pleaseEnterCode'))
    return
  }

  submitting.value = true
  errorMessage.value = ''
  redeemResult.value = null

  try {
    const result = await redeemAPI.redeem(redeemCode.value.trim())

    redeemResult.value = result

    // Refresh user data to get updated balance/concurrency
    try {
      await authStore.refreshUser()
    } catch (error) {
      console.error('Failed to refresh user after redeem:', error)
      appStore.showWarning(t('redeem.userRefreshFailed'))
    }

    // If subscription type, immediately refresh subscription status
    if (result.type === 'subscription' && !user.value?.enterprise_id) {
      try {
        await subscriptionStore.fetchActiveSubscriptions(true) // force refresh
      } catch (error) {
        console.error('Failed to refresh subscriptions after redeem:', error)
        appStore.showWarning(t('redeem.subscriptionRefreshFailed'))
      }
    }

    // Clear the input
    redeemCode.value = ''
    notice.value = ''

    if (user.value?.enterprise_role !== 'admin') await fetchHistory()

    // Show success toast
    appStore.showSuccess(t('redeem.codeRedeemSuccess'))
  } catch (error: any) {
    errorMessage.value = extractApiErrorMessage(error, t('redeem.failedToRedeem'))

    appStore.showError(t('redeem.redeemFailed'))
  } finally {
    submitting.value = false
  }
}

onMounted(async () => {
  if (user.value?.enterprise_role !== 'admin') fetchHistory()
  try {
    const settings = await authAPI.getPublicSettings()
    shopURL.value = sanitizeUrl(settings.redeem_shop_url || '')
    contactInfo.value = settings.contact_info || ''
  } catch (error) {
    console.error('Failed to load contact info:', error)
  }
})
</script>

<style scoped>
.redeem-page {
  margin: 0 auto;
  max-width: 42rem;
}
.with-shop {
  max-width: none;
  display: grid;
  gap: 1rem;
}
.store-panel {
  display: flex;
  flex-direction: column;
  min-width: 0;
  height: 76dvh;
  overflow: hidden;
}
.step-heading {
  display: flex;
  align-items: center;
  flex-wrap: wrap;
  gap: 0.625rem;
  min-height: 3.5rem;
  padding: 0.875rem 1.125rem;
  border-bottom: 1px solid rgb(148 163 184 / 18%);
}
.step-heading h2 {
  font-size: 0.9375rem;
  font-weight: 600;
}
.step {
  @apply rounded-md bg-primary-50 px-2 py-1 text-xs font-semibold text-primary-700 dark:bg-primary-900/40 dark:text-primary-300;
}
.redeem-column {
  display: flex;
  flex-direction: column;
  gap: 1rem;
  min-width: 0;
}
.history {
  min-width: 0;
  overflow-wrap: anywhere;
}
.code-ready {
  @apply rounded-xl ring-2 ring-emerald-500;
}
@media (min-width: 1024px) {
  .with-shop {
    grid-template-columns: minmax(0, 1fr) clamp(21rem, 30%, 28rem);
    height: max(36rem, calc(100dvh - 8rem));
    grid-template-rows: minmax(0, 1fr);
  }
  .with-shop .store-panel { height: auto; }
  .with-shop .redeem-column { overflow: auto; }
  .with-shop .history {
    min-height: 12rem;
    flex: 1 1 auto;
    overflow-y: auto;
  }
  .with-shop #redeem-form { flex: none; }
}
@media (prefers-reduced-motion: no-preference) {
  .code-ready { animation: code-ready 360ms ease-out 2; }
}
@keyframes code-ready {
  45% { transform: translateY(-4px); }
}

.fade-enter-active,
.fade-leave-active {
  transition: all 0.3s ease;
}

.fade-enter-from,
.fade-leave-to {
  opacity: 0;
  transform: translateY(-8px);
}
</style>
