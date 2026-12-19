<template>
  <BaseDialog
    :show="show"
    :keep-mounted="!!account"
    :title="t('admin.accounts.testAccountConnection')"
    width="normal"
    @close="handleClose"
  >
    <div class="space-y-4">
      <p v-if="requestInFlight && status !== 'connecting'" class="text-xs text-gray-500" role="status">{{ t('admin.accounts.batchTest.finishingRequest') }}</p>
      <p v-if="inputSummary && status !== 'idle'" class="break-all text-xs text-gray-500">{{ t('admin.accounts.batchTest.lastResult') }} · {{ inputSummary }}</p>
      <!-- Account Info Card -->
      <div
        v-if="account"
        class="flex items-center justify-between rounded-xl border border-gray-200 bg-gradient-to-r from-gray-50 to-gray-100 p-3 dark:border-dark-500 dark:from-dark-700 dark:to-dark-600"
      >
        <div class="flex items-center gap-3">
          <div
            class="flex h-10 w-10 items-center justify-center rounded-lg bg-gradient-to-br from-primary-500 to-primary-600"
          >
            <Icon name="play" size="md" class="text-white" :stroke-width="2" />
          </div>
          <div>
            <div class="font-semibold text-gray-900 dark:text-gray-100">{{ account.name }}</div>
            <div class="flex items-center gap-1.5 text-xs text-gray-500 dark:text-gray-400">
              <span
                class="rounded bg-gray-200 px-1.5 py-0.5 text-[10px] font-medium uppercase dark:bg-dark-500"
              >
                {{ account.type }}
              </span>
              <span>{{ t('admin.accounts.account') }}</span>
            </div>
          </div>
        </div>
        <span
          :class="[
            'rounded-full px-2.5 py-1 text-xs font-semibold',
            account.status === 'active'
              ? 'bg-green-100 text-green-700 dark:bg-green-500/20 dark:text-green-400'
              : 'bg-gray-100 text-gray-600 dark:bg-gray-700 dark:text-gray-400'
          ]"
        >
          {{ account.status }}
        </span>
      </div>

      <div v-if="!quickSelection && account && (loadingModels || modelLoadFailed)" class="rounded-lg border border-gray-200 p-3 text-sm text-gray-500 dark:border-dark-600">
        {{ loadingModels ? t('common.loading') : t('admin.accounts.batchTest.loadFailed') }}
        <button v-if="modelLoadFailed && !loadingModels" type="button" class="btn btn-secondary btn-sm ml-2" @click="loadAvailableModels">{{ t('admin.accounts.groupOptionsRetry') }}</button>
      </div>
      <div v-if="!quickSelection && account && (batchWasAvailable || batchModels.length || batchPanel?.running || batchPanel?.hasResults)" class="flex gap-2">
        <button type="button" data-testid="account-test-batch-mode" class="btn btn-sm" :class="batchMode ? 'btn-primary' : 'btn-secondary'" :disabled="requestInFlight" @click="batchMode = true">{{ t('admin.accounts.batchTest.allText') }}</button>
        <button type="button" data-testid="account-test-single-mode" class="btn btn-sm" :class="!batchMode ? 'btn-primary' : 'btn-secondary'" :disabled="Boolean(batchPanel?.running)" @click="batchMode = false">{{ t('admin.accounts.batchTest.single') }}</button>
      </div>
      <AccountTextBatchPanel v-if="account && !quickSelection" v-show="batchActive" ref="batchPanel" :account="account" :models="batchModels" :skipped-models="skippedBatchModels" :test-pool-allowed="testPoolAllowed" :directory-ready="show && !loadingModels && !modelLoadFailed" :can-start="show && !loadingModels && !modelLoadFailed && !requestInFlight && !savingAlphaSearchMode" />
      <template v-if="!batchActive">
      <p v-if="quickSelection" class="break-all text-xs text-gray-500">{{ t('admin.accounts.fromModel') }}: {{ quickSelection.mappingKey }} → {{ quickSelection.target }}</p>
      <p v-if="quickSelection && quickCanStart === false" class="text-xs text-amber-600">{{ t('admin.accounts.quickTest.saveFirst') }}</p>

      <!-- Grok: mode first, then optional model / mode params -->
      <div v-if="isGrokAccount" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.grok.testMode') }}
        </label>
        <Select
          v-model="grokTestMode"
          :options="grokTestModeOptions"
          :disabled="requestInFlight || !!quickSelection"
        />
        <p class="text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.grok.testModeHint') }}
        </p>
      </div>

      <div v-if="showModelSelect" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.selectTestModel') }}
        </label>
        <Select
          v-model="selectedModelForMode"
          :options="modelOptionsForMode"
          :disabled="loadingModels || requestInFlight || !!quickSelection"
          value-key="id"
          label-key="display_name"
          :placeholder="loadingModels ? t('common.loading') + '...' : t('admin.accounts.selectTestModel')"
        />
      </div>

      <div v-if="isOpenAIAccount" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.openai.testMode') }}
        </label>
        <Select
          v-model="testMode"
          data-testid="openai-account-test-mode"
          :options="openAITestModeOptions"
          :disabled="requestInFlight || !!quickSelection"
        />
      </div>

      <div v-if="showProbe" class="space-y-2">
        <label class="input-label">{{ probeText('effort') }}</label>
        <Select v-model="probeChoice" data-testid="reasoning-probe" :options="probeOptions" :disabled="requestInFlight" />
        <p v-if="probeChoice" class="input-hint">{{ probeText('cost') }}</p>
        <div v-if="canCompare" class="flex flex-wrap items-center gap-2">
          <button type="button" class="btn btn-secondary btn-sm" data-testid="compare-effort" :disabled="!canStartTest" @click="startTest(true)">
            {{ probeText('compare') }}
          </button>
          <span class="input-hint">{{ probeText('compareCost') }}</span>
        </div>
        <p class="input-hint">{{ probeText('check') }}</p>
        <button v-if="probeRunning" type="button" class="btn btn-secondary btn-sm" data-testid="stop-probe" @click="stopProbe(true)">
          {{ probeText('stop') }}
        </button>
        <p v-if="probeStopped" role="status" class="text-sm text-amber-600">{{ probeText('stopped') }}</p>
        <div v-for="row in probeRows" :key="row.probe" class="break-words rounded-lg border p-3 text-sm dark:border-dark-600">
          <strong>{{ probeLabel(row.probe) }} · {{ probeText(row.status) }}</strong>
          <p>{{ account?.name }} · {{ selectedModelId }} → {{ row.model }} · {{ row.sent }}</p>
          <p v-if="row.status !== 'skipped'">
            {{ probeText('model') }} {{ row.returned || probeText('missing') }} ·
            {{ probeText('receipt') }} {{ row.effort || probeText('missing') }}
          </p>
          <p v-if="row.deadline">{{ probeText('deadline') }} {{ row.deadline }}</p>
          <p v-if="row.detail" class="text-amber-600">{{ row.detail }}</p>
        </div>
      </div>

      <div v-if="isAlphaSearchTest" class="space-y-1.5">
        <label for="alpha-search-test-model" class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.openai.alphaSearchTestModel') }}
        </label>
        <input
          id="alpha-search-test-model"
          v-model="alphaSearchModelId"
          class="input"
          type="text"
          :placeholder="t('admin.accounts.openai.alphaSearchTestModelPlaceholder')"
          :disabled="requestInFlight"
          data-testid="alpha-search-test-model"
        />
        <p class="input-hint">{{ t('admin.accounts.openai.alphaSearchTestModelHint') }}</p>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.alphaSearchTestHint') }}</p>
      </div>

      <div v-if="supportsPromptInput" class="space-y-1.5">
        <TextArea
          v-model="promptForMode"
          :label="promptInputLabel"
          :placeholder="promptInputPlaceholder"
          :hint="promptInputHint"
          :disabled="requestInFlight"
          rows="3"
        />
      </div>
      <p
        v-else-if="isGrokAccount && promptInputHint"
        class="text-xs text-gray-500 dark:text-gray-400"
      >
        {{ promptInputHint }}
      </p>

      <!-- Optional media uploads for real generation / transcription -->
      <div v-if="supportsImageUpload" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ imageUploadLabel }}
        </label>
        <div class="flex items-center gap-3">
          <button
            type="button"
            class="btn btn-secondary btn-sm shrink-0"
            :disabled="requestInFlight"
            @click="imageFileInput?.click()"
          >
            {{ t('admin.accounts.grok.chooseImageFile') }}
          </button>
          <span class="min-w-0 truncate text-xs text-gray-500 dark:text-gray-400">
            {{
              uploadImageName
                ? t('common.selectedFile', { name: uploadImageName })
                : t('common.noFileSelected')
            }}
          </span>
          <input
            ref="imageFileInput"
            type="file"
            accept="image/png,image/jpeg,image/webp,image/gif"
            class="hidden"
            :disabled="requestInFlight"
            @change="onImageFileChange"
          />
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ imageUploadHint }}</p>
        <div v-if="uploadImagePreview" class="overflow-hidden rounded-lg border border-gray-200 dark:border-dark-500">
          <img
            :src="uploadImagePreview"
            :alt="t('admin.accounts.grok.uploadPreviewAlt')"
            class="max-h-40 w-full object-contain bg-gray-50 dark:bg-dark-700"
          />
        </div>
      </div>

      <div v-if="supportsAudioUpload" class="space-y-1.5">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t('admin.accounts.grok.audioUploadLabel') }}
        </label>
        <div class="flex items-center gap-3">
          <button
            type="button"
            class="btn btn-secondary btn-sm shrink-0"
            :disabled="requestInFlight"
            @click="audioFileInput?.click()"
          >
            {{ t('admin.accounts.grok.chooseAudioFile') }}
          </button>
          <span class="min-w-0 truncate text-xs text-gray-500 dark:text-gray-400">
            {{
              uploadAudioName
                ? t('common.selectedFile', { name: uploadAudioName })
                : t('common.noFileSelected')
            }}
          </span>
          <input
            ref="audioFileInput"
            type="file"
            accept="audio/*,.wav,.mp3,.m4a,.ogg,.webm"
            class="hidden"
            :disabled="requestInFlight"
            @change="onAudioFileChange"
          />
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.grok.audioUploadHint') }}</p>
      </div>

      <!-- Terminal Output -->
      <div class="group relative">
        <div
          ref="terminalRef"
          class="max-h-[240px] min-h-[120px] overflow-y-auto rounded-xl border border-gray-700 bg-gray-900 p-4 font-mono text-sm dark:border-gray-800 dark:bg-black"
        >
          <!-- Status Line -->
          <div v-if="status === 'idle'" class="flex items-center gap-2 text-gray-500">
            <Icon name="play" size="sm" :stroke-width="2" />
            <span>{{ t('admin.accounts.readyToTest') }}</span>
          </div>
          <div v-else-if="status === 'connecting'" class="flex items-center gap-2 text-yellow-400">
            <Icon name="refresh" size="sm" class="animate-spin" :stroke-width="2" />
            <span>{{ t('admin.accounts.connectingToApi') }}</span>
          </div>

          <!-- Output Lines -->
          <div v-for="(line, index) in outputLines" :key="index" :class="line.class">
            {{ line.text }}
          </div>

          <!-- Streaming Content -->
          <div v-if="streamingContent" class="text-green-400">
            {{ streamingContent }}<span class="animate-pulse">_</span>
          </div>

          <!-- Result Status -->
          <div
            v-if="status === 'success'"
            class="mt-3 flex items-center gap-2 border-t border-gray-700 pt-3 text-green-400"
          >
            <Icon name="check" size="sm" :stroke-width="2" />
            <span>{{ t('admin.accounts.testCompleted') }}</span>
          </div>
          <div
            v-else-if="status === 'error'"
            class="mt-3 flex items-center gap-2 border-t border-gray-700 pt-3 text-red-400"
          >
            <Icon name="x" size="sm" :stroke-width="2" />
            <span>{{ errorMessage }}</span>
          </div>
        </div>

        <!-- Copy Button -->
        <button
          v-if="outputLines.length > 0"
          @click="copyOutput"
          class="absolute right-2 top-2 rounded-lg bg-gray-800/80 p-1.5 text-gray-400 opacity-0 transition-all hover:bg-gray-700 hover:text-white group-hover:opacity-100"
          :title="t('admin.accounts.copyOutput')"
        >
          <Icon name="link" size="sm" :stroke-width="2" />
        </button>
      </div>

      <div v-if="generatedImages.length > 0" class="space-y-2">
        <div class="text-xs font-medium text-gray-600 dark:text-gray-300">
          {{ t('admin.accounts.imagePreview') }}
        </div>
        <div class="flex flex-wrap justify-center gap-3">
          <div
            v-for="(image, index) in generatedImages"
            :key="`${image.url}-${index}`"
            class="group/img relative cursor-pointer overflow-hidden rounded-xl border border-gray-200 bg-white shadow-sm transition hover:border-primary-300 hover:shadow-md dark:border-dark-500 dark:bg-dark-700"
            @click="previewImageUrl = image.url"
          >
            <img
              :src="image.url"
              :alt="t('admin.accounts.imagePreviewAlt', { index: index + 1 })"
              class="max-h-[360px] w-full object-contain"
            />
            <div class="absolute inset-0 flex items-center justify-center bg-black/0 transition-colors group-hover/img:bg-black/20">
              <Icon name="eye" size="lg" class="text-white opacity-0 drop-shadow-lg transition-opacity group-hover/img:opacity-100" :stroke-width="2" />
            </div>
            <div class="border-t border-gray-100 px-3 py-1.5 text-xs text-gray-500 dark:border-dark-500 dark:text-gray-300">
              {{ image.mimeType || 'image/*' }}
            </div>
          </div>
        </div>
      </div>

      <div v-if="generatedAudios.length > 0" class="space-y-2">
        <div class="text-xs font-medium text-gray-600 dark:text-gray-300">
          {{ t('admin.accounts.audioPreview') }}
        </div>
        <div
          v-for="(audio, index) in generatedAudios"
          :key="`audio-${index}`"
          class="rounded-xl border border-gray-200 bg-white p-3 dark:border-dark-500 dark:bg-dark-700"
        >
          <audio :src="audio.url" controls class="w-full" :type="audio.mimeType" />
          <div class="mt-1 text-xs text-gray-500 dark:text-gray-300">{{ audio.mimeType || 'audio/*' }}</div>
        </div>
      </div>

      <div v-if="generatedVideos.length > 0" class="space-y-2">
        <div class="text-xs font-medium text-gray-600 dark:text-gray-300">
          {{ t('admin.accounts.videoPreview') }}
        </div>
        <div
          v-for="(video, index) in generatedVideos"
          :key="`video-${index}`"
          class="overflow-hidden rounded-xl border border-gray-200 bg-black dark:border-dark-500"
        >
          <video :src="video.url" controls class="max-h-[360px] w-full" :type="video.mimeType" />
          <div class="border-t border-gray-100 bg-white px-3 py-1.5 text-xs text-gray-500 dark:border-dark-500 dark:bg-dark-700 dark:text-gray-300">
            {{ video.mimeType || 'video/*' }}
          </div>
        </div>
      </div>

      <!-- Image Lightbox -->
      <Teleport to="body">
        <Transition name="fade">
          <div
            v-if="previewImageUrl"
            class="fixed inset-0 z-[100] flex items-center justify-center bg-black/80 p-4"
            @click.self="previewImageUrl = ''"
          >
            <button
              class="absolute right-4 top-4 rounded-full bg-black/50 p-2 text-white transition-colors hover:bg-black/70"
              @click="previewImageUrl = ''"
            >
              <Icon name="x" size="lg" :stroke-width="2" />
            </button>
            <img
              :src="previewImageUrl"
              :alt="t('admin.accounts.imageLightboxAlt')"
              class="max-h-[90vh] max-w-[90vw] rounded-lg object-contain shadow-2xl"
            />
          </div>
        </Transition>
      </Teleport>

      <!-- Test Info -->
      <div class="flex items-center justify-between px-1 text-xs text-gray-500 dark:text-gray-400">
        <div class="flex items-center gap-3">
          <span class="flex items-center gap-1">
            <Icon name="grid" size="sm" :stroke-width="2" />
            {{ t('admin.accounts.testModel') }}
          </span>
        </div>
        <span class="flex items-center gap-1">
          <Icon name="chat" size="sm" :stroke-width="2" />
          {{ testModeSummary }}
        </span>
      </div>
      <div v-if="isAlphaSearchTest" class="space-y-2 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
        <label class="text-sm font-medium text-gray-700 dark:text-gray-300">{{ t('admin.accounts.openai.alphaSearchMode') }}</label>
        <div class="flex items-center gap-2">
          <div class="min-w-0 flex-1">
            <Select v-model="alphaSearchModeDraft" :options="alphaSearchModeOptions"
              :disabled="requestInFlight || savingAlphaSearchMode" data-testid="alpha-search-routing-mode" />
          </div>
          <button type="button" class="btn btn-primary btn-sm" data-testid="alpha-search-routing-save"
            :disabled="!canSaveAlphaSearchMode" @click="saveAlphaSearchMode">
            {{ savingAlphaSearchMode ? t('common.saving') : t('common.save') }}
          </button>
        </div>
        <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.alphaSearchTestRoutingHint') }}</p>
        <p v-if="alphaSearchModeDraft === 'only'" class="text-xs text-amber-600">{{ t('admin.accounts.openai.alphaSearchTestOnlyHint') }}</p>
        <p v-if="alphaSearchModeFeedback" role="status" class="text-xs" :class="alphaSearchModeSaveFailed ? 'text-red-600' : 'text-green-600'">
          {{ alphaSearchModeFeedback }}
        </p>
      </div>
      </template>
    </div>

    <template #footer>
      <div class="flex justify-end gap-3">
        <button
          @click="handleClose"
          class="rounded-lg bg-gray-100 px-4 py-2 text-sm font-medium text-gray-700 transition-colors hover:bg-gray-200 dark:bg-dark-600 dark:text-gray-300 dark:hover:bg-dark-500"
        >
          {{ t('common.close') }}
        </button>
        <button
          v-if="!batchActive"
          data-testid="start-account-test"
          @click="startTest()"
          :disabled="!canStartTest"
          :class="[
            'flex items-center gap-2 rounded-lg px-4 py-2 text-sm font-medium transition-all',
            !canStartTest
              ? 'cursor-not-allowed bg-primary-400 text-white'
              : status === 'success'
                ? 'bg-green-500 text-white hover:bg-green-600'
                : status === 'error'
                  ? 'bg-orange-500 text-white hover:bg-orange-600'
                  : 'bg-primary-500 text-white hover:bg-primary-600'
          ]"
        >
          <Icon
            v-if="status === 'connecting'"
            name="refresh"
            size="sm"
            class="animate-spin"
            :stroke-width="2"
          />
          <Icon v-else-if="status === 'idle'" name="play" size="sm" :stroke-width="2" />
          <Icon v-else name="refresh" size="sm" :stroke-width="2" />
          <span>
            {{
              status === 'connecting'
                ? t('admin.accounts.testing')
                : showProbe && probeChoice ? probeText('start')
                : status === 'idle'
                  ? t('admin.accounts.startTest')
                  : t('admin.accounts.retry')
            }}
          </span>
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch, nextTick, onBeforeUnmount } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Select from '@/components/common/Select.vue'
import TextArea from '@/components/common/TextArea.vue'
import { Icon } from '@/components/icons'
import { useClipboard } from '@/composables/useClipboard'
import { buildApiUrl } from '@/api/client'
import { ADMIN_UI_REQUEST_HEADER } from '@/api/adminUIRequest'
import { adminAPI } from '@/api/admin'
import type { Account, ClaudeModel } from '@/types'
import { isConcreteTextTestModel, mappedTextTestModel, isTextTestModel, type DetailedAccountTestMode } from '@/utils/accountQuickModelTest'
import AccountTextBatchPanel from './AccountTextBatchPanel.vue'
import type { QuickDetailedSnapshot } from '@/composables/useAccountQuickTestSession'
import { hasVideoRelayCredentials, readNonVideoCapabilities, isOrdinaryOpenAIAlphaSearchAccount, normalizeOpenAIAlphaSearchMode, type OpenAIAlphaSearchMode } from '@/components/account/openAIEndpointCapabilities'
import { extractApiErrorMessage } from '@/utils/apiError'

