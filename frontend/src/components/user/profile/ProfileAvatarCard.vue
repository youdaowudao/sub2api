<template>
  <div :class="props.embedded ? '' : 'card p-5'">
    <h4>{{ t('profile.avatar.title') }}</h4>
    <p class="hint mb-3.5">{{ t('profile.avatar.uploadHint') }}</p>
    <div class="flex flex-wrap items-center gap-4">
      <div class="av-lg !h-16 !w-16 !rounded-[22px]"><img data-testid="profile-avatar-preview" :src="savedAvatarUrl" :alt="displayName" /></div>
      <button type="button" class="btn btn-primary btn-sm" data-testid="profile-avatar-open" @click="pickerOpen = true">{{ t('profile.redesign.changeAvatar') }}</button>
      <button type="button" class="btn btn-danger btn-sm" data-testid="profile-avatar-delete" :disabled="avatarSaving" @click="handleAvatarDelete">{{ t('common.delete') }}</button>
    </div>
    <AvatarPickerModal :open="pickerOpen" :preview="avatarPreviewUrl" :selected="avatarDraft" :name="displayName" :email="emailDisplay" :saving="avatarSaving" @select="selectPreset" @upload="handleAvatarFileChange" @close="closePicker" @save="handleAvatarSave" />
  </div>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { userAPI } from '@/api'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import type { User } from '@/types'
import AvatarPickerModal from './AvatarPickerModal.vue'
import { isEmailBound } from '@/utils/profileEmailBound'
import { resolveAvatar } from '@/utils/defaultAvatar'
import { extractApiErrorMessage } from '@/utils/apiError'

const props = withDefaults(defineProps<{
  user: User | null
  embedded?: boolean
}>(), {
  embedded: false,
})

const { t } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()

const targetAvatarUploadBytes = 20 * 1024
const avatarScaleSteps = [1, 0.92, 0.84, 0.76, 0.68, 0.6, 0.52, 0.44, 0.36]
const avatarQualitySteps = [0.92, 0.84, 0.76, 0.68, 0.6, 0.52, 0.44, 0.36]
const avatarDraft = ref('')
const avatarSaving = ref(false)

const displayName = computed(() => props.user?.username?.trim() || props.user?.email?.trim() || t('profile.user'))
const emailDisplay = computed(() => {
  const email = props.user?.email || ''
  return email.endsWith('.invalid') && !isEmailBound(props.user) ? '' : email
})
const pickerOpen = defineModel<boolean>('open', { default: false })
const savedAvatarUrl = computed(() => resolveAvatar(props.user))
const avatarPreviewUrl = computed(() => avatarDraft.value.trim() || savedAvatarUrl.value)
let uploadAttempt = 0
function selectPreset(url: string) { ++uploadAttempt; avatarDraft.value = url }
function closePicker() {
  if (avatarSaving.value) return
  pickerOpen.value = false
  avatarDraft.value = ''
}
watch(pickerOpen, (open) => {
  if (!open) { ++uploadAttempt; avatarDraft.value = '' }
})

watch(
  () => props.user?.avatar_url,
  () => {
    avatarDraft.value = ''
  }
)

function normalizeUploadedAvatar(value: string): string | null {
  const normalized = value.trim()
  if (!normalized) {
    return null
  }

  if (!/^data:image\/[a-zA-Z0-9.+-]+;base64,/i.test(normalized)) {
    appStore.showError(t('profile.avatar.uploadRequired'))
    return null
  }

  return normalized
}

function readFileAsDataURL(file: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(typeof reader.result === 'string' ? reader.result : '')
    reader.onerror = () => reject(reader.error ?? new Error('avatar_read_failed'))
    reader.readAsDataURL(file)
  })
}

function loadImage(dataURL: string): Promise<HTMLImageElement> {
  return new Promise((resolve, reject) => {
    const image = new Image()
    image.onload = () => resolve(image)
    image.onerror = () => reject(new Error(t('profile.avatar.readFailed')))
    image.src = dataURL
  })
}

