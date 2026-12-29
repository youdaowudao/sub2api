<template>
  <!-- 收起时保留教程和轮换提示 -->
  <div v-if="!expanded" class="card qs-bar" data-testid="quick-start-collapsed">
    <template v-if="contact">
      <img v-if="contact.isQQ" src="/brand/qq-penguin.png" alt="" class="h-6 w-auto" />
      <span class="text-sm text-gray-500 dark:text-dark-400">{{ contact.label }}</span>
      <button v-if="contact.account" type="button" class="inline-flex items-center gap-1 font-bold" data-testid="quick-start-copy-qq" @click="copyNumber">
        {{ contact.account }}<Icon name="copy" size="sm" />
      </button>
      <button v-if="contact.qr" type="button" class="btn btn-primary btn-sm" @click="showQr = true">{{ contact.scanText }}</button>
      <a v-if="contact.link" :href="contact.link" target="_blank" rel="noopener noreferrer" class="btn btn-primary btn-sm">{{ t('community.openLink') }}</a>
    </template>
    <AutoConnectButton inline />
    <a v-if="guide" :href="guide" target="_blank" rel="noopener noreferrer" class="inline-flex items-center gap-1 text-sm text-gray-600 hover:text-primary-600 dark:text-dark-300">
      <Icon name="book" size="sm" />{{ t('dashboard.quickStart.tutorial') }}
    </a>
    <!-- 右侧空白放轮换小提示：大屏同一行靠右，小屏单独占最后一行 -->
    <p class="qs-tip" :data-tip="tip.id" data-testid="quick-start-tip">
      <Icon name="lightbulb" size="sm" class="flex-none text-amber-500" />
      <span class="flex-none font-medium text-amber-600 dark:text-amber-400">{{ t('dashboard.quickStart.tipsLabel') }}</span>
      <span class="min-w-0 md:truncate" :title="tipText">{{ tipText }}</span>
      <router-link v-if="'to' in tip" :to="tip.to" class="flex-none whitespace-nowrap font-medium text-primary-600 hover:underline dark:text-primary-400" data-testid="quick-start-tip-action">{{ t(`dashboard.quickStart.tipActions.${tip.id}`) }} →</router-link>
      <button v-else-if="'qr' in tip && contact?.qr" type="button" class="flex-none text-primary-600 hover:underline" data-testid="quick-start-tip-action" @click="showQr = true">{{ contact.scanText }} →</button>
      <a v-else-if="'qr' in tip && contact?.link" :href="contact.link" target="_blank" rel="noopener noreferrer" data-testid="quick-start-tip-action">{{ contact.label }} →</a>
    </p>
    <button type="button" class="ml-auto inline-flex items-center gap-1 text-sm text-primary-600 dark:text-primary-400" v-if="!hasUsage" data-testid="quick-start-expand" @click="manuallyCollapsed = false">
      {{ t('dashboard.quickStart.expand') }}<Icon name="chevronDown" size="sm" />
    </button>
    <QqGroupDialog v-if="contact?.qr" :brand="brand" :show="showQr" @close="showQr = false" />
  </div>

  <section v-else ref="quickStartPanel" class="card qs-full" data-testid="quick-start">
    <div class="qs-full-h">
      <div class="contents sm:flex sm:min-w-0 sm:flex-wrap sm:items-center sm:gap-x-3 sm:gap-y-1.5">
        <h2 class="text-lg font-bold text-gray-900 dark:text-white">{{ t('dashboard.quickStart.title') }}</h2>
        <span class="tagline chip chip-p max-sm:order-last" data-testid="quick-start-tagline">
          <Icon name="bolt" size="sm" class="tagline-icon" />
          <span class="tagline-text">{{ t('dashboard.quickStart.tagline') }}</span>
        </span>
      </div>
      <button v-if="contact?.help" type="button" class="header-help ml-auto hidden lg:inline-flex" data-testid="quick-start-header-help" @click="openContact">
        {{ contact.help }}
      </button>
      <button type="button" class="ml-4 max-sm:ml-auto flex-none text-sm text-gray-500 hover:text-gray-700 dark:text-dark-400 dark:hover:text-dark-200" data-testid="quick-start-collapse" @click="manuallyCollapsed = true">
        {{ t('dashboard.quickStart.collapse') }}
      </button>
    </div>

    <!-- 三个步骤做成独立小卡片：已完成 / 当前 / 未开始三种状态一眼区分 -->
    <ol class="quick-start-steps qs-steps">
      <!-- 员工使用公司额度，第一步直接管理自己的密钥。 -->
      <li v-if="employee" class="step" :class="stepClass(1, hasKeys)" data-testid="quick-start-step-1">
        <div class="step-inner">
          <StepHead :index="1" :done="hasKeys" :active="guideStep === 1" :title="t('dashboard.quickStart.step1')" />
          <div class="step-body">
            <p class="step-label">{{ t('dashboard.apiKeys') }}</p>
            <p class="step-value tabular-nums">{{ totalApiKeys }}</p>
          </div>
          <div class="step-foot flex-wrap gap-2">
            <router-link to="/keys" class="btn" :class="hasKeys ? 'btn-secondary' : 'btn-primary'">
              {{ t(hasKeys ? 'dashboard.quickStart.step1Manage' : 'dashboard.quickStart.step1Action') }}
            </router-link>
            <router-link v-if="rechargePath" :to="rechargePath" class="btn btn-secondary" data-testid="quick-start-recharge">
              {{ t('dashboard.quickStart.step2Action') }}
            </router-link>
          </div>
        </div>
      </li>
      <li v-else class="step" :class="stepClass(1, hasBalance)" data-testid="quick-start-step-1">
        <div class="step-inner step2-inner">
          <StepHead :index="1" :done="hasBalance" :active="guideStep === 1" :title="t('dashboard.quickStart.step2')" />
          <div class="step-body">
            <p class="step-label">{{ t(companyOwner ? 'enterprise.balance' : 'dashboard.quickStart.step2Label') }}</p>
            <p class="step-value tabular-nums" :class="hasBalance ? 'text-emerald-600 dark:text-emerald-400' : ''" data-testid="quick-start-balance">¥{{ balance.toFixed(2) }}</p>
          </div>
          <div class="step-foot flex-wrap gap-x-3 gap-y-2" :class="{ '!pt-14 step2-foot-guided': guideStep === 1 && !companyOwner }">
            <router-link v-if="rechargePath" :to="rechargePath" class="btn" :class="guideStep === 1 ? 'btn-primary' : 'btn-secondary'" data-testid="quick-start-recharge">{{ t('dashboard.quickStart.step2Action') }}</router-link>
            <span v-if="!companyOwner && contact?.reward" class="relative inline-flex">
              <button type="button" class="inline-flex items-center gap-1.5 text-[15px] font-medium text-primary-600 hover:underline dark:text-primary-400" data-testid="quick-start-reward" @click="openContact">
                {{ contact.reward }}
              </button>
              <GuideBubble v-if="guideStep === 1" :text="contact.reward" align="end" wrap class="card-bubble" />
            </span>
          </div>
        </div>
      </li>

      <!-- ② 一键接入 -->
      <li class="step connect-step" :class="stepClass(2, hasUsage)" data-testid="quick-start-step-2">
        <div class="step-inner step3-inner">
          <StepHead :index="2" :done="hasUsage" :active="guideStep === 2" :title="t('dashboard.quickStart.connectTitle')" :badge="t('dashboard.quickStart.step3Badge')" />
          <div class="mt-4 flex flex-col gap-2.5">
            <div class="connect-intro">
              <p v-if="guide" class="step3-lead" data-testid="quick-start-install">
                {{ t('dashboard.quickStart.installAgents') }}
                <a v-for="app in agentTutorials" :key="app.name" :href="app.href" target="_blank" rel="noopener noreferrer" class="agent-link">{{ app.name }}</a>
              </p>
              <template v-if="contact?.groupFile">
                <p class="step3-lead" data-testid="quick-start-group-lead">
                  {{ t('dashboard.quickStart.step3GroupLead') }}
                  <button type="button" class="step3-group-qq-link" data-testid="quick-start-group-join" @click="openContact">
                    <img src="/brand/qq-penguin.png" alt="" />
                    <span>{{ contact.label }} {{ contact.account }}</span>
                  </button>
                  {{ t('dashboard.quickStart.step3GroupTail') }}
                  <span class="helper-file-name">{{ t('dashboard.quickStart.step3HelperFile') }}</span>{{ t('dashboard.quickStart.unpackHelper') }}
                </p>
                <img :src="contact.groupFile" :alt="t('dashboard.quickStart.step3HelperFile')" width="318" height="218"
                  referrerpolicy="no-referrer" loading="lazy" draggable="false" class="group-file-shot tutorial-image" data-testid="quick-start-group-file" />
              </template>
              <p class="step3-lead" data-testid="quick-start-import-lead">
                {{ t('dashboard.quickStart.helperIntro') }}
              </p>
              <div class="col-start-1 flex flex-wrap items-center gap-3">
                <AutoConnectButton compact />
                <button type="button" class="connect-summary-link" :aria-expanded="showConnectPictures" aria-controls="quick-start-connect-pictures" data-testid="quick-start-connect-pictures-toggle" @click="showConnectPictures = !showConnectPictures">
                  <Icon name="chevronRight" size="sm" class="helper-chevron" :class="{ 'rotate-90': showConnectPictures }" />
                  {{ t('dashboard.quickStart.connectPictures') }}
                </button>
              </div>
              <p class="connect-note text-[13px] text-gray-500 dark:text-dark-400">
                {{ t('dashboard.quickStart.autoConnectKeys') }}
              </p>
              <p class="connect-note flex max-w-md items-start gap-1.5 text-[13px] leading-relaxed text-gray-500 dark:text-dark-400" data-testid="quick-start-trust">
                <Icon name="shield" size="sm" class="mt-0.5 flex-none" />
                <span>{{ t(os === 'mac' ? 'dashboard.quickStart.step3TrustMac' : 'dashboard.quickStart.step3Trust') }}</span>
              </p>
            </div>
            <div v-if="showConnectPictures" id="quick-start-connect-pictures" class="connect-picture-grid" data-testid="quick-start-connect-pictures">
              <figure v-for="picture in connectPictures" :key="picture.src" class="min-w-0">
                <figcaption>{{ picture.caption }}</figcaption>
                <img :src="picture.src" :alt="picture.caption" :width="picture.width" :height="picture.height" loading="lazy" draggable="false" class="instruction-shot tutorial-image" />
              </figure>
            </div>
          </div>
          <details v-if="os === 'windows' && helperCommand" :key="contact?.groupFile" :open="!contact?.groupFile" class="helper-help mt-2" data-testid="quick-start-helper-help">
            <summary class="helper-summary">
              <Icon name="chevronRight" size="sm" class="helper-chevron" />
              <span>{{ t('dashboard.quickStart.step3HelperTitle') }}</span>
            </summary>
            <ol class="helper-steps">
              <li>
                <span class="helper-number" aria-hidden="true">1.</span>
                <p>{{ t('dashboard.quickStart.step3HelperOpen') }}</p>
              </li>
              <li>
                <span class="helper-number" aria-hidden="true">2.</span>
                <div>
                  <div class="helper-copy-row">
                    <p class="helper-step-title">{{ t('dashboard.quickStart.step3HelperRunTitle') }}</p>
                    <button type="button" class="helper-copy" data-testid="quick-start-helper-copy" @click="copyHelperCommand">
                      <Icon :name="helperCommandCopied ? 'check' : 'copy'" size="sm" />
                      {{ helperCommandCopied ? t('common.copied') : t('dashboard.quickStart.step3HelperCopy') }}
                    </button>
                  </div>
                  <button type="button" class="helper-command" :aria-label="t('dashboard.quickStart.step3HelperCopyLabel')" :title="t('dashboard.quickStart.step3HelperCopyLabel')" data-testid="quick-start-helper-command" @click="copyHelperCommand">
                    <code>{{ helperCommand }}</code>
                  </button>
                </div>
              </li>
              <li>
                <span class="helper-number" aria-hidden="true">3.</span>
                <p>{{ t('dashboard.quickStart.step3HelperImport') }}</p>
              </li>
            </ol>
          </details>
        </div>
      </li>

      <!-- ③ 开始使用 -->
      <li class="step start-step" :class="stepClass(3, hasUsage)" data-testid="quick-start-step-3">
        <div class="step-inner">
          <StepHead :index="3" :done="hasUsage" :title="t('dashboard.quickStart.startUsing')" />
          <div class="test-instruction">
            <p class="step-text">{{ t('dashboard.quickStart.startUsingHint') }}</p>
            <img :src="chooseModelImage" :alt="t('dashboard.quickStart.chooseModel')" width="322" height="146" loading="lazy" draggable="false" class="model-shot tutorial-image" />
          </div>
          <!-- 示意要发什么：一个迷你对话输入框 -->
          <div class="chat-mock" aria-hidden="true">
            <span class="min-w-0 flex-1 truncate">{{ t('dashboard.quickStart.step4Sample') }}</span>
            <span class="chat-send"><Icon name="arrowUp" size="sm" /></span>
          </div>
          <div class="step-foot">
            <span class="inline-flex items-center gap-1.5 rounded-full px-3 py-1.5 text-sm font-medium" :class="hasUsage ? 'bg-emerald-50 text-emerald-600 dark:bg-emerald-900/20 dark:text-emerald-400' : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-dark-400'">
              <span class="h-2 w-2 rounded-full" :class="hasUsage ? 'bg-emerald-500' : 'animate-pulse bg-gray-400 dark:bg-dark-500'"></span>
              {{ hasUsage ? t('dashboard.quickStart.step4Done') : t('dashboard.quickStart.step4Waiting') }}
            </span>
          </div>
        </div>
      </li>
    </ol>

    <div v-if="contact || guide" class="quick-qq-foot flex flex-wrap items-center gap-4 border-t border-gray-100 bg-gray-50/70 px-5 py-4 dark:border-dark-700 dark:bg-dark-800/40">
      <template v-if="contact">
        <a v-if="contact.link" :href="contact.link" target="_blank" rel="noopener noreferrer" class="flex items-center gap-3 sm:hidden" data-testid="quick-start-qq-mobile">
          <img v-if="contact.isQQ" src="/brand/qq-penguin.png" alt="" class="h-8 w-auto" />
          <span>{{ contact.label }} {{ contact.account }}</span>
          <Icon name="externalLink" size="sm" />
        </a>
        <div class="flex flex-wrap items-center gap-3">
          <img v-if="contact.isQQ" src="/brand/qq-penguin.png" alt="" class="hidden h-9 w-auto sm:block" />
          <span :class="{ 'hidden sm:inline': contact.link }">{{ contact.label }}</span>
          <button v-if="contact.account" type="button" class="inline-flex items-center gap-2 font-semibold"
            :title="t('community.copyNumber')" data-testid="quick-start-qq-copy" @click="copyNumber">
            <span class="break-all text-xl">{{ contact.account }}</span>
            <Icon name="copy" size="sm" />
          </button>
          <button v-if="contact.qr" type="button" class="btn btn-primary" data-testid="quick-start-qq-scan" @click="showQr = true">{{ contact.scanText }}</button>
          <a v-if="contact.link" :href="contact.link" target="_blank" rel="noopener noreferrer" class="btn btn-secondary hidden sm:inline-flex">{{ t('community.openLink') }}</a>
          <span v-if="!companyOwner && !employee && contact.reward" class="text-sm">{{ contact.reward }}</span>
          <button v-if="contact.help" type="button" class="support-link inline-flex lg:!hidden" data-testid="quick-start-qq-help" @click="openContact">{{ contact.help }}</button>
        </div>
      </template>
      <a v-if="guide" :href="guide" target="_blank" rel="noopener noreferrer" class="btn btn-secondary ml-auto" data-testid="quick-start-tutorial">
        <Icon name="book" size="sm" />{{ t('dashboard.quickStart.tutorial') }}
      </a>
    </div>
    <QqGroupDialog v-if="contact?.qr" :brand="brand" :show="showQr" @close="showQr = false" />
  </section>