const { t } = useI18n()
const { copyToClipboard } = useClipboard()

interface OutputLine {
  text: string
  class: string
}

interface PreviewMedia {
  url: string
  mimeType?: string
}

const props = withDefaults(defineProps<{
  show: boolean
  account: Account | null
  quickHistory?: QuickDetailedSnapshot
  quickCanStart?: boolean
  quickSelection?: { mappingKey: string; target: string; mode: DetailedAccountTestMode; session?: number }
}>(), { quickCanStart: true })

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'quick-busy', session: number, value: boolean): void
  (e: 'quick-snapshot', session: number, value: QuickDetailedSnapshot): void
  (e: 'quick-result', result: { success: boolean; elapsed: number; error?: string; model?: string; session?: number }): void
}>()

let quickStarted = 0
let testGeneration = 0
let modelLoadGeneration = 0
const quickActualModel = ref('')
const terminalRef = ref<HTMLElement | null>(null)
const inFlightAccounts = reactive(new Set<number>())
const requestInFlight = computed(() => !!props.account && inFlightAccounts.has(props.account.id))
const testPoolAllowed = ref(false)
const status = ref<'idle' | 'connecting' | 'success' | 'error'>('idle')
const outputLines = ref<OutputLine[]>([])
const streamingContent = ref('')
const errorMessage = ref('')
const availableModels = ref<ClaudeModel[]>([])
const batchMode = ref(true)
const batchWasAvailable = ref(false)
const batchPanel = ref<InstanceType<typeof AccountTextBatchPanel> | null>(null)
const batchModels = computed(() => Array.from(new Map(availableModels.value.filter(m => isTextTestModel(props.account, m.id)).map(m => [m.id, m])).values()))
const skippedBatchModels = computed(() => [...new Set(availableModels.value.map(m => m.id).filter(id => !batchModels.value.some(m => m.id === id)))])
const batchActive = computed(() => !props.quickSelection && batchMode.value && (batchWasAvailable.value || batchModels.value.length > 0 || !!batchPanel.value?.running || !!batchPanel.value?.hasResults))
watch(batchModels, models => { if (models.length) batchWasAvailable.value = true })
const modelLoadFailed = ref(false)

