<template>
  <AuthLayout>
    <h2 class="mb-3 text-xl font-semibold text-gray-900 dark:text-white">{{ t('dashboard.autoConnect.title') }}</h2>
    <div role="status" class="text-sm leading-6 text-gray-600 dark:text-dark-300">
      <p>{{ t('dashboard.autoConnect.' + state) }}</p>
      <p v-if="ipRestricted" class="mt-2">{{ t('dashboard.autoConnect.ipRestricted') }}</p>
    </div>
    <button v-if="state === 'confirm'" class="btn btn-primary mt-5 w-full" type="button" @click="send">
      {{ t('dashboard.autoConnect.send') }}
    </button>
  </AuthLayout>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useRouter } from 'vue-router'
import { AuthLayout } from '@/components/layout'
import { useAuthStore } from '@/stores/auth'
import { captureCanvasIdentity } from '@/features/canvas/session'
import { autoConnectPath, type Launch } from '@/features/brand/autoConnectRequest'
import { handoff } from '@/features/brand/autoConnect'
import { clearAutoConnect, isAutoConnectSigningIn, trackAutoConnect } from '@/features/brand/autoConnectSession'

const props = defineProps<{ launch: Launch | null }>()
const launch = props.launch
const { t } = useI18n()
const router = useRouter()
const auth = useAuthStore()
const controller = launch ? trackAutoConnect(launch).controller : new AbortController()
const state = ref<'invalid' | 'confirm' | 'preparing' | 'sending' | 'failed'>(launch ? 'preparing' : 'invalid')
const ipRestricted = ref(false)

async function send() {
  if (!launch || state.value !== 'confirm') return
  if (!auth.isAuthenticated || launch.req.expires <= Date.now()) {
    state.value = 'invalid'
    return
  }
  state.value = 'preparing'
  try {
    const session = { ...captureCanvasIdentity(auth), signal: controller.signal }
    const result = await handoff(launch.req, session, auth.user?.balance)
    if (controller.signal.aborted) return
    state.value = 'sending'
    ipRestricted.value = result.ipRestricted
    clearAutoConnect(launch.req.id)
    window.location.replace(result.url)
  } catch {
    if (controller.signal.aborted) return
    state.value = launch.req.expires <= Date.now() ? 'invalid' : 'failed'
  }
}

onMounted(async () => {
  if (router.currentRoute.value.hash && !isAutoConnectSigningIn()) await router.replace(autoConnectPath)
  if (!launch || controller.signal.aborted) return
  state.value = 'confirm'
  if (launch.automatic) await send()
})
onUnmounted(() => {
  controller.abort()
  if (launch && !isAutoConnectSigningIn()) clearAutoConnect(launch.req.id)
})
</script>
