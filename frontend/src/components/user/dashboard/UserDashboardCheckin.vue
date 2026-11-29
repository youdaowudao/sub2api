<template>
  <section ref="host" data-testid="checkin-card" class="daily-sign-card ci-card card min-w-0" :class="{ wide, off: checkin.state?.enabled === false }">
    <header class="daily-sign-head card-h">
      <div class="daily-sign-title">
        <span class="daily-title-icon kpi-ic ci-ic"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3.5" y="5" width="17" height="16" rx="3"/><path d="M7.5 3v4M16.5 3v4M3.5 10h17m-12 5 2.7 2.7 5.3-5.1"/></svg></span>
        <h2>{{ t('checkin.title') }}</h2>
      </div>
      <span v-if="streak" class="daily-streak chip ci-streak"><svg viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M13.9 2.8c.4 4.5-1.7 5.9-3.1 7.4-.3-1.8-1.6-2.6-2.8-3.4C8.3 10 4.7 12 4.7 16.1A7.3 7.3 0 0 0 12 23a7.3 7.3 0 0 0 7.3-6.9c0-5.1-2.3-9.1-5.4-13.3ZM12 20.4c-1.6 0-2.8-1.2-2.8-2.8 0-1.9 1.8-3.5 3-4.9 1.5 1.8 2.6 3.3 2.6 4.9 0 1.6-1.2 2.8-2.8 2.8Z"/></svg>{{ t('checkin.streak', {count: streak}) }}</span>
    </header>
    <div v-if="checkin.loadError && !checkin.loading" class="daily-checkin-error-only" role="alert">{{ t('checkin.loadFailed') }} <button class="daily-sign-button compact" @click="checkin.load()">{{ t('checkin.retry') }}</button></div>
    <template v-else-if="!checkin.state">
      <div class="ci-body daily-loading-body" data-testid="checkin-skeleton" aria-busy="true">
        <div class="ci-act"><LoadingSpinner /></div>
        <div class="ci-cal" aria-hidden="true">
          <div class="ci-mh"><span class="daily-skeleton-nav"/><span class="daily-skeleton-month"/><span class="daily-skeleton-nav"/></div>
          <div class="ci-wk"><span v-for="day in 7" :key="day">&nbsp;</span></div>
          <div class="ci-grid"><span v-for="cell in 42" :key="cell" class="cd daily-skeleton-cell"/></div>
        </div>
      </div>
      <footer class="ci-foot" aria-hidden="true"><div v-for="metric in 3" :key="metric"><span>&nbsp;</span><b>—</b></div></footer>
    </template>
    <template v-else-if="checkin.state?.enabled === false">
      <div class="ci-body">
        <div class="ci-act off">
          <div><small>{{ t('checkin.dailyReward') }}</small><b>{{ t('profile.redesign.checkinOff') }}</b><span class="ci-soon">{{ t('profile.redesign.checkinSoon') }}</span></div>
          <span class="ci-gift"><Icon name="gift" size="xl" /></span>
        </div>
        <div class="ci-cal">
          <div class="ci-mh"><button type="button" class="ic-btn" disabled>‹</button><b>{{ t('checkin.month', {year: Number(placeholderToday.slice(0,4)), month: Number(placeholderToday.slice(5,7))}) }}</b><button type="button" class="ic-btn" disabled>›</button></div>
          <div class="ci-wk"><span v-for="day in 7" :key="day">{{ t('checkin.week.'+day) }}</span></div>
          <div class="ci-grid"><div v-for="cell in placeholderCells" :key="cell.date" class="cd" :class="{ out: !cell.inMonth, fut: cell.isFuture, today: cell.isToday }"><b>{{ cell.day }}</b></div></div>
        </div>
      </div>
      <footer class="ci-foot"><div><span>{{t('checkin.monthReward',{month:Number(placeholderToday.slice(5,7))})}}</span><b>—</b></div><div><span>{{ t('checkin.totalReward') }}</span><b>—</b></div><div><span>{{ t('checkin.totalDays') }}</span><b>—</b></div></footer>
    </template>
    <div v-else-if="!details" class="daily-checkin-error-only">{{ t('checkin.unavailableShort') }}</div>
    <template v-else>
      <div class="daily-sign-body ci-body">
        <div class="daily-action-slot" data-testid="checkin-action">
          <div v-if="details.status === 'done'" class="daily-reward-hero ci-act is-claimed done">
            <div class="daily-hero-content"><div class="daily-hero-kicker"><span class="daily-success-check">✓</span> {{ t('checkin.done') }}</div>
              <strong v-if="details.today_amount !== null" class="daily-reward-number" data-testid="checkin-amount">+¥{{ displayAmount.toFixed(2) }}</strong>
              <span v-if="details.today_amount !== null" class="daily-hero-caption">{{ t('checkin.todayReward') }}</span>
            </div>
            <span class="ci-gift" aria-hidden="true"><Icon name="check" size="xl" /></span>
          </div>
          <div v-else-if="details.status === 'bind_email'" class="daily-state-note">
            <p>{{ t('checkin.errors.CHECKIN_EMAIL_BIND_REQUIRED') }}</p>
            <router-link class="daily-sign-button" to="/profile?tab=account">{{ t('checkin.bindEmail') }}</router-link>
          </div>
          <div v-else-if="details.status === 'too_new'" class="daily-state-note">
            <button type="button" data-testid="checkin-submit" class="daily-sign-button is-waiting" disabled>{{ t('checkin.sign') }}</button>
            <p v-if="details.min_account_age_days">{{ t('checkin.accountAgeWait', {hours: details.min_account_age_days * 24}) }}</p>
            <p v-if="checkin.waitingChecking">{{ t('checkin.waitingConfirm') }}</p>
            <p v-else-if="checkin.waitingSeconds !== null && checkin.waitingSeconds > 0" data-testid="checkin-countdown">{{ t('checkin.waitingRemaining', {time: checkin.waitingTime}) }}</p>
            <p v-else-if="checkin.waitingSeconds === 0">{{ t('checkin.waitRefresh') }} <button type="button" class="text-primary-600" @click="checkin.load()">{{ t('checkin.retry') }}</button></p>
            <p>{{ t('checkin.availableAt', {date: availableAt}) }}</p>
          </div>
          <div v-else-if="details.status === 'unavailable'" class="daily-state-note">{{ t('checkin.errors.CHECKIN_UNAVAILABLE') }}</div>
          <div v-else-if="details.needs_email" v-show="!challengeActive" class="daily-verification daily-email">
            <p class="daily-email-message">{{ t('checkin.errors.CHECKIN_EMAIL_REQUIRED') }}</p>
            <div class="daily-email-row"><span class="daily-email-mask">{{ checkin.maskedEmail }}</span><button data-testid="checkin-send" class="daily-email-send" :disabled="checkin.sending || checkin.cooldown > 0 || checkin.submitting" @click="sendCode">{{ checkin.cooldown ? t('checkin.cooldown', {seconds:checkin.cooldown}) : t('checkin.sendCode') }}</button></div>
            <div class="daily-email-row"><input v-model="emailCode" data-testid="checkin-email-code" class="daily-email-input" inputmode="numeric" maxlength="6" :placeholder="t('checkin.emailCode')" :aria-label="t('checkin.emailCode')" /><button data-testid="checkin-submit" class="daily-sign-button compact" :disabled="checkin.submitting || checkin.loading" @click="startSign">{{ t('checkin.verifySign') }}</button></div>
            <p class="daily-email-support">{{ app.contactInfo ? t('checkin.emailSupport', {contact: app.contactInfo}) : t('checkin.emailSupportFallback') }}</p>
          </div>
          <div v-else v-show="!challengeActive" class="daily-reward-hero ci-act">
            <div class="daily-hero-content"><span class="daily-hero-kicker">{{ t('checkin.dailyReward') }}</span><strong class="daily-hero-heading">{{ t('checkin.todaySign') }}</strong>
              <button data-testid="checkin-submit" type="button" class="daily-sign-button" :disabled="checkin.loading || checkin.submitting" @click="startSign">{{ checkin.submitting ? t('checkin.submitting') : t('checkin.sign') }} <svg viewBox="0 0 20 20" width="15" height="15" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M4 10h12m-5-5 5 5-5 5"/></svg></button>
            </div>
            <span class="ci-gift" aria-hidden="true"><Icon name="gift" size="xl" /></span>
          </div>
          <div v-if="details.status === 'available' && details.needs_captcha && challengeMounted && (details.captcha_provider !== 'turnstile' || challengeActive)" v-show="challengeActive" class="daily-state-note">
            <p>{{ t('checkin.errors.CHECKIN_CAPTCHA_REQUIRED') }}</p>
            <p v-if="details.captcha_exempt_threshold !== undefined" data-testid="checkin-captcha-exemption">{{ t('checkin.captchaExemption', {amount:details.captcha_exempt_threshold}) }}</p>
            <div class="daily-captcha-host">
              <CaptchaChallenge :key="captchaKey" ref="captcha" v-bind="captchaProps" @verify="verifyTurnstile" @expire="captchaFailed" @error="captchaFailed" />
            </div>
            <LoadingSpinner v-if="checkin.submitting" />
          </div>
        </div>
        <p v-if="errorText" class="daily-status-message" role="alert">{{ errorText }}</p>
        <div class="ci-cal">
        <div class="daily-month ci-mh">
          <button type="button" data-testid="checkin-prev" :aria-label="t('checkin.prev')" :disabled="checkin.loading || checkin.viewingMonth <= details.registered_month" @click="changeMonth(-1)">‹</button>
          <strong>{{ t('checkin.month', {year, month: monthNumber}) }}</strong>
          <button type="button" data-testid="checkin-next" :aria-label="t('checkin.next')" :disabled="checkin.loading || checkin.viewingMonth >= details.today.slice(0,7)" @click="changeMonth(1)">›</button>
        </div>
        <div class="daily-week ci-wk"><span v-for="day in 7" :key="day">{{ t('checkin.week.'+day) }}</span></div>
        <div v-if="checkin.monthLoading" class="daily-placeholder"><LoadingSpinner /></div>
        <div v-else-if="checkin.monthError" class="daily-placeholder">{{ t('checkin.loadFailed') }}<button class="daily-sign-button" @click="checkin.showMonth(checkin.viewingMonth)">{{ t('checkin.retry') }}</button></div>
        <div v-else class="daily-days ci-grid">
          <component :is="cell.record ? 'button':'div'" v-for="cell in cells" :key="cell.date" class="daily-cell cd" :class="{'is-signed':!!cell.record,'is-today':cell.isToday && cell.inMonth,'is-future':!cell.inMonth||cell.isFuture,'is-signed-today':!!cell.record&&cell.isToday, on: !!cell.record, today: cell.isToday && cell.inMonth, out: !cell.inMonth, fut: cell.isFuture}" :title="cell.record ? recordDetail(cell.record) : undefined" :data-date="cell.date" :data-signed="!!cell.record" @click="cell.record && (selectedDetail=recordDetail(cell.record))"><span class="daily-day-number">{{cell.day}}</span><span v-if="cell.record" class="daily-cell-amount">+¥{{cell.record.amount.toFixed(2)}}</span><span v-if="cell.record" class="daily-cell-dot" aria-hidden="true"/></component>
        </div>

        </div>
      </div>
      <footer class="daily-metrics ci-foot"><div><span>{{t('checkin.monthReward',{month:monthNumber})}}</span><strong>{{checkin.currentMonth ? '¥'+checkin.currentMonth.month_amount.toFixed(2) : '—'}}</strong></div><div><span>{{t('checkin.totalReward')}}</span><strong>¥{{details.stats.total_amount.toFixed(2)}}</strong></div><div><span>{{t('checkin.totalDays')}}</span><strong>{{details.stats.total_days}}</strong></div></footer>
      <div v-if="selectedDetail" class="daily-record-detail" role="status">{{selectedDetail}}<button type="button" :aria-label="t('common.close')" @click="selectedDetail=''">×</button></div>
    </template>
  </section>