const selectedModelId = ref('')
const testPrompt = ref('')
const alphaSearchModelId = ref('')
const alphaSearchPrompt = ref('')
const loadingModels = ref(false)
const generatedImages = ref<PreviewMedia[]>([])
const generatedAudios = ref<PreviewMedia[]>([])
const generatedVideos = ref<PreviewMedia[]>([])
const previewImageUrl = ref('')
const testMode = ref<'default' | 'compact' | 'alpha_search' | 'images'>('default')
const grokTestMode = ref<'text' | 'image' | 'video' | 'search' | 'tts' | 'stt' | 'realtime'>('text')
const uploadImageDataURL = ref('')
const uploadImagePreview = ref('')
const uploadImageName = ref('')
const uploadAudioDataURL = ref('')
const uploadAudioName = ref('')
const imageFileInput = ref<HTMLInputElement | null>(null)
const audioFileInput = ref<HTMLInputElement | null>(null)
const isOpenAIAccount = computed(() => props.account?.platform === 'openai')
const isGrokAccount = computed(() => props.account?.platform === 'grok')
const canTestImages = computed(() =>
  !props.quickSelection && isOpenAIAccount.value && props.account?.type === 'apikey' &&
  props.account?.extra?.synthetic_ui_test !== true &&
  normalizeOpenAIAlphaSearchMode(props.account?.extra?.openai_alpha_search_mode) !== 'only' &&
  (!hasVideoRelayCredentials(props.account?.credentials) || readNonVideoCapabilities(props.account?.credentials).includes('images'))
)
const canTestAlphaSearch = computed(() =>
  !props.quickSelection && isOrdinaryOpenAIAlphaSearchAccount(props.account) &&
  props.account?.extra?.synthetic_ui_test !== true
)
const isAlphaSearchTest = computed(() => canTestAlphaSearch.value && testMode.value === 'alpha_search')
const savedAlphaSearchMode = ref<OpenAIAlphaSearchMode>('default')
const alphaSearchModeDraft = ref<OpenAIAlphaSearchMode>('default')
const savingAlphaSearchMode = ref(false)
const alphaSearchModeFeedback = ref('')
const alphaSearchModeSaveFailed = ref(false)
const alphaSearchModeOptions = computed(() => [
  { value: 'default', label: t('admin.accounts.openai.alphaSearchModeDefault') },
  { value: 'disabled', label: t('admin.accounts.openai.alphaSearchModeDisabled') },
  { value: 'only', label: t('admin.accounts.openai.alphaSearchModeOnly') }
])
const canSaveAlphaSearchMode = computed(() =>
  isAlphaSearchTest.value && !requestInFlight.value && !savingAlphaSearchMode.value &&
  alphaSearchModeDraft.value !== savedAlphaSearchMode.value
)
watch(() => [props.show, props.account] as const, ([show, account]) => {
  if (!show) return
  savedAlphaSearchMode.value = normalizeOpenAIAlphaSearchMode(account?.extra?.openai_alpha_search_mode)
  alphaSearchModeDraft.value = savedAlphaSearchMode.value
  alphaSearchModeFeedback.value = ''
}, { immediate: true })

