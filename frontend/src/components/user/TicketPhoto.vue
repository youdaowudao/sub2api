<template>
  <div ref="box" class="min-h-16 max-w-xs">
    <img v-if="source && !unavailable" :src="source" :alt="t('tickets.image')" class="max-h-80 max-w-full rounded-lg object-contain"
      @error="unavailable = true" />
    <span v-if="unavailable" class="text-sm text-gray-500">{{ t(expired ? 'tickets.expired' : 'tickets.imageMissing') }}</span>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { ticketsAPI } from '@/api/tickets'
import { getAuthToken } from '@/api/auth'

const props = defineProps<{
  admin: boolean | 'owner'
  ticketId: number
  messageId: number
  imageId: string
  sessionGuard: (token: string | null) => boolean
}>()
const { t } = useI18n()
const box = ref<HTMLElement>()
const source = ref('')
const unavailable = ref(false)
const expired = ref(false)
const controller = new AbortController()
let observer: IntersectionObserver | undefined

async function load() {
  observer?.disconnect()
  try {
    const blob = await ticketsAPI.image(props.admin, props.ticketId, props.messageId, props.imageId, {
      signal: controller.signal, sessionGuard: props.sessionGuard
    })
    if (!controller.signal.aborted && props.sessionGuard(getAuthToken())) source.value = URL.createObjectURL(blob)
  } catch (error) {
    if (controller.signal.aborted) return
    expired.value = error instanceof Error && error.message === 'TICKET_IMAGE_EXPIRED'
    unavailable.value = true
  }
}

onMounted(() => {
  if (!box.value || typeof IntersectionObserver === 'undefined') {
    void load()
    return
  }
  observer = new IntersectionObserver(entries => {
    if (entries.some(entry => entry.isIntersecting)) void load()
  })
  observer.observe(box.value)
})

onBeforeUnmount(() => {
  observer?.disconnect()
  controller.abort()
  if (source.value) URL.revokeObjectURL(source.value)
})
</script>