</template>

<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAppStore } from '@/stores/app'
import CaptchaChallenge from '@/components/CaptchaChallenge.vue'
import LoadingSpinner from '@/components/common/LoadingSpinner.vue'
import type { CheckinProof, CheckinRecord } from '@/api/checkin'
import { checkinErrorReason, type DashboardCheckin } from '@/composables/useDashboardCheckin'
import Icon from '@/components/icons/Icon.vue'
import { localDay } from '@/utils/dashboardMetrics'
import { checkinCalendar } from '@/utils/checkinCalendar'
import './checkin-card.css'

const props = defineProps<{ checkin: DashboardCheckin }>()
const { t } = useI18n()
const app = useAppStore()
const details = computed(() => props.checkin.details)
const placeholderToday = computed(() => localDay())
const placeholderCells = computed(() => checkinCalendar(placeholderToday.value.slice(0,7), placeholderToday.value, placeholderToday.value.slice(0,7)))
const host = ref<HTMLElement | null>(null), wide = ref(false)
let observer: ResizeObserver | undefined
watch(host, element => {
  observer?.disconnect()
  if (element && typeof ResizeObserver !== 'undefined') {
    observer = new ResizeObserver(([entry]) => { wide.value = entry.target.getBoundingClientRect().width >= 360 })
    observer.observe(element)
  }
})
const selectedDetail = ref('')
watch(() => props.checkin.viewingMonth, () => { selectedDetail.value = '' })
const monthNumber = computed(() => Number(props.checkin.viewingMonth.slice(5)))
const year = computed(() => Number(props.checkin.viewingMonth.slice(0,4)))
const streak = computed(() => details.value?.status === 'done' && details.value.today_amount === null ? 0 : details.value?.stats.streak || 0)
const availableAt = computed(() => (details.value?.available_at || '').slice(5,16).replace('T',' '))
const cells = computed(() => {
  const d = details.value
  if (!d) return []
  const records = new Map((props.checkin.currentMonth?.records || []).map(r => [r.date,r]))
  return checkinCalendar(props.checkin.viewingMonth,d.today,d.registered_month).map(cell => ({...cell,record:cell.inMonth ? records.get(cell.date) : undefined}))
})
function changeMonth(delta: number) { selectedDetail.value = ''; props.checkin.changeMonth(delta) }
function recordDetail(record: CheckinRecord) { return t('checkin.record',{month:Number(record.date.slice(5,7)),day:Number(record.date.slice(8,10)),amount:record.amount.toFixed(2),time:record.time}) }