watch(alphaSearchModeDraft, () => {
  if (alphaSearchModeDraft.value !== savedAlphaSearchMode.value) alphaSearchModeFeedback.value = ''
})

async function saveAlphaSearchMode() {
  if (!canSaveAlphaSearchMode.value || !props.account) return
  const id = props.account.id
  const mode = alphaSearchModeDraft.value
  savingAlphaSearchMode.value = true
  alphaSearchModeFeedback.value = ''
  try {
    const result = await adminAPI.accounts.bulkUpdate([id], { extra: { openai_alpha_search_mode: mode } })
    const item = result.results?.find(entry => entry.account_id === id)
    if (!item?.success || result.success !== 1 || result.failed !== 0) {
      throw new Error(item?.error || t('admin.accounts.openai.alphaSearchTestSaveFailed'))
    }
    if (props.account?.id !== id) return
    savedAlphaSearchMode.value = mode
    alphaSearchModeDraft.value = mode
    alphaSearchModeSaveFailed.value = false
    alphaSearchModeFeedback.value = t('admin.accounts.openai.alphaSearchTestSaved')
  } catch (error) {
    if (props.account?.id !== id) return
    alphaSearchModeSaveFailed.value = true
    alphaSearchModeFeedback.value = extractApiErrorMessage(error, t('admin.accounts.openai.alphaSearchTestSaveFailed'))
  } finally {
    savingAlphaSearchMode.value = false
  }
}

const selectedModelForMode = computed({
  get: () => isAlphaSearchTest.value ? alphaSearchModelId.value : selectedModelId.value,
  set: (value: string) => {
    if (isAlphaSearchTest.value) alphaSearchModelId.value = value
    else selectedModelId.value = value
  }
})
const promptForMode = computed({
  get: () => isAlphaSearchTest.value ? alphaSearchPrompt.value : testPrompt.value,
  set: (value: string) => {
    if (isAlphaSearchTest.value) alphaSearchPrompt.value = value
    else testPrompt.value = value
  }
})
const openAITestModeOptions = computed(() => [
  { value: 'default', label: t('admin.accounts.openai.testModeDefault') },
  { value: 'compact', label: t('admin.accounts.openai.testModeCompact') },
  ...(canTestImages.value ? [{ value: 'images', label: t('admin.accounts.openai.testModeImages') }] : []),
  ...(canTestAlphaSearch.value ? [{ value: 'alpha_search', label: t('admin.accounts.openai.testModeAlphaSearch') }] : [])
])
const grokTestModeOptions = computed(() => [
  { value: 'text', label: t('admin.accounts.grok.testModeText') },
  { value: 'image', label: t('admin.accounts.grok.testModeImage') },
  { value: 'video', label: t('admin.accounts.grok.testModeVideo') },
  { value: 'search', label: t('admin.accounts.grok.testModeSearch') },
  { value: 'tts', label: t('admin.accounts.grok.testModeTTS') },
  { value: 'stt', label: t('admin.accounts.grok.testModeSTT') },
  { value: 'realtime', label: t('admin.accounts.grok.testModeRealtime') }
])
const prioritizedGeminiModels = ['gemini-3.1-flash-image', 'gemini-2.5-flash-image', 'gemini-3.5-flash', 'gemini-2.5-flash', 'gemini-2.5-pro', 'gemini-3-flash-preview', 'gemini-3-pro-preview', 'gemini-2.0-flash']
const supportsGeminiImageTest = computed(() => {
  const modelID = selectedModelId.value.toLowerCase()
  if (!modelID.startsWith('gemini-') || !modelID.includes('-image')) return false

  return props.account?.platform === 'gemini' || props.account?.platform === 'antigravity'
})

const supportsOpenAIImageTest = computed(() => {
  if (testMode.value === 'images') return canTestImages.value
  const modelID = selectedModelId.value.toLowerCase()
  if (!modelID.startsWith('gpt-image-')) return false
  return props.account?.platform === 'openai'
})

const isGrokImageModel = (id: string) => {
  const modelID = id.toLowerCase()
  return (
    modelID === 'grok-imagine' ||
    modelID === 'grok-imagine-edit' ||
    modelID.startsWith('grok-imagine-image')
  )
}
const isGrokVideoModel = (id: string) => {
  const modelID = id.toLowerCase()
  return modelID.startsWith('grok-imagine-video') || modelID.startsWith('grok-video')
}
const isGrokTextModel = (id: string) => !isGrokImageModel(id) && !isGrokVideoModel(id)

const supportsGrokImageTest = computed(
  () => isGrokAccount.value && grokTestMode.value === 'image'
)
const supportsGrokVideoTest = computed(
  () => isGrokAccount.value && grokTestMode.value === 'video'
)

const supportsImageTest = computed(
  () => supportsGeminiImageTest.value || supportsOpenAIImageTest.value || supportsGrokImageTest.value
)

// Model select only when the mode needs a model.
const showModelSelect = computed(() => {
  if (props.quickSelection || !isGrokAccount.value) return true
  return grokTestMode.value === 'text' || grokTestMode.value === 'image' || grokTestMode.value === 'video'
})

