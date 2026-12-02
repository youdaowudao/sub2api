<template>
  <div class="bg-[#edf2f8] dark:bg-dark-950" :class="canvasPage ? 'h-dvh' : 'min-h-screen'">
    <!-- Background Decoration -->
    <div class="pointer-events-none fixed inset-0 hidden bg-mesh-gradient dark:block"></div>

    <!-- Sidebar -->
    <AppSidebar ref="sidebarRef" :normal-sidebar-collapsed="sidebarBeforeCanvas" />

    <!-- Main Content Area -->
    <div
      class="relative transition-all duration-[250ms]"
      :class="[sidebarCollapsed ? 'lg:ml-[68px]' : 'lg:ml-[232px]', canvasPage ? 'flex h-full flex-col' : 'min-h-screen']"
    >
      <!-- Header -->
      <AppHeader :class="{ 'shrink-0': canvasPage }">
        <template #actions><slot name="header-actions" /></template>
        <template v-if="$slots.headerStatus" #status><slot name="headerStatus" /></template>
      </AppHeader>

      <!-- Main Content -->
      <main ref="contentRef" :class="canvasPage ? 'min-h-0 flex-1' : redesigned ? 'px-[14px] pb-[110px] pt-4 lg:px-6 lg:pb-[120px] lg:pt-5' : 'p-4 md:p-6 lg:p-8'">
        <slot />
      </main>
    </div>
  </div>
</template>

<script setup lang="ts">
import '@/styles/onboarding.css'
import { computed, inject, onBeforeUnmount, onMounted, ref, watch, type ComponentPublicInstance } from 'vue'
import { useRoute } from 'vue-router'
import { useAppStore } from '@/stores'
import { useAuthStore } from '@/stores/auth'
import { useOnboardingTour } from '@/composables/useOnboardingTour'
import { useOnboardingStore } from '@/stores/onboarding'
import AppSidebar from './AppSidebar.vue'
import AppHeader from './AppHeader.vue'
import { pluginLayoutKey } from '@/components/plugins/layoutContext'

const { canvasPage = false } = defineProps<{ canvasPage?: boolean }>()
const route = useRoute()
const redesigned = computed(() => route.path === '/dashboard' || route.path === '/profile')
const appStore = useAppStore()
const authStore = useAuthStore()
const sidebarCollapsed = computed(() => appStore.sidebarCollapsed)
const sidebarBeforeCanvas = ref<boolean>()

watch(() => canvasPage, (enabled, _, onCleanup) => {
  if (!enabled) return

  const desktop = window.matchMedia('(min-width: 1024px)')
  let canvasSidebarCollapsed = true
  const update = () => {
    if (desktop.matches && sidebarBeforeCanvas.value === undefined) {
      sidebarBeforeCanvas.value = appStore.sidebarCollapsed
      appStore.setSidebarCollapsed(canvasSidebarCollapsed)
    } else if (!desktop.matches && sidebarBeforeCanvas.value !== undefined) {
      canvasSidebarCollapsed = appStore.sidebarCollapsed
      appStore.setSidebarCollapsed(sidebarBeforeCanvas.value)
      sidebarBeforeCanvas.value = undefined
    }
  }

  update()
  desktop.addEventListener('change', update)
  onCleanup(() => {
    desktop.removeEventListener('change', update)
    if (sidebarBeforeCanvas.value !== undefined) {
      appStore.setSidebarCollapsed(sidebarBeforeCanvas.value)
      sidebarBeforeCanvas.value = undefined
    }
  })
}, { immediate: true })

const isAdmin = computed(() => authStore.user?.role === 'admin')
const sidebarRef = ref<ComponentPublicInstance | null>(null)
const contentRef = ref<HTMLElement | null>(null)
const anchors = computed(() => ({ navigation: (sidebarRef.value?.$el as HTMLElement) || null, content: contentRef.value }))
const pluginLayout = inject(pluginLayoutKey, null)
if (pluginLayout) pluginLayout.value = anchors
onBeforeUnmount(() => {
  if (pluginLayout && Object.is(pluginLayout.value, anchors)) pluginLayout.value = null
})

const { replayTour } = useOnboardingTour({
  storageKey: isAdmin.value ? 'admin_guide' : 'user_guide',
  autoStart: true
})

const onboardingStore = useOnboardingStore()

onMounted(() => {
  onboardingStore.setReplayCallback(replayTour)
})

defineExpose({ replayTour })
</script>