function canvasToBlob(canvas: HTMLCanvasElement, type: string, quality: number): Promise<Blob> {
  return new Promise((resolve, reject) => {
    canvas.toBlob((blob) => {
      if (!blob) {
        reject(new Error(t('profile.avatar.compressFailed')))
        return
      }
      resolve(blob)
    }, type, quality)
  })
}

async function compressAvatarFile(file: File): Promise<File> {
  const sourceDataURL = await readFileAsDataURL(file)
  const image = await loadImage(sourceDataURL)
  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext('2d')
  if (!ctx) {
    throw new Error(t('profile.avatar.compressFailed'))
  }

  for (const scale of avatarScaleSteps) {
    const width = Math.max(1, Math.round(image.naturalWidth * scale))
    const height = Math.max(1, Math.round(image.naturalHeight * scale))
    canvas.width = width
    canvas.height = height
    ctx.clearRect(0, 0, width, height)
    ctx.drawImage(image, 0, 0, width, height)

    for (const quality of avatarQualitySteps) {
      const blob = await canvasToBlob(canvas, 'image/webp', quality)
      if (blob.size <= targetAvatarUploadBytes) {
        const fileName = file.name.replace(/\.[^.]+$/, '') || 'avatar'
        return new File([blob], `${fileName}.webp`, { type: 'image/webp' })
      }
    }
  }

  throw new Error(t('profile.avatar.compressTooLarge'))
}

async function prepareAvatarUpload(file: File): Promise<File> {
  if (!file.type.startsWith('image/')) {
    throw new Error(t('profile.avatar.invalidType'))
  }
  if (file.type === 'image/gif') {
    if (file.size > targetAvatarUploadBytes) {
      throw new Error(t('profile.avatar.gifTooLarge'))
    }
    return file
  }
  if (file.size <= targetAvatarUploadBytes) {
    return file
  }
  return compressAvatarFile(file)
}

async function handleAvatarFileChange(event: Event) {
  const input = event.target as HTMLInputElement | null
  const file = input?.files?.[0]
  if (input) {
    input.value = ''
  }
  if (!file) {
    return
  }

  const attempt = ++uploadAttempt
  try {
    const preparedFile = await prepareAvatarUpload(file)
    const dataURL = await readFileAsDataURL(preparedFile)
    if (attempt !== uploadAttempt || !pickerOpen.value) return
    const normalized = normalizeUploadedAvatar(dataURL)
    if (!normalized) {
      return
    }
    avatarDraft.value = normalized
  } catch (error: unknown) {
    appStore.showError(extractApiErrorMessage(error, t('common.error')))
  }
}

async function handleAvatarSave() {
  if (avatarSaving.value || !avatarDraft.value) return
  avatarSaving.value = true
  try {
    const draft = avatarDraft.value
    let dataUrl = draft
    if (!draft.startsWith('data:')) {
      const response = await fetch(draft)
      if (!response.ok) throw new Error(t('profile.avatar.readFailed'))
      dataUrl = await readFileAsDataURL(await response.blob())
    }
    const normalized = normalizeUploadedAvatar(dataUrl)
    if (!normalized) return
    const updated = await userAPI.updateProfile({ avatar_url: normalized })
    authStore.user = updated
    avatarDraft.value = ''
    pickerOpen.value = false
    appStore.showSuccess(t('profile.avatar.saveSuccess'))
  } catch (error: unknown) {
    appStore.showError(extractApiErrorMessage(error, t('common.error')))
  } finally {
    avatarSaving.value = false
  }
}

async function handleAvatarDelete() {
  if (avatarSaving.value) {
    return
  }
  if (!avatarDraft.value.trim() && !props.user?.avatar_url?.trim()) {
    appStore.showError(t('profile.avatar.emptyDeleteHint'))
    return
  }

  avatarSaving.value = true
  try {
    const updated = await userAPI.updateProfile({ avatar_url: '' })
    authStore.user = updated
    avatarDraft.value = ''
    appStore.showSuccess(t('profile.avatar.deleteSuccess'))
  } catch (error: unknown) {
    appStore.showError(extractApiErrorMessage(error, t('common.error')))
  } finally {
    avatarSaving.value = false
  }
}
</script>