const modelOptionsForMode = computed(() => {
  if (props.quickSelection || !isGrokAccount.value) return availableModels.value
  if (grokTestMode.value === 'image') {
    return availableModels.value.filter((m) => isGrokImageModel(m.id))
  }
  if (grokTestMode.value === 'video') {
    return availableModels.value.filter((m) => isGrokVideoModel(m.id))
  }
  if (grokTestMode.value === 'text') {
    return availableModels.value.filter((m) => isGrokTextModel(m.id))
  }
  return []
})

const supportsPromptInput = computed(() => {
  if (isAlphaSearchTest.value) return true
  if (!isGrokAccount.value) {
    return supportsImageTest.value
  }
  return (
    grokTestMode.value === 'image' ||
    grokTestMode.value === 'video' ||
    grokTestMode.value === 'search' ||
    grokTestMode.value === 'tts'
  )
})

const supportsImageUpload = computed(
  () => isGrokAccount.value && (grokTestMode.value === 'image' || grokTestMode.value === 'video')
)
const supportsAudioUpload = computed(() => isGrokAccount.value && grokTestMode.value === 'stt')
const imageUploadLabel = computed(() =>
  grokTestMode.value === 'video'
    ? t('admin.accounts.grok.videoFirstFrameLabel')
    : t('admin.accounts.grok.imageUploadLabel')
)

const imageUploadHint = computed(() =>
  grokTestMode.value === 'video'
    ? t('admin.accounts.grok.videoFirstFrameHint')
    : t('admin.accounts.grok.imageUploadHint')
)

const readFileAsDataURL = (file: File): Promise<string> =>
  new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => resolve(String(reader.result || ''))
    reader.onerror = () => reject(new Error(t('admin.accounts.grok.fileReadFailed')))
    reader.readAsDataURL(file)
  })

const onImageFileChange = async (event: Event) => {
  const generation = testGeneration
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) {
    uploadImageDataURL.value = ''
    uploadImagePreview.value = ''
    uploadImageName.value = ''
    return
  }
  if (file.size > 6 * 1024 * 1024) {
    errorMessage.value = t('admin.accounts.grok.mediaTooLarge')
    status.value = 'error'
    input.value = ''
    return
  }
  try {
    const dataURL = await readFileAsDataURL(file)
    if (generation !== testGeneration || input.files?.[0] !== file) return
    uploadImageDataURL.value = dataURL
    uploadImagePreview.value = dataURL
    uploadImageName.value = file.name
  } catch {
    if (generation !== testGeneration || input.files?.[0] !== file) return
    uploadImageDataURL.value = ''
    uploadImagePreview.value = ''
    uploadImageName.value = ''
    errorMessage.value = t('admin.accounts.grok.fileReadFailed')
    status.value = 'error'
  }
}

const onAudioFileChange = async (event: Event) => {
  const generation = testGeneration
  const input = event.target as HTMLInputElement
  const file = input.files?.[0]
  if (!file) {
    uploadAudioDataURL.value = ''
    uploadAudioName.value = ''
    return
  }
  if (file.size > 6 * 1024 * 1024) {
    errorMessage.value = t('admin.accounts.grok.mediaTooLarge')
    status.value = 'error'
    input.value = ''
    return
  }
  try {
    const dataURL = await readFileAsDataURL(file)
    if (generation !== testGeneration || input.files?.[0] !== file) return
    uploadAudioDataURL.value = dataURL
    uploadAudioName.value = file.name
  } catch {
    if (generation !== testGeneration || input.files?.[0] !== file) return
    uploadAudioDataURL.value = ''
    uploadAudioName.value = ''
    errorMessage.value = t('admin.accounts.grok.fileReadFailed')
    status.value = 'error'
  }
}

const clearMediaUploads = () => {
  uploadImageDataURL.value = ''
  uploadImagePreview.value = ''
  uploadImageName.value = ''
  uploadAudioDataURL.value = ''
  uploadAudioName.value = ''
  if (imageFileInput.value) imageFileInput.value.value = ''
  if (audioFileInput.value) audioFileInput.value.value = ''
}

const promptInputLabel = computed(() => {
  if (isAlphaSearchTest.value) return t('admin.accounts.openai.alphaSearchTestQuery')
  if (supportsGrokVideoTest.value || grokTestMode.value === 'video') {
    return t('admin.accounts.videoPromptLabel')
  }
  if (supportsImageTest.value || grokTestMode.value === 'image') {
    return t('admin.accounts.imagePromptLabel')
  }
  if (grokTestMode.value === 'search') {
    return t('admin.accounts.grok.searchQueryLabel')
  }
  if (grokTestMode.value === 'tts') {
    return t('admin.accounts.grok.ttsTextLabel')
  }
  return t('admin.accounts.imagePromptLabel')
})

const promptInputPlaceholder = computed(() => {
  if (isAlphaSearchTest.value) return t('admin.accounts.openai.alphaSearchTestQueryDefault')
  if (grokTestMode.value === 'video') {
    return t('admin.accounts.videoPromptPlaceholder')
  }
  if (grokTestMode.value === 'image' || supportsImageTest.value) {
    return t('admin.accounts.imagePromptPlaceholder')
  }
  if (grokTestMode.value === 'search') {
    return t('admin.accounts.grok.searchQueryPlaceholder')
  }
  if (grokTestMode.value === 'tts') {
    return t('admin.accounts.grok.ttsTextPlaceholder')
  }
  return ''
})

const promptInputHint = computed(() => {
  if (isAlphaSearchTest.value) return ''
  if (grokTestMode.value === 'video') {
    return t('admin.accounts.videoTestHint')
  }
  if (grokTestMode.value === 'image' || supportsImageTest.value) {
    return t('admin.accounts.imageTestHint')
  }
  if (grokTestMode.value === 'search') {
    return t('admin.accounts.grok.searchTestHint')
  }
  if (grokTestMode.value === 'tts') {
    return t('admin.accounts.grok.ttsTestHint')
  }
  if (grokTestMode.value === 'stt') {
    return t('admin.accounts.grok.sttTestHint')
  }
  if (grokTestMode.value === 'realtime') {
    return t('admin.accounts.grok.realtimeTestHint')
  }
  return ''
})

const testModeSummary = computed(() => {
  if (isAlphaSearchTest.value) return t('admin.accounts.openai.testModeAlphaSearch')
  if (isGrokAccount.value) {
    switch (grokTestMode.value) {
      case 'video':
        return t('admin.accounts.videoTestMode')
      case 'image':
        return t('admin.accounts.imageTestMode')
      case 'search':
        return t('admin.accounts.grok.searchTestMode')
      case 'tts':
        return t('admin.accounts.grok.ttsTestMode')
      case 'stt':
        return t('admin.accounts.grok.sttTestMode')
      case 'realtime':
        return t('admin.accounts.grok.realtimeTestMode')
      default:
        return t('admin.accounts.grok.textTestMode')
    }
  }
  if (supportsImageTest.value) return t('admin.accounts.imageTestMode')
  return t('admin.accounts.testPrompt')
})

const canStartTest = computed(() => {
  if (props.quickSelection && props.quickCanStart === false) return false
  if (requestInFlight.value || savingAlphaSearchMode.value || status.value === 'connecting' || batchPanel.value?.running) return false
  if (testMode.value === 'alpha_search') return isAlphaSearchTest.value && !!alphaSearchModelId.value.trim() && !!alphaSearchPrompt.value.trim()
  if (testMode.value === 'images' && !canTestImages.value) return false
  if (props.quickSelection?.mode === 'stt') return !!uploadAudioDataURL.value
  if (isGrokAccount.value) {
    if (
      grokTestMode.value === 'search' ||
      grokTestMode.value === 'tts' ||
      grokTestMode.value === 'stt' ||
      grokTestMode.value === 'realtime'
    ) {
      return true // standalone modes (prompt/model optional)
    }
    if (!props.quickSelection && (loadingModels.value || modelLoadFailed.value)) return false
    return Boolean(selectedModelId.value)
  }
  if (!props.quickSelection && (loadingModels.value || modelLoadFailed.value)) return false
  return Boolean(selectedModelId.value)
})