</template>

<script setup lang="ts">
import { computed, defineComponent, h, onMounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import AutoConnectButton from '@/features/brand/components/AutoConnectButton.vue'
import { helperInstallCommand, siteGuide } from '@/features/brand/tools'
import Icon from '@/components/icons/Icon.vue'
import QqGroupDialog from '@/features/brand/components/QqGroupDialog.vue'
import { currentTipIndex, quickStartTips } from '@/features/brand/config'
import { useSiteContact } from '@/features/brand/siteContact'
import GuideBubble from '@/features/brand/components/GuideBubble.vue'
import { hasUsedQuickImportKey, useQuickImportUsage } from '@/features/brand/useQuickImportUsage'
import { keysAPI } from '@/api/keys'
import { useAppStore } from '@/stores/app'
import { FeatureFlags, resolveFeatureFlag } from '@/utils/featureFlags'
import { canRechargeBalance } from '@/utils/balanceRecharge'
import { useClipboard } from '@/composables/useClipboard'
import type { ApiKey } from '@/types'
import chooseAppsImage from '@/assets/quick-start/choose-apps.png'
import connectedImage from '@/assets/quick-start/connected.png'
import chooseModelImage from '@/assets/quick-start/choose-model.png'

const props = defineProps<{
  accountId?: number
  statsAccountId?: number
  totalApiKeys: number
  totalRequests: number
  balance: number
  employee?: boolean
  companyOwner?: boolean
  isSimple?: boolean
}>()

const { t } = useI18n()
const appStore = useAppStore()
const showQr = ref(false)
const showConnectPictures = ref(false)
const quickStartPanel = ref<HTMLElement | null>(null)
const keys = ref<ApiKey[]>([])
const brand = computed(() => appStore.cachedPublicSettings?.site_brand)
const { contact, copyNumber } = useSiteContact(() => brand.value)
const guide = computed(() => siteGuide(appStore.cachedPublicSettings))
const helperCommand = computed(() => appStore.cachedPublicSettings?.partner_preview_only ? '' : helperInstallCommand(appStore.cachedPublicSettings?.helper_script))
const tip = computed(() => {
  const tips = appStore.cachedPublicSettings?.partner_customer
    ? quickStartTips.filter(item => !('to' in item))
    : props.employee || props.companyOwner ? quickStartTips.filter(item => item.id !== 'invite') : quickStartTips
  const visible = tips.filter(item => !('qr' in item) || contact.value)
  return visible[currentTipIndex(Date.now(), visible.length)]!
})
const tipText = computed(() => ('qr' in tip.value && contact.value?.help) || t('dashboard.quickStart.tips.' + tip.value.id))

const hasBalance = computed(() => props.balance > 0)
const hasKeys = computed(() => props.totalApiKeys > 0)
const accountId = computed(() => props.accountId)
const hasUsage = useQuickImportUsage(accountId, computed(() => (
  (props.statsAccountId === props.accountId && props.totalRequests > 0) || hasUsedQuickImportKey(keys.value, accountId.value)
)))

// 一旦确认当前账号有用量，立即收起引导。手动开合只适用于尚未使用的账号。
const manuallyCollapsed = ref(false)
const expanded = computed(() => !hasUsage.value && !manuallyCollapsed.value)
watch(accountId, () => { manuallyCollapsed.value = false })
watch(expanded, (value) => { if (!value) showConnectPictures.value = false })

// 看图教程仅在本次查看时展开。整块快速开始离开视口后再收起，避免阅读图片时提前关闭。
watch([showConnectPictures, quickStartPanel], ([open, panel], _, onCleanup) => {
  if (!open || !panel) return

  let active = true
  const closePictures = () => { if (active) showConnectPictures.value = false }
  const closeWhenHidden = () => {
    if (document.hidden) closePictures()
  }
  const observer = typeof IntersectionObserver === 'undefined' ? undefined : new IntersectionObserver(
    ([entry]) => { if (entry && !entry.isIntersecting) closePictures() }
  )
  observer?.observe(panel)
  document.addEventListener('visibilitychange', closeWhenHidden)
  window.addEventListener('pagehide', closePictures)

  onCleanup(() => {
    active = false
    observer?.disconnect()
    document.removeEventListener('visibilitychange', closeWhenHidden)
    window.removeEventListener('pagehide', closePictures)
  })
}, { flush: 'post' })

// 沿用已有密钥使用时间作为辅助证据；当前统计或已用标记足够时可跳过列表请求。
onMounted(async () => {
  if (props.employee || hasUsage.value || props.totalApiKeys <= 0) return
  const id = accountId.value
  try {
    const res = await keysAPI.list(1, 100)
    if (id === accountId.value) keys.value = res.items || []
  } catch {
    // 查询失败时继续使用已确认的账号使用记录。
  }
})

const agentTutorials = computed(() => [
  { name: 'Codex', href: guide.value + 'codex/' },
  { name: 'Claude', href: guide.value + 'claude/desktop' },
  { name: 'Antigravity', href: guide.value + 'clients/antigravity' }
])
const connectPictures = computed(() => [
  { src: chooseAppsImage, width: 524, height: 858, caption: t('dashboard.quickStart.chooseAppsPicture') },
  { src: connectedImage, width: 524, height: 862, caption: t('dashboard.quickStart.connectedPicture') }
])

const rechargePath = computed(() => {
  const settings = appStore.cachedPublicSettings
  if (settings?.partner_customer) return null
  if (props.employee || props.companyOwner) {
    if (props.isSimple) return null
    if (canRechargeBalance(settings)) return '/purchase'
    return props.companyOwner && resolveFeatureFlag(settings, FeatureFlags.redeemPage) ? '/redeem' : null
  }
  if (settings?.payment_enabled !== false) return '/purchase'
  return '/redeem'
})

type Os = 'windows' | 'mac'
const os: Os = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/i.test(navigator.userAgent) ? 'mac' : 'windows'
const { copied: helperCommandCopied, copyToClipboard: copyHelperText } = useClipboard()

async function copyHelperCommand() {
  if (!helperCommand.value) return
  await copyHelperText(helperCommand.value, t('dashboard.quickStart.step3HelperCopied'))
}

/** 步骤卡片的三种状态：已完成、当前（新人指引）、未开始 */
function stepClass(index: number, done: boolean) {
  return { 'step-done': done, 'step-guide': guideStep.value === index, 'step-todo': !done && guideStep.value !== index }
}

const guideStep = computed<1 | 2 | null>(() => {
  const ready = props.employee ? hasKeys.value : hasBalance.value
  return !ready ? 1 : !hasUsage.value ? 2 : null
})

function openContact() {
  if (contact.value?.qr) showQr.value = true
  else if (contact.value?.link) window.open(contact.value.link, '_blank', 'noopener,noreferrer')
  else copyNumber()
}

const StepHead = defineComponent({
  props: { index: { type: Number, required: true }, done: Boolean, active: Boolean, title: { type: String, required: true }, badge: { type: String, default: '' } },
  setup(p) {
    return () =>
      h('div', { class: 'flex flex-wrap items-center gap-x-2.5 gap-y-1.5' }, [
        h(
          'span',
          {
            class: [
              'flex h-[26px] w-[26px] flex-none items-center justify-center rounded-full text-[13px] font-bold',
              p.done
                ? 'bg-emerald-500 text-white'
                : p.active
                  ? 'guide-dot bg-primary-500 text-white'
                  : 'bg-gray-100 text-gray-500 dark:bg-dark-700 dark:text-dark-300'
            ],
            'data-done': p.done ? 'true' : 'false'
          },
          p.done ? '✓' : String(p.index)
        ),
        h('h3', { class: ['text-[15px] font-semibold', p.active ? 'guide-title' : 'text-gray-900 dark:text-white'] }, p.title),
        // 这里由子组件渲染，父组件的 scoped 样式够不到，只能用工具类；
        // 用浅橙色描边小胶囊，和青蓝渐变的“一键导入”按钮区分开
        p.badge
          ? h(
              'span',
              {
                class:
                  'whitespace-nowrap rounded-full bg-orange-50 px-2.5 py-0.5 text-xs font-semibold leading-5 text-orange-600 ring-1 ring-inset ring-orange-200 dark:bg-orange-500/10 dark:text-orange-300 dark:ring-orange-500/30',
                'data-testid': 'quick-start-step-badge'
              },
              p.badge
            )
          : null
      ])
  }
})
</script>

<style scoped>
/* 步骤小卡片：内容靠左铺满，不再在宽列里居中漂着 */
.step {
  @apply relative flex min-w-0 rounded-2xl border border-gray-200 bg-white p-5 transition-colors dark:border-dark-700 dark:bg-dark-800 xl:p-6;
}

.step-done {
  @apply border-emerald-200/70 dark:border-emerald-900/50;
}

/* 大屏时卡片之间画个小箭头，表示先后顺序 */
@media (min-width: 1280px) {
  .step:not(:last-child)::after {
    content: '';
    position: absolute;
    top: 50%;
    right: -11px;
    width: 7px;
    height: 7px;
    border-top: 2px solid rgb(203 213 225);
    border-right: 2px solid rgb(203 213 225);
    transform: translateY(-50%) rotate(45deg);
  }
  .dark .step:not(:last-child)::after {
    border-color: rgb(71 85 105);
  }
}

.step-inner {
  @apply flex h-full min-w-0 flex-1 flex-col;
}

.step-text {
  @apply mt-3 text-[15px] leading-relaxed text-gray-600 dark:text-dark-300;
}

/* 第四步的迷你对话框 */
.chat-mock {
  @apply mt-4 flex max-w-xs items-center gap-2 rounded-xl border border-gray-200 bg-gray-50 py-2 pl-3.5 pr-2 text-[15px] text-gray-700 dark:border-dark-600 dark:bg-dark-900/60 dark:text-dark-200;
}

.chat-send {
  @apply flex h-7 w-7 flex-none items-center justify-center rounded-lg bg-gray-900 text-white dark:bg-white dark:text-gray-900;
}

.step-body {
  @apply mt-3 min-w-0;
}

.step-label {
  @apply text-[13px] text-gray-500 dark:text-dark-400;
}

.step-value {
  @apply mt-1 text-3xl font-bold text-gray-900 dark:text-white;
}

.step-foot {
  @apply mt-auto flex items-center pt-5;
}

/* 每张卡片都是尺寸容器：气泡和排法按卡片自身宽度来 */
.step-inner {
  container-type: inline-size;
}

/* 第一、二步的气泡最宽不超过卡片内容宽度（可伸进内边距 8px），放不下就折成两行，不伸出卡片 */
.card-bubble {
  --gb-max-width: calc(100cqw + 8px);
}

.step2-inner {
  container: step2 / inline-size;
}
@container step2 (max-width: 239.98px) {
  .step2-foot-guided {
    flex-direction: column-reverse;
    align-items: flex-start;
  }
}

/* 第三步按卡片自身宽度决定下拉框和一键导入怎么排（容器查询） */
.step3-inner {
  container: step3 / inline-size;
}

/* 第三步里群文件说明与导入引导 */
.step3-lead {
  @apply text-[15px] font-medium text-gray-700 dark:text-dark-200;
}
.helper-file-name {
  overflow-wrap: anywhere;
}
.step3-group-qq-link {
  @apply inline-flex max-w-full items-center gap-1 rounded text-[15px] font-medium text-primary-600 hover:underline dark:text-primary-400;
  overflow-wrap: anywhere;
  vertical-align: -0.12em;
}
.step3-group-qq-link img {
  @apply h-4 w-auto flex-none;
}
.step3-group-qq-link span {
  @apply min-w-0 tabular-nums;
}

/* 下载说明与实际群文件窗口配图；截图只展示，不承担下载操作。 */
.agent-link {
  @apply mr-2 inline-block font-medium text-primary-600 underline-offset-2 hover:underline dark:text-primary-400;
}
.connect-intro {
  @apply flex flex-col gap-2.5;
}
.tutorial-image {
  @apply block h-auto max-w-full rounded-lg border border-gray-200 dark:border-dark-600;
}
.group-file-shot {
  width: min(100%, 240px);
}
@container step3 (min-width: 500px) {
  .connect-intro {
    display: grid;
    grid-template-columns: minmax(0, 1fr) clamp(180px, 28%, 220px);
    grid-template-rows: repeat(5, max-content);
    align-items: start;
    column-gap: 16px;
  }
  .connect-intro > p {
    grid-column: 1;
  }
  .group-file-shot {
    grid-column: 2;
    grid-row: 1 / span 5;
    align-self: start;
    justify-self: end;
    width: 100%;
    max-width: 220px;
  }
}
/* 中卡较窄时，群文件示意与操作步骤并排，两条说明利用下方整行。 */
@container step3 (min-width: 500px) and (max-width: 659.98px) {
  .connect-intro .group-file-shot {
    grid-row: 1 / span 3;
  }
  .connect-intro > .connect-note {
    grid-column: 1 / -1;
  }
}
.instruction-shot {
  width: 100%;
}
.connect-summary-link {
  @apply ml-2 whitespace-nowrap text-[13px] font-medium text-primary-600 hover:underline dark:text-primary-400;
}
.connect-summary-link .helper-chevron {
  @apply mt-0 inline-block;
  vertical-align: -2px;
}
.connect-picture-grid {
  @apply mt-2 grid grid-cols-2 gap-3;
  max-width: 850px;
}
.connect-picture-grid figure {
  max-width: 419px;
}
@container step3 (max-width: 500px) {
  .connect-picture-grid {
    grid-template-columns: 1fr;
  }
}
.connect-picture-grid figcaption {
  @apply mb-1 text-center text-xs font-medium text-gray-600 dark:text-dark-300;
}
.test-instruction {
  @apply mt-3 flex items-center gap-2.5;
}
.test-instruction .step-text {
  @apply mt-0 min-w-0 flex-1;
}
.model-shot {
  flex: none;
  width: clamp(100px, 38%, 148px);
  margin: 0;
}
@container main (min-width: 760px) and (max-width: 999.98px) {
  .start-step .step-inner {
    display: grid;
    grid-template-columns: minmax(0, 1.3fr) minmax(0, 1fr);
    align-items: center;
    gap: 8px 16px;
  }
  .start-step .step-inner > :first-child {
    grid-column: 1 / -1;
  }
  .start-step .test-instruction {
    grid-row: span 2;
    margin-top: 0;
  }
  .start-step .chat-mock {
    margin-top: 0;
  }
  .start-step .step-foot {
    margin-top: 0;
    padding-top: 0;
  }
}

/* 展开 PowerShell 帮助只增加当前卡片高度。 */
.quick-start-steps:has(.helper-help[open], .connect-picture-grid) {
  align-items: start;
}

.helper-help {
  @apply min-w-0 border-t border-gray-100 pt-2 dark:border-dark-700;
}
.helper-summary {
  @apply flex cursor-pointer list-none items-center gap-1.5 rounded text-[12px] leading-5 text-primary-600 dark:text-primary-400;
  overflow-wrap: anywhere;
}
.helper-summary::-webkit-details-marker {
  display: none;
}
.helper-chevron {
  @apply mt-1 flex-none transition-transform;
}
.helper-help[open] .helper-chevron {
  transform: rotate(90deg);
}
.helper-steps {
  @apply mt-2 grid gap-1.5 text-[12px] leading-5 text-gray-600 dark:text-dark-300;
}
.helper-help .helper-steps p {
  @apply text-[12px] leading-5;
}
.helper-help .helper-chevron {
  @apply mt-0;
}
.helper-steps > li {
  display: grid;
  grid-template-columns: 18px minmax(0, 1fr);
  gap: 6px;
  overflow-wrap: anywhere;
}
.helper-number,
.helper-step-title {
  @apply font-medium text-gray-800 dark:text-dark-100;
}
.helper-copy-row {
  @apply flex flex-wrap items-center gap-x-2 gap-y-1;
}
.helper-copy {
  @apply inline-flex flex-none items-center gap-1 rounded text-[12px] leading-5 text-primary-600 hover:underline dark:text-primary-400;
}
.helper-command {
  @apply mt-1 block w-fit max-w-full min-w-0 rounded-md border border-gray-200 bg-gray-50 px-2 py-1 text-left text-[12px] leading-5 text-gray-800 hover:border-primary-400 dark:border-dark-600 dark:bg-dark-900/60 dark:text-dark-100;
  white-space: normal;
  overflow-wrap: anywhere;
}
.helper-command code {
  font: inherit;
  word-break: break-all;
  @apply font-mono;
}
.helper-summary:focus-visible,
.helper-copy:focus-visible,
.helper-command:focus-visible {
  @apply outline-none ring-2 ring-primary-500 ring-offset-2 dark:ring-offset-dark-800;
}

.support-link {
  @apply items-center gap-1 whitespace-nowrap text-sm font-medium text-amber-600 hover:underline dark:text-amber-400;
}

/* 新人指引：当前步骤卡片淡青底 + 缓慢呼吸的描边，序号外圈轻扩散，标题颜色缓慢明暗变化 */
.step-guide {
  @apply border-primary-300 dark:border-primary-700;
  background-image: linear-gradient(180deg, rgb(var(--p50) / 1) 0%, rgba(255, 255, 255, 1) 70%);
  box-shadow: 0 14px 34px -18px rgb(var(--p600) / 0.55);
}

.dark .step-guide {
  background-image: linear-gradient(180deg, rgba(20, 184, 166, 0.14) 0%, rgba(20, 184, 166, 0.02) 70%);
}

.step-guide::before {
  content: '';
  position: absolute;
  inset: -1px;
  border-radius: inherit;
  pointer-events: none;
  box-shadow: 0 0 0 3px rgb(var(--p500) / 0.28);
  animation: guide-breathe 2.8s ease-in-out infinite;
}

.step-guide :deep(.guide-dot) {
  animation: guide-halo 2.2s ease-out infinite;
}

.step-guide :deep(.guide-title) {
  @apply text-primary-700 dark:text-primary-300;
  animation: guide-title 2.8s ease-in-out infinite;
}

@keyframes guide-breathe {
  0%,
  100% {
    opacity: 0.25;
  }
  50% {
    opacity: 1;
  }
}

@keyframes guide-halo {
  0% {
    box-shadow: 0 0 0 0 rgb(var(--p500) / 0.45);
  }
  80%,
  100% {
    box-shadow: 0 0 0 8px rgb(var(--p500) / 0);
  }
}

@keyframes guide-title {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.65;
  }
}