const emailCode = ref(''), errorText = ref('')
const challengeActive = ref(false), challengeMounted = ref(false), captcha = ref<InstanceType<typeof CaptchaChallenge> | null>(null)
const captchaKey = computed(() => JSON.stringify([details.value?.captcha_provider, details.value?.captcha_public]))
const captchaProps = computed(() => {
  const provider = details.value?.captcha_provider, p = details.value?.captcha_public || {}
  return { turnstileEnabled: provider==='turnstile', turnstileSiteKey: p.site_key || '', tencentEnabled: provider==='tencent', tencentAppId: p.app_id || '', tencentRegion:p.region, aliyunEnabled:provider==='aliyun', aliyunSceneId:p.scene_id, aliyunPrefix:p.prefix, aliyunRegion:p.region }
})
const actionBusy = computed(() => challengeActive.value || props.checkin.submitting)
const reloadReasons = new Set(['CHECKIN_DISABLED','CHECKIN_UNAVAILABLE','CHECKIN_ALREADY_DONE','CHECKIN_ACCOUNT_TOO_NEW','CHECKIN_CAPTCHA_REQUIRED','CHECKIN_CAPTCHA_FAILED','CHECKIN_EMAIL_REQUIRED','CHECKIN_EMAIL_BIND_REQUIRED'])
const knownReasons = new Set([...reloadReasons,'CHECKIN_IP_UNKNOWN','CHECKIN_IP_LIMIT','CHECKIN_FAILED','INVALID_VERIFY_CODE','VERIFY_CODE_MAX_ATTEMPTS','VERIFY_CODE_TOO_FREQUENT','CHECKIN_EMAIL_NOT_REQUIRED'])
function translateError(reason: string) {
  if (!knownReasons.has(reason)) return t('checkin.requestUnknown')
  return reason==='CHECKIN_ACCOUNT_TOO_NEW' ? t('checkin.availableAt', {date:availableAt.value}) : t('checkin.errors.'+reason)
}
function captchaFailed() {
  if (!challengeActive.value || props.checkin.submitting) return
  challengeActive.value = false
  captcha.value?.reset()
  errorText.value = t('checkin.errors.CHECKIN_CAPTCHA_FAILED')
}
async function submit(proof: CheckinProof) {
  if (props.checkin.submitting) return
  const d = details.value
  if (!d || d.status !== 'available') return
  if (d.needs_email) proof.email_code = emailCode.value
  errorText.value = ''
  try {
    if (await props.checkin.submit(proof)) emailCode.value = ''
  } catch (error) {
    captcha.value?.reset()
    const reason = checkinErrorReason(error)
    if (reason === 'VERIFY_CODE_MAX_ATTEMPTS') emailCode.value = ''
    const metadata = (error as { metadata?: Record<string, string> } | null)?.metadata
    errorText.value = reason === 'CHECKIN_FAILED' && metadata?.result_unknown === 'true'
      ? t('checkin.requestUnknown')
      : translateError(reason)
    if (reason === 'CHECKIN_DISABLED') app.showWarning(errorText.value)
    if (reloadReasons.has(reason)) {
      await props.checkin.load()
      if (reason === 'CHECKIN_ACCOUNT_TOO_NEW') errorText.value = translateError(reason)
    }
  } finally { challengeActive.value = false }
}
async function startSign() {
  const d = details.value
  if (!d || d.status !== 'available' || actionBusy.value || props.checkin.loading) return
  errorText.value = ''
  if (d.needs_email && !/^\d{6}$/.test(emailCode.value)) { errorText.value = t('checkin.emailCode'); return }
  if (!d.needs_captcha) { await submit({}); return }
  challengeMounted.value = true
  challengeActive.value = true
  if (d.captcha_provider === 'turnstile') return
  await nextTick()
  const widget = captcha.value
  const result = await widget?.verifyAction()
  if (captcha.value !== widget || !challengeActive.value) return
  if (result) await submit({captcha_token: result.token, captcha_randstr:result.randstr})
  else challengeActive.value = false
}
function verifyTurnstile(token: string) {
  if (challengeActive.value && details.value?.captcha_provider === 'turnstile') void submit({captcha_token:token})
}
async function sendCode() {
  errorText.value = ''
  try { await props.checkin.sendCode() }
  catch (error) {
    const reason = checkinErrorReason(error)
    errorText.value = reason === 'CHECKIN_EMAIL_NOT_REQUIRED' || reason === 'VERIFY_CODE_TOO_FREQUENT' ? translateError(reason) : t('checkin.sendFailed')
    if (reason === 'CHECKIN_EMAIL_NOT_REQUIRED') await props.checkin.load()
  }
}
function fromHeader() {
  if (details.value?.status !== 'available' || details.value.needs_email || details.value.needs_captcha) {
    host.value?.scrollIntoView?.({block:'center', behavior:'instant'})
    if (details.value?.status !== 'available' || details.value.needs_email) return
  }
  void startSign()
}
watch(captchaKey, () => { if (!props.checkin.submitting) challengeActive.value=false })
watch(() => details.value?.status, status => { if (status!=='available') challengeActive.value=false })
const displayAmount = ref(details.value?.today_amount || 0)
let frame = 0
watch(() => details.value?.today_amount, (value, previous) => {
  cancelAnimationFrame(frame)
  if (value == null || previous !== null || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) { displayAmount.value=value||0; return }
  const start = performance.now()
  const tick = (now: number) => {
    const p = Math.min(1, (now-start)/600)
    displayAmount.value = value*p
    if (p<1) frame=requestAnimationFrame(tick)
  }
  displayAmount.value=0; frame=requestAnimationFrame(tick)
})
onBeforeUnmount(() => {observer?.disconnect(); cancelAnimationFrame(frame); captcha.value?.reset()})
defineExpose({ fromHeader, actionBusy })
</script>