const sortTestModels = (models: ClaudeModel[]) => {
  const priorityMap = new Map(prioritizedGeminiModels.map((id, index) => [id, index]))

  return [...models].sort((a, b) => {
    const aPriority = priorityMap.get(a.id) ?? Number.MAX_SAFE_INTEGER
    const bPriority = priorityMap.get(b.id) ?? Number.MAX_SAFE_INTEGER
    if (aPriority !== bPriority) return aPriority - bPriority
    return 0
  })
}

// Load available models when modal opens
const applyDefaultPromptForMode = () => {
  if (!supportsPromptInput.value) return
  if (testPrompt.value.trim()) return
  if (grokTestMode.value === 'video') {
    testPrompt.value = t('admin.accounts.videoPromptDefault')
  } else if (grokTestMode.value === 'image' || supportsImageTest.value) {
    testPrompt.value = t('admin.accounts.imagePromptDefault')
  } else if (grokTestMode.value === 'search') {
    testPrompt.value = t('admin.accounts.grok.searchQueryDefault')
  } else if (grokTestMode.value === 'tts') {
    testPrompt.value = t('admin.accounts.grok.ttsTextDefault')
  }
}

const pickDefaultModelForMode = () => {
  if (props.quickSelection) { selectedModelId.value = props.quickSelection.target; return }
  const opts = modelOptionsForMode.value
  if (!opts.length) {
    selectedModelId.value = ''
    return
  }
  if (opts.some((m) => m.id === selectedModelId.value)) return
  if (grokTestMode.value === 'text') {
    const preferred =
      opts.find((m) => m.id.includes('grok-4.5')) ||
      opts.find((m) => m.id === 'grok') ||
      opts[0]
    selectedModelId.value = preferred.id
    return
  }
  selectedModelId.value = opts[0].id
}

type ModeSnapshot = QuickDetailedSnapshot & { model: string; prompt: string; inputSummary: string }
const modeSnapshots = new Map<string, ModeSnapshot>()
let initializingIdentity = false
const modeKey = computed(() => isGrokAccount.value ? 'grok:' + grokTestMode.value : testMode.value)
const inputSummary = ref('')
function takeSnapshot(): QuickDetailedSnapshot {
  return { status: status.value, output: outputLines.value.map(line => ({ ...line })), streaming: streamingContent.value,
    error: errorMessage.value, images: [...generatedImages.value], audios: [...generatedAudios.value], videos: [...generatedVideos.value] }
}
function restoreSnapshot(value?: QuickDetailedSnapshot) {
  resetState()
  if (!value) return
  status.value = value.status
  outputLines.value = value.output.map(line => ({ ...line }))
  streamingContent.value = value.streaming
  errorMessage.value = value.error
  generatedImages.value = [...value.images]
  generatedAudios.value = [...value.audios]
  generatedVideos.value = [...value.videos]
}
function publishQuickSnapshot() {
  if (props.quickSelection?.session !== undefined) emit('quick-snapshot', props.quickSelection.session, takeSnapshot())
}
watch(modeKey, (key, previous) => {
  if (initializingIdentity || key === previous || props.quickSelection) return
  testGeneration++ // isolate mode history and pending local media reads
  modeSnapshots.set(previous, { ...takeSnapshot(), model: previous === 'alpha_search' ? alphaSearchModelId.value : selectedModelId.value, prompt: previous === 'alpha_search' ? alphaSearchPrompt.value : testPrompt.value, inputSummary: inputSummary.value })
  const old = modeSnapshots.get(key)
  restoreSnapshot(old)
  inputSummary.value = old?.inputSummary || ''
  if (old) { selectedModelForMode.value = old.model; promptForMode.value = old.prompt }
  else { testPrompt.value = ''; clearMediaUploads(); pickDefaultModelForMode(); applyDefaultPromptForMode() }
  if (!isAlphaSearchTest.value && !(isGrokAccount.value && ['search', 'tts', 'stt', 'realtime'].includes(grokTestMode.value))) pickDefaultModelForMode()
  applyDefaultPromptForMode()
  if (key === 'alpha_search' && !old) {
    alphaSearchModelId.value ||= selectedModelId.value
    alphaSearchPrompt.value ||= t('admin.accounts.openai.alphaSearchTestQueryDefault')
  }
}, { flush: 'sync' })

const loadAvailableModels = async () => {
  const account = props.account
  if (!account) return
  const generation = ++modelLoadGeneration
  const stale = () => generation !== modelLoadGeneration || !props.show || props.account?.id !== account.id

  modelLoadFailed.value = false
  loadingModels.value = true
  try {
    const directory = typeof adminAPI.accounts.getAvailableModelsWithTestCapability === 'function'
      ? await adminAPI.accounts.getAvailableModelsWithTestCapability(account.id)
      : { models: await adminAPI.accounts.getAvailableModels(account.id), testPoolAllowed: false }
    const models = directory.models
    if (stale()) return
    testPoolAllowed.value = directory.testPoolAllowed
    availableModels.value = account.platform === 'gemini' || account.platform === 'antigravity'
      ? sortTestModels(models)
      : models
    // Default selection by platform
    if (availableModels.value.length > 0 && !availableModels.value.some(model => model.id === selectedModelId.value)) {
      if (account.platform === 'gemini') {
        selectedModelId.value = availableModels.value[0].id
      } else {
        // Try to select Sonnet as default, otherwise use first model
        const sonnetModel = availableModels.value.find((m) => m.id.includes('sonnet'))
        selectedModelId.value = sonnetModel?.id || availableModels.value[0].id
      }
      if (isAlphaSearchTest.value && !alphaSearchModelId.value.trim()) alphaSearchModelId.value = selectedModelId.value
    }
    pickDefaultModelForMode()
    applyDefaultPromptForMode()
  } catch (error) {
    if (stale()) return
    console.error('Failed to load available models:', error)
    modelLoadFailed.value = true
  } finally {
    if (!stale()) loadingModels.value = false
  }
}

const resetState = () => {
  status.value = 'idle'
  outputLines.value = []
  streamingContent.value = ''
  errorMessage.value = ''
  generatedImages.value = []
  generatedAudios.value = []
  generatedVideos.value = []
  previewImageUrl.value = ''
}

