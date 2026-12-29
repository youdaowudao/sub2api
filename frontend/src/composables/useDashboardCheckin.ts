import { computed, onBeforeUnmount, onMounted, ref, shallowRef, watch, type UnwrapNestedRefs } from 'vue'
import { checkinAPI, type CheckinDetails, type CheckinMonth, type CheckinProof, type CheckinState } from '@/api/checkin'
import { useAuthStore } from '@/stores/auth'
import { shiftCheckinMonth } from '@/utils/checkinCalendar'

export function checkinErrorReason(error: unknown): string {
  return typeof error === 'object' && error !== null && 'reason' in error ? String(error.reason || '') : ''
}

export function useDashboardCheckin(autoLoad = true) {
  const auth = useAuthStore()
  const state = shallowRef<CheckinState | null>(null)
  const details = computed(() => state.value && 'today' in state.value ? state.value : null)
  const enabled = computed(() => state.value?.enabled === true)
  const loading = ref(false)
  const loadError = ref(false)
  const submitting = ref(false)
  const viewingMonth = ref('')
  const months = shallowRef<Record<string, CheckinMonth>>({})
  const currentMonth = computed(() => months.value[viewingMonth.value])
  const monthLoading = ref(false)
  const monthError = ref(false)
  const cooldown = ref(0)
  const sending = ref(false)
  const maskedEmail = ref('')
  let resetTimer: ReturnType<typeof setTimeout> | undefined
  let cooldownTimer: ReturnType<typeof setInterval> | undefined
  let monthSeq = 0
  let monthBatch = 0
  let inFlight = new Map<string, Promise<CheckinMonth | null>>()
  let active = true
  let resetDue = false
  const waitingSeconds = ref<number | null>(null)
  const waitingChecking = ref(false)
  const waitingTime = computed(() => {
    if (waitingSeconds.value === null) return ''
    const n = waitingSeconds.value
    return [Math.floor(n / 3600), Math.floor(n % 3600 / 60), n % 60].map(v => String(v).padStart(2, '0')).join(':')
  })
  let waitTimer: ReturnType<typeof setInterval> | undefined
  let waitDeadline = 0
  let waitKey = ''
  let attemptedWait = ''
  let waitUserId: number | undefined

  function clearWait() {
    clearInterval(waitTimer); waitTimer = undefined
    waitingSeconds.value = null; waitingChecking.value = false
    waitKey = ''; waitDeadline = 0; waitUserId = undefined
  }
  function tickWait() {
    if (!active || !waitKey || details.value?.status !== 'too_new' || auth.user?.id !== waitUserId) { clearWait(); return }
    waitingSeconds.value = Math.max(0, Math.ceil((waitDeadline - performance.now()) / 1000))
    if (waitingSeconds.value !== 0 || document.visibilityState === 'hidden' || loading.value || submitting.value || attemptedWait === waitKey) return
    attemptedWait = waitKey
    waitingChecking.value = true
    void load()
  }
  function scheduleWait(data: CheckinDetails) {
    if (data.status !== 'too_new' || !data.available_at || data.seconds_until_available === undefined) { clearWait(); return }
    const key = `${auth.user?.id ?? ''}:${data.available_at}`
    const deadline = performance.now() + Math.max(0, data.seconds_until_available) * 1000
    waitDeadline = key === waitKey ? Math.min(waitDeadline, deadline) : deadline
    waitKey = key; waitUserId = auth.user?.id
    waitingChecking.value = false
    clearInterval(waitTimer)
    waitTimer = setInterval(tickWait, 1000)
    tickWait()
  }


  function clearReset() { clearTimeout(resetTimer); resetTimer = undefined }
  function stopCooldown() { clearInterval(cooldownTimer); cooldownTimer = undefined; cooldown.value = 0 }
  function scheduleReset(data: CheckinDetails) {
    clearReset()
    resetTimer = setTimeout(() => {
      if (submitting.value) resetDue = true
      else void load()
    }, Math.max(0, data.seconds_until_reset * 1000))
  }

  async function load() {
    const role = auth.user?.enterprise_role
    if (role === 'member' || role === 'admin' || !active || loading.value || submitting.value) return
    const userId = auth.user?.id
    if (waitKey && performance.now() >= waitDeadline) attemptedWait = waitKey
    clearReset()
    loading.value = true
    ++monthSeq
    ++monthBatch
    inFlight = new Map()
    monthLoading.value = false
    monthError.value = false
    try {
      const result = await checkinAPI.get()
      if (!active || auth.user?.id !== userId) return
      state.value = result
      loadError.value = false
      months.value = 'today' in result ? { [result.month]: result } : {}
      viewingMonth.value = 'today' in result ? result.month : ''
      maskedEmail.value = 'today' in result ? result.masked_email || '' : ''
      if ('today' in result) { scheduleReset(result); scheduleWait(result) }
      else { stopCooldown(); clearWait() }
    } catch {
      if (active && auth.user?.id === userId) {
        state.value = null
        clearWait()
        loadError.value = true
      }
    } finally {
      if (active) { loading.value = false; if (waitKey) tickWait() }
    }
  }

  function ensureMonth(month: string): Promise<CheckinMonth | null> {
    const d = details.value
    if (!active || loading.value || !d || month < d.registered_month || month > d.today.slice(0, 7)) return Promise.resolve(null)
    if (months.value[month]) return Promise.resolve(months.value[month])
    const pending = inFlight.get(month)
    if (pending) return pending
    const batch = monthBatch
    const requests = inFlight
    const request = checkinAPI.records(month).then(result => {
      if (!active || batch !== monthBatch) return null
      months.value = { ...months.value, [month]: result }
      return result
    }).catch(error => {
      if (!active || batch !== monthBatch) return null
      throw error
    }).finally(() => {
      requests.delete(month)
    })
    requests.set(month, request)
    return request
  }

  async function showMonth(month: string) {
    const d = details.value
    if (!active || loading.value || !d || month < d.registered_month || month > d.today.slice(0, 7)) return
    const seq = ++monthSeq
    viewingMonth.value = month
    monthLoading.value = false
    monthError.value = false
    if (months.value[month]) return
    monthLoading.value = true
    try {
      await ensureMonth(month)
    } catch {
      if (active && seq === monthSeq) monthError.value = true
    } finally {
      if (active && seq === monthSeq) monthLoading.value = false
    }
  }
  function changeMonth(offset: number) { void showMonth(shiftCheckinMonth(viewingMonth.value, offset)) }

  async function submit(proof: CheckinProof) {
    if (!active || loading.value || submitting.value || details.value?.status !== 'available') return false
    submitting.value = true
    const userId = auth.user?.id
    try {
      const result = await checkinAPI.submit(proof)
      if (auth.user?.id === userId) auth.applyBalance(result.balance)
      if (!active) return true
      const d = details.value
      if (!d) return true
      const sameMonth = result.month === viewingMonth.value
      if (sameMonth) {
        ++monthSeq
        monthLoading.value = false
        monthError.value = false
      }
      const previous = months.value[result.month]
      const record = { date: result.checkin_date, time: result.time, amount: result.amount }
      if (previous) months.value = { ...months.value, [result.month]: {
        month: result.month, month_amount: result.month_amount,
        records: [...previous.records.filter(r => r.date !== record.date), record].sort((a, b) => a.date.localeCompare(b.date)),
      } }
      // A POST can cross midnight/month boundaries. Reload authoritative state if
      // the month/date changed, rather than fabricating an incomplete month.
      if (result.checkin_date !== d.today || !previous) resetDue = true
      state.value = { ...d, status: 'done', needs_email: false, needs_captcha: false, today_amount: result.amount,
        today: result.checkin_date, stats: { total_days: result.total_days, total_amount: result.total_amount, streak: result.streak } }
      return true
    } finally {
      submitting.value = false
      if (active && resetDue) {
        resetDue = false
        void load()
      }
    }
  }

  function startCooldown(seconds: number) {
    stopCooldown()
    const end = Date.now() + seconds * 1000
    cooldown.value = seconds
    cooldownTimer = setInterval(() => {
      cooldown.value = Math.max(0, Math.ceil((end - Date.now()) / 1000))
      if (cooldown.value === 0) stopCooldown()
    }, 250)
  }
  async function sendCode() {
    if (!active || sending.value || cooldown.value || details.value?.status !== 'available' || !details.value.needs_email) return
    sending.value = true
    try {
      const result = await checkinAPI.sendCode()
      if (active) {
        maskedEmail.value = result.masked_email
        startCooldown(result.cooldown_seconds)
      }
    } catch (error) {
      if (active && checkinErrorReason(error) === 'VERIFY_CODE_TOO_FREQUENT') startCooldown(60)
      throw error
    } finally {
      sending.value = false
    }
  }

  watch(() => auth.user?.id, () => { clearWait(); clearReset(); stopCooldown(); attemptedWait = ''; state.value = null; months.value = {}; viewingMonth.value = ''; maskedEmail.value = ''; ++monthSeq; ++monthBatch })
  onMounted(() => {
    if (!autoLoad) return
    document.addEventListener('visibilitychange', tickWait)
    void load()
  })
  onBeforeUnmount(() => { active = false; ++monthSeq; ++monthBatch; clearReset(); stopCooldown(); clearWait(); document.removeEventListener('visibilitychange', tickWait) })
  return { state, details, enabled, loading, loadError, submitting, viewingMonth, currentMonth,
    monthLoading, monthError, cooldown, sending, maskedEmail, waitingSeconds, waitingChecking, waitingTime, months: computed<Readonly<Record<string, CheckinMonth>>>(() => months.value), load, ensureMonth, showMonth, changeMonth, submit, sendCode }
}
export type DashboardCheckin = UnwrapNestedRefs<ReturnType<typeof useDashboardCheckin>>
