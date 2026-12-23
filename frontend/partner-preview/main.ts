import { createApp } from 'vue'
import i18n, { initI18n } from '@/i18n'
import '@/style.css'
import PreviewPage from './PreviewPage.vue'

initI18n().then(() => createApp(PreviewPage).use(i18n).mount('#app'))