.header-help {
  @apply min-w-0 items-center gap-1.5 text-[15px] font-medium text-amber-600 hover:underline dark:text-amber-400;
}

/* 标题旁的卖点：渐变色与“一键导入”按钮一致，缓慢流光 */
.tagline {
  @apply inline-flex min-w-0 items-center gap-1.5 rounded-full bg-primary-50/80 px-3 py-1 text-xs font-semibold ring-1 ring-inset ring-primary-100 dark:bg-primary-900/20 dark:ring-primary-800/50 sm:text-sm;
}

.tagline-icon {
  color: #0891b2;
  animation: tagline-pulse 2.4s ease-in-out infinite;
}

.tagline-text {
  background: linear-gradient(90deg, rgb(var(--p600)) 0%, #0891b2 30%, #2563eb 50%, #0891b2 70%, rgb(var(--p600)) 100%);
  background-size: 200% auto;
  -webkit-background-clip: text;
  background-clip: text;
  color: transparent;
  animation: tagline-shine 4s linear infinite;
}

.dark .tagline-icon {
  color: #22d3ee;
}

.dark .tagline-text {
  background-image: linear-gradient(90deg, #2dd4bf 0%, #22d3ee 30%, #60a5fa 50%, #22d3ee 70%, #2dd4bf 100%);
}

@keyframes tagline-shine {
  to {
    background-position: -200% center;
  }
}

@keyframes tagline-pulse {
  0%,
  100% {
    opacity: 1;
    transform: scale(1);
  }
  50% {
    opacity: 0.6;
    transform: scale(1.15);
  }
}

@media (prefers-reduced-motion: reduce) {
  .tagline-icon,
  .tagline-text,
  .step-guide::before,
  .step-guide :deep(.guide-dot),
  .step-guide :deep(.guide-title) {
    animation: none;
  }
}

/* Use the confirmed card geometry; keep the existing guide actions and states. */
.qs-steps { padding: 0; margin-top: 14px; }
.step { padding: 16px; border-color: var(--line2); background: var(--well); }
.step-done { background: color-mix(in srgb,var(--ok) 5%,var(--card)); }
.step-guide { border-color: rgb(var(--p500) / .45); background: rgb(var(--p500) / .05); box-shadow: 0 0 0 3px rgb(var(--p500) / .08); }
.step:not(:last-child)::after { display: none; }
.step-text,.step3-lead { font-size: 13px; line-height: 1.7; margin-top: 10px; }
.chat-mock { background: var(--card); margin-top: 10px; border-radius: 10px; padding: 8px 10px; }
.step-foot { padding-top: 10px; }
.step-link,.step3-group-qq-link { font-size: 13px; }
.step .step-value { font-size: 28px; font-weight: 500; }
.step .step-value.text-emerald-600 { color: var(--ok); }
.dark .step .step-value.text-emerald-600 { color: #34d399; }
.header-help { color: rgb(var(--p600)); font-size: 13px; }
.tagline { font-size: 12px; }
html:not(.dark) .tagline-text { color: rgb(var(--p700)); background: none; animation: none; }
html:not(.dark) .tagline-icon { color: rgb(var(--p600)); animation: none; }
.quick-qq-foot { margin-top: 14px; padding: 10px 0 0; background: transparent; }

</style>