type ProbeRow = {
  probe: string; status: string; model: string; sent: string
  returned?: string; effort?: string; deadline?: string; detail?: string
}
const probeChoice = ref('')
const probeRunning = ref(false)
const probeStopped = ref(false)
const probeRows = ref<ProbeRow[]>([])
const probeText = (key: string) => t('admin.accounts.openai.probe.' + key)
const probeLabel = (key: string) => key.includes('_') ? probeText(key) : key
const probeChat = computed(() => {
  const extra = props.account?.extra
  return props.account?.type === 'apikey' && (extra?.openai_responses_mode === 'force_chat_completions' ||
    (extra?.openai_responses_mode !== 'force_responses' && extra?.openai_responses_supported === false))
})
const probeTarget = computed(() => {
  const a = props.account
  if (!probeChat.value && (a?.extra?.openai_passthrough === true || a?.extra?.openai_oauth_passthrough === true)) return selectedModelId.value
  return mappedTextTestModel(a, selectedModelId.value)
})
const showProbe = computed(() => {
  const a = props.account
  return !batchActive.value && !props.quickSelection && a?.platform === 'openai' && testMode.value === 'default' &&
    (a.type === 'oauth' || a.type === 'apikey') && a.extra?.synthetic_ui_test !== true && a.credentials?.auth_mode !== 'agent_identity' &&
    readNonVideoCapabilities(a.credentials).includes('chat_completions') && a.extra?.openai_alpha_search_mode !== 'only' &&
    isConcreteTextTestModel(a, selectedModelId.value) && isConcreteTextTestModel(a, probeTarget.value)
})
const canCompare = computed(() => showProbe.value && !probeChat.value && /(?:^|\/)gpt-6[.]3-astra(?:-|$)/i.test(probeTarget.value))
const probeOptions = computed(() => {
  const strict = /gpt-6[.](?:1-sol|2-(?:sol|astra)|3-astra)(?:-|$)/i.test(probeTarget.value)
  let values = ['low', 'medium', 'high', 'xhigh', 'max']
  if (!strict) {
    if (!/gpt-6[.]1-terra/i.test(probeTarget.value)) values.unshift('minimal')
    values.unshift('none')
  }
  const metadata = props.account?.extra?.upstream_model_metadata as { models?: Record<string, { reasoning?: boolean; supported_reasoning_levels?: string[] }> } | undefined
  const capability = metadata?.models?.[probeTarget.value]
  const levels = capability?.reasoning === false ? ['none'] : capability?.supported_reasoning_levels
  if (Array.isArray(levels) && levels.length) values = values.filter(level => levels.includes(level))
  if (canCompare.value) {
    values.push('codex_direct', 'codex_update')
    if (props.account?.type === 'apikey') values.push('api_persistent')
  }
  return [{ value: '', label: probeText('default') }, ...values.map(value => ({ value, label: probeLabel(value) }))]
})
let activeProbe: { controller: AbortController; id: number; reader?: ReadableStreamDefaultReader<Uint8Array> } | undefined
function stopProbe(manual = false) {
  const active = activeProbe
  if (!active) return
  testGeneration++
  activeProbe = undefined
  inFlightAccounts.delete(active.id)
  probeRunning.value = false
  probeStopped.value = manual
  active.controller.abort()
  void active.reader?.cancel().catch(() => undefined)
  resetState()
}
function resetProbe() {
  stopProbe()
  if (probeRows.value.length || probeStopped.value || probeChoice.value) resetState()
  probeRows.value = []
  probeStopped.value = false
  probeChoice.value = ''
}
watch([selectedModelId, testMode, batchActive, () => props.account?.id, () => props.show], resetProbe, { flush: 'sync' })

const handleClose = () => {
  resetProbe()
  batchPanel.value?.stop()
  publishQuickSnapshot()
  emit('close')
}

const addLine = (text: string, className: string = 'text-gray-300') => {
  outputLines.value.push({ text, class: className })
  scrollToBottom()
}

const scrollToBottom = async () => {
  await nextTick()
  if (terminalRef.value) {
    terminalRef.value.scrollTop = terminalRef.value.scrollHeight
  }
}

onBeforeUnmount(() => {
  stopProbe()
  modelLoadGeneration++
  testGeneration++
})

const startTest = async (compare = false) => {
  if (!props.account || !canStartTest.value) return
  quickStarted = performance.now()
  quickActualModel.value = ''

  resetState()
  status.value = 'connecting'
  addLine(t('admin.accounts.startingTestForAccount', { name: props.account.name }), 'text-blue-400')
  addLine(t('admin.accounts.testAccountTypeLabel', { type: props.account.type }), 'text-gray-400')
  if (isGrokAccount.value) {
    const modeLabel =
      grokTestModeOptions.value.find((o) => o.value === grokTestMode.value)?.label || grokTestMode.value
    addLine(t('admin.accounts.grok.selectedTestMode', { mode: modeLabel }), 'text-gray-400')
  }
  addLine('', 'text-gray-300')

  testGeneration++
  const current = testGeneration
  const alphaSearch = isAlphaSearchTest.value
  const accountId = props.account.id
  const probe = showProbe.value ? (compare && canCompare.value ? 'compare' : probeChoice.value) : ''
  const controller = probe ? new AbortController() : undefined
  probeRows.value = []
  probeStopped.value = false
  if (controller) {
    activeProbe = { controller, id: accountId }
    probeRunning.value = true
  }
  const stopOnTerminal = !!probe || alphaSearch || !!props.quickSelection
  const requestSession = props.quickSelection?.session
  inFlightAccounts.add(accountId)
  if (requestSession !== undefined) emit('quick-busy', requestSession, true)
  const stale = () => current !== testGeneration || props.account?.id !== accountId

  try {
    const requestBody: {
      model_id: string
      mapping_target?: string
      reasoning_probe?: string
      prompt?: string
      mode?: string
      image_data_url?: string
      audio_data_url?: string
    } = {
      model_id: alphaSearch ? alphaSearchModelId.value.trim() : showModelSelect.value ? selectedModelId.value : '',
      prompt: alphaSearch ? alphaSearchPrompt.value.trim() : supportsPromptInput.value ? testPrompt.value.trim() : ''
    }
    if (isOpenAIAccount.value) {
      requestBody.mode = testMode.value
    }
    if (isGrokAccount.value) {
      // Always send explicit Grok mode. search/tts/stt/realtime are standalone
      // endpoints (no free-form model select). text/image/video use optional model.
      requestBody.mode = grokTestMode.value
      if (
        grokTestMode.value === 'search' ||
        grokTestMode.value === 'tts' ||
        grokTestMode.value === 'stt' ||
        grokTestMode.value === 'realtime'
      ) {
        requestBody.model_id = ''
      }
      if (uploadImageDataURL.value && (grokTestMode.value === 'image' || grokTestMode.value === 'video')) {
        requestBody.image_data_url = uploadImageDataURL.value
      }
      if (uploadAudioDataURL.value && grokTestMode.value === 'stt') {
        requestBody.audio_data_url = uploadAudioDataURL.value
      }
    }

    if (props.quickSelection) {
      requestBody.model_id = props.quickSelection.mappingKey
      requestBody.mapping_target = props.quickSelection.target
    }

    if (probe) {
      delete requestBody.prompt
      requestBody.reasoning_probe = probe
    }
    inputSummary.value = [requestBody.model_id, requestBody.mode, requestBody.prompt].filter(Boolean).join(' · ')
    // Use the configured API base; EventSource does not support POST.
    const url = buildApiUrl(`/admin/accounts/${props.account.id}/test`)

    // Use fetch with streaming for SSE since EventSource doesn't support POST
    const response = await fetch(url, {
      method: 'POST',
      headers: {
        Authorization: `Bearer ${localStorage.getItem('auth_token')}`,
        'Content-Type': 'application/json',
        [ADMIN_UI_REQUEST_HEADER]: '1'
      },
      ...(controller ? { signal: controller.signal } : {}),
      body: JSON.stringify(requestBody)
    })

    if (!response.ok) {
      await response.text().catch(() => undefined)
      throw new Error(`HTTP error! status: ${response.status}`)
    }

    const reader = response.body?.getReader()
    if (!reader) {
      throw new Error(t('admin.accounts.grok.noResponseBody'))
    }

    if (controller) {
      if (stale()) {
        void reader.cancel().catch(() => undefined)
        return
      }
      if (activeProbe) activeProbe.reader = reader
    }
    const decoder = new TextDecoder()
    let buffer = ''
    let terminalSeen = false

    while (true) {
      const { done, value } = await reader.read()
      if (controller && stale()) return
      if (stale() && !stopOnTerminal) {
        // Drain detached ordinary tests so account recovery can finish.
        if (done) return
        continue
      }
      if (done) {
        if (stale()) return
        break
      }

      buffer += decoder.decode(value, { stream: true })
      const lines = buffer.split('\n')
      buffer = lines.pop() || ''

      for (const line of lines) {
        if (line.startsWith('data: ')) {
          const jsonStr = line.slice(6).trim()
          if (jsonStr) {
            try {
              const event = JSON.parse(jsonStr)
              if (event.type === 'test_complete' || event.type === 'error') terminalSeen = true
              if (!stale() && (!stopOnTerminal || status.value === 'connecting')) handleEvent(event)
            } catch (e) {
              console.error('Failed to parse SSE event:', e)
            }
          }
        }
      }
      if (stopOnTerminal && (stale() ? terminalSeen : status.value !== 'connecting')) {
        void reader.cancel().catch(() => undefined)
        if (stale()) return
        break
      }
    }
    if (stale()) return
    if (status.value === 'connecting') {
      status.value = 'error'
      errorMessage.value = t(alphaSearch ? 'admin.accounts.openai.alphaSearchTestIncomplete' : 'admin.accounts.quickTest.incomplete')
      if (props.quickSelection) emit('quick-result', { success: false, elapsed: performance.now() - quickStarted, error: errorMessage.value, model: quickActualModel.value, session: props.quickSelection.session })
    }
  } catch (error: unknown) {
    if (stale()) return
    status.value = 'error'
    const msg = error instanceof Error ? error.message : t('common.unknownError')
    errorMessage.value = msg
    if (props.quickSelection) emit('quick-result', { success: false, elapsed: performance.now() - quickStarted, error: msg, model: quickActualModel.value, session: props.quickSelection.session })
    addLine(t('admin.accounts.errorPrefix', { message: msg }), 'text-red-400')
  } finally {
    if (!controller || activeProbe?.controller === controller) inFlightAccounts.delete(accountId)
    if (controller && activeProbe?.controller === controller) {
      activeProbe = undefined
      probeRunning.value = false
    }
    if (requestSession !== undefined) emit('quick-busy', requestSession, false)
    if (current === testGeneration) publishQuickSnapshot()
  }
}

