<template>
  <!-- Custom Home Content: Full Page Mode -->
  <div v-if="hasHomeContent" class="min-h-screen">
    <!-- iframe mode -->
    <iframe
      v-if="isHomeContentUrl"
      :src="homeContent.trim()"
      class="h-screen w-full border-0"
      allowfullscreen
    ></iframe>
    <!-- HTML mode - SECURITY: homeContent is admin-only setting, XSS risk is acceptable -->
    <div v-else v-html="homeContent"></div>
  </div>

  <!-- Built-in brand home -->
  <div
    v-else
    data-testid="compact-home"
    class="relative flex min-h-screen flex-col overflow-x-hidden bg-[#f4f7fa] text-gray-900 dark:bg-[#030712] dark:text-white"
  >
    <StreamsBackground labels />
    <header class="relative z-10 border-b border-gray-200/70 bg-white/60 px-3 py-4 backdrop-blur-md sm:px-6 dark:border-dark-800/70 dark:bg-[#030712]/60">
      <nav class="mx-auto flex max-w-5xl flex-wrap items-center justify-between gap-2 sm:gap-4">
        <div class="flex min-w-0 flex-1 items-center gap-2 sm:gap-3">
          <img
            :src="siteLogo || '/logo.svg'"
            alt="Logo"
            class="h-8 w-8 shrink-0 rounded-lg object-contain sm:h-9 sm:w-9"
          />
          <span class="min-w-0 truncate text-[15px] font-semibold sm:text-base"><BrandName :name="siteName" /></span>
        </div>
        <div class="flex max-w-full shrink-0 flex-wrap items-center justify-end gap-0.5 sm:gap-2">
          <LocaleSwitcher />
          <a
            v-if="docUrl"
            :href="docUrl"
            target="_blank"
            rel="noopener noreferrer"
            class="flex h-10 w-8 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 sm:w-10 dark:text-dark-400 dark:hover:bg-dark-800"
            :title="t('home.viewDocs')"
          >
            <Icon name="book" size="md" />
          </a>
          <router-link
            v-if="showModelPlazaEntry"
            to="/model-plaza"
            class="flex h-10 shrink-0 items-center gap-1.5 rounded-lg px-1.5 text-sm sm:px-2.5 font-medium text-gray-500 hover:bg-gray-100 hover:text-gray-700 dark:text-dark-400 dark:hover:bg-dark-800 dark:hover:text-white"
            :title="t('nav.modelPlaza')"
          >
            <Icon name="grid" size="md" />
            <span class="hidden sm:inline">{{ t('nav.modelPlaza') }}</span>
          </router-link>
          <button
            class="flex h-10 w-8 shrink-0 items-center justify-center rounded-lg text-gray-500 hover:bg-gray-100 sm:w-10 dark:text-dark-400 dark:hover:bg-dark-800"
            :title="isDark ? t('home.switchToLight') : t('home.switchToDark')"
            @click="toggleTheme"
          >
            <Icon v-if="isDark" name="sun" size="md" />
            <Icon v-else name="moon" size="md" />
          </button>
          <router-link
            :to="isAuthenticated ? dashboardPath : '/login'"
            class="inline-flex min-h-10 shrink-0 items-center justify-center rounded-lg bg-gray-900 px-2.5 py-2 text-sm font-medium sm:px-4 text-white hover:bg-gray-800 dark:bg-white dark:text-gray-900 dark:hover:bg-gray-200"
          >
            {{ isAuthenticated ? t('home.dashboard') : t('home.login') }}
          </router-link>
        </div>
      </nav>
    </header>

    <main class="relative z-[1] flex min-w-0 flex-1 items-center justify-center px-4 pb-24 pt-8 sm:px-6 sm:pb-20">
      <BrandHero
        :brand="appStore.cachedPublicSettings?.site_brand"
        :site-name="siteName"
        :site-logo="siteLogo"
        :site-subtitle="siteSubtitle"
        :is-authenticated="isAuthenticated"
        :dashboard-path="dashboardPath"
        :show-register="showRegister"
      />
    </main>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore, useAppStore } from '@/stores'
import LocaleSwitcher from '@/components/common/LocaleSwitcher.vue'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import { FeatureFlags, isFeatureFlagEnabled } from '@/utils/featureFlags'
import StreamsBackground from '@/features/brand/components/StreamsBackground.vue'
import BrandName from '@/features/brand/components/BrandName.vue'
import BrandHero from '@/features/brand/components/BrandHero.vue'

const { t } = useI18n()

const authStore = useAuthStore()
const appStore = useAppStore()

// Site settings may arrive after the first render.
const siteName = computed(() => appStore.cachedPublicSettings?.site_name || appStore.siteName || 'Sub2API')
const siteLogo = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.site_logo || appStore.siteLogo || '', { allowRelative: true, allowDataUrl: true }))
const siteSubtitle = computed(() => appStore.cachedPublicSettings?.site_subtitle || 'AI API Gateway Platform')
const docUrl = computed(() => sanitizeUrl(appStore.cachedPublicSettings?.doc_url || appStore.docUrl || ''))
const homeContent = computed(() => appStore.cachedPublicSettings?.home_content || '')
const hasHomeContent = computed(() => homeContent.value.trim().length > 0)
// 与登录页“注册”入口相同的显示条件：注册开放且不是后端模式
const showRegister = computed(
  () =>
    appStore.cachedPublicSettings?.registration_enabled === true &&
    appStore.cachedPublicSettings?.backend_mode_enabled !== true,
)
const modelPlazaEnabled = computed(() => isFeatureFlagEnabled(FeatureFlags.modelPlaza))

// Check if homeContent is a URL (for iframe display)
const isHomeContentUrl = computed(() => {
  const content = homeContent.value.trim()
  return content.startsWith('http://') || content.startsWith('https://')
})

// Theme
const isDark = ref(document.documentElement.classList.contains('dark'))

// Auth state
const isAuthenticated = computed(() => authStore.isAuthenticated)
const modelPlazaRequiresAuth = computed(
  () => appStore.cachedPublicSettings?.model_plaza_require_auth === true,
)
const showModelPlazaEntry = computed(
  () => modelPlazaEnabled.value && (isAuthenticated.value || !modelPlazaRequiresAuth.value),
)
const isAdmin = computed(() => authStore.isAdmin)
const dashboardPath = computed(() => isAdmin.value ? '/admin/dashboard' : '/dashboard')

// Toggle theme
function toggleTheme() {
  isDark.value = !isDark.value
  document.documentElement.classList.toggle('dark', isDark.value)
  localStorage.setItem('theme', isDark.value ? 'dark' : 'light')
}

// Initialize theme
function initTheme() {
  const savedTheme = localStorage.getItem('theme')
  if (
    savedTheme === 'dark' ||
    (!savedTheme && window.matchMedia('(prefers-color-scheme: dark)').matches)
  ) {
    isDark.value = true
    document.documentElement.classList.add('dark')
  }
}

onMounted(() => {
  initTheme()

  // Check auth state
  authStore.checkAuth()

  // Ensure public settings are loaded (will use cache if already loaded from injected config)
  if (!appStore.publicSettingsLoaded) {
    appStore.fetchPublicSettings()
  }
})
</script>