const handleEvent = (event: {
  data?: ProbeRow
  type: string
  text?: string
  model?: string
  success?: boolean
  error?: string
  image_url?: string
  audio_url?: string
  video_url?: string
  mime_type?: string
}) => {
  switch (event.type) {
    case 'reasoning_probe_result':
      if (probeRunning.value && event.data) probeRows.value.push(event.data)
      break
    case 'test_start':
      if (isAlphaSearchTest.value) {
        if (event.model) addLine(t('admin.accounts.usingModel', { model: event.model }), 'text-cyan-400')
        addLine(t('admin.accounts.openai.alphaSearchTestRequesting'), 'text-gray-400')
        break
      }
      if (props.quickSelection && event.model) quickActualModel.value = event.model
      addLine(t('admin.accounts.connectedToApi'), 'text-green-400')
      if (event.model) {
        addLine(t('admin.accounts.usingModel', { model: event.model }), 'text-cyan-400')
      }
      addLine(
        isGrokAccount.value
          ? grokTestMode.value === 'video'
            ? t('admin.accounts.sendingVideoRequest')
            : grokTestMode.value === 'image'
              ? t('admin.accounts.sendingImageRequest')
              : grokTestMode.value === 'search'
                ? t('admin.accounts.grok.sendingSearchRequest')
                : grokTestMode.value === 'tts'
                  ? t('admin.accounts.grok.sendingTTSRequest')
                  : grokTestMode.value === 'stt'
                    ? t('admin.accounts.grok.sendingSTTRequest')
                    : grokTestMode.value === 'realtime'
                      ? t('admin.accounts.grok.sendingRealtimeRequest')
                      : t('admin.accounts.sendingTestMessage')
          : supportsImageTest.value
            ? t('admin.accounts.sendingImageRequest')
            : t('admin.accounts.sendingTestMessage'),
        'text-gray-400'
      )
      addLine('', 'text-gray-300')
      addLine(t('admin.accounts.response'), 'text-yellow-400')
      break

    case 'content':
      if (isAlphaSearchTest.value) break
      if (event.text) {
        streamingContent.value += event.text
        scrollToBottom()
      }
      break

    case 'image':
      if (isAlphaSearchTest.value) break
      if (event.image_url) {
        generatedImages.value.push({
          url: event.image_url,
          mimeType: event.mime_type
        })
        addLine(t('admin.accounts.imageReceived', { count: generatedImages.value.length }), 'text-purple-300')
      }
      break

    case 'audio':
      if (isAlphaSearchTest.value) break
      if (event.audio_url) {
        generatedAudios.value.push({
          url: event.audio_url,
          mimeType: event.mime_type
        })
        addLine(t('admin.accounts.audioReceived', { count: generatedAudios.value.length }), 'text-purple-300')
      }
      break

    case 'video':
      if (isAlphaSearchTest.value) break
      if (event.video_url) {
        generatedVideos.value.push({
          url: event.video_url,
          mimeType: event.mime_type
        })
        addLine(t('admin.accounts.videoReceived', { count: generatedVideos.value.length }), 'text-purple-300')
      }
      break

    case 'status':
      if (event.text) {
        addLine(event.text, 'text-cyan-300')
      }
      break

    case 'test_complete':
      // Move streaming content to output lines
      if (streamingContent.value) {
        addLine(streamingContent.value, 'text-green-300')
        streamingContent.value = ''
      }
      if (event.success) {
        status.value = 'success'
      } else {
        status.value = 'error'
        errorMessage.value = event.error || (probeRows.value.length ? probeText('partial') : t('admin.accounts.testFailed'))
      }
      if (props.quickSelection) emit('quick-result', { success: !!event.success, elapsed: performance.now() - quickStarted, error: errorMessage.value, model: quickActualModel.value, session: props.quickSelection.session })
      break

    case 'error':
      status.value = 'error'
      errorMessage.value = event.error || t('common.unknownError')
      if (props.quickSelection) emit('quick-result', { success: false, elapsed: performance.now() - quickStarted, error: errorMessage.value, model: quickActualModel.value, session: props.quickSelection.session })
      if (streamingContent.value) {
        addLine(streamingContent.value, 'text-green-300')
        streamingContent.value = ''
      }
      break
  }
}

const copyOutput = () => {
  const text = outputLines.value.map((l) => l.text).join('\n')
  copyToClipboard(text, t('admin.accounts.outputCopied'))
}

watch(
  () => [props.show, props.account?.id, props.quickSelection?.session] as const,
  async ([show, id, session], previous) => {
    const changed = id !== previous?.[1] || session !== previous?.[2]
    if (changed) {
      initializingIdentity = true
      testGeneration++
      modelLoadGeneration++
      modeSnapshots.clear()
      selectedModelId.value = ''; inputSummary.value = ''; clearMediaUploads()
      testPoolAllowed.value = false
      batchMode.value = !props.quickSelection
      batchWasAvailable.value = false
      testPrompt.value = ''; alphaSearchModelId.value = ''; alphaSearchPrompt.value = ''
      testMode.value = 'default'
      grokTestMode.value = props.quickSelection?.mode || 'text'
      restoreSnapshot(props.quickHistory)
      if (props.quickSelection) {
        selectedModelId.value = props.quickSelection.target
        availableModels.value = [{ id: props.quickSelection.target, display_name: props.quickSelection.target, type: 'model', created_at: '' } as ClaudeModel]
      } else availableModels.value = []
      initializingIdentity = false
      applyDefaultPromptForMode()
    }
    if (!show) {
      batchPanel.value?.stop()
      return
    }
    if (props.account && !props.quickSelection) await loadAvailableModels()
  }, { immediate: true }
)

</script>

<style>
.fade-enter-active,
.fade-leave-active {
  transition: opacity 0.2s ease;
}
.fade-enter-from,
.fade-leave-to {
  opacity: 0;
}
</style>
